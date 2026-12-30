package watch

import (
	"context"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/theme"
)

// A binary that hasn't answered by then isn't restarted into.
const askWithin = 10 * time.Second

// Upgrade restarts the dashboard onto an upgrade of its binary, so one left open never
// reads a newer router's document by older rules. It waits, however long, for a router
// that runs another version: only that router has checked the upgrade against the
// config. The zero Upgrade never restarts.
type Upgrade struct {
	Version string
	// Binary is as the dashboard started, and Look finds how its path leads now. A nil
	// Look looks at nothing.
	Binary router.Watched
	Look   func() filestate.State
	// Health is asked only if a read didn't hear from the router. The zero Health is none
	// answering.
	Health func(ctx context.Context) router.Health
	Ask    func(ctx context.Context) (string, error)
	// Exec replaces the process, so it returns only if it fails.
	Exec func(shown Shown) error
}

// Shown is what a restart carries over, whatever another dashboard keeps meanwhile.
// Pool is an id, "" for none.
type Shown struct {
	Prefs theme.Prefs
	Pool  string
}

// asking stays set through a restart. declined is the binary the watch last chose not
// to restart onto. It isn't asked about again until it changes. noted is set once the
// log says the watch waits for the binary in toward.
type upgrading struct {
	asking   bool
	restart  *restartNoted
	declined filestate.State
	toward   filestate.State
	noted    bool
}

// restartNoted is shared with the restart command, which reads it as Bubble Tea runs
// it. Every message until then notes it afresh.
type restartNoted struct {
	backdrop backdrop.Backdrop
	unkept   []prefsChange
	shown    Shown
}

// awaiting is set if the watch waits on the router, and version and err are then
// empty.
type upgradeAskedMsg struct {
	binary   filestate.State
	awaiting bool
	version  string
	err      error
}

type restartFailedMsg struct {
	binary filestate.State
	err    error
}

// One ask runs at a time, and none while a pool turn is under way.
func (m Model) upgradeLooked(binary filestate.State, health router.Health) (Model, tea.Cmd) {
	if m.upgrade.asking || m.turning || !m.cfg.Upgrade.Binary.MovedTo(binary) || !m.upgrade.declined.MovedTo(binary) {
		return m, nil
	}
	if !m.upgrade.toward.Same(binary) {
		m.upgrade.toward, m.upgrade.noted = binary, false
	}
	m.upgrade.asking = true
	u, ctx := m.cfg.Upgrade, m.ctx
	return m, func() tea.Msg { return u.ask(ctx, binary, health) }
}

func (u Upgrade) ask(ctx context.Context, binary filestate.State, health router.Health) upgradeAskedMsg {
	if !health.Answered() && u.Health != nil {
		health = u.Health(ctx)
	}
	msg := upgradeAskedMsg{binary: binary}
	if !u.movesOver(health) {
		msg.awaiting = true
		return msg
	}
	asking, cancel := context.WithTimeout(ctx, askWithin)
	defer cancel()
	msg.version, msg.err = u.Ask(asking)
	return msg
}

// A router slow to answer, or none running, is waited on.
func (u Upgrade) movesOver(health router.Health) bool {
	return health.Answered() && health.Version != u.Version
}

// While it waits on the router, or a pool turn is under way, it asks again at the next
// read. A binary that can't answer, or that answers this same version, as a dev build
// does, is declined, so it isn't asked at every read.
func (m Model) upgradeAsked(msg upgradeAskedMsg) (Model, tea.Cmd) {
	own := m.cfg.Upgrade.Version
	m.upgrade.asking = false
	switch {
	case msg.awaiting:
		if !m.upgrade.noted {
			logger.Info("the binary was upgraded; restarting onto it once a router runs another version", "version", own)
		}
		m.upgrade.noted = true
		return m, nil
	case m.turning:
		return m, nil
	case msg.err != nil:
		logger.Info("the upgraded binary didn't say its version; staying on this one until the binary changes again", "version", own, "error", msg.err)
	case msg.version == own:
		logger.Info("the upgraded binary is this version; staying on it until the binary changes again", "version", own)
	default:
		logger.Info("restarting onto the upgrade", "from", own, "to", msg.version)
		return m.restart(msg.binary)
	}
	m.upgrade.declined = msg.binary
	return m, nil
}

// Bubble Tea gives the terminal back before it runs the restart, and takes it back if
// the process isn't replaced.
func (m Model) restart(binary filestate.State) (Model, tea.Cmd) {
	noted := &restartNoted{}
	m.upgrade.asking, m.upgrade.restart = true, noted
	r := &restarting{noted: noted, unread: m.cfg.unread, gate: m.keeping.gate, prefs: m.cfg.Prefs, exec: m.cfg.Upgrade.Exec}
	handOver := m.cfg.handOver
	if handOver == nil {
		handOver = tea.Exec
	}
	return m, handOver(r, func(err error) tea.Msg { return restartFailedMsg{binary: binary, err: err} })
}

// Bubble Tea runs the restart between messages, so each message leaves it what to
// take.
func (m Model) noteRestart() {
	r := m.upgrade.restart
	if r == nil {
		return
	}
	r.backdrop, r.unkept, r.shown = m.backdrop, m.keeping.unkept, m.shownNow()
}

// The prefs carry the theme chosen, and any picked but not yet kept, as the restart
// keeps those too.
func (m Model) shownNow() Shown {
	prefs := m.keeping.shown
	if m.coloured() {
		prefs.Choice = m.choiceToBe()
	}
	return Shown{Prefs: prefs, Pool: m.cfg.Pool.ID}
}

func (m Model) restartFailed(msg restartFailedMsg) (Model, tea.Cmd) {
	logger.Warn("can't restart onto the upgrade; carrying on as this version until the binary changes again", "version", m.cfg.Upgrade.Version, "error", msg.err)
	m.upgrade.asking, m.upgrade.restart, m.upgrade.declined = false, nil, msg.binary
	return m.onBackdrop(m.backdrop.TakenBack(m.now()))
}

// Bubble Tea 2.0.10 may still be stopping its renderer's ticker as Run starts. A Run that
// fails at once has it stop the ticker of the renderer started again: a frozen screen.
const rendererStopsWithin = 100 * time.Millisecond

// Runs with the terminal given back: puts back its background, throws away what was
// typed and never read, and keeps the last preferences before it replaces the process.
type restarting struct {
	out    io.Writer
	noted  *restartNoted
	unread func()
	gate   *prefsGate
	prefs  Prefs
	exec   func(Shown) error
}

func (r *restarting) Run() error {
	now := *r.noted
	now.backdrop.PutBack(r.out)
	if r.unread != nil {
		r.unread()
	}
	err := r.gate.keepThen(r.prefs, now.unkept, func() error { return r.exec(now.shown) })
	if err != nil {
		time.Sleep(rendererStopsWithin)
	}
	return err
}

func (r *restarting) SetStdin(io.Reader) {}

func (r *restarting) SetStdout(out io.Writer) {
	r.out = out
}

func (r *restarting) SetStderr(io.Writer) {}
