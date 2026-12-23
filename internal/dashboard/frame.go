package dashboard

import (
	"time"

	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const phoneUnder = 100

type Frame struct {
	Width, Height int
	// Covered is how many cells at the right a slide-over covers, the page drawn whole
	// under it.
	Covered int
	Look    Look
	View    View
	Pool    status.ShownPool
	// Lost is when the router stopped answering, zero while it answers. Its last
	// document stays on screen.
	Lost time.Time
	// Failed is zero unless the last read failed.
	Failed Failure
	// Outdated is set where the router predates events and history.
	Outdated bool
	// Fresh, Changed, StateChanged and TurnedOut hold how far each cue has faded, from
	// 0, just seen, to 1, gone.
	Fresh        map[int]float64
	Changed      map[string]float64
	StateChanged map[string]float64
	TurnedOut    map[Ref]float64
	Trails       Trails
	// Eased is how full each easing bar is drawn, the pool's keyed by window alone.
	// nil once they're there.
	Eased map[Ref]float64
	// From 1, just changed, to 0, faded back.
	Brightened map[Number]float64
	Sections   Sections
	By         By
	Traces     views.Traces
	// TraceScale is the requests a minute that fill a trace. 0 is the live rule.
	TraceScale float64
	// nil where the router listed none, as while probing: sessions are then counted
	// from the document.
	Sessions []status.Session
	// Unlisted is set while no router lists the sessions, Sessions being its last
	// listing.
	Unlisted bool
	Stream   views.Stream
	Held     views.HeldSessions
	Traffic  Traffic
	// Scroll is in rows, but on the Overview within USAGE, and on Runway in accounts,
	// unless ScrollsRows says rows.
	Scroll int
	// The zero Layout, or one made for another frame or shape, lays it out afresh.
	Layout  Layout
	KeyLine KeyLine
	Card    Opened
	// Clock is zero but under a card, where the page stands still and only the clock
	// ticks on.
	Clock      time.Time
	Policy     score.Policy
	WindowName func(key string) string
	WeekWindow string
	// These two are known before any page is read, so a phone's Compare holds still as
	// it is.
	VersionNameCells int
	PlansAtMost      []views.PlanCost
	Period           views.Period
	Dial             views.Dial
	Accounts         AccountsShown
	Projects         ProjectsShown
	SessionsTab      SessionsShown
	Runway           RunwayShown
	Graphs           GraphsShown
	Session          *SessionShown
	Loading          bool
	Log              LogPage
	NerdFont         bool

	// Copies of a frame share these three. Where one is nil, each look works it
	// out afresh.
	held  *status.HeldMoment
	built *viewsBuilt
	runs  *runningHeld
}

// At holds the moment so every look at doc at now shares one. Each look must hold
// it first, so none works out two.
func (f Frame) At(doc status.Document, now time.Time) Frame {
	if f.held.Of(doc, now, f.Policy) {
		return f
	}
	f.held = doc.HoldAt(now, f.Policy)
	return f
}

func (f Frame) Holding(h *status.HeldMoment) Frame {
	f.held = h
	return f
}

func (f Frame) Moment(doc status.Document, now time.Time) status.Moment {
	if f.held.Of(doc, now, f.Policy) {
		return f.held.Moment()
	}
	return doc.At(now, f.Policy)
}

func (f Frame) Draw(doc status.Document, now time.Time) []string {
	f = f.At(doc, now)
	return f.finish(f.page(doc, now)).rows(f.Look)
}

func (f Frame) Rendered(doc status.Document, now time.Time) ([]string, Motion) {
	f = f.At(doc, now)
	c := f.page(doc, now)
	moving := f.moving(c)
	return f.finish(c).rows(f.Look), moving
}

func (f Frame) finish(c *canvas) *canvas {
	c.brighten(f.Brightened, f.Look)
	if f.Card != nil {
		card := f.Card.card(f)
		c.fade(card.kept()...)
		card.draw(c)
	}
	return c
}

func (f Frame) page(doc status.Document, now time.Time) *canvas {
	c := newCanvas(f.Width, f.Height)
	f.title(c, now)
	f.routerStatus(c, doc, now)
	f.headingRow(c)
	f.view(c, doc, now)
	f.emptyPool(c)
	f.stateLine(c, now)
	f.keyLine(c)
	return c
}

func (f Frame) view(c *canvas, doc status.Document, now time.Time) {
	if f.cramped() {
		return
	}
	c = c.within(f.body())
	top := f.top()
	switch f.Shown() {
	case SessionPage:
		f.sessionPage(c, doc, now)
	case Overview:
		f.overview(c, doc, now, top)
	case Accounts:
		f.accounts(c, doc, now, top)
	case Projects:
		f.projects(c, doc, now)
	case Sessions:
		f.sessions(c, doc, now, top)
	case Runway:
		f.runway(c, doc, now, top)
	case Graphs:
		f.graphsTab(c, doc, now, top)
	case Log:
		f.log(c, doc, now, top)
	}
}

func (f Frame) stateLine(c *canvas, now time.Time) {
	switch f.Shown() {
	case Graphs:
		if !f.cramped() {
			f.graphsState(c)
		}
	case Log:
		f.logState(c, now)
	}
}

func (f Frame) logState(c *canvas, now time.Time) {
	y := f.stateRow()
	if found, ok := f.Log.findLine(f.Width); ok && f.LogFinds() {
		c.line(0, y, found)
		return
	}
	if f.Log.Read && !f.cramped() {
		c.line(0, y, f.Log.state(f.LogRows()).line(f.Width, now))
	}
}

func (f Frame) stateRow() int {
	return f.Height - underView
}

func (f Frame) LogFinds() bool {
	return f.stateRow() > f.statusRow()
}

const (
	underView = 2
	leastView = 3
)

func (f Frame) statusRow() int {
	return f.titleRows() + 1
}

func (f Frame) headingY() int {
	return f.statusRow() + 2
}

func (f Frame) top() int {
	shown := f.Shown()
	if shown.headsItself() {
		return f.headingY()
	}
	return f.headingY() + f.heading().rows(f.Width, f.phone()) + shown.blankUnderHeading()
}

func (f Frame) body() bounds {
	y := f.statusRow() + 1
	return bounds{y: y, width: f.Width, rows: f.Height - 1 - y}
}

func (f Frame) viewRows() int {
	return f.Height - underView - f.top()
}

func (f Frame) tabViewRows() int {
	f.Session = nil
	return f.viewRows()
}

type Under int

const (
	UnderNothing Under = iota
	UnderCard
	UnderView
	UnderProjectsList
)

func (f Frame) Under(doc status.Document, now time.Time, x, y int) Under {
	f = f.At(doc, now)
	inside := func(left, top, width, height int) bool {
		return left <= x && x < left+width && top <= y && y < top+height
	}
	switch {
	case f.Card != nil && inside(f.Card.card(f).box(f.Width, f.Height)):
		return UnderCard
	case f.Card != nil || f.cramped():
	case inside(f.chooses(doc, now)):
		return UnderProjectsList
	case inside(f.scrolls(doc, now)):
		return UnderView
	}
	return UnderNothing
}

func (f Frame) chooses(doc status.Document, now time.Time) (x, y, width, rows int) {
	if f.Shown() == Projects {
		return f.projectsLaying(doc, now).chooses()
	}
	return 0, 0, 0, 0
}

func (f Frame) scrolls(doc status.Document, now time.Time) (x, y, width, rows int) {
	switch f.Shown() {
	case SessionPage:
		l := f.pageLayout()
		return 0, l.turnsAt, f.Width, l.turns
	case Overview:
		return f.overviewScrolls(doc, now)
	case Accounts:
		return f.accountsScrolls(doc, now)
	case Projects:
		return f.projectsLaying(doc, now).scrolls()
	case Sessions:
		return f.sessionsScrolls(doc, now)
	case Runway:
		return f.runwayScrolls(doc, now)
	case Graphs:
		return 0, f.top(), f.Width, f.graphsLaid().room
	case Log:
		return 0, f.top() + 1, f.Width, f.LogRows()
	}
	return 0, f.top(), f.Width, f.viewRows()
}

// Read Shown, not View, for what's on screen: View is still the tab under a session's
// page.
func (f Frame) Shown() View {
	if f.Session != nil {
		return SessionPage
	}
	return f.View
}

func (f Frame) cramped() bool {
	switch {
	case f.Pool.Empty():
		return true
	case f.Shown() == SessionPage:
		return f.pageLayout().chrome
	}
	return f.viewRows() < leastView
}

func (f Frame) phone() bool {
	return Phone(f.Width)
}

func Phone(width int) bool {
	return width < phoneUnder
}

func (f Frame) edge() int {
	return f.Width - margin
}
