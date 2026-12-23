package dashboard

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	turnedNameAt   = 1
	turnedApart    = 2
	turnedBar      = 20
	turnedBarFloor = 10
)

const (
	turnedIndent = iota
	turnedNames
	turnedBars
	turnedGrown
	turnedFigures
	turnedHundred
)

// The names give way first, then the figures' column, then the bars: never a
// share cut.
const (
	figuresNarrowed = iota + 1
	barsNarrowed
)

type turnedLayout struct {
	names, at, bar, figures int
}

// The figures' column reads no page, so nothing moves as it's read, or as the
// period changes.
func (cp compared) turnedLaid(columns []compareColumn) turnedLayout {
	names := 0
	for _, col := range columns {
		names = max(names, wholeName(turnedNamed(col)))
	}
	figures := largestCells(cp.f.VersionNameCells, 0.55)
	s, _ := flex.Lay(cp.f.edge(), []flex.Part{
		turnedIndent:  {Least: turnedNameAt, Natural: turnedNameAt},
		turnedNames:   {Least: compareNameLeast, Natural: names, Most: compareNameMost},
		turnedBars:    {Least: turnedBarFloor, Natural: turnedBar, Narrows: barsNarrowed, Gap: turnedApart},
		turnedGrown:   {Grows: true, Most: barMost - turnedBar},
		turnedFigures: {Least: 1 + largestCells(1, 1), Natural: 1 + figures, Narrows: figuresNarrowed, Gap: 1},
		turnedHundred: {Natural: largestCells(cp.f.VersionNameCells, 1) - figures},
	}...)
	return turnedLayout{names: s[turnedNames].Size, at: s[turnedBars].At, bar: s[turnedBars].Size + s[turnedGrown].Size, figures: s[turnedFigures].At}
}

func largestCells(name int, share float64) int {
	v := ledger.Version{Name: strings.Repeat("x", name)}
	return partsWidth(versionsNamed([]versionUsed{{version: v, share: &share}}, 0))
}

func largestIn(used versionUsed, cells int) line {
	name := prose.Clean(used.version.Name)
	named := versionNamed(used, name)
	if over := partsWidth(named) - cells; over > 0 {
		named = versionNamed(used, prose.Cut(name, max(ansi.StringWidth(name)-over, 1)))
	}
	return fitParts(cells, named...)
}

const (
	stackBarLeast  = 18
	stackHalf      = 26
	stackLabels    = 10
	stackAt        = 10
	stackPeakCells = 5
)

const (
	detailUsageNames = iota
	detailUsageBar
	detailUsageAfter
	detailUsageWords
)

type detailUsage struct {
	names, at, bar int
}

// The bars grow with no barMost, so the percentage and words sit at the row's
// end, the owner's call.
type detailUsageRow struct {
	bar, least, names, words int
}

func (r detailUsageRow) laid(room int) (detailUsage, bool) {
	s, ok := flex.Lay(room, r.parts()...)
	return detailUsage{names: s[detailUsageNames].Size, at: s[detailUsageBar].At, bar: s[detailUsageBar].Size}, ok
}

func (r detailUsageRow) leastCells() int {
	s, _ := flex.Lay(0, r.parts()...)
	return s[detailUsageWords].At + s[detailUsageWords].Size
}

func (r detailUsageRow) parts() []flex.Part {
	return []flex.Part{
		detailUsageNames: {Least: max(r.least, compareNameLeast), Natural: r.names, Most: compareNameMost},
		detailUsageBar:   {Least: r.bar, Natural: r.bar, Grows: true, Gap: 1},
		detailUsageAfter: {Least: afterBar, Natural: afterBar},
		detailUsageWords: {Least: r.words, Natural: r.words},
	}
}

const partsApart = 2

func (f Frame) detailStackedBody(doc status.Document, now time.Time) accountsForm {
	s := f.stackedOf(doc, now)
	return f.stackForm(s.whole, s.filled)
}

type stack struct {
	c        *canvas
	targets  []Target
	sessions detailSessions
}

func (f Frame) stackForm(drawn func() stack, filled func() map[Ref]float64) accountsForm {
	drawn = sync.OnceValue(drawn)
	return accountsForm{
		draw:      func(c *canvas, top int) { f.drawStack(c, drawn(), top) },
		scrolling: func(offset int) Scrolling { return pagedWhole(drawn().c, f.viewRows()).scrolling(offset) },
		targets:   func() []Target { return f.stackTargets(drawn()) },
		filled:    filled,
		sessions:  func() detailSessions { return f.stackSessions(drawn()) },
	}
}

func (f Frame) stackSessions(s stack) detailSessions {
	laid := s.sessions
	laid.paged = pagedWhole(s.c, f.tabViewRows())
	return laid
}

func (f Frame) drawStack(c *canvas, s stack, top int) {
	paged := pagedWhole(s.c, f.viewRows())
	from, to := paged.shown(f.Scroll)
	c.paste(s.c, from, top, to-from)
	c.line(0, f.Height-underView, outOfView(from, paged.content-to, f.edge(), compareOut))
}

func (f Frame) stackTargets(s stack) []Target {
	from, to := pagedWhole(s.c, f.viewRows()).shown(f.Scroll)
	var shown []Target
	for _, t := range s.targets {
		if y := t.Y - from; y >= 0 && y < to-from {
			t.Y = f.top() + y
			shown = append(shown, t)
		}
	}
	return shown
}

func (f Frame) turned(doc status.Document, now time.Time) compared {
	m := f.Moment(doc, now)
	return compared{
		f: f, m: m, accounts: m.Configured(f.Accounts.Accounts), now: now, page: f.Accounts.Page, shown: len(f.Accounts.Accounts),
		week: f.WeekWindow, gone: f.Dial.Gone(),
	}
}

func (cp compared) turnedWhole() stack {
	c := growing(cp.f.Width)
	columns := cp.columns()
	l := cp.turnedLaid(columns)
	byModel := 0
	if !cp.gone {
		byModel = cp.turnedWeek(c, 0, l, columns) + partsApart
	}
	if cp.page != nil {
		y := cp.turnedByModel(c, byModel, l, columns)
		y = cp.turnedWeeks(c, y+partsApart, l, columns)
		y = cp.turnedWorth(c, y+partsApart, l, columns)
		for _, g := range cp.turnedGroups() {
			y = cp.turnedGroup(c, y+partsApart, l, g, columns)
		}
		if foot := cp.noLongerHere(); foot != nil {
			cp.drawNoLongerHere(c, y+partsApart, foot)
		}
	}
	return stack{c: c}
}

func turnedNamed(col compareColumn) accountName {
	if col.all {
		return accountName{label: "all"}
	}
	return accountName{label: name(col.account), primary: col.account.Primary}
}

func turnedName(col compareColumn, cells int) line {
	if col.all {
		return line{{"all", strongInk}}
	}
	named := turnedNamed(col)
	return named.inColumn(cells-named.marks().width(), markedCells(cells+turnedApart, 0))
}

func (cp compared) turnedWeek(c *canvas, y int, l turnedLayout, columns []compareColumn) int {
	c.line(0, y, weekLabel(cp.f.Period))
	c.heading(y, y+partsApart)
	for _, col := range columns {
		y += partsApart
		c.line(turnedNameAt, y, turnedName(col, l.names))
		g := cp.weekGauge(col)
		g.bar.draw(c, cp.f.Look, l.at, y, l.bar)
		c.barred(l.at, y, l.bar, g.of)
		c.right(l.figures+percentCells, y, g.percentage())
		if col.noted {
			y++
			cells := cp.f.edge() - l.at
			c.line(l.at, y, fitParts(cells, tokenShortForms(col.note).fitting(cells)...))
		}
	}
	return y
}

func (cp compared) turnedByModel(c *canvas, y int, l turnedLayout, columns []compareColumn) int {
	c.line(0, y, compareByModelHead(true))
	c.heading(y, y+partsApart)
	versions := cp.page.Versions
	hues := versionHues(versions)
	for _, col := range columns {
		y += partsApart
		c.line(turnedNameAt, y, turnedName(col, l.names))
		stackedBar(c, cp.f.Look, l.at, y, splitCells(shareAmounts(col.row, versions), l.bar), hues)
		if most, ok := largestVersion(versionsUsed(col.row, versions)); ok {
			c.line(l.figures+1, y, largestIn(most, cp.f.edge()-l.figures-1))
		}
	}
	return y
}

func largestVersion(used []versionUsed) (versionUsed, bool) {
	var most versionUsed
	for _, u := range used {
		if shareSize(u.share) > shareSize(most.share) {
			most = u
		}
	}
	return most, most.share != nil
}

type turnedGroup struct {
	name    string
	columns []turnedColumn
}

// bound is the most a figure the config gives can say, so it's never cut. It's nil
// for one the data gives.
type turnedColumn struct {
	head  string
	said  func(col compareColumn) partForms
	bound [][]part
}

func (cp compared) turnedGroups() []turnedGroup {
	page, names := *cp.page, cp.f.windowNamer(cp.m)
	return []turnedGroup{
		{name: "ACTIVITY", columns: []turnedColumn{
			{head: "reqs", said: cp.recorded(figureForm(compareColumn.requests))},
			{head: "sessions", said: cp.recorded(figureForm(compareColumn.sessions))},
			{head: "moved", said: cp.recorded(compareColumn.moved)},
		}},
		{name: "LIMITS", columns: []turnedColumn{
			{head: "hit", said: cp.recorded(func(col compareColumn) partForms { return limitsShortForms(col.row.Totals, names, col.ink()) })},
			{head: "at cap", said: cp.recorded(figureForm(compareColumn.atCap))},
			{head: "left", said: shortestOf(func(col compareColumn) partForms { return leftForms(col.row, col.ink()) })},
		}},
		{name: "VALUE", columns: []turnedColumn{
			{head: "plan", said: shortestOf(func(col compareColumn) partForms { return planForms(col.row, col.ink()) }), bound: cp.f.plansBound()},
			{head: "worth", said: cp.recorded(figureForm(compareColumn.worth))},
			{head: "against it", said: cp.recorded(shortestOf(func(col compareColumn) partForms { return againstForms(page, col.row) }))},
		}},
	}
}

func (f Frame) plansBound() [][]part {
	said := make([][]part, len(f.PlansAtMost))
	for i, cost := range f.PlansAtMost {
		said[i] = planForms(views.AccountsRow{Plan: cost}, secondaryInk).shortest()
	}
	return said
}

func (g turnedGroup) spans(room int) []flex.Span {
	parts := make([]flex.Part, len(g.columns))
	for i := range parts {
		parts[i] = flex.Part{Grows: true}
	}
	for {
		spans, _ := flex.Lay(room, parts...)
		held := false
		for i, s := range spans {
			if least := g.least(i); parts[i].Grows && s.Size < least {
				parts[i], held = flex.Part{Least: least, Natural: least}, true
			}
		}
		if !held {
			return spans
		}
	}
}

// The data, as worth, never sets it: the arrangement would move as the data does.
func (g turnedGroup) least(i int) int {
	column := g.columns[i]
	cells := ansi.StringWidth(column.head)
	for _, said := range column.bound {
		cells = max(cells, partsWidth(said))
	}
	return cells + g.apart(i)
}

func (g turnedGroup) apart(i int) int {
	if i+1 < len(g.columns) {
		return 1
	}
	return 0
}

func shortestOf(said func(col compareColumn) partForms) func(col compareColumn) partForms {
	return func(col compareColumn) partForms { return partForms{said(col).shortest()} }
}

func (cp compared) turnedGroup(c *canvas, y int, l turnedLayout, g turnedGroup, columns []compareColumn) int {
	spans := g.spans(cp.f.edge() - l.at)
	c.line(0, y, line{{g.name, headingInk}})
	c.heading(y, y+1)
	for i, head := range g.columns {
		c.line(l.at+spans[i].At, y, line{{head.head, dimInk}})
	}
	for _, col := range columns {
		y++
		c.line(turnedNameAt, y, turnedName(col, l.names))
		for i, figure := range g.columns {
			at := l.at + spans[i].At
			cells := min(spans[i].Size-g.apart(i), cp.f.edge()-at)
			c.line(at, y, fitParts(cells, periodNumbered(figure.said(col).fitting(cells), col.id, figure.head)...))
		}
	}
	return y
}

type stacked struct {
	detailDrawn
}

var stackLayout = detailLayout{into: stackAt, gap: 1}

func (f Frame) stackLaid() detailLayout {
	l, room := stackLayout, f.stackStretch().Size
	l.dw = daysFitting(room, f.Period.Length().WeeksLeast(), l.gap)
	l.weeks = weeksFitting(room, 7*l.dw, l.gap)
	return l
}

func (f Frame) stackStretch() flex.Span {
	spans, _ := flex.Lay(f.edge(), flex.Part{Least: stackAt, Natural: stackAt}, flex.Part{Grows: true})
	return spans[1]
}

func (f Frame) stackedOf(doc status.Document, now time.Time) stacked {
	return stacked{f.detailDrawn(doc, now, f.stackLaid())}
}

func (s stacked) whole() stack {
	c := growing(s.f.Width)
	y := s.top(c)
	if s.page != nil {
		y = s.thisWeek(c, y+partsApart)
		y = s.byModel(c, y+partsApart)
		y = s.stackedWeeks(c, y+partsApart)
		y = s.stackedWorth(c, y+partsApart)
	}
	var targets []Target
	var sessions detailSessions
	if len(s.running) > 0 {
		sessions = s.sessionsAt(y + partsApart)
		y, targets = s.sessions(c, y+partsApart)
	}
	y += partsApart
	c.line(0, y, line{{"LATELY", headingInk}})
	c.heading(y, y+1)
	s.lately(c, y+1, 0, s.f.edge())
	return stack{c: c, targets: targets, sessions: sessions}
}

func (s stacked) top(c *canvas) int {
	s.picker(c, 0)
	if s.gone {
		return 0
	}
	s.stands(c, 0, 1, true)
	return s.usage(c, s.note(c, 1)+partsApart)
}

func (s stacked) stackedWeeks(c *canvas, y int) int {
	if s.id == "" {
		c.line(0, y, line{{"WEEKS", headingInk}})
		c.heading(y, y+1)
		s.tableAt(c, s.tableFrom(0, s.f.edge()), y+1, nil)
		return y + tableRows(len(s.page.Rows))
	}
	s.byDay(c, y, s.daysWeeks())
	return s.weeks(c, y+1+partsApart)
}

// The heading is paged with the chart down to its axis: a page showing chart rows
// alone reads as blank, as the bars are drawn as ground.
func (s stacked) stackedWorth(c *canvas, y int) int {
	c.line(0, y, line{{"WORTH", headingInk}})
	c.heading(y, y+1+detailWorthChart)
	worthAcross(c, s.f.Look, 0, y+1, s.f.edge(), s.row.WorthBy)
	return y + detailWorthRows
}

func (s stacked) note(c *canvas, y int) int {
	for _, l := range s.noteLines(s.f.edge() - stateWordsAt) {
		y++
		c.line(stateWordsAt, y, l)
	}
	return y
}

func (s stacked) picker(c *canvas, y int) {
	if s.f.Accounts.Alone() {
		c.line(0, y, s.named(s.f.edge()))
		return
	}
	shown := slices.Concat(line{{"◂", keyInk}, spaces(1)}, s.named(s.f.edge()-4), line{spaces(1), {"▸", keyInk}})
	c.line(0, y, shown)
	if hint := (line{{"↑↓", keyInk}, {" an account, or all", dimInk}}); shown.width()+1+hint.width() <= s.f.Width {
		c.right(s.f.Width, y, hint)
	}
}

func (s stacked) named(cells int) line {
	if s.id == "" {
		return allAccountsNamed.fit(cells)
	}
	return listName(s.account).said(cells)
}

func (s stacked) usage(c *canvas, y int) int {
	c.line(0, y, line{{"USAGE", headingInk}})
	c.heading(y, y+1)
	b := usageBlock{width: s.f.Width, look: s.f.Look}
	l, _ := detailUsageRow{bar: stackBarLeast, names: s.windowNames(), words: b.widestWords()}.laid(s.f.edge())
	last := y
	for i, w := range s.windows() {
		last = y + 1 + i*windowsApart
		c.line(0, last, line{{prose.Cut(status.Short(w.name), l.names), dimInk}})
		b.gauge(c, s.gauge(w.key).besideLabel(), l.at, last, l.bar, s.f.edge())
	}
	return last
}

func (s stacked) thisWeek(c *canvas, y int) int {
	c.line(0, y, line{{s.f.Dial.Title(), headingInk}})
	c.heading(y, y+1)
	halves := s.thisWeekItems()
	for h, items := range halves {
		x, end := h*stackHalf, s.f.edge()
		if h+1 < len(halves) {
			end = (h+1)*stackHalf - 1
		}
		for i, item := range items {
			c.line(x, y+1+i, line{{padded(item.label, stackLabels), dimInk}})
			c.line(x+stackLabels, y+1+i, fitParts(end-x-stackLabels, periodNumbered(item.parts, s.id, item.label)...))
		}
	}
	return y + len(halves[0])
}

type thisWeekItem struct {
	label string
	parts []part
}

func (s stacked) thisWeekItems() [][]thisWeekItem {
	totals, page := s.row.Totals, *s.page
	return [][]thisWeekItem{
		{
			{"requests", periodParts(page, []part{figureIn(prose.Grouped(totals.Requests), secondaryInk)}, secondaryInk)},
			{"limits", periodParts(page, limitsParts(totals, s.f.windowNamer(s.m), secondaryInk), secondaryInk)},
			{"plan", planNamed(s.row, secondaryInk)},
		},
		{
			{"worth", periodParts(page, worthParts(s.row, secondaryInk), secondaryInk)},
			{"extra use", extraShort(s.extra(), secondaryInk)},
			{"against", periodParts(page, againstCompact(s.row), secondaryInk)},
		},
	}
}

func (s stacked) byModel(c *canvas, y int) int {
	c.line(0, y, line{{"BY MODEL", headingInk}})
	versions := s.page.Versions
	stretch := s.stretch()
	stackedBar(c, s.f.Look, stretch.At, y, splitCells(shareAmounts(s.row, versions), stretch.Size), versionHues(versions))
	for _, l := range versionsOver(versionsUsed(s.row, versions), s.f.edge()) {
		y++
		c.line(0, y, l)
	}
	return y
}

func versionsOver(used []versionUsed, width int) []line {
	first := 0
	for first < len(used) && partsWidth(versionsNamed(used[:first+1], 0)) <= width {
		first++
	}
	rows := []line{fitParts(width, versionsNamed(used[:first], 0)...), versionShares(used[first:], width)}
	return slices.DeleteFunc(rows, func(l line) bool { return len(l) == 0 })
}

func (s stacked) stretch() flex.Span {
	return s.f.stackStretch()
}

func (s stacked) daysWeeks() []flex.Span {
	return s.l.weeksIn(s.stretch().Size, s.weeksShown())
}

// openHang is the … of a week still running, which hangs past its peak's cells so
// the % lines up.
var openHang = ansi.StringWidth(views.Peak(0, true)) - ansi.StringWidth(views.Peak(0, false))

func (s stacked) weeks(c *canvas, y int) int {
	c.line(0, y, line{{"WEEKS", headingInk}})
	spans := s.daysWeeks()
	for i, p := range lastPeaks(s.row.Peaks, len(spans)) {
		end := s.l.cx() + spans[i].At + stackPeakCells
		if p.Open && p.Share != nil {
			end += openHang
		}
		c.rightFit(end, s.f.edge(), y, peakPart(p, strongInk, Number{}))
	}
	cells := s.f.edge()
	c.line(0, y+1, fitParts(cells, s.factsSaid().fitting(cells)...))
	return y + 1
}

func (s stacked) sessions(c *canvas, y int) (int, []Target) {
	s.detailDrawn.sessions(c, y)
	first, shown := sessionsScrolled(len(s.running), s.selected())
	targets := make([]Target, shown)
	for i, r := range s.running[first : first+shown] {
		targets[i] = Target{Y: y + 1 + i, Width: sessionLit, On: OnSession, Session: r.Session}
	}
	return y + enterUnder, targets
}
