package watch

import (
	"errors"
	"reflect"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// What the dashboard shows of a pool. The fields are Config's of the same names,
// but for Read, its PoolRead, Grounds, its LedgerGrounds, and NewLedger.
type Pooled struct {
	Pool      status.ShownPool
	Accounts  config.Accounts
	Source    Source
	Events    views.Events
	PoolNamed func(id string) string
	Read      views.PoolRead
	// How the config file stood before it was read, so a change during the read is
	// seen as one.
	Stamp   filestate.State
	Placed  status.Placement
	Grounds ledger.Grounds
	// Called only if Grounds differ from those of the ledger in use, as a new
	// ledger reads today's lines and the summaries cold. It may be nil only if
	// they're the same.
	NewLedger func() views.Ledger
	Removed   status.RemovedAccounts
	Moved     status.MovedAccounts
}

// ErrPoolsTold is what the source fails a read with once the pools, which couldn't
// be told, can be. The watch then reads the pool shown again.
var ErrPoolsTold = errors.New("the pools can be told now")

// ErrConfigUnread is what Turn fails with, joined to why. It holds till the config
// file changes, so the pools told don't have it asked again. After any other
// failure they do, at the next read.
var ErrConfigUnread = errors.New("the config can't be read")

type PoolAsk int

const (
	NextPool PoolAsk = iota
	// The pool shown, read again, or the first if it's gone.
	SamePool
)

type turnedMsg struct {
	ask    PoolAsk
	pooled Pooled
	err    error
}

var poolKey = dashboard.Key{Key: "P", Does: "pool"}

func (m Model) pool(now time.Time) status.ShownPool {
	if m.refusing != nil {
		return m.cfg.Pool.Refused(*m.refusing)
	}
	return m.cfg.Pool.AsRead(m.moment(now))
}

// The router refuses a pool added to the config since it started, till it
// restarts. A failure with no router's answer beside it is a probe's, of a pool
// the config no longer has.
func (m Model) refusesPool(msg fetchedMsg) bool {
	need, ok := errors.AsType[router.PoolNeeded](msg.err)
	return ok && msg.router.Answered() && m.cfg.Pool.ID != "" && config.SamePool(need.Named, m.cfg.Pool.ID)
}

func (m Model) turnsPools() bool {
	return m.cfg.Pool.Turns() && m.cfg.Turn != nil
}

// Not only if a second pool is known: one may have been added to the config since.
func (m Model) asksPools() bool {
	return m.cfg.Pool.Pooled() && m.cfg.Turn != nil
}

func (m Model) turnPool() (Model, tea.Cmd) {
	return m.askPool(NextPool)
}

// The stamp counts as acted on once the ask goes out, so a config that can't be
// read is asked for again only once it changes. One found changed while the pool
// is held is asked for at the next read. It's followed with no pools too, so the
// first config naming some starts the view afresh.
func (m Model) followConfig(stamp filestate.State, changed bool) (Model, tea.Cmd) {
	stamped := m.cfg.ConfigStamp != nil && !stamp.Same(m.cfg.Stamp)
	// An accounts change found while the pool is held is dropped. That lasts
	// milliseconds, and a config that changed is caught by its stamp. One only the
	// router tells, such as an account it took up, is dropped for good.
	if m.cfg.Turn == nil || m.poolHeld() || !stamped && !changed {
		return m, nil
	}
	m.cfg.Stamp = stamp
	return m.askPool(SamePool)
}

// During a turn, a second P would turn from the pool before. During a restart, the
// pool it carries must be the one shown.
func (m Model) poolHeld() bool {
	return m.turning || m.upgrade.restart != nil
}

func (m Model) askPool(ask PoolAsk) (Model, tea.Cmd) {
	// P is dropped then, which is safe: it can be pressed again.
	if m.poolHeld() {
		return m, nil
	}
	m.turning = true
	ctx, turn, from := m.ctx, m.cfg.Turn, m.cfg.Pool.ID
	return m, func() tea.Msg {
		pooled, err := turn(ctx, from, ask)
		return turnedMsg{ask: ask, pooled: pooled, err: err}
	}
}

func (m Model) turnedTo(msg turnedMsg) (Model, tea.Cmd) {
	m.turning = false
	switch {
	case msg.err != nil && msg.ask == NextPool:
		logger.Warn("can't turn to the next pool", "error", msg.err)
		return m.noting(prose.TurnFailed(msg.err.Error()))
	case msg.err != nil:
		logger.Warn("can't read the pool shown again as the config changed", "error", msg.err)
		m.toldInVain = errors.Is(msg.err, ErrConfigUnread)
		return m, nil
	}
	m.toldInVain = false
	held := config.SamePool(msg.pooled.Pool.ID, m.cfg.Pool.ID)
	shown, started := m.shownAfresh(msg.pooled)
	if msg.ask == NextPool && held && !msg.pooled.Pool.Turns() {
		noted, note := shown.noting(prose.OnePool)
		return noted, tea.Batch(started, note)
	}
	return shown, started
}

// With the pool, the accounts' places and the ledger's grounds the same, a fresh
// start would read what's already held. So a change such as a comment only takes
// the new stamp. A page's turn is read from the whole ledger, not the pool's,
// which is safe: it takes one prompt's lines, and a session's pool is fixed for
// its process.
func (m Model) shownAfresh(pooled Pooled) (Model, tea.Cmd) {
	if config.SamePool(pooled.Pool.ID, m.cfg.Pool.ID) && pooled.Placed.Same(m.cfg.Placed) && pooled.Grounds.Same(m.cfg.LedgerGrounds) {
		m.cfg.Stamp = pooled.Stamp
		return m, nil
	}
	logger.Info("pool shown", "pool", pooled.Pool.ID)
	fresh := m.freshIn(pooled)
	return fresh, fresh.started()
}

// Starts from New, so nothing held of the pool before carries over. What's the
// screen's or the user's rather than the pool's has to be copied here. The ledger
// is kept if its grounds are the same, with what it holds of the days read.
func (m Model) freshIn(pooled Pooled) Model {
	m.stream.end()
	cfg := m.cfg
	cfg.Pool, cfg.Accounts, cfg.Source, cfg.Events, cfg.PoolNamed, cfg.Stamp, cfg.Placed = pooled.Pool, pooled.Accounts, pooled.Source, pooled.Events, pooled.PoolNamed, pooled.Stamp, pooled.Placed
	cfg.Removed, cfg.Moved, cfg.PoolRead = pooled.Removed, pooled.Moved, pooled.Read
	if !pooled.Grounds.Same(cfg.LedgerGrounds) {
		cfg.Ledger, cfg.LedgerGrounds = pooled.NewLedger(), pooled.Grounds
	}
	cfg.Size, cfg.View, cfg.Sections, cfg.By, cfg.Graphs = m.size, m.view, m.sections, m.by, m.graphs
	cfg.Period, cfg.KeepGraphs = m.period, false
	cfg.AccountsShown = dashboard.AccountsKept(m.accounts.shown.Kept())
	cfg.SessionsShown = dashboard.SessionsKept(m.sessionsTab.shown.Kept())
	cfg.RunwayShown = dashboard.RunwayKept(m.runwayTab.shown.Kept())
	cfg.Log = m.log.page.Columns
	fresh := New(m.ctx, cfg)
	fresh.choice, fresh.pair, fresh.showing, fresh.backdrop, fresh.themes = m.choice, m.pair, m.showing, m.backdrop, m.themes
	if m.open == themesOpen {
		fresh.open = themesOpen
	}
	fresh.keeping, fresh.upgrade, fresh.poolTurns, fresh.touched = m.keeping, m.upgrade, m.poolTurns+1, m.touched
	return fresh
}

// Drops a message that a command sends back once P has turned to another pool, so
// nothing of one pool lands in the next.
type turns struct {
	Model
}

type ofTurn struct {
	turn int
	msg  tea.Msg
}

func (t turns) Init() tea.Cmd {
	return stamped(t.poolTurns, t.Model.Init())
}

func (t turns) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if s, ok := msg.(ofTurn); ok {
		if s.turn != t.poolTurns && !lastsTurns(s.msg) {
			return t, nil
		}
		msg = s.msg
	}
	next, cmd := t.Model.Update(msg)
	t.Model = next.(Model)
	return t, stamped(t.poolTurns, cmd)
}

var ownPackage = reflect.TypeFor[Model]().PkgPath()

// Bubble Tea's own messages pass unstamped, as it acts on them itself: a quit
// would be lost to it.
func stamped(turn int, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		switch msg := cmd().(type) {
		case nil:
			return nil
		case tea.BatchMsg:
			cmds := make(tea.BatchMsg, len(msg))
			for i, c := range msg {
				cmds[i] = stamped(turn, c)
			}
			return cmds
		default:
			if reflect.TypeOf(msg).PkgPath() != ownPackage {
				return msg
			}
			return ofTurn{turn: turn, msg: msg}
		}
	}
}

// Whatever freshIn keeps across a turn needs its messages here, or they're
// dropped.
func lastsTurns(msg tea.Msg) bool {
	switch msg.(type) {
	case prefsKeptMsg, listedMsg, upgradeAskedMsg, restartFailedMsg:
		return true
	}
	return false
}

func (m Model) emptyPoolKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "tab":
		return m.turn(1)
	case "shift+tab":
		return m.turn(-1)
	case "t":
		return m.openThemes()
	}
	return m, nil
}
