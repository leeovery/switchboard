package launch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
)

type place struct {
	pools config.Pools
	placing
	accounts config.Accounts
	from     poolsSource
}

type placing struct {
	pool config.Pool
	// alone is whether only the outer session puts this launch in its pool, a
	// fenced one: no fence holds Dir.
	within session
	alone  bool
}

type poolsSource int

const (
	fromConfig poolsSource = iota
	fromRouter
	fromRecord
)

// The config's own pools hold every account, so fromConfig never gets here.
func (s poolsSource) noPool() string {
	if s == fromRecord {
		return "no pool the accounts record keeps"
	}
	return "no pool the router routes yet"
}

// Only the config's pools are named, as the user can change those by editing
// it.
func (s poolsSource) whose() string {
	if s == fromConfig {
		return "the config's"
	}
	return ""
}

func (s poolsSource) unlike(what, verb string) string {
	return what + " " + verb + " " + cmp.Or(s.whose(), "the same")
}

func (p place) pooled() bool {
	return len(p.pools) > 0
}

// One unfenced pool counts as none: every directory is in it, so no session can
// go out on another pool's account.
func (p place) asBefore() bool {
	return len(p.pools) == 0 || len(p.pools) == 1 && !p.pools[0].Fenced()
}

// With one pool no session can be spread across pools, so a difference doesn't
// matter.
func (p place) compared() bool {
	return len(p.pools) > 1
}

func (p place) id() string {
	return p.pool.ID
}

func (p place) holds(a config.Account) bool {
	return !p.pooled() || config.SamePool(a.Pool, p.pool.ID)
}

func (p place) noToken() string {
	return "pool " + poolSaid(p.pool) + " has no account with a usable token"
}

func (p place) elsewhere(a config.Account) error {
	named := prose.AccountNamed(a.Label, a.ID)
	ours := "this directory is in pool " + poolSaid(p.pool)
	if p.alone {
		ours += throughWithin
	}
	if a.Pool == "" {
		return fmt.Errorf("%s is in %s; %s", named, p.from.noPool(), ours)
	}
	theirs, ok := p.pools.ByID(a.Pool)
	if !ok {
		theirs = config.Pool{ID: a.Pool}
	}
	return fmt.Errorf("%s is in pool %s; %s", named, poolSaid(theirs), ours)
}

// A session launched without a pool would be in the router's first one for its
// whole life, and that may be fenced.
func (l Launcher) withPools(r Route, ask func() (router.Health, routerState)) (Route, error) {
	health := func() router.Health {
		h, _ := ask()
		return h
	}
	pooled, from, ok := poolsOf(r.Config, r.Moved, health, r.Kept)
	if !ok {
		return r, l.refuse(l.unpooled(), "dir", l.Dir)
	}
	r.Config, r.from = pooled, from
	return r, nil
}

// PoolsOf returns cfg with the pools its accounts are in: its own, else the
// router's, else the accounts record's. health and kept are called only if
// they're needed. It reports false if the move to pools is done and nothing
// names a pool.
func PoolsOf(cfg *config.Config, moved bool, health func() router.Health, kept func(cfg *config.Config) (*config.Config, bool)) (*config.Config, bool) {
	pooled, _, ok := poolsOf(cfg, moved, health, kept)
	return pooled, ok
}

const NoPoolsNamed = "neither the config, the router nor the accounts record names any pools"

func poolsOf(cfg *config.Config, moved bool, health func() router.Health, kept func(cfg *config.Config) (*config.Config, bool)) (*config.Config, poolsSource, bool) {
	if !moved || len(cfg.Pools) > 0 {
		return cfg, fromConfig, true
	}
	h := health()
	if pools, reported := RoutedPools(h); reported {
		return pooledBy(cfg, h, pools), fromRouter, true
	}
	if kept != nil {
		if pooled, ok := kept(cfg); ok && len(pooled.Pools) > 0 {
			return pooled, fromRecord, true
		}
	}
	return cfg, fromConfig, false
}

func (l Launcher) unpooled() string {
	return "can't tell which pool " + l.where() + " is in: " + NoPoolsNamed
}

// Unpooled refuses to start on Claude Code's own login because no pools can be
// found, so any directory may be fenced.
func (l Launcher) Unpooled() error {
	return l.refuse(l.unpooled(), "mode", "own login", "dir", l.Dir)
}

// OwnLoginFences returns the pools whose fences keep Claude Code's own login
// out: the config file's or the router's, else the accounts record's, as a
// router that has failed closed lists none. It reports false if the move to
// pools is done and nothing names a pool.
func OwnLoginFences(w Written, moved bool, routers, kept func() config.Pools) (config.Pools, bool) {
	if pools := w.Fences(routers); len(pools) > 0 || !moved {
		return pools, true
	}
	if pools := kept(); len(pools) > 0 {
		return pools, true
	}
	return nil, false
}

func (r Route) keptFences() config.Pools {
	if r.Kept == nil {
		return nil
	}
	if kept, ok := r.Kept(&config.Config{}); ok {
		return kept.Pools
	}
	return nil
}

// An account the router doesn't list, such as one added since it started, is
// left in no pool.
func pooledBy(cfg *config.Config, h router.Health, pools config.Pools) *config.Config {
	pooled := *cfg
	pooled.Pools = pools
	pooled.Accounts = make(config.Accounts, len(cfg.Accounts))
	for i, a := range cfg.Accounts {
		a.Pool, a.Primary = "", false
		for _, p := range h.Pools {
			if slices.ContainsFunc(p.Accounts, func(id string) bool { return strings.EqualFold(id, a.ID) }) {
				a.Pool, a.Primary = p.ID, strings.EqualFold(p.Primary, a.ID)
			}
		}
		pooled.Accounts[i] = a
	}
	return &pooled
}

func (l Launcher) placed(r Route) (place, error) {
	if len(r.Config.Pools) == 0 {
		return place{within: l.outer.among(nil), accounts: r.Config.Accounts}, nil
	}
	p, why := l.sessionPool(r.Config.Pools)
	if why != "" {
		return place{}, l.refuse(why, "dir", l.Dir)
	}
	pool := p.pool
	in := place{pools: r.Config.Pools, placing: p, accounts: r.Config.Accounts.InPool(pool.ID), from: r.from}
	if len(in.accounts) > 0 {
		return in, nil
	}
	if r.from == fromRouter {
		return place{}, l.refuse("the router routes no account of pool "+poolSaid(pool)+" yet: any the config gives it waits for the router to restart", "pool", pool.ID)
	}
	return place{}, l.refuse("pool "+poolSaid(pool)+" has no accounts", "pool", pool.ID)
}

const unknownDir = "can't tell which pool the directory claude starts in is in"

const ownLoginNever = ", where claude never starts on its own login"

const throughWithin = ", through the session it's started within"

func (l Launcher) sessionPool(pools config.Pools) (placing, string) {
	f, why := l.fencesOf(pools)
	switch {
	case why != "":
		return placing{}, why
	case len(f.held) > 1:
		return placing{}, l.placeSaid(f) + ", as its links lead"
	}
	if within, pool, ok := l.outerPool(pools); ok {
		return l.linked(within, pool, f)
	}
	if len(f.held) == 1 {
		return placing{pool: f.held[0]}, ""
	}
	if p, ok := pools.Unfenced(); ok {
		return placing{pool: p}, ""
	}
	return placing{}, "no pool covers " + l.where()
}

// A session's tooling often starts claude outside every fence, and that stays
// in the session's pool. A fence keeps its own work, so a launch between two
// fenced pools is refused.
func (l Launcher) linked(s session, pool config.Pool, f fencing) (placing, string) {
	switch {
	case len(f.held) == 0:
		return placing{pool: pool, within: s, alone: pool.Fenced()}, ""
	case config.SamePool(f.held[0].ID, pool.ID):
		return placing{pool: pool, within: s}, ""
	case !pool.Fenced():
		return placing{pool: f.held[0]}, ""
	}
	return placing{}, l.placeSaid(f) + ", but the session it's started within is in pool " + poolSaid(pool)
}

// Claude Code's own login may be any account, so it's kept out of every fence,
// and out of every directory while a pool's can't be placed. That one is
// redacted: a token pasted into the config reads as a directory.
func (l Launcher) ownLoginBarred(pools config.Pools) string {
	f, why := l.fencesOf(pools)
	switch {
	case why != "":
		return why
	case len(f.held) > 0:
		return l.placeSaid(f) + ownLoginNever
	}
	if _, pool, ok := l.outerPool(pools); ok && pool.Fenced() {
		return l.where() + " is in pool " + poolSaid(pool) + throughWithin + ownLoginNever
	}
	if i := slices.IndexFunc(pools, func(p config.Pool) bool { return len(p.Unplaced) > 0 }); i >= 0 {
		return "can't tell which pool " + l.where() + " is in: pool " + poolSaid(pools[i]) + "'s directory " + prose.Quoted(redact.Text(pools[i].Unplaced[0])) + " can't be placed"
	}
	return ""
}

func (l Launcher) placedInHome(pools config.Pools) config.Pools {
	placed := make(config.Pools, len(pools))
	for i, p := range pools {
		placed[i] = p.PlacedIn(l.Home)
	}
	return placed
}

type fencing struct {
	held config.Pools
	// mapped is Dir's place in its repository, if that place is fenced and Dir
	// itself isn't.
	mapped string
}

// A worktree whose repository can't be found may be a fenced repository's, so
// it's refused.
func (l Launcher) fencesOf(pools config.Pools) (fencing, string) {
	if !slices.ContainsFunc(pools, config.Pool.Fenced) {
		return fencing{}, ""
	}
	if l.Dir == "" {
		return fencing{}, unknownDir
	}
	around := l.worktreesAround()
	switch {
	case around.lost.Lost != "":
		return fencing{}, l.lostWhy(around.lost)
	case len(around.nearest) == 0:
		return fencing{held: l.fencesHolding(pools, l.Dir)}, ""
	}
	return l.inWorktree(pools, around)
}

type worktrees struct {
	// nearest has one for Dir as given and one for Dir with its links resolved,
	// if each has one.
	nearest, outer []Linked
	lost           Worktree
}

func (l Launcher) worktreesAround() worktrees {
	var w worktrees
	if l.Worktree == nil {
		return w
	}
	for _, start := range l.alsoResolved(l.Dir) {
		found := l.Worktree(start)
		if found.Lost != "" && w.lost.Lost == "" {
			w.lost = found
		}
		if len(found.Around) > 0 {
			w.nearest = append(w.nearest, found.Around[0])
			w.outer = append(w.outer, found.Around[1:]...)
		}
	}
	return w
}

func (l Launcher) lostWhy(w Worktree) string {
	why := "its .git file at " + l.shown(w.Lost) + " leads to no repository that can be found"
	if w.NoCheckout {
		why = "its worktree at " + l.shown(w.Lost) + " is a submodule's or a separate git directory's, which can't be placed"
	}
	return "can't tell which pool " + l.where() + " is in: " + why
}

// A worktree follows its repository, unless it lies in a fence its repository
// isn't in, which is refused. A worktree nested in another also lies where the
// outer one does in its own repository.
func (l Launcher) inWorktree(pools config.Pools, around worktrees) (fencing, string) {
	lying := l.fencesHolding(pools, append([]string{l.Dir}, placesOf(around.outer)...)...)
	theirs := l.fencesHolding(pools, placesOf(around.nearest)...)
	switch {
	case len(lying) == 0 && len(theirs) > 0:
		return fencing{held: theirs, mapped: l.deciding(pools, around.nearest).Place}, ""
	case slices.EqualFunc(lying, theirs, func(a, b config.Pool) bool { return config.SamePool(a.ID, b.ID) }):
		return fencing{held: lying}, ""
	}
	return fencing{}, l.disagreed(pools, around, lying, theirs)
}

func (l Launcher) disagreed(pools config.Pools, around worktrees, lying, theirs config.Pools) string {
	own := l.fencesHolding(pools, l.Dir)
	said := l.where() + " is in " + poolsNamed(lying)
	if len(own) == 0 {
		said = l.where() + " lies in " + poolsNamed(lying) + ", through the worktree " + l.shown(l.deciding(pools, around.outer).Root)
	}
	decides := l.deciding(pools, around.nearest)
	said += ", but in its repository it's at " + l.shown(decides.Place) + ", in " + inPools(pools, theirs)
	if decides.Bare && len(theirs) == 0 && len(own) == 1 && len(lying) == 1 {
		said += ": add that bare repository to pool " + poolSaid(lying[0]) + "'s directories"
	}
	return said
}

// linked must not be empty.
func (l Launcher) deciding(pools config.Pools, linked []Linked) Linked {
	i := slices.IndexFunc(linked, func(w Linked) bool { return len(l.fencesHolding(pools, w.Place)) > 0 })
	return linked[max(i, 0)]
}

func placesOf(linked []Linked) []string {
	places := make([]string, len(linked))
	for i, w := range linked {
		places[i] = w.Place
	}
	return places
}

func inPools(pools, held config.Pools) string {
	if len(held) > 0 {
		return poolsNamed(held)
	}
	if p, ok := pools.Unfenced(); ok {
		return poolsNamed(config.Pools{p})
	}
	return "no pool"
}

func (l Launcher) placeSaid(f fencing) string {
	if f.mapped == "" {
		return l.where() + " is in " + poolsNamed(f.held)
	}
	return "in its repository, " + l.where() + " is at " + l.shown(f.mapped) + ", in " + poolsNamed(f.held)
}

// No two pools' directories overlap as written, but they can once links are
// resolved, so more than one pool can hold dirs.
func (l Launcher) fencesHolding(pools config.Pools, dirs ...string) config.Pools {
	starts := l.alsoResolved(dirs...)
	var held config.Pools
	for _, p := range pools {
		fence := config.Pool{Dirs: l.alsoResolved(p.Dirs...)}
		if p.Fenced() && slices.ContainsFunc(starts, fence.Covers) && !slices.ContainsFunc(held, sameID(p.ID)) {
			held = append(held, p)
		}
	}
	return held
}

func sameID(id string) func(config.Pool) bool {
	return func(p config.Pool) bool { return config.SamePool(p.ID, id) }
}

func (l Launcher) alsoResolved(paths ...string) []string {
	var both []string
	for _, path := range paths {
		both = append(both, path)
		if real := l.resolved(path); real != path {
			both = append(both, real)
		}
	}
	return both
}

func (l Launcher) resolved(path string) string {
	if path == "" {
		return ""
	}
	if real, err := l.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func (l Launcher) where() string {
	return cmp.Or(l.shownDir(), "the directory claude starts in")
}

func (l Launcher) refuse(why string, attrs ...any) error {
	logger.Warn("not starting claude", append([]any{"reason", why}, attrs...)...)
	Notice(l.Stderr, why+" — not starting claude")
	return ErrNotStarted
}

// A router that has failed closed is still routed through. It refuses every
// request itself, but counted as down it could be bypassed, and the session
// would go out outside its pool.
func (r Route) takingUp(ctx context.Context, h router.Health, state routerState, in place) routerState {
	if !in.compared() || r.failedClosed(h) {
		return state
	}
	why := r.poolsDiffer(h, in.id())
	if why == "" {
		return state
	}
	p := r.Patience.orDefault()
	began := time.Now()
	waiting, cancel := context.WithTimeout(ctx, p.TakeUp)
	defer cancel()
	for pause(waiting, p.Again) == nil {
		answer, err := r.Router.Health(waiting)
		next := stateOf(answer, err)
		if !next.routable() {
			continue
		}
		if why = r.poolsDiffer(answer, in.id()); why == "" || r.failedClosed(answer) {
			next.asked = state.asked + since(began)
			return next
		}
	}
	return routerState{name: otherPools, reason: why, asked: state.asked + since(began), pools: r.from}
}

// A router fails closed if nothing tells it which pool each account is in. A
// healthy one that lists no pools has a config from before pools instead.
func (r Route) failedClosed(h router.Health) bool {
	return r.Moved && !h.OK && h.ReportsPools && len(h.Pools) == 0
}

// Without its header, a session would be routed in the router's first pool.
const passesHeaders = "it would pass switchboard's own headers on to the API"

// An account the config has added since the router started may be missing: the
// router takes it up when it restarts.
func (r Route) poolsDiffer(h router.Health, pool string) string {
	switch {
	case !h.ReportsPools:
		return "it's from before pools"
	case !h.StripsOwnHeaders:
		return passesHeaders
	}
	cfg := r.Config
	routed := routing(h.Pools)
	if why := routed.fencesDiffer(cfg.Pools, r.from); why != "" {
		return why
	}
	for _, p := range cfg.Pools {
		if why := routed.accountsDiffer(p, cfg.Accounts, r.from); why != "" {
			return why
		}
	}
	if launched, _ := routed.of(pool); len(launched.Accounts) == 0 {
		ours, _ := cfg.Pools.ByID(pool)
		return "it routes none of pool " + poolSaid(ours) + "'s accounts till it restarts"
	}
	return ""
}

type routing []router.RoutedPool

func (r routing) of(id string) (router.RoutedPool, bool) {
	i := slices.IndexFunc(r, func(p router.RoutedPool) bool { return config.SamePool(p.ID, id) })
	if i < 0 {
		return router.RoutedPool{}, false
	}
	return r[i], true
}

func (r routing) has(id string) bool {
	return slices.ContainsFunc(r, func(p router.RoutedPool) bool {
		return slices.ContainsFunc(p.Accounts, func(a string) bool { return strings.EqualFold(a, id) })
	})
}

// Pools read unchecked can repeat an id. Two could then match one of the
// router's, and leave another unmatched.
func (r routing) fencesDiffer(pools config.Pools, from poolsSource) string {
	for i, p := range pools {
		if slices.ContainsFunc(pools[:i], sameID(p.ID)) {
			return cmp.Or(from.whose(), "the") + " pools repeat the id " + prose.Quoted(p.ID)
		}
	}
	if len(r) != len(pools) {
		return from.unlike("its pools", "aren't")
	}
	for _, p := range pools {
		routed, ok := r.of(p.ID)
		switch {
		case !ok:
			return from.unlike("its pools", "aren't")
		case !sameDirs(p.Dirs, routed.Dirs):
			return from.unlike("pool "+poolSaid(p)+"'s directories", "aren't")
		}
	}
	return ""
}

func (r routing) accountsDiffer(p config.Pool, accounts config.Accounts, from poolsSource) string {
	routed, _ := r.of(p.ID)
	switch {
	case !allIn(routed.Accounts, p.ID, accounts):
		return from.unlike("pool "+poolSaid(p)+"'s accounts", "aren't")
	case !r.samePrimary(routed, p.ID, accounts):
		return from.unlike("pool "+poolSaid(p)+"'s primary", "isn't")
	}
	return ""
}

func sameDirs(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func allIn(ids []string, pool string, accounts config.Accounts) bool {
	return !slices.ContainsFunc(ids, func(id string) bool {
		a, ok := accounts.ByID(id)
		return !ok || !config.SamePool(a.Pool, pool)
	})
}

func (r routing) samePrimary(routed router.RoutedPool, pool string, accounts config.Accounts) bool {
	primary, ok := accounts.PrimaryOf(pool)
	return !ok || !r.has(primary.ID) || strings.EqualFold(routed.Primary, primary.ID)
}

// Written is the pools the config file writes, for when the config can't be
// read. Unchecked means they break the config's rules: they still keep Claude
// Code's own login out of their fences, but are never routed by.
type Written struct {
	Pools     config.Pools
	Unchecked bool
}

// Fences returns the pools whose fences keep Claude Code's own login out. Pools
// that break the config's rules are joined with the router's, which can only
// keep it out of more. routers is called only if it's needed.
func (w Written) Fences(routers func() config.Pools) config.Pools {
	switch {
	case len(w.Pools) > 0 && !w.Unchecked:
		return w.Pools
	case len(w.Pools) > 0:
		return append(slices.Clone(w.Pools), routers()...)
	}
	return routers()
}

// unroutedBy returns why the router can't be routed through, "" if it can. One
// that reports no pools has every account in one, though the accounts record's
// may be fenced.
func (w Written) unroutedBy(h router.Health, moved bool) (string, poolsSource) {
	if _, reported := RoutedPools(h); !reported && moved && len(w.Pools) == 0 {
		return "it reports no pools, and the config file writes none once the move to pools is done", fromRecord
	}
	return w.fileUnrouted(h), fromConfig
}

func (w Written) fileUnrouted(h router.Health) string {
	if slices.ContainsFunc(w.Pools, func(p config.Pool) bool { return len(p.Unplaced) > 0 }) {
		return "the config file writes a directory that can't be placed"
	}
	if _, reported := RoutedPools(h); reported {
		switch {
		case len(h.Pools) > 1 && !h.StripsOwnHeaders:
			return passesHeaders
		case len(w.Pools) > 0:
			return routing(h.Pools).fencesDiffer(w.Pools, fromConfig)
		}
		return ""
	}
	switch {
	case len(w.Pools) > 1:
		return "it reports no pools, and the config file writes several"
	case w.Unchecked && len(w.Pools) > 0:
		return "it reports no pools, and the config file's break its rules"
	}
	return ""
}

// RoutedPools reports false for a router from before pools, or one that has
// failed closed and lists none.
func RoutedPools(h router.Health) (config.Pools, bool) {
	if !h.ReportsPools || len(h.Pools) == 0 {
		return nil, false
	}
	pools := make(config.Pools, len(h.Pools))
	for i, p := range h.Pools {
		pools[i] = config.Pool{ID: p.ID, Label: cmp.Or(p.Label, p.ID), Dirs: p.Dirs, WrittenDirs: p.WrittenDirs}
	}
	return pools, true
}

// The health answer gives no labels, so each account is labelled by its id.
func routedConfig(h router.Health, pools config.Pools) (*config.Config, error) {
	var accounts config.Accounts
	for _, p := range h.Pools {
		for _, id := range p.Accounts {
			accounts = append(accounts, config.Account{ID: id, Label: id, Pool: p.ID, Primary: id == p.Primary})
		}
	}
	if len(accounts) == 0 {
		return nil, errors.New("the router's health answer names no account in any pool")
	}
	return &config.Config{Accounts: accounts, Pools: pools}, nil
}

// Cleaned before it's redacted: dropping an invisible character can join up a
// token that was split by it.
func poolSaid(p config.Pool) string {
	return redact.Text(prose.Clean(prose.LabelOr(p.Label, p.ID)))
}

func poolsNamed(pools config.Pools) string {
	said := make([]string, len(pools))
	for i, p := range pools {
		said[i] = poolSaid(p)
	}
	if len(said) == 1 {
		return "pool " + said[0]
	}
	return "pools " + prose.List(said)
}
