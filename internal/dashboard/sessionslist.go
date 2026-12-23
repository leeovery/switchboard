package dashboard

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	listFrom   = 2
	listGap    = 2
	endedApart = 2
)

// listOnLeast is the most on's least takes, where the widest name is wider.
const (
	listDirLeast     = 6
	listProjectLeast = 6
	listNameMost     = 14
	listSessionLeast = listProjectLeast + 1 + status.IDShown
	listSessionWhole = 2*listNameMost + 1
	listOnLeast      = 14
)

type listPart int

const (
	listSession listPart = iota
	listOn
	listModel
	listState
	listStarted
	listRequests
	listWorth
	listRouting
)

// The turns are ordered so routing never shows beside a cut name, nor worth or
// started beside a cut session, and model leaves before on is cut below
// listOnLeast.
const (
	routingLeaves = iota + 1
	onNarrows
	worthLeaves
	startedLeaves
	sessionNarrows
	modelLeaves
)

// A natural of 0 is the least. listParts fills in on's and the session's, and
// raises model's, started's and worth's to the widest said.
var listPartFacts = [...]struct {
	head            string
	least, natural  int
	aligned         alignment
	narrows, leaves int
}{
	listSession:  {"session", listSessionLeast, listSessionWhole, alignLeft, sessionNarrows, 0},
	listOn:       {"on", 0, 0, alignLeft, onNarrows, 0},
	listModel:    {"model", 9, 0, alignLeft, 0, modelLeaves},
	listState:    {"state", 11, 0, alignLeft, 0, 0},
	listStarted:  {"started", 15, 0, alignLeft, 0, startedLeaves},
	listRequests: {"requests", 8, 0, alignRight, 0, 0},
	listWorth:    {"worth", 7, 0, alignRight, 0, worthLeaves},
	listRouting:  {"routing", routingLeast, 0, alignLeft, 0, routingLeaves},
}

type listNaturals struct {
	on, model, started, worth, project, name int
}

// No natural comes from the rows shown, so the columns hold still as the List
// scrolls.
func listParts(n listNaturals) []flex.Part {
	parts := make([]flex.Part, len(listPartFacts))
	for p, facts := range listPartFacts {
		parts[p] = flex.Part{
			Least: facts.least, Natural: cmp.Or(facts.natural, facts.least),
			Narrows: facts.narrows, Leaves: facts.leaves, Gap: listGap,
		}
	}
	parts[listSession].Natural = sessionNatural(sessionWhole(n))
	parts[listOn].Least, parts[listOn].Natural = min(n.on, listOnLeast), n.on
	for p, widest := range map[listPart]int{listModel: n.model, listStarted: n.started, listWorth: n.worth} {
		parts[p].Least = max(parts[p].Least, widest)
		parts[p].Natural = parts[p].Least
	}
	parts[listRouting].Grows = true
	return parts
}

type listColumn struct {
	part     listPart
	x, width int
}

// The first pass picks the columns that show, the second lays out only those,
// so the spare goes to the session, then on, and the session grows to its
// whole project and name before routing takes what's left.
func listColumnsOf(width int, n listNaturals) []listColumn {
	room := width - listFrom
	n.on = max(n.on, ansi.StringWidth(listPartFacts[listOn].head))
	parts := listParts(n)
	decided, _ := flex.Lay(room, parts...)
	routingLeft := decided[listRouting].Left
	var shown []listPart
	var kept []flex.Part
	for p, span := range decided {
		part, ok := parts[p].Decided(span)
		if !ok {
			continue
		}
		if listPart(p) == listSession {
			part.Grows, part.Most = true, max(part.Natural, sessionWhole(n))
			if routingLeft {
				part.Most = 0
			}
		}
		shown, kept = append(shown, listPart(p)), append(kept, part)
	}
	spans, _ := flex.Lay(room, kept...)
	return columnsAt(spans, shown)
}

func sessionWhole(n listNaturals) int {
	if n.project == 0 {
		return n.name
	}
	return n.project + 1 + n.name
}

// sessionNatural stops at listSessionWhole, so a log of short names leaves the
// other columns its cells.
func sessionNatural(whole int) int {
	return min(listSessionWhole, max(whole, listSessionLeast))
}

func columnsAt(spans []flex.Span, kinds []listPart) []listColumn {
	return spannedColumns(spans, kinds, func(p listPart, x, width int) listColumn { return listColumn{part: p, x: x, width: width} })
}

func spannedColumns[P, C any](spans []flex.Span, kinds []P, column func(part P, x, width int) C) []C {
	columns := make([]C, 0, len(kinds))
	for i, p := range kinds {
		if !spans[i].Left {
			columns = append(columns, column(p, listFrom+spans[i].At, spans[i].Size))
		}
	}
	return columns
}

func (c listColumn) head() string {
	return listPartFacts[c.part].head
}

type listed struct {
	sessionsByDay
	f      Frame
	foot   []line
	top    int
	page   int
	marked bool
}

var sessionsOut = []outForm{{noun: "session", gap: " · ", inks: keyedOut}, {gap: " · ", inks: keyedOut}}

// LogMeasured is measured once as the log is built, so a frame measures only
// the sessions running. It holds for the log it measured, by pointer. marked is
// name with Nerd Font's marks.
type LogMeasured struct {
	of                    *views.SessionLog
	model, started, worth int
	project, name, marked int
}

func MeasureLog(log *views.SessionLog, now time.Time, dial views.Dial) LogMeasured {
	words := sessionWords{now: now, gone: dial.Gone()}
	return LogMeasured{
		of: log, model: words.widest(listModel, log.Sessions, sessionStill),
		started: words.widest(listStarted, log.Sessions, sessionStill), worth: words.widest(listWorth, log.Sessions, sessionStill),
		project: widestSaid(log.Sessions, sessionStill, projectCells),
		name:    widestSaid(log.Sessions, sessionStill, nameCells(false)), marked: widestSaid(log.Sessions, sessionStill, nameCells(true)),
	}
}

func (m LogMeasured) naturals(words sessionWords, sessions []views.PeriodSession) listNaturals {
	name := m.name
	if words.glyphs {
		name = m.marked
	}
	return listNaturals{
		on:      widestLabel(words.m),
		model:   max(m.model, words.widest(listModel, sessions, sessionRunning)),
		started: max(m.started, words.widest(listStarted, sessions, sessionRunning)),
		worth:   max(m.worth, words.widest(listWorth, sessions, sessionRunning)),
		project: max(m.project, widestSaid(sessions, sessionRunning, projectCells)),
		name:    max(name, widestSaid(sessions, sessionRunning, nameCells(words.glyphs))),
	}
}

func widestSaid(sessions []views.PeriodSession, of func(views.PeriodSession) bool, cells func(views.PeriodSession) int) int {
	widest := 0
	for _, s := range sessions {
		if of(s) {
			widest = max(widest, cells(s))
		}
	}
	return widest
}

func projectCells(s views.PeriodSession) int {
	return ansi.StringWidth(s.ProjectName)
}

func nameCells(glyphs nerdFont) func(views.PeriodSession) int {
	return func(s views.PeriodSession) int {
		return sessionWords{glyphs: glyphs}.nameSaid(s, math.MaxInt).width()
	}
}

// Of takes what was measured as that of log, which views' Live told afresh of
// the log measured: its ended sessions say the same.
func (m LogMeasured) Of(log *views.SessionLog) LogMeasured {
	m.of = log
	return m
}

func (f Frame) listForm(doc status.Document, now time.Time) sessionsForm {
	if f.SessionsTab.Log == nil {
		return sessionsForm{}
	}
	l := f.listing(doc, now)
	return sessionsForm{draw: l.draw, scrolling: l.scrolling, scrolls: l.scrolls, targets: l.targets}
}

// Where the sessions don't fit, the period line moves a row up for the row
// saying how many are out of view.
func (f Frame) listing(doc status.Document, now time.Time) listed {
	m := f.Moment(doc, now)
	log := f.SessionsTab.Log
	words := sessionWords{m: m, now: now, gone: f.Dial.Gone(), glyphs: nerdFont(f.NerdFont)}
	measured := f.SessionsTab.Measured
	if measured.of != log {
		measured = MeasureLog(log, now, f.Dial)
	}
	naturals := measured.naturals(words, log.Sessions)
	columns := listColumnsOf(f.Width, naturals)
	words.projectCells = projectCellsOf(sessionCells(columns), naturals)
	rows := f.Height - underView - f.top()
	l := listed{
		f: f, top: f.top(), foot: periodLine(*log, f.Dial, f.Width),
		words: words, columns: columns,
		lines: listLines(log.Sessions, log.Unkept, f.Dial, now), width: f.Width, lit: f.SessionsTab.Chosen.Session,
	}
	l.page = rows - len(l.foot)
	if l.marked = len(l.lines) > l.page && l.page > 1; l.marked {
		l.page--
	}
	l.sessionsByDay = l.within(l.page)
	return l
}

func periodLine(log views.SessionLog, dial views.Dial, width int) []line {
	name := line{{dial.Name(), dimInk}}
	if !log.CountsTold() {
		return []line{name.fit(width)}
	}
	parts := []line{{{prose.SessionCount(0), mutedInk}}}
	forms := emptyPeriodForms
	if log.All.Sessions > 0 {
		parts = []line{
			logCounted(log.All.Sessions, "session", secondaryInk), logCounted(log.All.Requests, "request", secondaryInk),
			periodWorth(log.All.Worth),
		}
		forms = periodForms
	}
	var rows []line
	for _, form := range forms {
		if rows = form.rows(name, parts); rowsFit(rows, width) {
			return rows
		}
	}
	for i := range rows {
		rows[i] = rows[i].fit(width)
	}
	return rows
}

type periodForm struct {
	first, second []int
}

var (
	periodForms = []periodForm{
		{first: []int{0, 1, 2}}, {first: []int{0, 1}, second: []int{2}}, {second: []int{0, 1, 2}},
		{first: []int{0}, second: []int{2}}, {second: []int{0, 2}}, {second: []int{2}},
	}
	emptyPeriodForms = []periodForm{{first: []int{0}}, {second: []int{0}}}
)

func (f periodForm) rows(name line, parts []line) []line {
	joined := func(at []int) line {
		var said line
		for i, p := range at {
			if i > 0 {
				said = append(said, span{" · ", mutedInk})
			}
			said = append(said, parts[p]...)
		}
		return said
	}
	first := slices.Clone(name)
	if len(f.first) > 0 {
		first = slices.Concat(first, line{{"  ", dimInk}}, joined(f.first))
	}
	if len(f.second) == 0 {
		return []line{first}
	}
	return []line{first, joined(f.second)}
}

func rowsFit(rows []line, width int) bool {
	for _, r := range rows {
		if r.width() > width {
			return false
		}
	}
	return true
}

func periodWorth(w views.Worth) line {
	said := line{{w.GroupedCents(), strongInk}}
	if w.Amount == nil && len(w.Unpriced) > 0 {
		return said
	}
	return append(said, span{" at API prices", mutedInk})
}

func listLines(sessions []views.PeriodSession, unkept views.UnkeptDays, dial views.Dial, now time.Time) []sessionLine {
	lines := sessionLines(sessions)
	if len(lines) == 0 && unkept.SaysNoSessions() {
		lines = append(lines, sessionLine{said: noSessionsIn(dial)})
	}
	if said := unkept.Said(now); said != "" {
		lines = append(lines, sessionLine{said: line{{said, dimInk}}})
	}
	return lines
}

func noSessionsIn(dial views.Dial) line {
	said := prose.SessionCount(0) + " " + dial.Within()
	if dial.Gone() {
		return line{{said, dimInk}}
	}
	return line{{said, faintInk}}
}

func (l listed) draw(c *canvas, top int) {
	columnHeads(c, top, l.columns)
	paged := l.paged()
	l.drawPage(c, top+1, paged, l.f.Scroll)
	at := l.f.stateRow() - len(l.foot) + 1
	if l.marked {
		at--
		from, to := paged.shown(l.f.Scroll)
		above, below := l.outOfView(paged.top(from, to), to)
		c.line(listFrom, l.f.stateRow(), outOfView(above, below, l.f.Width-listFrom, sessionsOut...))
	}
	for i, said := range l.foot {
		c.line(0, at+i, said)
	}
}

func (f Frame) ListScroll(doc status.Document, now time.Time) int {
	l, r, ok := f.listedChosen(doc, now)
	if !ok {
		return f.Scroll
	}
	return l.paged().revealing(f.Scroll, r)
}

func (f Frame) ListStepScroll(doc status.Document, now time.Time) int {
	l, r, ok := f.listedChosen(doc, now)
	if !ok {
		return f.Scroll
	}
	return l.stepRevealing(l.paged(), f.Scroll, r)
}

func (f Frame) listedChosen(doc status.Document, now time.Time) (listed, int, bool) {
	if f.SessionsTab.Log == nil {
		return listed{}, 0, false
	}
	l := f.listing(doc, now)
	r := l.lineOf(f.SessionsTab.Chosen.Session)
	return l, r, r >= 0
}

func (l listed) paged() rowsPaged {
	return rowsPaged{rows: l.page, content: len(l.lines), heads: l.heads(), kept: l.kept(), inserts: true}
}

func (l listed) scrolling(offset int) Scrolling {
	return l.paged().scrolling(offset)
}

func (l listed) scrolls() (x, y, width, rows int) {
	return 0, l.top + 1, l.f.Width, l.page
}

func (l listed) targets() []Target {
	return l.sessionsByDay.targets(l.top+1, l.paged(), l.f.Scroll)
}

func columnHeads(c *canvas, y int, columns []listColumn) {
	for _, col := range columns {
		col.draw(c, y, line{{col.head(), dimInk}})
	}
}

func (col listColumn) draw(c *canvas, y int, said line) {
	if listPartFacts[col.part].aligned == alignRight {
		c.right(col.x+col.width, y, said)
		return
	}
	c.line(col.x, y, said)
}

func endedRule(c *canvas, y, width int, said line) {
	x := c.line(listFrom, y, said) + endedApart
	c.line(x, y, line{{rule(width - x), borderInk}})
}

func (w sessionWords) sessionRow(c *canvas, y int, columns []listColumn, s views.PeriodSession, width int, lit bool) {
	mark := rowMarkInks[s.Mark]
	if s.Mark == views.MarkAsking || s.Mark == views.MarkAnswering {
		mark = asKnown(s.Activity, mark)
	}
	c.line(0, y, line{{s.Mark.String(), mark}})
	for _, col := range columns {
		col.draw(c, y, w.says(col, s).fit(col.width))
	}
	if lit {
		c.surface(0, y, width, litInk)
	}
}

type sessionWords struct {
	m            status.Moment
	now          time.Time
	gone         bool
	projectCells int
	glyphs       nerdFont
}

func (w sessionWords) says(col listColumn, s views.PeriodSession) line {
	switch col.part {
	case listSession:
		return w.named(s, col.width)
	case listOn:
		return w.onSays(s.ListedSession)
	case listModel:
		return line{{modelNamed(s.Model), mutedInk}}
	case listState:
		return w.stateSays(s)
	case listStarted:
		return w.startedSays(s)
	case listRequests:
		return line{{prose.Grouped(s.Requests), mutedInk}}
	case listWorth:
		return worthSays(s.ListedSession)
	default:
		return rowWordsIn(s.Routing.BriefSaid(), func(id string) string { return named(w.m, id) }, col.width)
	}
}

func (w sessionWords) named(s views.PeriodSession, cells int) line {
	if w.projectCells == 0 {
		return w.nameSaid(s, cells)
	}
	project := padded(prose.Cut(s.ProjectName, w.projectCells), w.projectCells) + " "
	return append(line{{project, mutedInk}}, w.nameSaid(s, cells-w.projectCells-1)...)
}

func (w sessionWords) nameSaid(s views.PeriodSession, cells int) line {
	shown := s.ShownName()
	name := line{{w.glyphs.marked(shown), secondaryInk}}
	if shown.ID == "" {
		return name.fit(cells)
	}
	id := line{{" " + shown.ID, dimInk}}
	if room := cells - id.width(); room > 0 {
		return slices.Concat(name.fit(room), id)
	}
	return slices.Concat(name, id).fit(cells)
}

func sessionCells(columns []listColumn) int {
	if i := slices.IndexFunc(columns, func(c listColumn) bool { return c.part == listSession }); i >= 0 {
		return columns[i].width
	}
	return 0
}

// The widest name keeps listNameMost cells at most, so one long name doesn't
// cut every project.
func projectCellsOf(cells int, n listNaturals) int {
	if n.project == 0 {
		return 0
	}
	return min(n.project, max(listProjectLeast, cells-1-min(n.name, listNameMost)))
}

func sessionIn(id, dir string, idInk ink, cells int) line {
	said := line{{status.ShownID(id), idInk}}
	if dir := status.DirName(dir, cells-status.IDShown-1); dir != "" {
		said = append(said, span{" " + dir, mutedInk})
	}
	return said
}

func (w sessionWords) onSays(s views.ListedSession) line {
	if s.Account == "" {
		return nil
	}
	return line{{named(w.m, s.Account), accountInk}}
}

var listStateInks = map[views.Doing]ink{
	views.Asking: keyInk, views.Answering: keyInk, views.Refused: exhaustedInk, views.Throttled: dimInk,
	views.Idle: mutedInk, views.Ended: mutedInk,
}

func (w sessionWords) stateSays(s views.PeriodSession) line {
	return line{{s.DayState(w.now), asKnown(s.Activity, listStateInks[s.Activity.Doing])}}
}

func (w sessionWords) startedSays(s views.PeriodSession) line {
	switch {
	case s.Started.IsZero():
		return nil
	case !s.WentOn && prose.SameDay(w.now, w.dayOf(s.ListedSession), s.Started):
		return line{{prose.TimeOfDay(w.now, s.Started), mutedInk}}
	case w.gone:
		return line{{prose.PastAt(w.now, s.Started), mutedInk}}
	}
	return line{{prose.Begun(w.now, s.Started), mutedInk}}
}

func (w sessionWords) dayOf(s views.ListedSession) time.Time {
	if s.Activity.Doing == views.Ended {
		return s.Ended.In(w.now.Location())
	}
	return w.now
}

func worthSays(s views.ListedSession) line {
	if s.Requests == 0 {
		return line{{"—", faintInk}}
	}
	return line{{s.Cents(), mutedInk}}
}
