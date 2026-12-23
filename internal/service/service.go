// Package service manages the LaunchAgent that keeps the router running on
// macOS.
package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/routercopy"
	"github.com/leeovery/switchboard/internal/tokens"
)

var logger = logs.For("service")

const Label = "io.github.leeovery.switchboard"

const (
	StartWait      = 5 * time.Second
	startPoll      = 100 * time.Millisecond
	bootstrapTries = 5
	bootstrapPause = 500 * time.Millisecond
	unloadPoll     = 250 * time.Millisecond
)

var (
	ErrUnsupported = errors.New("the service is macOS only for now: elsewhere, run switchboard serve under your system's service manager")
	ErrNotLoaded   = errors.New("the service isn't loaded")
)

type Router interface {
	Health(ctx context.Context) (router.Health, error)
	Restart(ctx context.Context) (router.Restart, error)
}

type Restarting int

const (
	InPlace Restarting = iota
	ByLaunchd
)

func (r Restarting) String() string {
	if r == InPlace {
		return "it restarts in place"
	}
	return "launchd starts it again"
}

type Config struct {
	GOOS string
	// The token files must belong to UID.
	UID               int
	Home              string
	Getenv            func(key string) string
	StateDir          string
	Launchctl, Plutil Runner
	// The router whose state is in StateDir.
	Router   Router
	RouterAt func(stateDir string) Router
	// Hold takes SIGINT, SIGTERM, SIGHUP and SIGPIPE until release: SIGPIPE so a
	// write to a reader that's gone fails, not ends the process. nil holds them
	// through os/signal. Finishing, nil for none, is told of the first interrupt.
	Hold      func(caught chan<- os.Signal) (release func())
	Finishing func()
	// nil waits on the system's clock.
	Clock Clock
}

// A Clock's Sleep must move Now on, or the waits for launchd never end.
type Clock interface {
	Now() time.Time
	Sleep(d time.Duration)
}

type systemClock struct{}

func (systemClock) Now() time.Time        { return time.Now() }
func (systemClock) Sleep(d time.Duration) { time.Sleep(d) }

type Service struct {
	cfg Config
	// home is "" for the user's own.
	home      string
	emptyHome bool
	unplaced  bool
	// also are routers it may run besides cfg.Router's. base is nil unless the service
	// is seen in another environment.
	also []Router
	base *Service
}

func New(cfg Config) (*Service, error) {
	if cfg.GOOS != "darwin" {
		return nil, ErrUnsupported
	}
	return &Service{cfg: cfg}, nil
}

func (s *Service) Plist() string {
	return filepath.Join(s.cfg.Home, "Library", "LaunchAgents", Label+".plist")
}

func (s *Service) Log() string {
	return LogIn(s.cfg.StateDir)
}

func LogIn(stateDir string) string {
	return filepath.Join(logs.Dir(stateDir), "launchd.log")
}

type InstallOptions struct {
	Executable string
	// "" for the one it finds itself.
	Config string
	// "" for the one SWITCHBOARD_LOG_LEVEL names.
	LogLevel string
	Accounts config.Accounts
	// nil has Install work it out. Only Options and Planned set it, as it decides
	// where the router keeps its state and tokens.
	environment map[string]string
	unread      error
}

type Swap int

const (
	NotSwapped Swap = iota
	SwapFailed
	Swapped
)

type Installed struct {
	// Swap is given with an error too: Swapped if only the wait for the router was
	// cut short.
	Swap     Swap
	Warnings []string
	// nil if none answered within StartWait.
	Router *router.Health
	// Unread is why the plist in place couldn't be read back, so variables added to it
	// by hand are gone. nil if it could, or there was none.
	Unread error
}

// Install refuses a binary that won't last, such as go run's. Once the swap begins
// it finishes whatever ctx does, which can take minutes. Installed.Swap is set
// even when it fails.
func (s *Service) Install(ctx context.Context, opts InstallOptions) (Installed, error) {
	s, opts, err := s.Planned(ctx, opts)
	if err != nil {
		return Installed{}, err
	}
	a, err := s.describe(opts)
	if err != nil {
		return Installed{}, err
	}
	if err := context.Cause(ctx); err != nil {
		return Installed{}, err
	}
	unlock, err := a.own.Lock()
	if err != nil {
		return Installed{}, err
	}
	defer unlock()
	if err := a.placeCopy(); err != nil {
		return Installed{}, err
	}
	before, i, _ := s.answering(ctx)
	if swap, err := s.swap(ctx, a, unlock); err != nil {
		return Installed{Swap: swap}, err
	}
	// With none answering before, one that answers now is launchd's, wherever it is.
	// With one answering, it may be a router run some other way.
	waitFor := s.routers()
	if i >= 0 {
		waitFor = waitFor[:1]
	}
	h, at := s.waitForRouter(ctx, waitFor, before, StartWait)
	if err := context.Cause(ctx); err != nil {
		return Installed{Swap: Swapped}, err
	}
	installed := Installed{Swap: Swapped, Router: h, Unread: opts.unread}
	// Judged where the router answered, whose token files it reads.
	if s.seenAt(at).tokenless(opts.Accounts) {
		installed.Warnings = append(installed.Warnings, "no account has a usable token, so the router will have nothing to route to: switchboard accounts says why")
		logger.Warn("no account has a usable token")
	}
	return installed, nil
}

func (s *Service) describe(opts InstallOptions) (agent, error) {
	binary, built, err := s.binary(opts.Executable)
	if err != nil {
		return agent{}, err
	}
	opts.Executable = binary
	a, err := s.agent(opts)
	if err != nil {
		return agent{}, err
	}
	a.built = built
	return a, nil
}

// placeCopy copies what the binary led to when described, so an upgrade since
// isn't copied unjudged. Replacing the copy is safe under a running router, as the
// rename leaves it the old file.
func (a agent) placeCopy() error {
	if err := a.own.RemoveLeftovers(); err != nil {
		return err
	}
	matches, err := a.own.Matches(a.built)
	if err != nil || matches {
		return err
	}
	return a.own.Make(a.built)
}

func (s *Service) tokenless(accounts config.Accounts) bool {
	files := tokens.NewStore(s.cfg.StateDir, s.cfg.UID)
	return len(accounts) > 0 && !slices.ContainsFunc(accounts, func(a config.Account) bool {
		_, err := files.Read(a.ID)
		return err == nil
	})
}

func (s *Service) Uninstall(ctx context.Context) (removed bool, err error) {
	own, err := s.installedCopy(ctx)
	if err != nil {
		return false, err
	}
	if err := s.unload(ctx); err != nil {
		return false, err
	}
	removed, err = s.removePlist()
	if err != nil {
		return false, err
	}
	return removed, own.Remove()
}

func (s *Service) removePlist() (bool, error) {
	err := os.Remove(s.Plist())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("remove the service's plist: %w", err)
	}
	logger.Info("uninstalled the service", "plist", s.Plist())
	return true, nil
}

func (s *Service) installedCopy(ctx context.Context) (routercopy.Copy, error) {
	seen := s
	if opts, err := s.Options(ctx); err == nil {
		if installed, err := s.For(opts); err == nil {
			seen = installed
		}
	}
	return seen.routerCopy()
}

// Restart returns nil if no router answers in time. It calls draining while the
// router finishes its requests, before it waits.
func (s *Service) Restart(ctx context.Context, draining func(Restarting)) (*router.Health, error) {
	loaded, err := s.loaded(ctx)
	switch {
	case err != nil:
		return nil, err
	case !loaded:
		return nil, ErrNotLoaded
	}
	answering, i, _ := s.answering(ctx)
	if i < 0 {
		return s.startAfresh(ctx)
	}
	rt := s.routers()[i]
	how, before, err := s.restart(ctx, answering, rt, i > 0 || s.unplaced)
	if err != nil {
		return nil, err
	}
	draining(how)
	h, _ := s.waitForRouter(ctx, []Router{rt}, before, exitTimeout+StartWait)
	return h, nil
}

// restart also returns the health to await a replacement of, as rt may have
// restarted since it answered. A router too old to be asked gets SIGTERM, unless
// elsewhere: then it isn't known to be launchd's, which is left alone.
func (s *Service) restart(ctx context.Context, answering router.Health, rt Router, elsewhere bool) (Restarting, router.Health, error) {
	asked, err := rt.Restart(ctx)
	switch {
	case err == nil && asked.InPlace:
		logger.Info("restarting the router in place", "pid", asked.PID)
		return InPlace, asked.Health, nil
	case err == nil:
		logger.Info("restarting the router, which can't replace itself, for launchd to start again", "pid", asked.PID)
		return ByLaunchd, asked.Health, nil
	case !errors.Is(err, router.ErrNoRestart):
		return 0, router.Health{}, err
	case elsewhere:
		return 0, router.Health{}, fmt.Errorf("%w, and it isn't known to be the one launchd runs, as it answers where this shell keeps its state, not where the service's plist does, or the plist couldn't say: launchd's job is left alone", err)
	}
	if killed := s.launchctl(ctx, "kill", "SIGTERM", s.target()); killed != nil {
		return 0, router.Health{}, killed
	}
	logger.Info("stopping the router, for launchd to start again", "pid", answering.PID, "error", err)
	return ByLaunchd, answering, nil
}

// None answered before, so any that answers now is the one launchd started.
func (s *Service) startAfresh(ctx context.Context) (*router.Health, error) {
	if err := s.launchctl(ctx, "kickstart", "-k", s.target()); err != nil {
		return nil, err
	}
	logger.Info("started the service afresh")
	h, _ := s.waitForRouter(ctx, s.routers(), router.Health{}, StartWait)
	return h, nil
}

type Status struct {
	Installed, Loaded bool
	// PID is 0 if no router runs or it can't be read. StateUnread is print saying
	// neither, so whether one runs is unknown.
	Running, StateUnread bool
	PID                  int
	// Router is nil if none answered, and RouterErr then says why. Elsewhere is the
	// answer coming from the asker's state directory, so which router the service
	// runs can't be told.
	Router    *router.Health
	RouterErr error
	Elsewhere bool
	// MissingCopy is the copy's path if the plist runs it and it's gone, else "".
	MissingCopy string
	// Direct is the binary the plist runs itself, as one written before the router's
	// copy does, else "".
	Direct string
	// LoadedDirect is that for launchd's loaded job where the plist runs the copy: a
	// router that moved over, until launchd loads the plist again. Else "".
	LoadedDirect string
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	_, err := os.Stat(s.Plist())
	st := Status{Installed: err == nil}
	j, err := s.job(ctx)
	if err != nil {
		return Status{}, err
	}
	st.Loaded, st.Running, st.StateUnread, st.PID = j.loaded, j.running, j.unread, j.pid
	st.MissingCopy, st.Direct, st.LoadedDirect = s.runsCopy(ctx, j.program)
	if h, i, err := s.answering(ctx); i >= 0 {
		st.Router, st.Elsewhere = &h, i > 0
	} else {
		st.RouterErr = err
	}
	return st, nil
}

func (s *Service) runsCopy(ctx context.Context, loaded []string) (missing, direct, loadedDirect string) {
	if s.unplaced {
		return "", "", ""
	}
	installed, err := s.readPlist(ctx)
	if err != nil {
		return "", "", ""
	}
	program, _ := lookup(installed, "ProgramArguments")
	args := program.strings()
	own, err := s.routerCopy()
	if err != nil || len(args) == 0 {
		return "", "", ""
	}
	if args[0] != own.Path() {
		return "", itself(args, own), ""
	}
	if own.Missing() {
		missing = own.Path()
	}
	return missing, "", itself(loaded, own)
}

func itself(program []string, own routercopy.Copy) string {
	if len(program) == 0 || program[0] == own.Path() {
		return ""
	}
	_, flags, _ := arguments(program)
	if _, from := lookup(flags, fromFlag); from {
		return ""
	}
	return program[0]
}

// Answered fails if h is nil: no router answered Install or Restart.
func (s *Service) Answered(h *router.Health) error {
	if h == nil {
		return fmt.Errorf("the router didn't answer within %v of starting: see why with switchboard logs router, and in %s", StartWait, s.Log())
	}
	return nil
}

func Health(h router.Health) string {
	return fmt.Sprintf("%s, pid %d", Healthy(h), h.PID)
}

func Healthy(h router.Health) string {
	if !h.OK {
		return "unhealthy: " + h.Reason
	}
	return "healthy"
}

func (s *Service) domain() string {
	return "gui/" + strconv.Itoa(s.cfg.UID)
}

func (s *Service) target() string {
	return s.domain() + "/" + Label
}

// Binary keeps the path exe was run by, not where its links lead, so a link such
// as Homebrew's stays the one an upgrade moves on.
func (s *Service) Binary(exe string) (string, error) {
	path, _, err := s.binary(exe)
	return path, err
}

func (s *Service) binary(exe string) (path, built string, err error) {
	path, err = filepath.Abs(exe)
	if err != nil {
		return "", "", fmt.Errorf("find this switchboard binary: %w", err)
	}
	built, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", fmt.Errorf("find this switchboard binary: %w", err)
	}
	if temporary(built, cmp.Or(s.cfg.Getenv("TMPDIR"), "/tmp")) {
		return "", "", fmt.Errorf("this switchboard is a temporary build, %s, which won't last: use one that does, such as Homebrew's or one go install built", built)
	}
	return path, built, nil
}

// go run builds in a go-build directory.
func temporary(path, tmp string) bool {
	if slices.ContainsFunc(strings.Split(filepath.Dir(path), string(filepath.Separator)), isGoBuild) {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	rel, err := filepath.Rel(tmp, path)
	return err == nil && filepath.IsLocal(rel)
}

func isGoBuild(dir string) bool {
	return strings.HasPrefix(dir, "go-build")
}

func absolute(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	return filepath.Abs(path)
}

// launchd leaves making its log's directory to us.
func (s *Service) write(a agent) error {
	data, err := a.plist()
	if err != nil {
		return fmt.Errorf("describe the service: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.Plist()), 0o755); err != nil {
		return fmt.Errorf("create the LaunchAgents directory: %w", err)
	}
	if err := logs.MakeDir(filepath.Dir(a.Log)); err != nil {
		return err
	}
	return s.writePlist(data)
}

// Through any link in the plist's place.
func (s *Service) writePlist(data []byte) error {
	target, err := atomicfile.Target(s.Plist())
	if err != nil {
		return fmt.Errorf("find where the service's plist goes: %w", err)
	}
	if err := atomicfile.Write(target, data, 0o644); err != nil {
		return fmt.Errorf("write the service's plist: %w", err)
	}
	return nil
}

// launchd refuses to load a service it hasn't finished letting go, with "5:
// Input/output error", so it tries till until, then bootstrapTries times more.
func (s *Service) bootstrap(ctx context.Context, until time.Time) error {
	late := 0
	for try := 1; ; try++ {
		err := s.launchctl(ctx, "bootstrap", s.domain(), s.Plist())
		switch {
		case err == nil && try > 1:
			logger.Info("launchd loaded the service", "tries", try)
			return nil
		case err == nil:
			return nil
		case try == 1:
			logger.Info("launchd didn't load the service; trying again", "error", err)
		}
		if !s.clock().Now().Before(until) {
			if late++; late == bootstrapTries {
				return err
			}
		}
		s.clock().Sleep(bootstrapPause)
	}
}

func (s *Service) unload(ctx context.Context) error {
	loaded, err := s.loaded(ctx)
	if err != nil || !loaded {
		return err
	}
	_, err = s.bootOut(ctx)
	return err
}

func (s *Service) Answering(ctx context.Context) *router.Health {
	if h, i, _ := s.answering(ctx); i >= 0 {
		return &h
	}
	return nil
}

func (s *Service) answering(ctx context.Context) (router.Health, int, error) {
	return answeringOf(ctx, s.routers())
}

func answeringOf(ctx context.Context, routers []Router) (router.Health, int, error) {
	var first error
	for i, rt := range routers {
		h, err := rt.Health(ctx)
		if err == nil {
			return h, i, nil
		}
		if i == 0 {
			first = err
		}
	}
	return router.Health{}, -1, first
}

// The first is the one at its state directory.
func (s *Service) routers() []Router {
	return append([]Router{s.cfg.Router}, s.also...)
}

func (s *Service) Await(ctx context.Context, wait time.Duration) *router.Health {
	h, _ := s.waitForRouter(ctx, s.routers(), router.Health{}, wait)
	return h
}

// before may not have stopped yet, so its answer doesn't count.
func (s *Service) waitForRouter(ctx context.Context, routers []Router, before router.Health, wait time.Duration) (*router.Health, int) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		if h, i, _ := answeringOf(ctx, routers); i >= 0 && !h.Same(before) {
			logger.Info("the router answered", "pid", h.PID, "ok", h.OK)
			return &h, i
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				logger.Warn("the router didn't answer", "within", wait)
			}
			return nil, -1
		case <-time.After(startPoll):
		}
	}
}
