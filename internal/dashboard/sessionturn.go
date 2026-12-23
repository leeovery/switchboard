package dashboard

import (
	"slices"
	"strconv"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const treeAt = 2

var turnTicks = LogTicks{}.Toggled(LogSession)

var requestsOut = outForm{
	above: " of its requests", below: " of its requests", gap: "   ·   ", keys: "j/k", does: " through them",
	inks: turnsOut.inks,
}

type turnsRowKind int

const (
	aTurn turnsRowKind = iota
	openHeads
	openRequest
	openFoot
)

// index is a turn's among the page's, newest first, or a request's among the open
// turn's.
type turnsRow struct {
	kind  turnsRowKind
	index int
}

// Rows are made only as they're asked for: a session of weeks has thousands of
// turns, and its page is drawn at every turn of the wheel.
type turnsLaid struct {
	turns int
	// open is the open turn's index, -1 if none; from and to are its requests shown,
	// to excluded.
	open     int
	from, to int
}

func (s *SessionShown) turnsLaid(l sessionLayout) turnsLaid {
	t := turnsLaid{turns: len(s.Page.Turns), open: -1}
	if s.Open != 0 {
		t.open = s.Page.TurnIndex(s.Open)
	}
	if t.open >= 0 {
		t.from, t.to = s.requestsShown(l)
	}
	return t
}

func (t turnsLaid) len() int {
	return t.turns + t.under()
}

func (t turnsLaid) under() int {
	if t.open < 0 {
		return 0
	}
	return t.to - t.from + 2
}

func (t turnsLaid) row(i int) turnsRow {
	under := t.under()
	switch {
	case i <= t.open:
		return turnsRow{kind: aTurn, index: i}
	case i > t.open+under:
		return turnsRow{kind: aTurn, index: i - under}
	case i == t.open+1:
		return turnsRow{kind: openHeads}
	case i == t.open+under:
		return turnsRow{kind: openFoot}
	}
	return turnsRow{kind: openRequest, index: t.from + i - t.open - 2}
}

func (t turnsLaid) turnsBefore(i int) int {
	under := t.under()
	switch {
	case i <= t.open+1:
		return i
	case i > t.open+under:
		return i - under
	}
	return t.open + 1
}

func (s *SessionShown) turnsInView(l sessionLayout) (laid turnsLaid, from, to int) {
	laid = s.turnsLaid(l)
	n := laid.len()
	from = min(max(s.Scroll, 0), max(n-l.turns, 0))
	return laid, from, min(from+l.turns, n)
}

func (s *SessionShown) requestsShown(l sessionLayout) (from, to int) {
	shown := min(len(s.Requests), s.requestsAtOnce(l))
	from = min(max(s.RequestsScroll, 0), len(s.Requests)-shown)
	return from, from + shown
}

func (s *SessionShown) requestsAtOnce(l sessionLayout) int {
	return min(max(s.RequestsRows, 1), max(l.turns-openRows+1, 1))
}

// As many as the rows under every turn hold, so none lie blank; failing that, up
// to requestsNatural with the open turn still whole.
func (f Frame) RequestsFit() int {
	l := f.pageLayout()
	return max(l.turns-len(f.Session.Page.Turns)-2, min(l.turns-openRows+1, requestsNatural), 1)
}

type PageScrolling struct {
	Turns Scrolling
	// Kept is how many rows under the chosen turn's scroll into view with it.
	Kept     int
	Requests Scrolling
}

func (f Frame) PageScrolling() PageScrolling {
	s := f.Session
	if s == nil {
		return PageScrolling{}
	}
	l := f.pageLayout()
	p := PageScrolling{Turns: s.turnsScrolling(l), Requests: s.requestsScrolling(l)}
	if s.Open != 0 && s.Open == s.Turn {
		from, to := s.requestsShown(l)
		p.Kept = 1 + to - from + 1
	}
	return p
}

func (f Frame) RequestsScrolling() Scrolling {
	if f.Session == nil {
		return Scrolling{}
	}
	return f.Session.requestsScrolling(f.pageLayout())
}

func (s *SessionShown) requestsScrolling(l sessionLayout) Scrolling {
	if s.Open == 0 {
		return Scrolling{}
	}
	return byRows(len(s.Requests), s.requestsAtOnce(l))
}

func (f Frame) turnLitRow() (int, bool) {
	l := f.pageLayout()
	if l.chrome {
		return 0, false
	}
	laid, from, to := f.Session.turnsInView(l)
	for i := from; i < to; i++ {
		if r := laid.row(i); r.kind == openRequest && r.index == f.Session.Request {
			return l.turnsAt + i - from, true
		}
	}
	return 0, false
}

func (f Frame) turnCardRows() (first, last int) {
	l := f.pageLayout()
	return l.heading, l.moreTurns - 1
}

func (d sessionDrawn) requestsLayout() logLayout {
	return turnSpread.laid(d.Width, turnTicks.shown(), 0)
}

func (d sessionDrawn) pageRow(r turnsRow) pageRow {
	row := pageRow{turnsRow: r}
	switch r.kind {
	case aTurn:
		t := d.page.Turns[r.index]
		row.click = Target{On: OnTurn, Turn: t.Turn}
		row.draw = func(c *canvas, y int) { d.turn(c, y, t, r.index == 0) }
	case openHeads:
		row.draw = func(c *canvas, y int) { logHeads(c, y, d.requestsLayout(), faintInk) }
	case openRequest:
		row.click = Target{On: OnRequest, Row: r.index}
		row.draw = func(c *canvas, y int) { d.request(c, y, r.index) }
	case openFoot:
		row.draw = d.foot
	}
	return row
}

func (d sessionDrawn) request(c *canvas, y, i int) {
	c.text(treeAt, y, "│", borderInk)
	requestRow(c, y, d.shown.Requests[i].Row.Live(d.Stream, d.now), d.requestsLayout(), func(id string) string { return named(d.m, id) }, d.now)
	if i == d.shown.Request {
		c.surface(0, y, d.Width, litInk)
	}
}

func (d sessionDrawn) foot(c *canvas, y int) {
	c.text(treeAt, y, "└", borderInk)
	if d.shown.RequestsLoading {
		c.line(turnSpread.left, y, line{{loadingWord, dimInk}}.fit(d.Width-turnSpread.left))
		return
	}
	from, to := d.shown.requestsShown(d.l)
	c.line(turnSpread.left, y, outOfView(from, len(d.shown.Requests)-to, d.Width-turnSpread.left, requestsOut))
}

type turnPart int

const (
	// The account a turn ran on is three parts drawn as one column: a name, then a
	// move's arrow and second name, whose least is turnMoveKept.
	turnNumber turnPart = iota
	turnStarted
	turnTook
	turnRequests
	turnTools
	turnRead
	turnWritten
	turnOut
	turnWorth
	turnOn
	turnMove
	turnMoveKept
	turnAsking
)

const (
	// The order the parts give way in. Tools grows, so it leaves first: later, it
	// would come back and narrow the rest as the frame widened.
	toolsLeaves = iota + 1
	askingLeaves
	moveNarrows
	readLeaves
	writtenLeaves
	outLeaves
	figuresNarrow
	turnOnNarrows
)

const (
	turnGap  = 2
	tightGap = 1
)

var (
	// Each figure is held whole at the widest views says it.
	tookCells     = ansi.StringWidth(views.TookSaidWidest())
	requestsCells = ansi.StringWidth(views.TurnRequestsSaidWidest())
	worthCells    = ansi.StringWidth(widestOf(views.WorthSaidWidest()))
)

var (
	startedCells = ansi.StringWidth(prose.TimeOfDayWidest())
	tokensCells  = ansi.StringWidth(prose.TokensWidest())
)

const (
	toolsLeast, toolsNatural = 12, 30
	readCells                = 7
)

var toolsMost = ansi.StringWidth(views.ToolsSaidWidest())

const moveToLeast = 3

var turnPartFacts = [...]struct {
	heads           []string
	least, natural  int
	right           bool
	narrows, leaves int
}{
	turnNumber:   {heads: []string{"#"}, right: true},
	turnStarted:  {heads: []string{"started", "start"}, least: startedCells, narrows: figuresNarrow},
	turnTook:     {heads: []string{"took"}, least: tookCells},
	turnRequests: {heads: []string{"requests", "req"}, least: requestsCells, right: true, narrows: figuresNarrow},
	turnTools:    {heads: []string{"tools"}, least: toolsLeast, natural: toolsNatural, leaves: toolsLeaves},
	turnRead:     {heads: []string{"read"}, least: readCells, right: true, leaves: readLeaves},
	turnWritten:  {heads: []string{"written"}, least: readCells, right: true, leaves: writtenLeaves},
	turnOut:      {heads: []string{"out"}, least: tokensCells, right: true, leaves: outLeaves},
	turnWorth:    {heads: []string{"worth"}, least: worthCells, right: true},
	turnOn:       {heads: []string{"on"}, narrows: turnOnNarrows},
	turnMove:     {narrows: moveNarrows},
	turnMoveKept: {narrows: turnOnNarrows},
	turnAsking:   {leaves: askingLeaves},
}

type turnFacts struct {
	number     int
	name, move int
	asks       bool
}

const leastNumber = 3

// Only the number's natural comes from the turns shown, and widens only at the
// thousandth turn, so the columns hold still as they scroll.
func turnParts(facts turnFacts) []flex.Part {
	parts := make([]flex.Part, len(turnPartFacts))
	for p, part := range turnPartFacts {
		parts[p] = flex.Part{
			Least: part.least, Natural: max(part.natural, part.least, headCells(part.heads)),
			Narrows: part.narrows, Leaves: part.leaves, Gap: turnGap,
		}
	}
	kept := min(facts.move, ansi.StringWidth(moveArrow)+moveToLeast)
	parts[turnNumber].Least, parts[turnNumber].Natural = facts.number, facts.number
	on := recordedNames(facts.name)
	parts[turnOn].Least, parts[turnOn].Natural = on.Least, on.Natural
	parts[turnMove].Natural, parts[turnMove].Gap = facts.move-kept, 0
	parts[turnMoveKept].Natural, parts[turnMoveKept].Gap = kept, 0
	if facts.asks {
		asking := ansi.StringWidth(views.Activity{Doing: views.Asking}.WaitingSaid())
		parts[turnAsking].Least, parts[turnAsking].Natural = asking, asking
	} else {
		parts[turnAsking].Gap = 0
	}
	parts[turnTools].Grows, parts[turnTools].Most = true, toolsMost
	return parts
}

func headCells(heads []string) int {
	if len(heads) == 0 {
		return 0
	}
	return ansi.StringWidth(heads[0])
}

// The figures stay at their leasts, or laying again would give their room back.
func tightened(parts []flex.Part) []flex.Part {
	parts = slices.Clone(parts)
	for p := range parts {
		if parts[p].Gap == turnGap {
			parts[p].Gap = tightGap
		}
		if turnPartFacts[p].narrows == figuresNarrow {
			parts[p].Natural = parts[p].Least
		}
	}
	return parts
}

type turnColumn struct {
	part     turnPart
	x, width int
}

// The gaps narrow before the name does, so the figures keep their leasts. Columns
// that still don't fit are cut at the frame's edge.
func turnColumnsOf(width int, facts turnFacts) []turnColumn {
	parts := turnParts(facts)
	spans, _ := flex.Lay(width, parts...)
	if spans[turnOn].Size < parts[turnOn].Natural || spans[turnMoveKept].Size < parts[turnMoveKept].Natural {
		spans, _ = flex.Lay(width, tightened(parts)...)
	}
	var columns []turnColumn
	for p, span := range spans {
		part := turnPart(p)
		if part == turnMove || part == turnMoveKept {
			columns[len(columns)-1].width += span.Size
			continue
		}
		if !span.Left && span.Size > 0 {
			columns = append(columns, turnColumn{part: part, x: span.At, width: span.Size})
		}
	}
	for i := range columns {
		columns[i].width = min(columns[i].width, width-columns[i].x)
	}
	return slices.DeleteFunc(columns, func(col turnColumn) bool { return col.width <= 0 })
}

func (col turnColumn) head() line {
	heads := turnPartFacts[col.part].heads
	if len(heads) == 0 {
		return nil
	}
	forms := make([]line, len(heads))
	for i, h := range heads {
		forms[i] = line{{h, dimInk}}
	}
	return firstFit(col.width, forms...)
}

func (col turnColumn) draw(c *canvas, y int, l line) {
	l = l.fit(col.width)
	if turnPartFacts[col.part].right {
		c.right(col.end(), y, l)
		return
	}
	c.line(col.x, y, l)
}

func (col turnColumn) end() int {
	return col.x + col.width
}

func turnFactsOf(page views.SessionPage, m status.Moment) turnFacts {
	facts := turnFacts{number: leastNumber, asks: page.Runs()}
	if len(page.Turns) > 0 {
		facts.number = max(leastNumber, len(strconv.Itoa(page.Turns[0].Turn)))
	}
	facts.name, facts.move = turnOnCells(m)
	return facts
}

// It counts the accounts configured, not those the session ran on, so the columns
// hold still.
func turnOnCells(m status.Moment) (name, move int) {
	cells := labelsCells(m)
	if len(cells) == 0 {
		return 0, 0
	}
	name = cells[0]
	if len(cells) > 1 {
		move = ansi.StringWidth(moveArrow) + cells[1]
	}
	return name, move
}
