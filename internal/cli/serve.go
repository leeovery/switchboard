package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/routercopy"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/skill"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/views"
)

func newServeCommand(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the router in the foreground",
		Long: `Run the router in the foreground, until interrupted or terminated. Claude Code
sends its requests to it through ANTHROPIC_BASE_URL, and it sends each on to
the API on the account chosen for it. The service normally runs it.

It takes up a change to a token file as it comes. Run by the service, it
restarts itself once its config file makes another valid config, an
upgrade replaces it, or the Mac's time zone changes, replacing itself with
its binary in place and handing its listeners over, so no request is
refused; run by hand, it logs that a restart is due. Run by a service
installed before the router had a copy of switchboard of its own, it moves
over to the copy as it starts, writing the service afresh to run it.

It logs to the router's log, and to the terminal when it runs in one.
--log-level overrides SWITCHBOARD_LOG_LEVEL.`,
		Args:        noArgs,
		Annotations: map[string]string{roleAnnotation: string(logs.RoleRouter)},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.checking {
				return a.check(cmd)
			}
			a.trimLaunchdLog(cmd.OutOrStdout(), cmd.ErrOrStderr())
			return a.serve(cmd.Context(), cmd.Root())
		},
	}
	cmd.Flags().Var(levelFlag{&a.logLevel}, "log-level",
		"log at `LEVEL` and above: debug, info, warn or error (default $SWITCHBOARD_LOG_LEVEL, else info)")
	cmd.Flags().BoolVar(&a.checking, handover.CheckFlag, false, "check what the router would start from, the config above all, and exit")
	_ = cmd.Flags().MarkHidden(handover.CheckFlag)
	cmd.Flags().StringVar(&a.from, routercopy.FromFlag, "", "the binary the router upgrades from, of which it runs a copy")
	_ = cmd.Flags().MarkHidden(routercopy.FromFlag)
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		err = hideTokens(cmd, err)
		// Parsing stops at a flag this version lacks, and a router asking puts the check
		// flag last, so a.checking may be unset.
		if slices.Contains(a.Args, "--"+handover.CheckFlag) {
			return refuse(cmd, err)
		}
		return err
	})
	return cmd
}

// serve stats the watched files after heal, which may rewrite the config, and
// before startingFrom reads it, so a change made as it starts calls for a
// restart too.
func (a *app) serve(ctx context.Context, root *cobra.Command) error {
	path, err := a.configFile()
	if err != nil {
		return err
	}
	stateDir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return err
	}
	unhealed := heal(path, stateDir, a.HomeDir)
	exe := a.binary()
	configFile, binary, from, zone := router.Watch(path), router.Watch(exe), router.WatchFrom(a.from, exe), router.Watch(a.ZoneFile)
	cfg, files, err := a.startingFrom(stateDir, path)
	if err != nil {
		return err
	}
	if cfg.Supervised && a.from == "" && a.moveOver(ctx, exe, binary) {
		return nil
	}
	cfg.ConfigFile, cfg.Binary, cfg.From, cfg.Zone = configFile, binary, from, zone
	cfg.Move, cfg.PoolMove, cfg.Unhealed = a.mover(path, stateDir, files, cfg), a.poolMover(path, stateDir), unhealed
	tighten(files)
	a.refreshSkill()
	a.refreshHooks()
	a.refreshShellFiles(root)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return router.Run(ctx, cfg)
}

// moveOver must run before the router listens: handed-over listeners pass to the
// copy untouched, and connections made meanwhile wait to be accepted.
func (a *app) moveOver(ctx context.Context, exe string, binary router.Watched) bool {
	err := a.movingOver(ctx, exe, binary)
	switch {
	case err == nil:
		return true
	case errors.Is(err, service.ErrPutOff):
		logger.Info("not moving over to the router's own copy of switchboard this time; carrying on from the binary it was started as", "binary", exe, "why", err)
	default:
		logger.Warn("can't move over to the router's own copy of switchboard; carrying on from the binary it was started as", "binary", exe, "error", err)
	}
	return false
}

func (a *app) movingOver(ctx context.Context, exe string, binary router.Watched) error {
	if exe == "" {
		return errors.New("this switchboard binary can't be found")
	}
	cfg, err := a.serviceConfig()
	if err != nil {
		return err
	}
	svc, err := service.New(cfg)
	if err != nil {
		return err
	}
	return svc.MoveOver(ctx, service.MovingOver{
		Binary:  exe,
		Running: binary,
		Restart: func(own routercopy.Copy) error {
			logger.Info("moving over to the router's own copy of switchboard", "copy", own.Path(), "from", exe, "listeners", a.Getenv(handover.Variable))
			return a.Exec(own.Path(), asCopy(a.Args, own.Path(), exe), a.Environ())
		},
	})
}

func asCopy(argv []string, own, from string) []string {
	return slices.Concat([]string{own}, argv[min(1, len(argv)):], []string{"--" + routercopy.FromFlag, from})
}

// check answers as handover.Ask reads it: nothing if the router could start,
// else why not.
func (a *app) check(cmd *cobra.Command) error {
	if _, err := a.startable(); err != nil {
		return refuse(cmd, err)
	}
	return nil
}

func (a *app) startable() (router.Config, error) {
	path, err := a.configFile()
	if err != nil {
		return router.Config{}, err
	}
	stateDir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return router.Config{}, err
	}
	return a.startableAt(service.Start{StateDir: stateDir, ConfigFile: path})
}

func (a *app) startableAt(start service.Start) (router.Config, error) {
	if start.LogLevel != "" {
		if _, err := logs.ParseLevel(start.LogLevel); err != nil {
			return router.Config{}, fmt.Errorf("--log-level: %w", err)
		}
	}
	cfg, _, err := a.startingFrom(start.StateDir, start.ConfigFile)
	if err != nil {
		return router.Config{}, err
	}
	return cfg, router.Startable(cfg)
}

func (a *app) startableIn(start service.Start) error {
	_, err := a.startableAt(start)
	return err
}

func refuse(cmd *cobra.Command, err error) error {
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	_, _ = io.WriteString(cmd.OutOrStdout(), err.Error()+"\n")
	// The router asking says why at warn.
	return expected{refusal{err}}
}

type refusal struct {
	error
}

func (r refusal) Unwrap() error {
	return r.error
}

func (a *app) startingFrom(stateDir, path string) (router.Config, tokens.Store, error) {
	cfg, err := a.loadConfigAt(path)
	if err != nil {
		return router.Config{}, tokens.Store{}, err
	}
	files := tokens.NewStore(stateDir, a.UID)
	return router.Config{
		Accounts:      cfg.Accounts,
		Pools:         cfg.Pools,
		Token:         files.Read,
		Taken:         files.Taken,
		Upstream:      cfg.Upstream,
		Provider:      claude.Provider{},
		Prober:        installedProber{upstream: cfg.Upstream, version: a.ClaudeVersion},
		Policy:        claude.Policy(),
		Prime:         cfg.Prime,
		Now:           a.Now,
		Version:       a.Version,
		Notifier:      a.Notifier,
		Notifications: cfg.Notifications,
		History:       cfg.History,
		Ledger:        cfg.Ledger,
		Digester:      views.Digests{},
		Export:        cfg.Export,
		Pace:          cfg.Pace,
		HomeDir:       a.HomeDir,
		Listen:        cfg.Listen,
		StateDir:      stateDir,
		Supervised:    a.Getenv(launchdJob) == service.Label,
		Exec:          a.Exec,
		Check:         a.Check,
		Args:          a.Args,
		Environ:       a.Environ(),
		Handed:        a.Getenv(handover.Variable),
		WatchEvery:    a.WatchEvery,
		Formerly:      formerly(stateDir),
	}, files, nil
}

// launchd sets this variable to the label of the job it runs a program as.
const launchdJob = "XPC_SERVICE_NAME"

// held are the router's own output, trimmed only if it's launchd's log: nothing
// else trims that.
func (a *app) trimLaunchdLog(held ...io.Writer) {
	stateDir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return
	}
	path := service.LogIn(stateDir)
	if err := logs.TrimOutput(path, held...); err != nil {
		logger.Warn("can't trim launchd's log", "path", path, "error", err)
	}
}

func (a *app) binary() string {
	exe, err := a.Executable()
	if err != nil {
		logger.Warn("can't find this switchboard binary, so an upgrade won't restart the router", "error", err)
		return ""
	}
	return exe
}

func tighten(files tokens.Store) {
	was, tightened, err := files.Tighten()
	switch {
	case err != nil:
		logger.Warn("can't make the tokens directory private", "path", files.Dir(), "error", err)
	case tightened:
		logger.Info("made the tokens directory private", "path", files.Dir(), "was", fmt.Sprintf("%04o", was))
	}
}

func (a *app) refreshSkill() {
	path, err := skill.Path(a.Getenv, a.HomeDir)
	if err != nil {
		logger.Warn("can't find the skill to bring it up to date", "error", err)
		return
	}
	found, err := skill.Refresh(path)
	switch {
	case err != nil:
		logger.Warn("can't bring the skill up to date", "path", path, "error", err)
	case !found.Installed:
		logger.Info("no skill installed to bring up to date; setup writes it", "path", path)
	case found.Rewritten:
		logger.Info("brought the skill up to date", "path", path, "was", found.Was, "version", skill.Version())
	default:
		logger.Info("the skill is up to date", "path", path, "version", found.Was)
	}
}

func (a *app) refreshHooks() {
	files, err := hooks.In(a.Getenv, a.HomeDir)
	if err != nil {
		logger.Warn("can't find the hooks to bring them up to date", "error", err)
		return
	}
	outcome, err := files.Refresh()
	switch {
	case err != nil:
		logger.Warn("can't bring the hooks up to date", "path", files.Settings, "error", err)
	case outcome == hooks.Absent:
		logger.Info("no hooks installed to bring up to date; setup installs them", "path", files.Settings)
	case outcome == hooks.PutRight:
		logger.Info("brought the hooks up to date", "path", files.Settings)
	default:
		logger.Info("the hooks are up to date", "path", files.Settings)
	}
}

type installedProber struct {
	upstream string
	version  func() string
}

func (p installedProber) Probe(ctx context.Context, token string, transport http.RoundTripper) (quota.Probe, error) {
	prober := &claude.Prober{Upstream: p.upstream, Version: p.version(), Transport: transport}
	return prober.Probe(ctx, token)
}

type levelFlag struct {
	level *slog.Leveler
}

func (f levelFlag) String() string {
	if *f.level == nil {
		return ""
	}
	return strings.ToLower((*f.level).Level().String())
}

func (f levelFlag) Set(name string) error {
	level, err := logs.ParseLevel(name)
	if err != nil {
		return err
	}
	*f.level = level
	return nil
}

func (f levelFlag) Type() string {
	return "level"
}
