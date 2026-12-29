// Package cli is switchboard's command line. Commands stay thin: they parse
// flags, call the packages that do the work, and print.
package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/interrupts"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/setup/screen"
	"github.com/leeovery/switchboard/internal/setuptoken"
	"github.com/leeovery/switchboard/internal/shell"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/swipe"
	"github.com/leeovery/switchboard/internal/tokens"
)

// Deps is what the commands take from the process around them.
type Deps struct {
	Version string
	Getenv  func(key string) string
	Environ func() []string
	Args    []string
	HomeDir func() (string, error)
	Getwd   func() (string, error)
	// nil tells the router of no project.
	FindProject func(dir string) (string, bool)
	// nil finds no session that claude was started within.
	Processes launch.Processes
	// nil asks none.
	TmuxSession func() (string, error)
	// nil: no directory is in a repository.
	RepositoryOf func(dir string) (string, bool)
	// nil reads every project as status.ProjectOf does, and finds no directories
	// to fence a pool to.
	Root       fs.FS
	Executable func() (string, error)
	Now        func() time.Time
	// Every read asks it, as a watch can outlive the version it started with.
	ClaudeVersion func() string
	Watch         func(ctx context.Context, cfg watch.Config, out io.Writer, environ []string) error
	SetupScreen   func(ctx context.Context, cfg screen.Config, out io.Writer, environ []string) (screen.Left, error)
	Notifier      Notifier
	// Zero means every half second.
	FollowEvery time.Duration
	// Zero means every 3 seconds.
	WatchEvery        time.Duration
	Exec              func(path string, argv, env []string) error
	Check             handover.Runner
	Launchctl, Plutil service.Runner
	LoginShell        shell.Runner
	// nil reads it natural, macOS's default.
	Scrolling              swipe.Runner
	Browser, PrivateWindow setuptoken.Opener
	// nil makes it with claude setup-token.
	TokenMaker setup.TokenMaker
	// nil takes them through os/signal.
	Interrupt     func(context.Context) (context.Context, context.CancelFunc)
	Hold          interrupts.Holder
	Hidden        func(stdin io.Reader) (read func() ([]byte, error), ok bool)
	Terminal      func(out io.Writer) bool
	TerminalInput func(in io.Reader) bool
	Background    func(out io.Writer) color.Color
	// The token files must belong to UID.
	GOOS  string
	UID   int
	PID   int
	Pause func(time.Duration)
	// Zero means switchboard's own.
	Patience launch.Patience
	ZoneFile string
}

type Notifier interface {
	Notify(ctx context.Context, message string) error
	Prepare(ctx context.Context)
	Uninstall(ctx context.Context) error
}

const roleAnnotation = "log-role"

// unmadeAnnotation marks a command whose logging mustn't make the state
// directory: uninstall may have removed it.
const unmadeAnnotation = "log-unmade"

var logger = logs.For("cli")

func NewRootCommand(deps Deps) *cobra.Command {
	a := &app{Deps: deps}
	root := &cobra.Command{
		Use:     "switchboard",
		Short:   "Spread Claude Code sessions across several Claude subscriptions",
		Version: deps.Version,
		// Flags and arguments have parsed by the time this runs, so usage still
		// follows a mistyped command line but not a failure after it.
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			cmd.SilenceUsage = true
			a.startLog(cmd)
		},
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetVersionTemplate(versionTemplate)
	root.PersistentFlags().StringVar(&a.configPath, "config", "",
		"config file (default $SWITCHBOARD_CONFIG, else $XDG_CONFIG_HOME/switchboard/config.toml, else ~/.config/switchboard/config.toml)")
	root.SetFlagErrorFunc(hideTokens)
	root.AddCommand(newAccountsCommand(a), newSetupCommand(a), newUninstallCommand(a), newStatusCommand(a), newUsageCommand(a), newPaceCommand(a), newDashboardCommand(a), newRequestsCommand(a),
		newHistoryCommand(a), newSessionsCommand(a), newEventsCommand(a), newExportCommand(a), newImportCommand(a), newLogsCommand(a), newServeCommand(a), newPinCommand(a), newRunCommand(a),
		newServiceCommand(a), newVersionCommand(a), newHookCommand(a), newPoolCommand(a), newAgentCommand())
	return root
}

// Args returns what the root command parses for a process started as argv. Run
// by the name claude, every argument is Claude Code's.
func Args(argv []string) []string {
	if len(argv) == 0 {
		// Never nil, for which Cobra parses os.Args itself.
		return []string{}
	}
	if filepath.Base(argv[0]) != claude.Command {
		return argv[1:]
	}
	return append([]string{"run", "--"}, argv[1:]...)
}

func Execute(root *cobra.Command) int {
	status := 0
	if cmd, err := root.ExecuteC(); err != nil {
		logger.Log(context.Background(), failureLevel(err), "command failed", "command", cmd.CommandPath(), "error", err)
		status = exitStatus(err)
	}
	logs.Close(status)
	return status
}

func exitStatus(err error) int {
	if errors.Is(err, accounts.ErrInterrupted) {
		return interruptedStatus
	}
	if _, ok := errors.AsType[refusal](err); ok {
		return handover.Refused
	}
	return 1
}

const interruptedStatus = 130

// Cobra's errors quote what it was given, which may hold a token.
func hideTokens(_ *cobra.Command, err error) error {
	if err == nil || !redact.HoldsToken(err.Error()) {
		return err
	}
	return errors.New(redact.Text(err.Error()))
}

func noArgs(cmd *cobra.Command, args []string) error {
	return hideTokens(cmd, cobra.NoArgs(cmd, args))
}

// expected is logged at debug: a statusline asking every few seconds would
// fill the log with warnings.
type expected struct {
	error
}

func (e expected) Unwrap() error {
	return e.error
}

func failureLevel(err error) slog.Level {
	if _, ok := errors.AsType[expected](err); ok {
		return slog.LevelDebug
	}
	if errors.Is(err, accounts.ErrInterrupted) {
		return slog.LevelInfo
	}
	return slog.LevelWarn
}

type app struct {
	Deps
	configPath string
	logLevel   slog.Leveler
	checking   bool
	// from is the binary service install was run by, of which the router runs a
	// copy.
	from      string
	noted     func() string
	notedOnce sync.Once
	// logging lets a dashboard whose restart failed open its log again.
	logging logs.Options
}

// A command never fails for its log: with no state directory it logs nowhere.
func (a *app) startLog(cmd *cobra.Command) {
	dir, _ := a.logDir()
	if _, unmade := cmd.Annotations[unmadeAnnotation]; unmade && !a.stateThere() {
		dir = ""
	}
	role := logs.Role(cmd.Annotations[roleAnnotation])
	if a.checking {
		role = logs.RoleCLI
	}
	a.logging = logs.Options{
		Dir:     dir,
		Role:    role,
		Level:   a.logLevel,
		Getenv:  a.Getenv,
		Mirror:  mirror(cmd, role),
		Version: a.Version,
		Command: cmd.CommandPath(),
	}
	logs.Init(a.logging)
}

func mirror(cmd *cobra.Command, role logs.Role) io.Writer {
	if role != logs.RoleRouter {
		return nil
	}
	if f, ok := cmd.ErrOrStderr().(term.File); ok && term.IsTerminal(f.Fd()) {
		return f
	}
	return nil
}

func (a *app) stateThere() bool {
	state, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return false
	}
	_, err = os.Stat(state)
	return err == nil
}

func (a *app) logDir() (string, error) {
	state, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return "", err
	}
	return logs.Dir(state), nil
}

func (a *app) tokens() (tokens.Store, error) {
	dir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return tokens.Store{}, err
	}
	return tokens.NewStore(dir, a.UID), nil
}

func (a *app) readToken(id string) (tokens.Token, error) {
	files, err := a.tokens()
	if err != nil {
		return tokens.Token{}, err
	}
	return files.Read(id)
}

func (a *app) tokenTaken(id string, token tokens.Token) (time.Time, error) {
	files, err := a.tokens()
	if err != nil {
		return time.Time{}, err
	}
	return files.Taken(id, token)
}

var errRouterDown = fmt.Errorf("%w: start it with switchboard service install (or switchboard serve)", router.ErrNotRunning)

func (a *app) routerClient() (*router.Client, error) {
	dir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return nil, err
	}
	return router.NewClient(router.SocketPath(dir)), nil
}

func fromRouter(err error) error {
	if router.IsNotRunning(err) {
		return errRouterDown
	}
	return err
}

var errChangeUnanswered = errors.New("the router closed as it was asked, so it may or may not have made the change: switchboard status shows which")

func fromRouterChange(err error) error {
	if errors.Is(err, router.ErrUnanswered) {
		return errChangeUnanswered
	}
	return fromRouter(err)
}

func (a *app) loadConfig() (*config.Config, error) {
	path, err := a.configFile()
	if err != nil {
		return nil, err
	}
	return a.loadConfigAt(path)
}

func (a *app) loadConfigAt(path string) (*config.Config, error) {
	cfg, err := config.Load(path, a.HomeDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no config file at %s: run switchboard setup, which adds your accounts and writes it", redact.Text(path))
	}
	if err != nil {
		return nil, err
	}
	logger.Debug("loaded config", "path", path, "accounts", len(cfg.Accounts))
	return cfg, nil
}

func (a *app) configFile() (string, error) {
	if a.configPath != "" {
		return a.configPath, nil
	}
	return config.Path(a.Getenv, a.HomeDir)
}

func (a *app) collect(ctx context.Context, probe bool, r status.Read, pool string) (*config.Config, status.Document, error) {
	cfg, err := a.loadConfig()
	if err != nil {
		return nil, status.Document{}, err
	}
	doc, _, err := a.source(ctx, cfg, probe).inPool(pool).Read(ctx, r)
	return cfg, doc, poolFlagNeeded(err)
}

// A router goes on answering with the config it has while a new one is refused,
// so its document is read if ours can't be. It's asked once, so the config's
// error comes at once if no router runs.
func (a *app) statusDocument(ctx context.Context, probe bool, r status.Read, pool string) (doc status.Document, unread, err error) {
	cfg, doc, err := a.collect(ctx, probe, r, pool)
	if cfg != nil || probe {
		return doc, nil, err
	}
	source := a.routerSource().inPool(pool)
	source.patience = launch.Patience{Answer: cmp.Or(a.Patience.Answer, launch.AskTimeout)}
	doc, _, readErr := source.Read(ctx, status.Read{Refresh: r.Refresh})
	if readErr != nil {
		logger.Debug("can't read the router's document either", "error", readErr)
		return status.Document{}, nil, err
	}
	return doc, err, nil
}

// Every command that reports usage reads it through source.
func (a *app) source(ctx context.Context, cfg *config.Config, probe bool) usageSource {
	source := a.routerSource()
	source.probe = probeSource{
		deps: a.Deps, readToken: a.readToken, tokenTaken: a.tokenTaken, upstream: cfg.Upstream,
		pooled: sync.OnceValues(func() (*config.Config, error) { return a.pooledConfig(ctx, cfg) }), prime: cfg.Prime,
	}
	source.ask = !probe
	return source
}

func (a *app) routerSource() usageSource {
	source := usageSource{ask: true, patience: a.Patience}
	// Without a state directory there's no socket, which reads as a router that
	// isn't running.
	var err error
	if source.router, err = a.routerClient(); err != nil {
		logger.Debug("can't find the router", "error", err)
	}
	return source
}
