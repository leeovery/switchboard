// Package watch keeps the dashboard on screen: a Bubble Tea model over the router's
// status document, or over its own probes while the router doesn't answer. Beyond its
// log the model does no I/O in Update. It's handed all it needs, so tests drive it as
// a terminal would.
package watch

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/notify"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/swipe"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

var logger = logs.For("watch")

// Source is where the dashboard reads: the router while it answers, else a probe of
// every account.
type Source interface {
	// The router's health is zero for a document built by probing.
	Read(ctx context.Context, r status.Read) (status.Document, router.Health, error)
	// Pin sends every new session to the best of the accounts with these ids, and with
	// move, every running session on another account too.
	Pin(ctx context.Context, accounts []string, move bool) error
	Unpin(ctx context.Context) error
	PinSession(ctx context.Context, session, account string) error
	UnpinSession(ctx context.Context, session string) error
	// RouterAnswers can be true while the source probes, if it probes as asked. The router
	// then posts the desktop notifications.
	RouterAnswers(ctx context.Context) bool
	// History has a point each step. It fails with router.ErrNoHistory, wrapped, for a
	// router from before it.
	History(ctx context.Context, window string, step time.Duration) (router.History, error)
	// Sessions lists the last hour's, the one seen last first.
	Sessions(ctx context.Context) ([]status.Session, error)
	// The channel closes when ctx or the router ends the stream. Stream fails with
	// router.ErrNoStream, wrapped, for a router from before it.
	Stream(ctx context.Context) (<-chan router.StreamEvent, error)
}

// A full read probes every account if the router doesn't answer, and reads the
// router's history if it does.
func full(r status.Read) bool {
	return r.Probe
}

// Notify can wait for what it posts through to be readied, until ctx ends.
type Notifier interface {
	Notify(ctx context.Context, message string) error
}

type Config struct {
	Source Source
	// ProbeOnly is set for --probe: the source never reads the router's document, so a
	// failed read doesn't mean a router was lost.
	ProbeOnly bool
	NeverCalm bool
	Notifier  Notifier
	// Notifications are what the dashboard posts while it probes without the router.
	Notifications config.Notifications
	Now           func() time.Time
	// nil takes a real timer.
	After func(d time.Duration, msg tea.Msg) tea.Cmd
	// Await runs the command that blocks until the request stream tells something. A test
	// holds it, to tell the stream's events in turn. nil runs it as any other.
	Await func(wait tea.Cmd) tea.Cmd
	// Interval is the longest between full reads.
	Interval time.Duration
	Policy   score.Policy
	// nil names a window by its label in the document.
	WindowName func(key string) string
	// PoolNamed is nil if the recorded files hold one pool's work.
	PoolNamed func(id string) string
	// Turn is given the id of the pool to turn from. nil turns to none.
	Pool status.ShownPool
	Turn func(ctx context.Context, from string, ask PoolAsk) (Pooled, error)
	// PoolRead's zero value reads every pool's work, and views.NoPool none.
	PoolRead views.PoolRead
	// ConfigStamp says how the config file stands now, Stamp and Placed how it stood as
	// the pool shown was read. A nil ConfigStamp never finds it changed.
	ConfigStamp func() filestate.State
	Stamp       filestate.State
	Placed      status.Placement
	// Removed and Moved are the accounts no longer in the pool shown, which documents and
	// pages still name by label.
	Accounts   config.Accounts
	WeekStarts time.Weekday
	Removed    status.RemovedAccounts
	Moved      status.MovedAccounts
	// WeekWindow is the key of the week every model shares. Family reads the family of a
	// model the version table doesn't name.
	WeekWindow string
	Family     func(model string) string
	// Size is drawn at until the terminal gives its size, and in place of a width or
	// height it gives as zero, which means it doesn't know.
	Size   Size
	Choice theme.Choice
	Pair   theme.Pair
	// nil draws without colour, as NO_COLOR asks, and leaves t doing nothing.
	Themes Themes
	// AsksTheme has the themes open by themselves at the start if none is picked for the terminal
	// as it is. A dashboard that restarted itself never asks, nor one that can't read what's kept,
	// which would ask at every start.
	AsksTheme bool
	// What the preferences keep. KeepGraphs has the watch write Graphs and its sections
	// back to them as it opens. Prefs is never called in Update, and nil keeps nothing.
	View       dashboard.View
	Sections   dashboard.Sections
	By         dashboard.By
	Graphs     dashboard.GraphsSections
	KeepGraphs bool
	Log        dashboard.LogTicks
	Prefs      Prefs
	// Opened is what the settings above were read from. A restart onto an upgrade carries
	// it on, with what has changed since.
	Opened theme.Prefs
	// Now's period, or the past one shown when the pool turned.
	Period        views.Period
	AccountsShown dashboard.AccountsShown
	SessionsShown dashboard.SessionsShown
	RunwayShown   dashboard.RunwayShown
	// TraceScale is the requests a minute that fill a trace's height. 0 scales to the
	// busiest trace on the page.
	TraceScale float64
	// LedgerGrounds are what Ledger was made on. A fresh start on other grounds makes
	// another.
	Ledger        views.Ledger
	LedgerGrounds ledger.Grounds
	Readings      views.Readings
	Events        views.Events
	// 0 is config.DefaultLedgerKeep, and dayfile.Forever keeps every line.
	LedgerKeep time.Duration
	// The config's prices take the place of any of the table's.
	Prices ledger.Table
	// "" shows directories whole, not under ~.
	Home     string
	NerdFont bool
	Projects status.Projects
	// Which way the Mac scrolls. The wheel moves the choice the way the fingers move.
	Scrolling swipe.Direction
	// The zero Upgrade never restarts.
	Upgrade Upgrade
	// Tests set readsWhole, to hold a Log read through its filters to one read whole.
	readsWhole bool
	// nil uses tea.Exec. Tests set it, to run the restart in place.
	handOver func(tea.ExecCommand, tea.ExecCallback) tea.Cmd
	// unread throws away what was typed and never read, as the watch stops or restarts.
	// nil throws away nothing.
	unread func()
}

type Size struct {
	Width, Height int
}

// A zero dimension isn't known.
func (s Size) or(known Size) Size {
	return Size{Width: cmp.Or(s.Width, known.Width), Height: cmp.Or(s.Height, known.Height)}
}

type Model struct {
	ctx   context.Context
	cfg   Config
	after func(d time.Duration, msg tea.Msg) tea.Cmd

	size Size

	doc    status.Document
	asRead asRead
	// Zero outside Update.
	taking taking
	// Zero until a document has arrived.
	updated  time.Time
	plan     plan
	fetching bool
	// again asks for a look as soon as the read under way lands.
	again bool
	// lost is when the router was first found gone. Zero once a read lands.
	lost time.Time
	// "" once a read lands.
	failed string

	ordering bool
	// noteUntil is zero while a card covers the page, which holds the note until it
	// closes.
	note      string
	noteUntil time.Time

	// A tick from an earlier chain is dropped.
	chain int
	// Only the frame numbered frames counts: one armed before it is dropped. framing is
	// set until it comes, due at frameDue.
	ease     easing
	frames   int
	framing  bool
	frameDue time.Time
	readings lastReads
	// Calm counts from touched: the last input, or the first message.
	touched time.Time

	choice   theme.Choice
	pair     theme.Pair
	showing  theme.Theme
	backdrop backdrop.Backdrop
	themes   themesHeld

	view    dashboard.View
	news    news
	changes changes
	numbers numbers
	history history
	trails  dashboard.Trails
	// nil if the router listed none. listedBy is the router that listed them, which can be
	// another than the document's.
	sessions []status.Session
	listedBy router.Health
	stream   streaming
	traffic  traffic
	traces   views.Traces
	// toldBefore is what the stream had told when the page was last built, to compare its
	// numbers with. nil if nothing told since can change one.
	toldBefore *toldSoFar
	sections   dashboard.Sections
	by         dashboard.By
	graphs     dashboard.GraphsSections
	// layout is kept from look to look, so the page only moves under the user on their own
	// input, a resize, or a section's shape changing.
	layout dashboard.Layout
	// scroll counts rows, or accounts on Runway. readIn is the form it was counted in.
	scroll   int
	readIn   scrollRead
	period   views.Period
	accounts accountsTab
	past     pastDays
	// Where the pool's work in the ledger begins, held once for every reader, whichever
	// asks first.
	begun begun
	// sessionDays serve Projects and Sessions' List alike.
	projects    projectsTab
	sessionDays periodDays
	pastDay     pastDay
	// held is the one store of sessions every reader shares, and stored counts how often
	// it changed what it had told, so what's built of it knows. merged are the sessions
	// taken in while a read of the tail is under way. The read feeds a store of its own,
	// which takes them as it lands.
	sessionsTab sessionsTab
	held        views.HeldSessions
	stored      int
	merged      views.HeldSessions
	mergedAny   bool
	// Worked out once, in New: the accounts and prices don't change while it runs.
	versionNameCells int
	plansAtMost      []views.PlanCost
	runwayTab        runwayTab
	graphsTab        graphsTab
	trends           trendsPast
	// Pages open once their read lands, and only the last asked for: opening counts those
	// asked for, and arrived is the last to land. pending is the id of one waiting on the
	// tail's read.
	session    *sessionShown
	opening    int
	arrived    int
	pending    string
	waiting    waiting
	log        logTab
	tail       ledgerTail
	events     heldEvents
	pastLately pastLately

	// page is the page as it stood when the card opened, which stands still behind it.
	open    opened
	routing routing
	help    helping
	page    frozen

	keeping keeping
	upgrade upgrading

	// What a command of an earlier pool turn sends back is dropped. refusing is nil unless
	// the router refuses the pool shown. toldInVain is set if ErrPoolsTold had the pool
	// read again and the config couldn't be read. It isn't asked again until a read fails
	// otherwise or the config changes.
	poolTurns  int
	turning    bool
	refusing   *status.RouterAnswer
	toldInVain bool

	// still is the screen as it was when the first message held came. nil while none is
	// held.
	shown shown
	still *tea.View
}

// shown is the screen as Update left it. page is nil behind a card and before the
// terminal has said its background. View then draws the screen itself. view is set,
// with drawn, only if render had to draw it to know what moves.
type shown struct {
	page   *dashboard.Frame
	at     time.Time
	moving dashboard.Motion
	view   tea.View
	drawn  bool
}

type opened int

const (
	nothingOpen opened = iota
	routingOpen
	helpOpen
	logCardOpen
	logPanelOpen
	// The Log's card, over a session's page.
	turnCardOpen
	// The one card over the page as it stands, live.
	themesOpen
)

// Only the size and look of a frozen page follow the terminal's while the card is
// open.
type frozen struct {
	frame dashboard.Frame
	doc   status.Document
	at    time.Time
}

// listed is false if the router couldn't list its sessions.
type fetchedMsg struct {
	read     status.Read
	doc      status.Document
	router   router.Health
	sessions []status.Session
	listed   bool
	err      error
	stamp    filestate.State
	// Zero if Upgrade looks at no binary.
	binary filestate.State
}

type tickMsg struct {
	chain int
}

// gen is the frame's number as it was armed.
type frameMsg struct {
	gen int
}

func New(ctx context.Context, cfg Config) Model {
	m := Model{
		ctx: ctx, cfg: cfg, after: cfg.After, size: cfg.Size, plan: plan{interval: cfg.Interval}, fetching: true,
		choice: cfg.Choice, pair: cfg.Pair, view: opening(cfg.View), sections: cfg.Sections, by: cfg.By, graphs: cfg.Graphs,
		period: cfg.Period, accounts: accountsTab{shown: cfg.AccountsShown},
		sessionsTab: sessionsTab{shown: cfg.SessionsShown}, runwayTab: runwayTab{shown: cfg.RunwayShown}, log: openingLog(cfg.Log),
		traffic: traffic{heard: new(views.Hearing)}, held: views.HoldSessions(cfg.Prices), versionNameCells: views.VersionNameCells(cfg.Prices),
		plansAtMost: views.PlansAtMost(cfg.Accounts, cfg.Prices),
		keeping:     keeping{gate: new(prefsGate), shown: cfg.Opened},
	}
	if cfg.AsksTheme && cfg.Themes != nil && cfg.Prefs != nil {
		m.themes.asksTill = m.now().Add(themeAskedWithin)
	}
	m.accounts.shown.Accounts = cfg.Accounts
	if m.after == nil {
		m.after = after
	}
	if m.coloured() {
		m.backdrop = backdrop.New()
	}
	if cfg.KeepGraphs {
		m = m.keepGraphsShown()
	}
	return m
}

func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// In colour, the screen stays blank until the terminal says what its background is, or
// for theme.AnswerWithin, so it never flashes one theme and then the other.
func (m Model) Init() tea.Cmd {
	if !m.coloured() {
		return m.started()
	}
	return tea.Batch(m.started(), backdrop.Ask(m.after))
}

func (m Model) started() tea.Cmd {
	return tea.Batch(m.fetch(m.plan.full()), m.armTick(m.now()))
}

// Update's order matters. The pages are built of what the message and the readers
// left, and the frame of them all. A look at Runway can start a read, so what's loading
// is worked out after. The layout is kept before the numbers are compared, and frames
// start last. A frame takes nothing in, so it never lays the page out or scrolls it.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	now := m.now()
	m.taking = taking{at: now, moment: m.doc.HoldAt(now, m.cfg.Policy)}
	if m.touched.IsZero() || input(msg) {
		m.touched = now
	}
	next, cmd := m.take(msg)
	if m.holds(msg, now) {
		return next.(Model).heldStill(m), cmd
	}
	tuned, closed := next.(Model).letGo().relived(msg, now).closing()
	tuned, stream := tuned.tune()
	tuned, past := tuned.readPast()
	tuned, projected := tuned.readDays()
	tuned, hours := tuned.readPastDay()
	tuned, told := tuned.readPastLately()
	tuned = tuned.accountsBuilt().trendsBuilt().projectsBuilt(msg).followed(msg).sessionsLooked(msg).runwayLooked(msg)
	tuned, paged := tuned.readPage()
	tuned, logged := tuned.readLog()
	tuned, found := tuned.readFind()
	tuned, listed := tuned.readSessions()
	tuned, tailing := tuned.followTail()
	tuned, costs := tuned.costing()
	tuned, keeps := tuned.keptPrefs()
	f := tuned.frame(now)
	tuned, ran := tuned.readRunway()
	tuned, lately := tuned.readLately()
	tuned, waits := tuned.waited(now)
	f.Loading = tuned.loading(now)
	page := f.Built(tuned.doc, now)
	if _, frame := msg.(frameMsg); !frame {
		tuned = tuned.keepLayout(page, now)
		tuned, page = tuned.rescrolled(page, now)
		tuned, page = tuned.sessionsKept(page, now)
	}
	tuned = tuned.compared(page, now)
	tuned, frames := tuned.startFrames(page, now)
	tuned.taking, tuned.still = taking{}, nil
	tuned.noteRestart()
	return tuned, tea.Batch(cmd, closed, stream, past, projected, hours, told, paged, logged, found, listed, ran, lately, tailing, costs, keeps, waits, frames)
}

// Every look within a message is of one time and shares one moment of the document,
// worked out only if asked for.
type taking struct {
	at     time.Time
	moment *status.HeldMoment
}

func (m Model) keepLayout(page dashboard.Frame, now time.Time) Model {
	m.layout = page.LayoutOf(m.doc, now)
	return m
}

type scrollRead struct {
	form  dashboard.ScrollForm
	noted bool
}

// An offset is never read in a form it wasn't taken in: if a key, a resize or a read
// changed the form, the view goes back to its top. A session's page scrolls its own,
// and leaves the tab's alone.
func (m Model) rescrolled(page dashboard.Frame, now time.Time) (Model, dashboard.Frame) {
	switch {
	case m.session != nil:
		return m, page
	case m.scroll == 0:
		m.readIn = scrollRead{}
		return m, page
	}
	laid := m.laidOut(page, now)
	form := laid.ScrollForm(m.doc, now)
	if m.readIn.noted && form != m.readIn.form {
		m.readIn, m.scroll = scrollRead{}, 0
		return m, m.frame(now).Built(m.doc, now)
	}
	m.readIn = scrollRead{form: form, noted: true}
	return m, page
}

func (m Model) laidOut(page dashboard.Frame, now time.Time) dashboard.Frame {
	page.Layout, page.Brightened = m.layout, m.numbers.brightened(now)
	return page
}

// Every input the page acts on goes through here, so it lays the page out alike from a
// key, a click or the wheel.
func (m Model) acting() Model {
	m.layout = dashboard.Layout{}
	return m
}

func (m Model) shownOf(page dashboard.Frame, now time.Time) shown {
	if m.frozen() || m.blank() {
		return shown{}
	}
	live := m.laidOut(page, now)
	return shown{page: &live, at: now}
}

func (m Model) shownPage() dashboard.Frame {
	return m.dressed(*m.shown.page, m.shown.at)
}

// render draws the screen only if something on it may be settling, as nothing else
// needs a drawing to know whether it moves.
func (m Model) render() Model {
	switch page, at := m.shown.page, m.shown.at; {
	case page == nil:
	case !page.MaySettle():
		m.shown.moving = page.Motion(m.doc, at)
	default:
		live := m.shownPage()
		lines, moving := live.Rendered(m.doc, at)
		m.shown.view, m.shown.moving, m.shown.drawn = m.viewOf(lines, live.Look), moving, true
	}
	return m
}

func (m Model) take(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.resized(msg)
	case tea.KeyPressMsg:
		return m.busied().pressed(msg)
	case tea.PasteMsg:
		return m.busied().pasted(msg.Content), nil
	case tea.MouseClickMsg:
		return m.busied().clicked(msg)
	case tea.MouseWheelMsg:
		return m.busied().wheeled(msg), nil
	case tea.BackgroundColorMsg:
		return m.settled(m.backdrop.Answered(msg.Color, m.pair, m.now()))
	case backdrop.Unanswered:
		return m.settled(m.backdrop.NoAnswer())
	case backdrop.SaysDark, backdrop.SaysLight:
		return m.onBackdrop(m.backdrop.Reported(msg, m.now()))
	case tea.RawMsg:
		return m.onBackdrop(m.backdrop.Written(msg, m.now()))
	case backdrop.ModeDue:
		return m.onBackdrop(m.backdrop.AskMode())
	case listedMsg:
		return m.listed(msg)
	case prefsKeptMsg:
		return m.prefsWritten(msg)
	case fetchedMsg:
		return m.fetched(msg)
	case historyMsg:
		m.history = m.history.answered(msg)
		m.trails = m.history.drawn(m.moment(m.now()))
		return m, nil
	case filedMsg:
		m.history = m.history.filedAs(msg)
		m.trails = m.history.drawn(m.moment(m.now()))
		return m, nil
	case pastReadMsg:
		return m.pastRead(msg), nil
	case sinceMsg:
		return m.sinceRead(msg), nil
	case daysReadMsg:
		return m.daysRead(msg), nil
	case tailedMsg:
		return m.tailed(msg), nil
	case logReadMsg:
		return m.logRead(msg), nil
	case findReadMsg:
		return m.findRead(msg), nil
	case reachMsg:
		return m.reachRead(msg), nil
	case filedReachMsg:
		return m.filedReachRead(msg), nil
	case orderedMsg:
		return m.ordered(msg)
	case costedMsg:
		return m.costed(msg), nil
	case streamOpenedMsg:
		return m.opened(msg)
	case streamHeardMsg:
		return m.heard(msg)
	case rejoinMsg:
		return m.rejoined(msg), nil
	case joinedMsg:
		return m.joinedBy(msg), nil
	case tickMsg:
		return m.ticked(msg)
	case frameMsg:
		return m.framed(msg), nil
	case sessionReadMsg:
		return m.sessionRead(msg), nil
	case turnReadMsg:
		return m.turnRead(msg), nil
	case turnLoadingMsg:
		return m.turnLoading(msg), nil
	case pageLoadingMsg:
		return m.pageLoading(msg), nil
	case loadingMsg:
		return m, nil
	case listReadMsg:
		return m.listRead(msg), nil
	case runwayReadMsg:
		return m.runwayRead(msg), nil
	case latelyReadMsg:
		return m.latelyRead(msg), nil
	case pastLatelyReadMsg:
		return m.pastLatelyRead(msg)
	case pastDayReadMsg:
		return m.pastDayRead(msg), nil
	case turnedMsg:
		return m.turnedTo(msg)
	case upgradeAskedMsg:
		return m.upgradeAsked(msg)
	case restartFailedMsg:
		return m.restartFailed(msg)
	}
	return m, nil
}

func (m Model) View() tea.View {
	switch {
	case m.still != nil:
		return *m.still
	case m.shown.drawn:
		return m.shown.view
	case m.shown.page != nil:
		live := m.shownPage()
		return m.viewOf(live.Draw(m.doc, m.shown.at), live.Look)
	case m.blank():
		return blankView()
	}
	f, doc, at := m.screen(m.now())
	return m.viewOf(f.Draw(doc, at), f.Look)
}

func (m Model) blank() bool {
	return m.coloured() && !m.backdrop.Settled()
}

func blankView() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	return v
}

// The mouse is on, so selecting text takes the terminal's own modifier key.
func (m Model) viewOf(lines []string, look dashboard.Look) tea.View {
	v := blankView()
	v.SetContent(strings.Join(lines, "\n"))
	v.BackgroundColor = m.backdrop.Background(look)
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) pressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k := key.String(); {
	case k == "ctrl+c":
		return m, tea.Quit
	case m.open == routingOpen:
		return m.routingKey(k)
	case m.open == helpOpen:
		return m.helpKey(k)
	case m.open == logCardOpen:
		return m.logCardKey(k)
	case m.open == logPanelOpen:
		return m.logPanelKey(k)
	case m.open == turnCardOpen:
		return m.turnCardKey(k)
	case m.open == themesOpen:
		return m.themesKey(k)
	case m.finding():
		return m.logFindKey(key)
	case k == "q":
		return m, tea.Quit
	case k == "p" && !m.pool(m.now()).Empty():
		return m.openRouting()
	case k == "?":
		return m.openHelp(), nil
	case k == "R":
		return m.refresh()
	case k == "P" && m.asksPools():
		return m.turnPool()
	case m.pool(m.now()).Empty():
		return m.emptyPoolKey(k)
	case m.shownView() == dashboard.SessionPage:
		return m.sessionKey(key)
	}
	return m.pageKey(key)
}

func (m Model) refresh() (Model, tea.Cmd) {
	logger.Debug("refresh key pressed", "already_reading", m.fetching)
	return m.read(status.Fresh())
}

func (m Model) screen(now time.Time) (dashboard.Frame, status.Document, time.Time) {
	if !m.frozen() {
		return m.live(now), m.doc, now
	}
	f := m.page.frame
	f.Width, f.Height, f.Look = m.size.Width, m.size.Height, m.look()
	f.Card, f.Clock = m.card(now), now
	return f, m.page.doc, m.page.at
}

func (m Model) live(now time.Time) dashboard.Frame {
	return m.dressed(m.frame(now), now)
}

func (m Model) dressed(page dashboard.Frame, now time.Time) dashboard.Frame {
	page.KeyLine = m.keyLine(page, now)
	if m.open == themesOpen {
		page.Card = m.themesDrawn()
	}
	return page
}

func (m Model) frozen() bool {
	return m.open != nothingOpen && m.open != themesOpen
}

func (m Model) card(now time.Time) dashboard.Opened {
	switch m.open {
	case routingOpen:
		return m.routingCard(now)
	case logCardOpen:
		return m.logCardAt(now)
	case logPanelOpen:
		return m.logPanel(now)
	case turnCardOpen:
		return m.turnCardAt(now)
	}
	return m.helpCard()
}

// A session's page still loading is dropped, so no card opened over one page ends up
// over another.
func (m Model) cover(card opened) Model {
	now := m.now()
	m.open, m.page = card, frozen{frame: m.live(now), doc: m.doc, at: now}
	return m.unasked()
}

func (m Model) uncover() (Model, tea.Cmd) {
	m.open, m.page = nothingOpen, frozen{}
	return m.seen()
}

// frame is without its key line and any card. It shares the moment Update holds if now
// is when the message came.
func (m Model) frame(now time.Time) dashboard.Frame {
	f := dashboard.Frame{
		Width: m.size.Width, Height: m.size.Height, Look: m.look(),
		View: m.view, Pool: m.pool(now),
		Lost: m.lostShown(), Failed: m.failure(), Outdated: m.history.outdated, Fresh: m.news.faded(now), Changed: m.changes.faded(now), StateChanged: m.changes.wordFaded(now), TurnedOut: m.changes.turnedOut(now), Trails: m.trails,
		Brightened: m.numbers.brightened(now), Sections: m.sections, By: m.by, Traces: m.traces, TraceScale: m.cfg.TraceScale, Layout: m.layout,
		Sessions: m.sessions, Unlisted: m.unlisted(), Stream: m.traffic.stream(now), Held: m.held, Traffic: m.traffic.at(now), Scroll: m.scroll, SessionsTab: m.sessionsTab.shown,
		Policy:           m.cfg.Policy,
		WindowName:       m.cfg.WindowName,
		WeekWindow:       m.cfg.WeekWindow,
		VersionNameCells: m.versionNameCells,
		PlansAtMost:      m.plansAtMost,
		Period:           m.period,
		Dial:             m.dial(now),
		Accounts:         m.accounts.shown,
		Projects:         m.projects.shown,
		Runway:           m.runwayTab.shown,
		Graphs:           m.graphsShown(),
		Session:          m.session.frame(),
		Loading:          m.loading(now),
		Log:              m.log.page,
		NerdFont:         m.cfg.NerdFont,
	}.Holding(m.taking.moment).At(m.doc, now)
	if m.view == dashboard.Accounts {
		f.Accounts = m.accounts.standing(f)
	}
	f.Eased = m.ease.eased(f, m.doc, now)
	return f
}

func (m Model) resized(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	given := Size{Width: msg.Width, Height: msg.Height}
	m.size = given.or(m.size)
	m = m.sessionResized()
	m, closed := m.fitThemes()
	m, asks := m.onBackdrop(m.backdrop.Resized(m.after))
	if m.size == given {
		return m, tea.Batch(closed, asks)
	}
	// Bubble Tea cuts every frame to the last size message it passed on, so the model
	// passes on the size it draws at. Proven on a pseudo-terminal giving 0×0: without
	// this, the screen stayed blank.
	size := tea.WindowSizeMsg{Width: m.size.Width, Height: m.size.Height}
	return m, tea.Batch(closed, asks, func() tea.Msg { return size })
}

func (m Model) read(r status.Read) (Model, tea.Cmd) {
	if m.fetching {
		return m, nil
	}
	m.fetching = true
	return m, m.fetch(r)
}

func (m Model) fetch(r status.Read) tea.Cmd {
	ctx, source, policy, asked, stamp, binary := m.ctx, m.cfg.Source, m.cfg.Policy, m.now(), m.cfg.ConfigStamp, m.cfg.Upgrade.Look
	return func() tea.Msg {
		msg := fetchFrom(ctx, source, r, policy, asked)
		if stamp != nil {
			msg.stamp = stamp()
		}
		if binary != nil {
			msg.binary = binary()
		}
		return msg
	}
}

// A router that can't list its sessions doesn't fail the read.
func fetchFrom(ctx context.Context, source Source, r status.Read, policy score.Policy, asked time.Time) fetchedMsg {
	doc, from, err := source.Read(ctx, r)
	msg := fetchedMsg{read: r, doc: doc, router: from, err: err}
	if err != nil || !doc.At(asked, policy).Routed {
		return msg
	}
	sessions, err := source.Sessions(ctx)
	if err != nil {
		logger.Debug("couldn't list the router's sessions", "error", err)
		return msg
	}
	msg.sessions, msg.listed = sessions, true
	return msg
}

// A router that refuses the pool has answered, so it isn't lost. One found gone clears
// the last reason only before any document: after, nothing new was found, and the
// reason stands.
func (m Model) fetched(msg fetchedMsg) (tea.Model, tea.Cmd) {
	now := m.now()
	m.fetching, m.past.due, m.tail.due, m.runwayTab.due = false, true, true, true
	var shown tea.Cmd
	changed := false
	told := errors.Is(msg.err, ErrPoolsTold)
	m.refusing, m.toldInVain = nil, m.toldInVain && told
	switch {
	case m.refusesPool(msg):
		answer := msg.router.Answer()
		m.refusing = &answer
		m.plan, m.failed, m.lost = m.plan.missed(now), "", time.Time{}
	case told:
		m.plan, changed = m.plan.missed(now), !m.toldInVain
	case errors.Is(msg.err, status.ErrNoRouter):
		m.plan = m.plan.missed(now)
		if m.awaitsRouter() {
			m.failed = ""
		}
		m = m.lose(now)
	case msg.err != nil:
		m.plan = m.plan.failed(m.doc, now)
		m.failed = redact.Text(msg.err.Error())
		logger.Warn("usage read failed", "error", msg.err, "next", m.plan.due)
		m = m.lose(now)
	default:
		msg.doc = msg.doc.WithRemoved(m.cfg.Removed).WithMoved(m.cfg.Moved)
		look := msg.doc.At(now, m.cfg.Policy)
		changed = msg.doc.AccountsChanged(m.doc)
		m.plan = m.plan.landed(msg.read, msg.doc, look.Routed, now)
		m, shown = m.show(msg, look)
		logRead(msg, look, m.plan.due)
	}
	m, following := m.followConfig(msg.stamp, changed)
	m, upgrade := m.upgradeLooked(msg.binary, msg.router)
	m.chain++
	var again tea.Cmd
	if m.again {
		m.again = false
		m, again = m.reread()
	}
	return m, tea.Batch(shown, m.armTick(now), again, following, upgrade)
}

// A look at the router's document, every few seconds, is logged only at debug.
func logRead(msg fetchedMsg, look status.Moment, next time.Time) {
	var read, failed []string
	for _, a := range look.Accounts {
		if a.Read {
			read = append(read, a.ID)
		} else {
			failed = append(failed, a.ID)
		}
	}
	level := slog.LevelInfo
	if look.Routed && msg.read == (status.Read{}) {
		level = slog.LevelDebug
	}
	logger.Log(context.Background(), level, "usage read", "source", sourceOf(look),
		"read", strings.Join(read, ","), "failed", strings.Join(failed, ","), "next", next)
}

// The bars ease, and the numbers compare, from the screen as it was, so both are read
// before the document is replaced. If the router couldn't list its sessions, those it
// last listed stay, unless this is another router. The router posts its own
// notifications, so none are posted for a routed document.
func (m Model) show(msg fetchedMsg, look status.Moment) (Model, tea.Cmd) {
	doc, now, read := msg.doc, look.Now, originOf(look, msg.router)
	was := m.numbersDrawn(now)
	var post, asked tea.Cmd
	if !look.Routed {
		post = m.post(m.readings.alerts(look, read, m.cfg.Notifications, m.cfg.Pool.Named()), routerMayPost(look))
	}
	ask := look.Routed && (full(msg.read) || !m.answering() || m.news.another(msg.router))
	if look.Routed {
		m = m.answeredAgain(msg.router)
		m.history.filedSince = false
	}
	m.readings = m.readings.with(look, read)
	m = m.follow(look)
	m.news = m.news.looked(look, msg.router)
	m.changes = m.changes.looked(look, msg.router)
	m.history = m.history.saw(look)
	m.ease = easing{from: m.ease.standing(m.frame(now), m.doc, now), start: now}
	m.doc, m.asRead, m.taking.moment, m.updated, m.failed = doc, asReadOf(look), look.Held(), now, ""
	switch {
	case msg.listed || !look.Routed:
		m.sessions, m.listedBy = msg.sessions, msg.router
		m.traffic = m.traffic.listedAs(msg.sessions)
	case !msg.router.Same(m.listedBy):
		m.sessions = nil
	}
	m.trails = m.history.drawn(look)
	m = m.lookedLog(look, msg.router).runwaySaw(look)
	m.numbers = m.numbers.looked(was, m.numbersDrawn(now), read, now)
	switch {
	case ask:
		m, asked = m.askHistory(look)
	case !look.Routed && full(msg.read) && !m.history.filedSince:
		m, asked = m.readFiled(look)
	}
	return m, tea.Batch(post, asked)
}

func (m Model) follow(look status.Moment) Model {
	switch was, is := m.routed(), look.Routed; {
	case was && !is:
		logger.Warn("the router stopped answering; probing directly", "router", look.Fallback.Router, "reason", look.Fallback.Reason)
	case is && (!was || !m.lost.IsZero()):
		logger.Info("reading the router")
	}
	m.lost = time.Time{}
	return m
}

// While the router's document is on screen, a read asks the router first and fails
// only if it doesn't answer. A read that fails while probing says nothing of the
// router.
func (m Model) lose(now time.Time) Model {
	switch {
	case !m.lost.IsZero():
		return m
	case m.routed():
		logger.Warn("the router stopped answering; showing its last document")
	case m.awaitsRouter() && m.failed == "":
		logger.Warn("the router isn't answering, and nothing has been read")
	default:
		return m
	}
	m.lost = now
	return m
}

// Before any document, a read that failed for its own reason is shown instead. When
// the router was first found gone is kept, for a later read that finds it gone again.
func (m Model) lostShown() time.Time {
	if m.awaitsRouter() && m.failed != "" {
		return time.Time{}
	}
	return m.lost
}

func (m Model) awaitsRouter() bool {
	return m.updated.IsZero() && !m.cfg.ProbeOnly
}

func (m Model) failure() dashboard.Failure {
	if m.failed == "" {
		return dashboard.Failure{}
	}
	return dashboard.Failure{Reason: m.failed, Next: m.plan.due}
}

func (m Model) ticked(msg tickMsg) (tea.Model, tea.Cmd) {
	if msg.chain != m.chain {
		return m, nil
	}
	now := m.now()
	m.traffic = m.traffic.tidied(now)
	m.changes = m.changes.ticked(m.moment(now))
	var read tea.Cmd
	if r, ok := m.plan.at(now, m.routed()); ok {
		m, read = m.read(r)
	}
	return m, tea.Batch(read, m.armTick(now))
}

// Ticks never come as one long timer to the next read. A timer's clock stops while a
// Mac sleeps, so one set for half an hour before the lid closes would fire half an
// hour after it opens. Each tick reads the wall clock instead.
func (m Model) armTick(now time.Time) tea.Cmd {
	delay := tickDelay(now)
	if until := m.plan.next.Sub(now); m.routed() && until > 0 {
		delay = min(delay, until+tickSlack)
	}
	return m.after(delay, tickMsg{chain: m.chain})
}

// The wall clock can run a little behind the timer, so a frame that waits for a step
// comes just past it.
const stepSlack = time.Millisecond

// A frame already due within frameEvery is left to come, and saves render its work.
func (m Model) startFrames(page dashboard.Frame, now time.Time) (Model, tea.Cmd) {
	m.shown = m.shownOf(page, now)
	if m.framing && !m.frameDue.After(now.Add(frameEvery)) {
		return m, nil
	}
	m = m.render()
	next, moving := m.nextFrame(now)
	if !moving || m.framing && !m.frameDue.After(now.Add(next)) {
		return m, nil
	}
	m.frames++
	m.framing, m.frameDue = true, now.Add(next)
	return m, m.after(next, frameMsg{gen: m.frames})
}

// A frame armed before a sooner one is dropped. Neither is held to the wall clock,
// which can read behind the timer that brought it.
func (m Model) framed(msg frameMsg) Model {
	if msg.gen == m.frames {
		m.framing = false
	}
	return m
}

func (m Model) nextFrame(now time.Time) (time.Duration, bool) {
	var next []time.Duration
	switch moving := m.shown.moving; {
	case m.calm(now), m.frozen():
		return 0, false
	case moving.Smooth:
		return frameEvery, true
	case moving.Shimmer:
		next = append(next, untilStep(now, shimmerStep)+stepSlack)
	}
	if shows, ok := m.traffic.showing(now); ok && m.view == dashboard.Sessions && m.session == nil {
		next = append(next, shows.Sub(now)+stepSlack)
	}
	if len(next) == 0 {
		return 0, false
	}
	return slices.Min(next), true
}

const calmAfter = 10 * time.Minute

// While calm, no frame is drawn for motion. The tick each second and every read still
// redraw.
func (m Model) calm(now time.Time) bool {
	return !m.cfg.NeverCalm && now.Sub(m.touched) >= calmAfter
}

// While calm, what the stream tells waits for the next redraw, a tick at the latest. A
// swarm tells several times a second, and each would build every session's calls
// afresh.
func (m Model) holds(msg tea.Msg, now time.Time) bool {
	_, heard := msg.(streamHeardMsg)
	return heard && m.calm(now)
}

// The screen is drawn from was, the model before the first message held, so View shows
// nothing half taken in.
func (m Model) heldStill(was Model) Model {
	m.taking = taking{}
	if m.still == nil {
		v := was.View()
		m.still = &v
	}
	return m
}

func input(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg, tea.WindowSizeMsg:
		return true
	}
	return false
}

func untilStep(now time.Time, step time.Duration) time.Duration {
	return step - time.Duration(now.UnixNano()%int64(step))
}

func (m Model) post(alerts []notify.Notice, asked bool) tea.Cmd {
	if len(alerts) == 0 {
		return nil
	}
	ctx, source, notifier := m.ctx, m.cfg.Source, m.cfg.Notifier
	return func() tea.Msg {
		if asked && source.RouterAnswers(ctx) {
			for _, a := range alerts {
				logger.Debug("notification left to the router", "account", a.Account, "news", a.News)
			}
			return nil
		}
		for _, a := range alerts {
			if ctx.Err() != nil {
				return nil
			}
			if err := notifier.Notify(ctx, a.Message); err != nil {
				logger.Warn("notification failed", "account", a.Account, "news", a.News, "error", err)
				continue
			}
			logger.Info("notification", "account", a.Account, "news", a.News)
		}
		return nil
	}
}

func (m Model) noted(now time.Time) string {
	if now.Before(m.noteUntil) {
		return m.note
	}
	return ""
}

func (m Model) routed() bool {
	return m.asRead.routed
}

type asRead struct {
	routed   bool
	accounts int
	pinned   bool
}

func asReadOf(look status.Moment) asRead {
	return asRead{routed: look.Routed, accounts: len(look.Accounts), pinned: !look.Pin.IsZero()}
}

// The router may be running if the probe was asked for, and a router from before pools
// is. Either posts its own notifications.
func routerMayPost(look status.Moment) bool {
	return !look.Routed && (look.Fallback == (status.Fallback{}) || look.Fallback.Router == status.RouterBeforePools)
}

func sourceOf(look status.Moment) string {
	switch {
	case look.Routed:
		return status.SourceRouter
	case look.Probed:
		return status.SourceProbe
	default:
		return ""
	}
}

// now is one time for the whole of a message. The wall clock is read without its
// monotonic reading, which stops while a Mac sleeps and would put every deadline off
// by the time asleep.
func (m Model) now() time.Time {
	if !m.taking.at.IsZero() {
		return m.taking.at
	}
	return m.cfg.Now().Round(0)
}
