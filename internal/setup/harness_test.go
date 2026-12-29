package setup_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/shell"
	"github.com/leeovery/switchboard/internal/skill"
	"github.com/leeovery/switchboard/internal/tokens"
)

// Shaped like a Claude token, but not one.
const tokenShaped = "sk-ant-oat01-fake_token-shaped"

var tokenTaken = time.Date(2026, 10, 27, 9, 30, 0, 0, time.UTC)

const doneConfig = `[[account]]
id    = "work"  # do not edit: links the account to its history
label = "Work"
primary = true

[[account]]
id    = "side"  # do not edit: links the account to its history
label = "Side"

[prime]
day = "08:00-23:00"
`

type world struct {
	root            string
	config          string
	state           string
	home            string
	tmp             string
	skill           string
	settings        string
	switchboard     string
	bin, realClaude string
	path            []string
	installPaths    []string
	// configFlag "" gives setup no --config.
	configFlag string
	// env is read over the world's own, and a variable set to "" is unset.
	env         map[string]string
	unstartable error
	checked     []string
	// binary "" is no binary plist, and plutilSays "" leaves plutil's own words.
	binary, plutilSays   string
	shellDir, routerCopy string
	login                *fakeLogin
	interrupt            context.CancelFunc
	interrupts           *fakeInterrupts
	launchd              *fakeLaunchd
	api                  *fakeAPI
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	w := &world{
		root:       root,
		config:     at("config", "switchboard", "config.toml"),
		state:      at("state", "switchboard"),
		home:       at("home"),
		tmp:        at("tmp"),
		skill:      at("claude", "skills", "switchboard", "SKILL.md"),
		settings:   at("claude", "settings.json"),
		bin:        at("home", ".local", "share", "switchboard", "bin"),
		shellDir:   at("home", ".local", "share", "switchboard", "shell"),
		routerCopy: at("home", ".local", "share", "switchboard", "router", "switchboard"),
		env:        map[string]string{},
		launchd:    &fakeLaunchd{home: at("home")},
		api:        &fakeAPI{},
		interrupts: &fakeInterrupts{},
	}
	w.login = &fakeLogin{w: w}
	mkdir(t, w.tmp)
	version := claudetest.Program(t, at("Cellar", "switchboard", "1.2.3", "bin", "switchboard"))
	w.switchboard = claudetest.Link(t, version, at("brew", "bin", "switchboard"))
	w.realClaude = claudetest.Program(t, at("claude-code", "bin", "claude"))
	w.path = []string{filepath.Dir(w.realClaude)}
	return w
}

func (w *world) goInstalled(t *testing.T) string {
	t.Helper()
	return claudetest.Program(t, filepath.Join(w.root, "go", "bin", "switchboard"))
}

func (w *world) hookFiles() hooks.Files {
	return hooks.Files{Settings: w.settings, Record: filepath.Join(w.state, "hooks.json")}
}

func (w *world) startable(start service.Start) error {
	w.checked = append(w.checked, strings.TrimSpace(start.StateDir+" "+start.ConfigFile+" "+start.LogLevel))
	return w.unstartable
}

func (w *world) plutil(_ context.Context, args ...string) ([]byte, error) {
	if w.binary == "" || args[len(args)-1] != w.plist() {
		return nil, errors.New(cmp.Or(w.plutilSays, "plutil: not a binary plist the world knows"))
	}
	return []byte(w.binary), nil
}

func (w *world) getenv(key string) string {
	env := map[string]string{
		"TMPDIR":            w.tmp,
		"XDG_CONFIG_HOME":   filepath.Join(w.root, "config"),
		"XDG_STATE_HOME":    filepath.Join(w.root, "state"),
		"CLAUDE_CONFIG_DIR": filepath.Join(w.root, "claude"),
		"SHELL":             "/bin/zsh",
	}
	maps.Copy(env, w.env)
	return env[key]
}

func (w *world) shellFiles() shell.Files {
	return shell.Files{Dir: w.shellDir, Bin: w.bin, Completion: func(sh shell.Shell) ([]byte, error) {
		return []byte("# switchboard's completions for " + string(sh) + "\n"), nil
	}}
}

func (w *world) startupFile() string {
	sh, _ := shell.Of(w.getenv("SHELL"))
	return shell.StartupFile(sh, w.home, w.login.reads())
}

func (w *world) line() string {
	sh, _ := shell.Of(w.getenv("SHELL"))
	return shell.Line(sh, shell.InitFile(w.shellDir, sh), w.home)
}

func (w *world) addLine(t *testing.T) {
	t.Helper()
	if err := shell.AddLine(w.startupFile(), w.line()); err != nil {
		t.Fatal(err)
	}
}

func (w *world) setup(t *testing.T) *setup.Setup {
	t.Helper()
	stateDir, err := config.StateDir(w.getenv, func() (string, error) { return w.home, nil })
	if err != nil {
		t.Fatal(err)
	}
	svc, err := service.New(service.Config{
		GOOS:      "darwin",
		UID:       os.Getuid(),
		Home:      w.home,
		Getenv:    w.getenv,
		StateDir:  stateDir,
		Launchctl: w.launchd.run,
		Plutil:    w.plutil,
		Router:    w.launchd.at(stateDir),
		RouterAt:  func(dir string) service.Router { return w.launchd.at(dir) },
		Hold:      func(chan<- os.Signal) func() { return func() {} },
		Clock:     &waitedClock{at: tokenTaken},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &setup.Setup{
		Accounts: accounts.Registry{
			ConfigPath: w.config, Tokens: w.tokens(), Record: w.record(),
			Prober: w.api.proberAt, Now: func() time.Time { return tokenTaken }, Random: drawn(),
		},
		LaunchAgent:  svc,
		Install:      service.InstallOptions{Executable: w.switchboard, Config: w.configFlag},
		Startable:    w.startable,
		Path:         strings.Join(w.path, string(filepath.ListSeparator)),
		InstallPaths: w.installPaths,
		Bin:          w.bin,
		Home:         w.home,
		Shells:       w.shellFiles(),
		Login:        w.login,
		Getenv:       w.getenv,
		Interrupt:    w.interruptible,
		Hold:         w.interrupts.hold,
		SkillFile:    w.skill,
		HookFiles:    w.hookFiles(),
	}
}

var marks = map[setup.Mark]string{setup.Done: "✓", setup.Warning: "!", setup.Failed: "✗"}

func (w *world) serviced(t *testing.T, s *setup.Setup) (string, error) {
	t.Helper()
	got, err := s.Service(t.Context())
	var told strings.Builder
	for _, said := range w.rootedSaid(got.Said) {
		fmt.Fprintf(&told, "%s %s: %s\n", marks[said.Mark], said.Label, said.Detail)
	}
	if got.Router != nil {
		told.WriteString(routerPID(got.Router.PID))
	}
	return told.String(), err
}

func (w *world) service(t *testing.T) string {
	t.Helper()
	told, err := w.serviced(t, w.setup(t))
	if err != nil {
		t.Fatalf("Service() error = %v; it said\n%s", err, told)
	}
	return told
}

func routerPID(pid int) string {
	return fmt.Sprintf("its router: pid %d\n", pid)
}

func up(pid int) string {
	return "✓ Router: healthy · 127.0.0.1:4747\n" + routerPID(pid)
}

const installedRow = "✓ Installed: ~/Library/LaunchAgents/io.github.leeovery.switchboard.plist\n"

func (w *world) done(t *testing.T) {
	t.Helper()
	w.writeConfig(t, doneConfig)
	w.writeToken(t, "work", "test-token-work")
	w.writeToken(t, "side", "test-token-side")
	w.installService(t, w.switchboard)
	claudetest.Link(t, w.switchboard, filepath.Join(w.bin, "claude"))
	if _, err := w.shellFiles().Write(); err != nil {
		t.Fatal(err)
	}
	w.addLine(t)
	if _, err := w.hookFiles().Install(w.switchboard); err != nil {
		t.Fatal(err)
	}
	if err := skill.Install(w.skill); err != nil {
		t.Fatal(err)
	}
}

// fakeLogin's PATH finds the claude link if switchboard's line is in its startup file and
// overridden is unset. configDir, if set, moves that file. answers are given first, in turn.
type fakeLogin struct {
	w           *world
	overridden  bool
	configDir   string
	front       shell.Front
	answers     []shell.Answer
	interrupted bool
	asked       []string
}

func (f *fakeLogin) Which(ctx context.Context, link string) shell.Answer {
	f.asked = append(f.asked, link)
	if f.interrupted {
		f.w.interrupt()
		return shell.Answer{Why: context.Cause(ctx).Error()}
	}
	sh, known := shell.Of(f.w.getenv("SHELL"))
	switch {
	case f.w.getenv("SHELL") == "":
		return shell.Answer{Why: "$SHELL isn't set"}
	case !known:
		return shell.Answer{Why: "switchboard asks zsh, bash and fish alone"}
	case len(f.answers) > 0:
		answer := f.answers[0]
		f.answers = f.answers[1:]
		return answer
	}
	answer := shell.Answer{Kind: shell.Other, Claude: f.w.realClaude, Front: f.front, ConfigDir: f.reads()}
	init := shell.InitFile(f.w.shellDir, sh)
	_, err := os.Stat(init)
	if found, _ := shell.FindLine(sh, f.w.startupFile(), f.w.home); found.Sources == init && err == nil && !f.overridden {
		answer.Kind, answer.Claude = shell.Link, ""
	}
	return answer
}

// zsh reads $ZDOTDIR, else the home, fish fish/ in $XDG_CONFIG_HOME, else in ~/.config, and
// bash says nothing.
func (f *fakeLogin) reads() string {
	getenv := f.w.getenv
	switch sh, _ := shell.Of(getenv("SHELL")); {
	case f.configDir != "":
		return f.configDir
	case sh == shell.Zsh:
		return cmp.Or(getenv("ZDOTDIR"), f.w.home)
	case sh == shell.Fish:
		return filepath.Join(cmp.Or(getenv("XDG_CONFIG_HOME"), filepath.Join(f.w.home, ".config")), "fish")
	}
	return ""
}

func (w *world) interruptible(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	w.interrupt = cancel
	return ctx, cancel
}

func (w *world) installService(t *testing.T, binary string) {
	t.Helper()
	w.installServiceWith(t, service.InstallOptions{Executable: binary})
}

func (w *world) installServiceWith(t *testing.T, opts service.InstallOptions) {
	t.Helper()
	if _, err := w.setup(t).LaunchAgent.Install(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	w.launchd.calls = nil
}

func (w *world) editPlist(t *testing.T, edit func(plist string) string) {
	t.Helper()
	plist, err := os.ReadFile(w.plist())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, w.plist(), edit(string(plist)), 0o644)
}

func (w *world) plist() string {
	return filepath.Join(w.home, "Library", "LaunchAgents", "io.github.leeovery.switchboard.plist")
}

func (w *world) tokens() tokens.Store {
	return tokens.NewStore(w.state, os.Getuid())
}

func drawn() io.Reader {
	return strings.NewReader(strings.Repeat("setup", 100))
}

func randomID(t *testing.T) string {
	t.Helper()
	id, err := identity.Record{}.Random(drawn(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func derivedID(organization string) string {
	return identity.Record{}.Derive(organization, nil)
}

func (w *world) record() identity.File {
	return identity.NewFile(w.state)
}

func (w *world) writeConfig(t *testing.T, content string) {
	t.Helper()
	writeFile(t, w.config, content, 0o644)
}

func (w *world) readConfig(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(w.config)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (w *world) writeToken(t *testing.T, id, secret string) {
	t.Helper()
	mkdir(t, filepath.Dir(w.tokens().Path(id)))
	writeFile(t, w.tokens().Path(id), secret+"\n", 0o600)
}

func (w *world) removeToken(t *testing.T, id string) {
	t.Helper()
	if err := os.Remove(w.tokens().Path(id)); err != nil {
		t.Fatal(err)
	}
}

var untouched = []string{"print"}

func (w *world) checkToken(t *testing.T, id, want string) {
	t.Helper()
	token, err := w.tokens().Read(id)
	if err != nil || token.Reveal() != want {
		t.Errorf("%s's token file holds %q (%v), want %q", id, token.Reveal(), err, want)
	}
}

func (w *world) checkNoToken(t *testing.T, id string) {
	t.Helper()
	if _, err := os.Lstat(w.tokens().Path(id)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s's token file: %v, want none", id, err)
	}
}

func (w *world) snapshot(t *testing.T) map[string]string {
	t.Helper()
	s := make(map[string]string)
	err := filepath.WalkDir(w.root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			s[path] = "a link to " + target
			return err
		case info.IsDir():
			s[path] = "a directory, " + info.Mode().String()
		default:
			data, err := os.ReadFile(path)
			s[path] = fmt.Sprintf("%v, %d: %q", info.Mode(), info.ModTime().UnixNano(), data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (w *world) checkUnchanged(t *testing.T, before map[string]string) {
	t.Helper()
	after := w.snapshot(t)
	for _, path := range slices.Sorted(maps.Keys(before)) {
		if after[path] != before[path] {
			t.Errorf("%s was %s; is %s", path, before[path], after[path])
		}
	}
	for _, path := range slices.Sorted(maps.Keys(after)) {
		if _, ok := before[path]; !ok {
			t.Errorf("%s appeared: %s", path, after[path])
		}
	}
}

// fakeLaunchd stands in for launchctl, launchd and its router. As launchctl does, bootstrap
// fails while the service is loaded, and print exits 113 while it isn't.
type fakeLaunchd struct {
	// stateDir is found as launchd would: the plist's XDG_STATE_HOME and HOME, else what
	// launchctl setenv gave.
	home, stateDir string
	setenv         map[string]string
	loaded         bool
	dead           bool
	// byHand is the pid of a router run by hand in place of launchd's, which print doesn't name.
	// pidless and stateUnread are what print might leave out.
	byHand                           int
	byHandAt                         string
	anonymous                        bool
	pidless, stateUnread, printFails bool
	bootoutSays                      string
	old                              bool
	// exporting is the folder of an export under way, "" for none.
	exporting string
	// late starts a router as print runs after an unanswered health check, and missed notes one.
	late, missed bool
	// unhealthy "" is healthy. A router run by hand always answers healthy.
	version, unhealthy string
	// slow fails an ask whose deadline is sooner. stuck never answers till the context ends.
	slow       time.Duration
	stuck      bool
	pid        int
	restarts   int
	started    int
	unanswered int
	calls      [][]string
	before     func(args []string) error
	program    []string
}

func (f *fakeLaunchd) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if f.before != nil {
		if err := f.before(args); err != nil {
			return nil, err
		}
	}
	if args[0] == "print" && f.late && f.missed {
		f.late = false
		f.start()
	}
	switch {
	case args[0] == "bootstrap" && f.loaded:
		return []byte("Bootstrap failed: 5: Input/output error\n"), exitStatus(5)
	case args[0] == "bootstrap":
		f.loaded = true
		f.stateDir, f.program = f.stateDirOf(args[2]), programIn(args[2])
		f.start()
	case !f.loaded:
		return []byte("Could not find service \"io.github.leeovery.switchboard\" in domain for user gui: 501\n"), exitStatus(113)
	case args[0] == "bootout" && f.bootoutSays != "":
		return []byte(f.bootoutSays + "\n"), exitStatus(5)
	case args[0] == "bootout":
		f.loaded, f.pid = false, 0
	case args[0] == "kickstart", args[0] == "kill":
		f.start()
	case args[0] == "print" && f.printFails:
		return []byte("Could not print: Input/output error\n"), exitStatus(5)
	case args[0] == "print":
		return f.printed(args[1]), nil
	}
	return nil, nil
}

func (f *fakeLaunchd) printed(target string) []byte {
	state := "\tstate = not running\n"
	switch {
	case f.stateUnread:
		state = ""
	case f.pid != 0 && f.pidless:
		state = "\tstate = running\n"
	case f.pid != 0:
		state = fmt.Sprintf("\tstate = running\n\tpid = %d\n", f.pid)
	}
	if f.program != nil {
		state += "\n\tprogram = " + f.program[0] + "\n\targuments = {\n\t\t" + strings.Join(f.program, "\n\t\t") + "\n\t}\n"
	}
	return []byte(target + " = {\n" + state + "}\n")
}

var (
	programArguments = regexp.MustCompile(`(?s)<key>ProgramArguments</key>\s*<array>(.*?)</array>`)
	argument         = regexp.MustCompile(`<string>([^<]*)</string>`)
)

func programIn(path string) []string {
	plist, _ := os.ReadFile(path)
	listed := programArguments.FindSubmatch(plist)
	if listed == nil {
		return nil
	}
	var program []string
	for _, arg := range argument.FindAllSubmatch(listed[1], -1) {
		program = append(program, string(arg[1]))
	}
	return program
}

func (f *fakeLaunchd) start() {
	f.pid = 0
	if !f.dead {
		f.pid = 4242 + f.started
		f.started++
	}
}

var stateHome = regexp.MustCompile(`<key>XDG_STATE_HOME</key>\s*<string>([^<]*)</string>`)

var homeOf = regexp.MustCompile(`<key>HOME</key>\s*<string>([^<]*)</string>`)

func (f *fakeLaunchd) stateDirOf(path string) string {
	plist, _ := os.ReadFile(path)
	value, home := f.setenv["XDG_STATE_HOME"], cmp.Or(f.setenv["HOME"], f.home)
	if m := stateHome.FindSubmatch(plist); m != nil {
		value = string(m[1])
	}
	if m := homeOf.FindSubmatch(plist); m != nil {
		home = string(m[1])
	}
	dir, _ := config.StateDir(func(string) string { return value }, func() (string, error) { return home, nil })
	return dir
}

func (f *fakeLaunchd) at(dir string) service.Router {
	return routerAt{f, dir}
}

type routerAt struct {
	launchd *fakeLaunchd
	dir     string
}

var errNoRouterThere = fmt.Errorf("%w: dial unix control.sock: connect: no such file or directory", router.ErrNotRunning)

func (r routerAt) Health(ctx context.Context) (router.Health, error) {
	f := r.launchd
	if f.byHand != 0 && r.dir == cmp.Or(f.byHandAt, f.stateDir) {
		h := f.router()
		h.OK, h.Reason = true, ""
		if !f.anonymous {
			h.PID = f.byHand
		}
		return h, nil
	}
	if r.dir != f.stateDir {
		return router.Health{}, errNoRouterThere
	}
	return f.Health(ctx)
}

func (r routerAt) Restart(ctx context.Context) (router.Restart, error) {
	if r.dir != r.launchd.stateDir {
		return router.Restart{}, errNoRouterThere
	}
	return r.launchd.Restart(ctx)
}

func (f *fakeLaunchd) ran() []string {
	var subcommands []string
	for _, call := range f.calls {
		subcommands = append(subcommands, call[0])
	}
	return subcommands
}

func (f *fakeLaunchd) Health(ctx context.Context) (router.Health, error) {
	if f.stuck {
		<-ctx.Done()
		return router.Health{}, fmt.Errorf("ask the router: %w", ctx.Err())
	}
	if deadline, ok := ctx.Deadline(); f.slow > 0 && (!ok || time.Until(deadline) < f.slow) {
		return router.Health{}, fmt.Errorf("ask the router: %w", context.DeadlineExceeded)
	}
	unanswered := f.unanswered > 0
	f.unanswered = max(f.unanswered-1, 0)
	if f.pid == 0 || unanswered {
		f.missed = true
		return router.Health{}, fmt.Errorf("%w: dial unix control.sock: connect: no such file or directory", router.ErrNotRunning)
	}
	return f.router(), nil
}

func (f *fakeLaunchd) router() router.Health {
	startedAt := time.Date(2026, 9, 28, 13, f.started, f.restarts, 0, time.UTC)
	h := router.Health{OK: f.unhealthy == "", Reason: f.unhealthy, PID: f.pid, Listen: "127.0.0.1:4747", Version: f.version, StartedAt: startedAt}
	if f.anonymous {
		h.PID = 0
	}
	return h
}

func (f *fakeLaunchd) Restart(context.Context) (router.Restart, error) {
	if f.old {
		return router.Restart{}, fmt.Errorf("%w: the router answered POST /restart with 404 Not Found", router.ErrNoRestart)
	}
	if f.exporting != "" {
		return router.Restart{}, router.ExportUnderWay{Dir: f.exporting}
	}
	took := f.router()
	f.restarts++
	return router.Restart{Health: took, InPlace: true}, nil
}

type exitStatus int

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(int(e)) }

func (e exitStatus) ExitCode() int { return int(e) }

const refusedToken = "test-token-refused"

type fakeAPI struct {
	asked         []string
	organizations map[string]string
	down          error
	probing       func()
}

func (a *fakeAPI) proberAt(string) accounts.Prober {
	return a
}

func (a *fakeAPI) Probe(_ context.Context, token string) (quota.Probe, error) {
	a.asked = append(a.asked, token)
	if a.probing != nil {
		a.probing()
	}
	switch {
	case a.down != nil:
		return quota.Probe{}, a.down
	case token == refusedToken:
		return quota.Probe{}, refusal{}
	}
	return quota.Probe{Organization: a.organizations[token]}, nil
}

// No interrupt is a real signal. mu is needed: they're held on setup-token's goroutine and
// asked of on setup's.
type fakeInterrupts struct {
	mu        sync.Mutex
	caught    chan<- os.Signal
	atRelease os.Signal
	holds     int
}

func (f *fakeInterrupts) hold(caught chan<- os.Signal) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.caught = caught
	f.holds++
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.atRelease != nil {
			f.sendHeld(f.atRelease)
		}
		f.caught = nil
	}
}

func (f *fakeInterrupts) send(sig os.Signal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendHeld(sig)
}

func (f *fakeInterrupts) sendHeld(sig os.Signal) {
	if f.caught == nil {
		return
	}
	select {
	case f.caught <- sig:
	default:
	}
}

func (f *fakeInterrupts) held() (bool, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.caught != nil, f.holds
}

type refusal struct{}

func (refusal) Error() string { return "HTTP 401 · Invalid bearer token" }

func (refusal) Refused() bool { return true }

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string, perm fs.FileMode) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

type waitedClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *waitedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *waitedClock) Sleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}
