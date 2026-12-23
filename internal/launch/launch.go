// Package launch starts Claude Code in this process's place, pointed at the
// router while the router can take its requests.
package launch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

var logger = logs.For("launch")

// A writer that empties the file before writing the token leaves it empty for a
// moment.
const lookAgain = 200 * time.Millisecond

type Router interface {
	Health(ctx context.Context) (router.Health, error)
}

// Launcher starts Claude Code in this process's place, so the methods that
// start it return only if they couldn't.
type Launcher struct {
	// Claude Code is looked for on this PATH, not the process's own.
	Environ []string
	// Each is "" if it isn't known.
	Dir  string
	Home string
	// Project returns the project dir is in, and whether dir is in a
	// repository. nil finds none.
	Project func(dir string) (string, bool)
	// If nil, no launch is found to be within a session.
	Processes    Processes
	EvalSymlinks func(path string) (string, error)
	// If nil, no directory is found to be in a worktree.
	Worktree func(dir string) Worktree
	// If nil, a session inside tmux goes unnamed.
	TmuxSession func() (string, error)
	// Tried in order if Claude Code isn't on PATH.
	InstallPaths []string
	// The path of this binary, so that switchboard's own claude link is never
	// taken for Claude Code.
	Executable func() (string, error)
	// exec keeps the process id, so the claude started has it too.
	PID    int
	Now    func() time.Time
	Exec   func(path string, argv, env []string) error
	Stderr io.Writer

	// Each launch finds these once, first, so every rule sees the same
	// sessions.
	outer outerSessions
}

// Route is what starting Claude Code on an account's token takes.
type Route struct {
	// RunUnread ignores this, and makes one from what the router routes for.
	Config *config.Config
	// Only RunUnread reads this.
	Written Written
	from    poolsSource
	Token   func(id string) (tokens.Token, error)
	Pause   func(time.Duration)
	Router  Router
	// An empty pool asks for the one the verbs act on. nil if the router can't
	// be asked.
	Document func(ctx context.Context, pool string) (status.Document, error)
	// What the router's state file says holds the account back. nil if it isn't
	// to be read.
	Held     func(id string, token tokens.Token) router.KeptHold
	Patience Patience
	// The id of the account to pin the session to, or "" to leave it to the
	// router.
	Account string
	// Set once the move to pools is done. A config that names no pools can't be
	// launched as it is after that.
	Moved bool
	// Kept fills in the pools the accounts record keeps, for a cfg that names
	// none. It reports false if the record has none. nil means the same.
	Kept func(cfg *config.Config) (*config.Config, bool)
}

// Run starts Claude Code through the router or, if the router is down and the
// user's setting allows it, straight to the API. The pools and the pin are
// checked first, so a refusal needn't wait for the router.
func (l Launcher) Run(ctx context.Context, r Route, args []string) error {
	l.outer = l.findOuter()
	path, err := l.find()
	if err != nil {
		return err
	}
	ask := r.asker(ctx)
	if r, err = l.withPools(r, ask); err != nil {
		return err
	}
	in, err := l.placed(r)
	if err != nil {
		return err
	}
	pin, err := r.pinned(in)
	if err != nil {
		return err
	}
	h, state := ask()
	if state.routable() {
		state = r.takingUp(ctx, h, state, in)
	}
	if !state.routable() {
		if err := l.goDirect(r.Config.WhenRouterDown, state); err != nil {
			return err
		}
	}
	c, err := r.choose(in.accounts, pin, state.routable(), r.standing(ctx, state, in))
	if err != nil {
		return l.tokenless(in, err, func() error {
			return l.unaided(path, args, cantTakePart{couldnt: "no account has a usable token", err: err}, !state.routable(), in.pools)
		})
	}
	if state.routable() {
		return l.routed(path, args, state, c, r.Account, in, nil)
	}
	return l.connectDirectly(path, args, state, c, in)
}

// Claude Code's own login may be an account in another pool, so with pools it
// never stands in for a token.
func (l Launcher) tokenless(in place, err error, aside func() error) error {
	if !in.asBefore() {
		return l.refuse(in.noToken(), "pool", in.id(), "error", err)
	}
	return aside()
}

const CouldntReadConfig = "couldn't read the config"

// Stderr hears one of these if the router answers, so that starting without
// switchboard isn't taken for the router being down.
const (
	routerUnsaid    = "the running router doesn't say which accounts it routes for"
	routerTokenless = "the running router names no account with a usable token"
)

func routerUnpooled(from poolsSource) string {
	if whose := from.whose(); whose != "" {
		return "the running router doesn't route by " + whose + " pools"
	}
	return "the running router reports no pools"
}

// RunUnread is Run for a config that can't be read. It launches on the pools
// and accounts the running router reports, else unaided.
func (l Launcher) RunUnread(ctx context.Context, r Route, args []string, unread error) error {
	l.outer = l.findOuter()
	path, err := l.find()
	if err != nil {
		return err
	}
	h, state := r.health(ctx)
	r.Written.Pools = l.placedInHome(r.Written.Pools)
	fences, known := OwnLoginFences(r.Written, r.Moved, func() config.Pools {
		pools, _ := RoutedPools(h)
		return pools
	}, r.keptFences)
	aside := func(cant cantTakePart, foundDown bool) error {
		if !known {
			return l.refuse(cant.said()+" — "+l.unpooled(), "error", cant.err, "dir", l.Dir)
		}
		return l.unaided(path, args, cant, foundDown, fences)
	}
	cant := cantTakePart{couldnt: CouldntReadConfig, err: unread}
	if !state.routable() {
		logger.Info("the router can't be routed through", "router", state.name, "reason", state.reason, "asked", state.asked)
		return aside(cant, true)
	}
	if why, whose := r.Written.unroutedBy(h, r.Moved); why != "" {
		logger.Warn("the router doesn't route by the pools", "router", state.name, "reason", why)
		return aside(cant.besides(routerUnpooled(whose)), true)
	}
	var stood standing
	if r.Config, stood, err = r.routersConfig(ctx, h); err != nil {
		logger.Warn("can't read which accounts the router routes for", "error", err)
		return aside(cant.besides(routerUnsaid), false)
	}
	r.from = fromRouter
	return l.routeUnread(ctx, path, args, r, state, stood, cant, aside)
}

func (l Launcher) routeUnread(ctx context.Context, path string, args []string, r Route, state routerState, known standing, cant cantTakePart, aside func(cantTakePart, bool) error) error {
	in, err := l.placed(r)
	if err != nil {
		return err
	}
	pin, err := r.pinned(in)
	if err != nil {
		return err
	}
	if !known.read {
		known = r.standing(ctx, state, in)
	}
	c, err := r.choose(in.accounts, pin, true, known)
	if err != nil {
		logger.Warn("no account the router routes for has a usable token", "error", err)
		return l.tokenless(in, err, func() error { return aside(cant.besides(routerTokenless), false) })
	}
	Warn(l.Stderr, CouldntReadConfig, cant.err, "starting claude through the running router")
	return l.routed(path, args, state, c, r.Account, in, cant.err)
}

func (l Launcher) routed(path string, args []string, state routerState, c choice, pin string, in place, unread error) error {
	own, project := l.own(), l.project(in)
	env := own.with(claude.BaseURLEnv, "http://"+state.listen).with(claude.TokenEnv, c.token.Reveal()).
		pinnedTo(pin).workingIn(l.told(state, args, project)).named(l.toldName(state)).inPool(state.told(in.id())).
		withOrUnset(PoolEnv, in.id()).withOrUnset(projectEnv, project).hinting()
	l.routedThrough(state, c, pin, in, path, unread)
	return l.execSession(path, args, env, own)
}

func (l Launcher) routedThrough(state routerState, c choice, pin string, in place, path string, unread error) {
	attrs := []any{"mode", "routed", "router", state.name}
	if !state.healthy() {
		attrs = append(attrs, "reason", state.reason)
	}
	attrs = append(attrs, "asked", state.asked, "account", c.account.ID, "chosen", c.why, "pin", pin)
	if in.pooled() {
		attrs = append(attrs, "pool", in.id())
	}
	attrs = append(attrs, in.within.attrs()...)
	if unread != nil {
		attrs = append(attrs, "config_error", unread)
	}
	level := slog.LevelInfo
	if !state.healthy() || unread != nil {
		level = slog.LevelWarn
	}
	logger.Log(context.Background(), level, "starting claude", append(attrs, "claude", path)...)
	if !state.healthy() {
		Notice(l.Stderr, "the router "+state.String()+" — starting claude through it all the same")
	}
}

func (l Launcher) connectDirectly(path string, args []string, state routerState, c choice, in place) error {
	own := l.own()
	env := own.without(claude.BaseURLEnv).with(claude.TokenEnv, c.token.Reveal()).pinnedTo("").workingIn("", "").named("").inPool("").
		withOrUnset(PoolEnv, in.id()).withOrUnset(projectEnv, l.project(in))
	attrs := []any{"mode", "direct", "router", state.name, "reason", state.reason, "asked", state.asked, "account", c.account.ID, "chosen", c.why}
	if in.pooled() {
		attrs = append(attrs, "pool", in.id())
	}
	attrs = append(attrs, in.within.attrs()...)
	logger.Warn("starting claude", append(attrs, "claude", path)...)
	Notice(l.Stderr, "the router "+state.String()+" — connecting directly on "+title(c.account))
	return l.execSession(path, args, env, own)
}

// Direct starts Claude Code on its own login, without the router or an
// account's token. It refuses inside a fenced pool, as that login may be
// another pool's account.
func (l Launcher) Direct(args []string, pools config.Pools) error {
	l.outer = l.findOuter()
	path, err := l.find()
	if err != nil {
		return err
	}
	if why := l.ownLoginBarred(l.placedInHome(pools)); why != "" {
		return l.refuse(why, "mode", "own login", "dir", l.Dir)
	}
	logger.Info("starting claude", "mode", "own login", "claude", path)
	return l.exec(path, args, environ(OwnLogin(l.Environ)))
}

// OwnLogin returns env as it was before switchboard set anything in it, and
// without a token or base URL, even the user's own.
func OwnLogin(env []string) []string {
	return environ(env).unmarked().without(claude.TokenEnv, claude.BaseURLEnv, startedEnv, whenDownEnv, PoolEnv, projectEnv).pinnedTo("").workingIn("", "").named("").inPool("")
}

// Local starts one of Claude Code's local subcommands, in the environment as it
// is. An outer session's mark of what run set stays: it names another claude,
// so this one is never taken for a session.
func (l Launcher) Local(args []string) error {
	path, err := l.find()
	if err != nil {
		return err
	}
	logger.Debug("starting claude", "mode", "local", "claude", path)
	return l.exec(path, args, l.Environ)
}

// KeyEnv returns the name of the variable holding a key Claude Code may use in
// place of an account's token, or "".
func (l Launcher) KeyEnv() string {
	return claude.KeyEnv(environ(l.Environ).get)
}

// StepAside starts Claude Code without switchboard because the variable key is
// set: its requests would go unrouted, and be billed to that key.
func (l Launcher) StepAside(args []string, key string) error {
	path, err := l.find()
	if err != nil {
		return err
	}
	logger.Info("starting claude without switchboard", "reason", key+" is set", "claude", path)
	Notice(l.Stderr, key+" is set, so Claude Code uses it — starting claude without switchboard")
	return l.exec(path, args, l.own())
}

// Unaided starts Claude Code as if switchboard weren't there, as switchboard
// mustn't stand between the user and claude. It still refuses inside a fenced
// pool.
func (l Launcher) Unaided(args []string, pools config.Pools, couldnt string, err error) error {
	l.outer = l.findOuter()
	path, findErr := l.find()
	if findErr != nil {
		return findErr
	}
	return l.unaided(path, args, cantTakePart{couldnt: couldnt, err: err}, false, pools)
}

// RouterUnfound is Run for a router that couldn't be located, which counts as
// one that isn't running.
func (l Launcher) RouterUnfound(r Route, args []string, err error) error {
	l.outer = l.findOuter()
	path, findErr := l.find()
	if findErr != nil {
		return findErr
	}
	state := routerState{name: notFound, reason: firstLine(err)}
	cant := cantTakePart{couldnt: "couldn't find the router", err: err}
	if len(r.Config.Pools) == 0 {
		if stopped := l.goDirect(r.Config.WhenRouterDown, state); stopped != nil {
			return stopped
		}
		return l.unaided(path, args, cant, false, nil)
	}
	in, err := l.placed(r)
	if err != nil {
		return err
	}
	pin, err := r.pinned(in)
	if err != nil {
		return err
	}
	if stopped := l.goDirect(r.Config.WhenRouterDown, state); stopped != nil {
		return stopped
	}
	c, err := r.choose(in.accounts, pin, false, standing{kept: r.Held})
	switch {
	case err == nil:
		return l.connectDirectly(path, args, state, c, in)
	case in.asBefore():
		return l.unaided(path, args, cant, false, in.pools)
	}
	// The token files are in the state directory, as the router's socket is: why the
	// router wasn't found is most often why no token can be read.
	return l.refuse(cant.said()+" — "+in.noToken(), "pool", in.id(), "error", err)
}

type cantTakePart struct {
	couldnt string
	err     error
	also    string
}

func (c cantTakePart) besides(also string) cantTakePart {
	c.also = also
	return c
}

func (c cantTakePart) said() string {
	said := c.couldnt + " (" + firstLine(c.err) + ")"
	if c.also != "" {
		said += " — " + c.also
	}
	return said
}

func (l Launcher) unaided(path string, args []string, cant cantTakePart, foundDown bool, pools config.Pools) error {
	pools = l.placedInHome(pools)
	if why := l.ownLoginBarred(pools); why != "" {
		return l.refuse(cant.said()+" — "+why, "error", cant.err, "dir", l.Dir)
	}
	env := l.unaidedEnv(foundDown, pools)
	routed := env.routedByRun()
	instead := "starting claude without it"
	if routed {
		instead = "starting claude through this session's router"
	}
	logger.Warn("starting claude without switchboard", "reason", cant.couldnt, "error", cant.err, "session_router", routed, "claude", path)
	Notice(l.Stderr, cant.said()+" — "+instead)
	return l.exec(path, args, env)
}

// A session's environment goes on as it is, mark and all, while its router can
// still take this claude: this launch hasn't found it down, and it routes the
// session in this directory's pool. Otherwise, with a pool fenced, the token
// goes too: a session's can't be told from the user's own, and may be another
// pool's account.
func (l Launcher) unaidedEnv(foundDown bool, pools config.Pools) environ {
	env := environ(l.Environ)
	fenced := slices.ContainsFunc(pools, config.Pool.Fenced)
	if env.routedByRun() && !foundDown && (!fenced || l.inSessionsPool(env, pools)) {
		return env
	}
	if !fenced {
		return env.unmarked()
	}
	return env.unmarked().without(claude.TokenEnv)
}

// The pool run gave the session counts, not what PoolEnv holds now: the router
// goes by the header run set beside it.
func (l Launcher) inSessionsPool(env environ, pools config.Pools) bool {
	p, why := l.sessionPool(pools)
	return why == "" && config.SamePool(env.runGave(PoolEnv), p.pool.ID)
}

func (l Launcher) own() environ {
	return environ(l.Environ).unmarked()
}

func Warn(w io.Writer, couldnt string, err error, instead string) {
	Notice(w, couldnt+" ("+firstLine(err)+") — "+instead)
}

// Notice writes one line to w. If it can't be written it's let go, as whatever
// it's about goes ahead anyway.
func Notice(w io.Writer, text string) {
	_, _ = fmt.Fprintf(w, "switchboard: %s\n", text)
}

// An invalid config's error lists its problems a line each, below a first line
// ending in a colon.
func firstLine(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return strings.TrimSuffix(strings.TrimSpace(line), ":")
}

func (l Launcher) exec(path string, args []string, env environ) error {
	return l.execMarked(path, args, env, l.starting(path))
}

// Both marks name the claude by the second it started, so the clock is read
// once.
func (l Launcher) execSession(path string, args []string, env, own environ) error {
	m := l.starting(path)
	return l.execMarked(path, args, env.markedAgainst(own, m), m)
}

func (l Launcher) starting(path string) startedMark {
	return startedMark{pid: l.PID, at: l.Now(), path: path}
}

// args are never logged: they can hold a prompt. whenDownEnv is for this launch
// only, so the session doesn't inherit it.
func (l Launcher) execMarked(path string, args []string, env environ, m startedMark) error {
	env = env.without(whenDownEnv).startingAt(m)
	if err := l.Exec(path, append([]string{claude.Command}, args...), env); err != nil {
		return fmt.Errorf("start claude at %s: %w", path, err)
	}
	return nil
}

func (l Launcher) find() (string, error) {
	env := environ(l.Environ)
	after := env.startedAt(l.PID, l.Now())
	if after != "" {
		logger.Info("started again in place of the claude it started; looking past it", "claude", after)
	}
	return claude.FindAfter(after, env.get("PATH"), l.InstallPaths, l.Executable)
}

func (l Launcher) told(state routerState, args []string, project string) (dir, shownProject string) {
	if !state.strips || l.Dir == "" {
		return "", ""
	}
	dir = l.shown(l.startedIn(args))
	if project == "" {
		return dir, ""
	}
	return dir, l.shown(project)
}

// Claude Code makes the worktree args name only after it starts, so its path is
// worked out here.
func (l Launcher) startedIn(args []string) string {
	folder, ok := claude.WorktreeArg(args)
	if !ok || l.Project == nil {
		return l.Dir
	}
	root, inRepository := l.Project(l.Dir)
	if !inRepository {
		return l.Dir
	}
	return claude.WorktreePath(root, folder)
}

// A claude that a session's tooling starts in a scratchpad, in no repository,
// runs in the session's project.
func (l Launcher) project(in place) string {
	if l.Project == nil || l.Dir == "" {
		return ""
	}
	project, inRepository := l.Project(l.Dir)
	if !inRepository && in.within.project != "" {
		return in.within.project
	}
	return project
}

func (l Launcher) shownDir() string {
	return l.shown(l.Dir)
}

func (l Launcher) shown(path string) string {
	if l.Home == "" {
		return path
	}
	if rel, err := filepath.Rel(l.Home, path); err == nil && filepath.IsLocal(rel) {
		return filepath.Join("~", rel)
	}
	return path
}

// Only healthy and unhealthy can be routed through, so no other state is ever
// called unhealthy.
const (
	healthy      = "healthy"
	unhealthy    = "unhealthy"
	notRunning   = "not running"
	notFound     = "not found"
	notAnswering = "not answering"
	unusable     = "unusable"
	otherPools   = "other pools"
)

var said = map[string]string{
	notRunning:   "isn't running",
	notFound:     "couldn't be found",
	notAnswering: "isn't answering",
	unusable:     "can't be used",
}

type routerState struct {
	name   string
	reason string
	// listen is where the proxy listens, "" if the router can't be routed
	// through. strips is whether the router takes every header of switchboard's
	// own off what it sends upstream. One that doesn't would send them on to
	// the API, so it's told nothing.
	listen string
	strips bool
	asked  time.Duration
	pools  poolsSource
}

func (s routerState) healthy() bool {
	return s.name == healthy
}

func (s routerState) routable() bool {
	return s.listen != ""
}

func (s routerState) told(value string) string {
	if !s.strips {
		return ""
	}
	return value
}

func (s routerState) String() string {
	if s.reason == "" {
		return s.text()
	}
	return s.text() + " (" + s.reason + ")"
}

func (s routerState) text() string {
	if whose := s.pools.whose(); s.name == otherPools && whose != "" {
		return "doesn't route by " + whose + " pools"
	}
	if s.name == otherPools {
		return "routes by other pools"
	}
	if text, ok := said[s.name]; ok {
		return text
	}
	return "is " + s.name
}

func (r Route) health(ctx context.Context) (router.Health, routerState) {
	began := time.Now()
	h, err := r.Patience.Ask(ctx, r.Router)
	state := stateOf(h, err)
	state.asked = since(began)
	return h, state
}

func (r Route) asker(ctx context.Context) func() (router.Health, routerState) {
	return sync.OnceValues(func() (router.Health, routerState) { return r.health(ctx) })
}

func since(then time.Time) time.Duration {
	return time.Since(then).Round(time.Millisecond)
}

func stateOf(h router.Health, err error) routerState {
	switch {
	case router.IsNotRunning(err):
		return routerState{name: notRunning}
	case err != nil:
		return routerState{name: notAnswering, reason: err.Error()}
	case h.Listen == "":
		return routerState{name: unusable, reason: "it doesn't say where it listens"}
	}
	state := routerState{name: healthy, listen: h.Listen, strips: h.StripsOwnHeaders}
	if !h.OK {
		state.name, state.reason = unhealthy, h.Reason
	}
	return state
}

// OwnAccount is the account whose token a routed, unpinned session starts on,
// going by the config alone. r's Config must hold one pool's accounts only.
func (r Route) OwnAccount() (config.Account, bool) {
	c, err := r.choose(r.Config.Accounts, choice{}, true, standing{})
	return c.account, err == nil
}

// A router that reports no pools has every account in one. The standing is
// returned too, so the document is asked for once.
func (r Route) routersConfig(ctx context.Context, h router.Health) (*config.Config, standing, error) {
	if pools, reported := RoutedPools(h); reported {
		cfg, err := routedConfig(h, pools)
		return cfg, standing{}, err
	}
	if r.Document == nil {
		return nil, standing{}, errors.New("the router can't be asked for its status document")
	}
	doc, err := r.document(ctx, "")
	if err != nil {
		return nil, standing{}, err
	}
	if len(doc.Accounts) == 0 {
		return nil, standing{}, errors.New("the router's status document names no account")
	}
	cfg := &config.Config{Accounts: make(config.Accounts, len(doc.Accounts))}
	if len(r.Written.Pools) == 1 && !r.Written.Unchecked {
		cfg.Pools = r.Written.Pools
	}
	for i, a := range doc.Accounts {
		cfg.Accounts[i] = config.Account{ID: a.ID, Label: a.Label, Primary: a.ID == doc.Primary}
		if len(cfg.Pools) == 1 {
			cfg.Accounts[i].Pool = cfg.Pools[0].ID
		}
	}
	return cfg, standing{doc: doc, read: true}, nil
}

type choice struct {
	account config.Account
	token   tokens.Token
	why     string
}

// Claude Code's own token also carries what isn't the conversation, such as
// artifacts and uploads. On an account the router doesn't route yet these would
// pass it by, and on one it holds back be refused, so such accounts are passed
// over while another will do. A pin going direct is never passed over: the user
// asked for it.
func (r Route) choose(accounts config.Accounts, pin choice, routed bool, known standing) (choice, error) {
	if pin.account.ID != "" && !routed {
		return pin, nil
	}
	var passed []choice
	for c := range r.inTurn(accounts, pin) {
		why := known.against(c.account.ID, c.token)
		if why == "" {
			return c, nil
		}
		logger.Info("passing over an account for Claude Code's own token", "account", c.account.ID, "chosen", c.why, "reason", why)
		passed = append(passed, c)
	}
	if len(passed) > 0 {
		logger.Warn("every account Claude Code could start on is passed over; starting as if nothing held any back", "account", passed[0].account.ID, "chosen", passed[0].why)
		return passed[0], nil
	}
	return r.first(accounts)
}

func (r Route) inTurn(accounts config.Accounts, pin choice) iter.Seq[choice] {
	return func(yield func(choice) bool) {
		var offered []string
		offer := func(c choice, ok bool) bool {
			if !ok || slices.Contains(offered, c.account.ID) {
				return true
			}
			offered = append(offered, c.account.ID)
			return yield(c)
		}
		if !offer(r.primary(accounts)) || !offer(pin, pin.account.ID != "") {
			return
		}
		for _, a := range accounts {
			if !slices.Contains(offered, a.ID) && !offer(r.withToken(a, "the first with a token")) {
				return
			}
		}
	}
}

func (r Route) withToken(a config.Account, why string) (choice, bool) {
	token, err := r.Token(a.ID)
	return choice{account: a, token: token, why: why}, err == nil
}

func (r Route) pinned(in place) (choice, error) {
	if r.Account == "" {
		return choice{}, nil
	}
	i := slices.IndexFunc(r.Config.Accounts, func(a config.Account) bool { return a.ID == r.Account })
	if i < 0 {
		return choice{}, router.UnknownAccount(r.Account, r.usable(in.accounts))
	}
	a := r.Config.Accounts[i]
	if !in.holds(a) {
		return choice{}, in.elsewhere(a)
	}
	token, err := r.lookTwice(a.ID)
	if err != nil {
		return choice{}, fmt.Errorf("account %s has no usable token for Claude Code to start on: %w", a.ID, err)
	}
	return choice{account: a, token: token, why: "pinned"}, nil
}

// Claude Code keeps the token it starts on for the whole session, so a file
// caught empty as it's rewritten gets a second look.
func (r Route) lookTwice(id string) (tokens.Token, error) {
	token, err := r.Token(id)
	if !errors.Is(err, tokens.ErrEmpty) {
		return token, err
	}
	logger.Debug("token file empty; looking again", "account", id, "error", err)
	r.Pause(lookAgain)
	return r.Token(id)
}

func (r Route) usable(accounts config.Accounts) config.Accounts {
	var usable config.Accounts
	for _, a := range accounts {
		if _, err := r.Token(a.ID); err == nil {
			usable = append(usable, a)
		}
	}
	return usable
}

func (r Route) primary(accounts config.Accounts) (choice, bool) {
	if len(accounts) == 0 {
		return choice{}, false
	}
	a := accounts.Primary()
	token, err := r.lookTwice(a.ID)
	if err != nil {
		return choice{}, false
	}
	return choice{account: a, token: token, why: "the primary"}, true
}

func (r Route) first(accounts config.Accounts) (choice, error) {
	if len(accounts) == 0 {
		return choice{}, errors.New("there's no account")
	}
	problems := make([]error, len(accounts))
	for i, a := range accounts {
		token, err := r.Token(a.ID)
		if err == nil {
			return choice{account: a, token: token, why: "the first with a token"}, nil
		}
		problems[i] = fmt.Errorf("%s: %w", a.ID, err)
	}
	return choice{}, errors.Join(problems...)
}

func title(a config.Account) string {
	return status.Account{ID: a.ID, Label: a.Label}.Title()
}
