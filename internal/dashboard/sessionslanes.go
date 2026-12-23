package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	laneIndent   = 2
	laneDoingGap = 2
)

func laneColumnsOf(width, from int) callColumns {
	s, _ := flex.Lay(width-laneIndent, callParts(laneDoingGap, from)...)
	return callColumnsOf(s, laneIndent)
}

const (
	laneWindowsAt = 1
	laneFirstBar  = 7
	laneNextBar   = 7
)

var laneBarsAfter = []int{laneFirstBar, laneNextBar}

// A lane's line runs to the frame's last column, unlike the board's.
const laneLineBeside = lineBeside - afterWords

const stackedStep = 1

type laneStep struct {
	stacked            bool
	apart, beforeCalls int
}

var laneSteps = []laneStep{
	{stacked: true, apart: 2, beforeCalls: 1},
	{apart: 2, beforeCalls: 1},
	{apart: 1},
}

func (s laneStep) lineRows(windows int) int {
	if s.stacked {
		return lineRows(stackedStep, windows)
	}
	return 2
}

const laneKeyGap = 1

type lanesBoard struct {
	f     Frame
	now   time.Time
	lines linesDrawn
	calls callColumns
	lanes []boardLane
	step  laneStep
	// keyAt is -1 where the key gives way.
	keyAt int
	// scrollsByRows' answer, worked out once a board.
	rowAtATime bool
}

type boardLane struct {
	account  status.AccountNow
	name     accountName
	calls    []views.Call
	saysNone bool
}

func (l boardLane) rows(step laneStep, windows int) int {
	calls := len(l.calls)
	if l.saysNone {
		calls++
	}
	if calls > 0 {
		calls += step.beforeCalls
	}
	return step.lineRows(windows) + calls
}

func (f Frame) laneLines(m status.Moment) linesDrawn {
	s, _ := flex.Lay(f.Width, lineParts(laneLineBeside)...)
	return f.linesDrawn(m, boardLayout{step: stackedStep, columns: boardColumns{
		bar:        s[lineBarsPastPart].Size + s[lineBarsPart].Size,
		words:      s[lineSaidPart].Size,
		shortWords: s[lineSaidPart].Left,
	}})
}

func (f Frame) lanesForm(doc status.Document, now time.Time, laid boardLayout) sessionsForm {
	b := f.lanesOf(doc, now, laid)
	return sessionsForm{
		draw:      b.draw,
		scrolling: b.scrolling,
		targets:   b.targets,
		filled:    func() map[Ref]float64 { return b.shown().filled },
		byRows:    b.byRows(),
	}
}

func (f Frame) lanesOf(doc status.Document, now time.Time, laid boardLayout) lanesBoard {
	m := f.Moment(doc, now)
	found := make(map[Plug]views.Call, len(f.SessionsTab.Calls))
	for _, c := range f.SessionsTab.Calls {
		found[Plug{Session: c.Session, Account: c.Account}] = c
	}
	b := lanesBoard{f: f, now: now, lines: f.laneLines(m), calls: laneColumnsOf(f.Width, f.fromCells(m)), keyAt: -1}
	for i, a := range m.Accounts {
		l := boardLane{account: a, name: b.lines.names[i]}
		ln, _ := laid.line(a.ID)
		for _, p := range ln.patched.Calls {
			plug := Plug{Session: p.Session, Account: a.ID}
			c, ok := found[plug]
			if !ok {
				c.Session, c.Account = plug.Session, plug.Account
			}
			l.calls = append(l.calls, c)
		}
		b.lanes = append(b.lanes, l)
	}
	if len(b.lanes) > 0 && !slices.ContainsFunc(b.lanes, func(l boardLane) bool { return len(l.calls) > 0 }) {
		b.lanes[0].saysNone = true
	}
	for _, b.step = range laneSteps {
		if b.keyed() {
			break
		}
	}
	b.rowAtATime = b.scrollsByRows()
	return b
}

func (b *lanesBoard) keyed() bool {
	if len(b.lanes) == 0 {
		return true
	}
	at, ok := keyPlaced(b.f.viewRows(), b.height(b.lanes), laneKeyGap)
	if ok {
		b.keyAt = at
	}
	return ok
}

func (b lanesBoard) height(lanes []boardLane) int {
	rows := 0
	for i, l := range lanes {
		if i > 0 {
			rows += b.step.apart
		}
		rows += b.rows(l)
	}
	return rows
}

func (b lanesBoard) rows(l boardLane) int {
	return l.rows(b.step, len(b.lines.windows))
}

func (b lanesBoard) draw(c *canvas, top int) {
	shown := b.shown()
	c.paste(shown.c, 0, top, b.f.viewRows())
	if b.keyAt >= 0 {
		b.lines.drawKey(c, top+b.keyAt)
	}
	c.right(b.f.Width, b.f.Height-underView, shown.out)
}

func (b lanesBoard) targets() []Target {
	top, rows := b.f.top(), b.f.viewRows()
	var shown []Target
	for _, t := range b.shown().targets {
		if t.Y < rows {
			t.Y += top
			shown = append(shown, t)
		}
	}
	return shown
}

type lanesShown struct {
	stack
	filled map[Ref]float64
	out    line
}

func (b lanesBoard) shown() lanesShown {
	switch {
	case b.fits():
		return b.laned()
	case b.byRows():
		return b.pagedShown()
	}
	s := lanesShown{c: growing(b.f.Width), filled: make(map[Ref]float64)}
	scrolling := b.scrolling(b.f.Scroll)
	above := scrolling.clamped(b.f.Scroll)
	y := 0
	if above > 0 {
		s.c.line(0, y, outOfView(above, 0, b.f.Width, boardOut))
		y++
	}
	b.drawLanes(&s, y, b.lanes[above:above+scrolling.Page])
	s.out = outOfView(0, len(b.lanes)-above-scrolling.Page, b.f.Width, boardOut)
	return s
}

func (b lanesBoard) byRows() bool {
	return b.rowAtATime
}

func (b lanesBoard) scrollsByRows() bool {
	if b.fits() {
		return false
	}
	return pagesByRows(b.f.viewRows(), b.eachFits, func(rows int) int {
		return b.height(b.lanes[:b.fittingIn(0, rows)])
	}, b.pagedIn)
}

func (b lanesBoard) eachFits(rows int) bool {
	for i, l := range b.lanes {
		if b.rows(l)+min(i, 1) > rows {
			return false
		}
	}
	return true
}

func (b lanesBoard) laned() lanesShown {
	return b.lanedOn(growing(b.f.Width))
}

// lanedHeld draws every lane's line, so filled is every lane's, but only the
// calls' rows in view: drawing thousands of sessions' rows would cost each
// frame far more than it shows.
func (b lanesBoard) lanedHeld(first, rows int) lanesShown {
	return b.lanedOn(growingHeld(b.f.Width, first, rows))
}

func (b lanesBoard) lanedOn(c *canvas) lanesShown {
	s := lanesShown{c: c, filled: make(map[Ref]float64)}
	b.drawLanes(&s, 0, b.lanes)
	return s
}

func (b lanesBoard) paged() rowsPaged {
	return b.pagedIn(b.f.viewRows())
}

// pagedIn draws nothing, as it's asked for at every height under the view's.
func (b lanesBoard) pagedIn(rows int) rowsPaged {
	p := rowsPaged{rows: rows, content: b.height(b.lanes)}
	y := 0
	for i, l := range b.lanes {
		if i > 0 {
			y += b.step.apart
		}
		p.heads = append(p.heads, headed{at: y, first: y + 1})
		y += b.rows(l)
	}
	return p
}

func (b lanesBoard) pagedShown() lanesShown {
	paged := b.paged()
	from, to := paged.shown(b.f.Scroll)
	held := b.lanedHeld(from, to-from)
	s := lanesShown{c: growing(b.f.Width), filled: held.filled, out: outOfView(from, paged.content-to, b.f.Width, usageRowsOut)}
	s.c.paste(held.c, from, 0, to-from)
	for _, t := range held.targets {
		t.Y -= from
		s.targets = append(s.targets, t)
	}
	return s
}

func (b lanesBoard) fits() bool {
	return len(b.lanes) == 0 || b.keyAt >= 0
}

func (b lanesBoard) scrolling(offset int) Scrolling {
	if b.fits() {
		return Scrolling{}
	}
	if b.byRows() {
		return b.paged().scrolling(offset)
	}
	return thingsPaged(b.mostScrolled(), offset, b.fitting)
}

func (b lanesBoard) mostScrolled() int {
	most := 0
	for most < len(b.lanes)-1 && b.fitting(most) < len(b.lanes)-most {
		most++
	}
	return most
}

func (b lanesBoard) fitting(first int) int {
	return b.fittingIn(first, b.f.viewRows())
}

func (b lanesBoard) fittingIn(first, rows int) int {
	if first > 0 {
		rows--
	}
	shown, taken := 1, b.rows(b.lanes[first])
	for _, l := range b.lanes[first+1:] {
		if taken += b.step.apart + b.rows(l); taken > rows {
			break
		}
		shown++
	}
	return shown
}

func (b lanesBoard) drawLanes(s *lanesShown, y int, lanes []boardLane) int {
	for i, l := range lanes {
		if i > 0 {
			y += b.step.apart
		}
		y = b.drawLane(s, y, l)
	}
	return y
}

func (b lanesBoard) drawLane(s *lanesShown, y int, l boardLane) int {
	y = b.drawLine(s, y, l)
	if l.saysNone || len(l.calls) > 0 {
		y += b.step.beforeCalls
	}
	if l.saysNone {
		s.c.line(b.calls.id, y, line{{noSessionsRunning, faintInk}})
		y++
	}
	for _, call := range l.calls {
		if s.c.holds(y) {
			b.callRow(s.c, y, call)
			s.targets = append(s.targets, Target{Y: y, Width: b.f.Width, On: OnSession, Session: call.Session, Account: call.Account})
		} else {
			// The canvas still takes the row in, so it ends where the whole drawing does.
			s.c.grow(y + 1)
		}
		y++
	}
	return y
}

func (b lanesBoard) drawLine(s *lanesShown, y int, l boardLane) int {
	s.c.heading(y, y+1)
	shown := b.lines.beside
	if b.step.stacked {
		shown = b.lines.windows
	}
	gauges := make([]gauge, len(shown))
	for i, w := range shown {
		gauges[i] = b.lines.gauge(l.account, w.key)
	}
	b.lines.nameRow(s.c, l.account, l.name, y, true)
	if b.step.stacked {
		b.lines.stacked(s.c, l.account, y+1)
	} else {
		windowsBeside(s.c, b.f.Look, laneWindowsAt, y+1, sideBySideBar(b.f.Width, laneBarsAfter), laneBarsAfter, shown, gauges)
	}
	for _, g := range gauges {
		if !g.bar.empty {
			s.filled[g.of] = g.bar.used
		}
	}
	return y + b.step.lineRows(len(b.lines.windows))
}

func (b lanesBoard) callRow(c *canvas, y int, call views.Call) {
	drawCall(c, y, call, b.calls, b.lines.m, b.now)
	if b.f.SessionsTab.Chosen == (Plug{Session: call.Session, Account: call.Account}) {
		c.surface(0, y, b.f.Width, hue{token: theme.BgSelection})
	}
}
