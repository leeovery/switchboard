package dashboard

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	// The grid shows as many weeks as fit, two cells a week.
	yearGridX            = 14
	yearNarrowGridX      = 4
	yearLabelCells       = 13
	yearNarrowLabelCells = 10
	// The numbers beside the grid sit past the most weeks a span holds, so a shorter
	// span ends further short of them.
	yearNumbersGap     = 6
	yearFiguresDown    = 3
	yearColumnsApart   = 4
	yearKeyRow         = 9
	yearNumbersRow     = 11
	byMonthNameX       = 2
	byMonthBarX        = 60
	byMonthNarrowNameX = 1
	byMonthNarrowBarX  = 32
	byMonthNoteGap     = 2
)

type yearForm struct {
	narrow      bool
	gridX       int
	dayName     func(time.Weekday) string
	key         keyForm
	labelCells  int
	nameX, barX int
}

var (
	yearWide = yearForm{
		gridX: yearGridX, dayName: prose.Weekday, key: keyWide, labelCells: yearLabelCells,
		nameX: byMonthNameX, barX: byMonthBarX,
	}
	yearNarrow = yearForm{
		narrow: true, gridX: yearNarrowGridX, dayName: prose.WeekdayInitial, key: keyNarrow, labelCells: yearNarrowLabelCells,
		nameX: byMonthNarrowNameX, barX: byMonthNarrowBarX,
	}
)

func (f yearForm) label(figure yearFigure) string {
	if f.narrow {
		return figure.short
	}
	return figure.label
}

type yearLaid struct {
	weeks                int
	numbersX, numbersRow int
	columns              []figureColumn
	beside               bool
	byMonth              byMonthPlaced
	bar                  int
}

type figureColumn struct {
	figures       []yearFigure
	x, row, cells int
}

type yearDrawn struct {
	Frame
	page  views.YearPage
	ask   views.YearAsk
	alone string
	form  yearForm
	laid  yearLaid
}

func (f Frame) yearFor(y yearDrawn) yearDrawn {
	y.Frame, y.form = f, yearWide
	if !y.wideFits() {
		y.form = yearNarrow
	}
	return y.laidOut()
}

func (y yearDrawn) laidOut() yearDrawn {
	y.laid = y.layOut()
	return y
}

// The form never hangs on the data: the key is reckoned with every cut at
// reckonedCut, and its unit without the use shown. A wider key is cut.
func (y yearDrawn) wideFits() bool {
	key := partsWidth(y.keyParts(keyWide, []int{reckonedCut, reckonedCut, reckonedCut}, "requests a day"))
	_, fits := flex.Lay(y.Width, flex.Part{Least: yearGridX, Natural: yearGridX}, flex.Part{Least: key, Natural: key})
	return fits
}

func barParts(f yearForm) []flex.Part {
	return []flex.Part{
		{Least: f.barX, Natural: f.barX},
		{Least: 1, Natural: 1, Grows: true},
	}
}

func (y yearDrawn) barRoom() int {
	return y.Width - byMonthNameX
}

func noteParts(f yearForm, bar, note int) []flex.Part {
	return []flex.Part{
		{Least: f.barX, Natural: f.barX},
		{Least: bar, Natural: bar},
		{Least: note, Natural: note, Gap: byMonthNoteGap, Leaves: 1},
	}
}

func (y yearDrawn) layOut() yearLaid {
	l := yearLaid{weeks: y.weeksShown(), bar: y.barCells(), byMonth: y.monthsFrom(0)}
	if beside, ok := y.besideAt(); ok {
		l.numbersX, l.beside = beside.At, true
		l.columns = []figureColumn{{figures: y.figures(), x: beside.At, row: 1, cells: beside.Size}}
	} else {
		l.numbersRow, l.columns = yearNumbersRow, y.figureColumns(l.weeks)
	}
	return l
}

func (y yearDrawn) weeksShown() int {
	for w := len(y.page.Weeks); w > 0; w-- {
		if y.gridReach(w) <= y.edge() {
			return w
		}
	}
	return 0
}

func (y yearDrawn) gridReach(weeks int) int {
	x, first := y.form.gridX, len(y.page.Weeks)-weeks
	end := x + 2*(weeks-1) + 1
	for _, l := range y.page.Months {
		if l.Week >= first {
			end = max(end, x+2*(l.Week-first)+ansi.StringWidth(monthName(l.Month, false)))
		}
	}
	return end
}

func (y yearDrawn) besideAt() (flex.Span, bool) {
	if y.form.narrow {
		return flex.Span{}, false
	}
	numbers := y.reckonedNumbers()
	s, fits := flex.Lay(y.Width,
		flex.Part{Least: yearGridX, Natural: yearGridX},
		flex.Part{Least: 2 * views.MostYearWeeks, Natural: 2 * views.MostYearWeeks},
		flex.Part{Least: numbers, Natural: numbers, Gap: yearNumbersGap, Grows: true},
	)
	return s[2], fits
}

const reckonedLimit = 9_999

// Reckoned at the widest any figure's format draws, whatever is shown, so the
// numbers hold still as the data, v and < > change.
func (y yearDrawn) reckonedNumbers() int {
	widest := y.limitsFigure(map[string]int{"5h": reckonedLimit, "7d": reckonedLimit}).value.width()
	for _, version := range []bool{false, true} {
		for _, figure := range y.figuresOf(version) {
			widest = max(widest, figure.widest)
		}
	}
	return yearLabelCells + widest
}

// Short of room, figures take shorter forms before any whole figure leaves. Those
// of columns that leave go under the rest, so none goes unsaid.
func (y yearDrawn) figureColumns(weeks int) []figureColumn {
	figures := slices.Collect(slices.Chunk(y.figures(), yearFiguresDown))
	columns, kept, _ := y.laidColumns(figures, true)
	if kept < len(figures) {
		columns = y.underColumns(figures, kept)
	}
	return y.spread(columns, y.form.gridX+2*(weeks-1)+1)
}

func (y yearDrawn) underColumns(figures [][]yearFigure, kept int) []figureColumn {
	for ; kept > 1; kept-- {
		if columns, _, fits := y.laidColumns(rowsUnder(figures, kept), false); fits {
			return columns
		}
	}
	columns, _, _ := y.laidColumns(rowsUnder(figures, 1), false)
	return columns
}

// Spread by the last column's figures at their widest, so the columns hold still
// as they change.
func (y yearDrawn) spread(columns []figureColumn, end int) []figureColumn {
	gaps := len(columns) - 1
	if gaps < 1 {
		return columns
	}
	last := columns[gaps]
	spare := end - last.x - min(y.columnPart(last.figures).Natural, last.cells)
	if spare <= 0 {
		return columns
	}
	moved := 0
	for i := 1; i <= gaps; i++ {
		moved += spare / gaps
		if i <= spare%gaps {
			moved++
		}
		columns[i].x += moved
	}
	columns[gaps].cells -= spare
	return columns
}

func (y yearDrawn) laidColumns(figures [][]yearFigure, leaving bool) ([]figureColumn, int, bool) {
	n := len(figures)
	parts := make([]flex.Part, n, n+1)
	for i, column := range figures {
		parts[i] = y.columnPart(column)
		switch i {
		case 0:
			parts[i].Narrows = n
		case 1:
			parts[i].Narrows, parts[i].Leaves = 1, n+1
		default:
			parts[i].Leaves = n + 1 - i
		}
		if !leaving {
			parts[i].Leaves = 0
		}
		if i > 0 {
			parts[i].Gap = yearColumnsApart
		}
	}
	s, fits := flex.Lay(y.Width, append(parts, flex.Part{Grows: true})...)
	end := s[n].At + s[n].Size
	var columns []figureColumn
	for i, column := range figures {
		if !s[i].Left {
			columns = append(columns, figureColumn{figures: column, x: s[i].At, row: yearNumbersRow + 1, cells: min(s[i].Size, y.Width-s[i].At)})
		}
	}
	last := &columns[len(columns)-1]
	// If even the first column's least doesn't fit, flex lays the row past the frame.
	last.cells = min(end, y.Width) - last.x
	return columns, len(columns), fits
}

func rowsUnder(figures [][]yearFigure, kept int) [][]yearFigure {
	columns := make([][]yearFigure, kept)
	for i := range columns {
		columns[i] = slices.Clone(figures[i])
	}
	for i, figure := range slices.Concat(figures[kept:]...) {
		columns[i%kept] = append(columns[i%kept], figure)
	}
	return columns
}

// A figure of bounded length counts at its widest, so where a column narrows or
// leaves never hangs on what it says.
func (y yearDrawn) columnPart(figures []yearFigure) flex.Part {
	var p flex.Part
	for _, figure := range figures {
		label := max(y.form.labelCells, ansi.StringWidth(y.form.label(figure)))
		shortest := figure.value
		if n := len(figure.shorter); n > 0 {
			shortest = figure.shorter[n-1]
		}
		p.Least = max(p.Least, label+max(shortest.width(), figure.widest))
		p.Natural = max(p.Natural, label+max(figure.value.width(), figure.widest))
	}
	return p
}

// The bars are shortened until a part month's note fits, so it never reads as a
// whole month and each bar keeps its share. Not below half: past that the note
// leaves.
func (y yearDrawn) barCells() int {
	room := y.barRoom()
	s, _ := flex.Lay(room, barParts(y.form)...)
	most := max(min(s[1].Size, room-y.form.barX), 0)
	least := (most + 1) / 2
	largest := largestWorth(y.page.ByMonth)
	for _, m := range y.page.ByMonth {
		lowered := most
		for lowered > least && !y.noteFits(m, largest, lowered) {
			lowered--
		}
		if y.noteFits(m, largest, lowered) {
			most = lowered
		}
	}
	return most
}

func (y yearDrawn) noteAt(m views.MonthRow, largest ledger.Picodollars, most int) (int, bool) {
	note := monthNote(m)
	if note == nil {
		return 0, false
	}
	s, _ := flex.Lay(y.Width, noteParts(y.form, barUnits(amountOf(m.Worth), largest, most), partsWidth(note))...)
	return s[2].At, !s[2].Left
}

func (y yearDrawn) noteFits(m views.MonthRow, largest ledger.Picodollars, most int) bool {
	_, fits := y.noteAt(m, largest, most)
	return fits || monthNote(m) == nil
}

func (y yearDrawn) days(c *canvas, top int) {
	f, weeks := y.form, y.page.Weeks
	first := len(weeks) - y.laid.weeks
	y.grid(c, f.gridX, top, weeks[first:], first, f.dayName)
	y.key(c, top+yearKeyRow, f.key)
	y.numbers(c, top)
}

func (y yearDrawn) daysRows() int {
	if y.laid.beside {
		return yearKeyRow + 1
	}
	rows := 0
	for _, column := range y.laid.columns {
		rows = max(rows, column.row+len(column.figures))
	}
	return rows
}

func (y yearDrawn) numbers(c *canvas, top int) {
	y.heading(c, y.laid.numbersX, top+y.laid.numbersRow)
	for _, column := range y.laid.columns {
		for i, figure := range column.figures {
			c.line(column.x, top+column.row+i, figure.drawn(y.form.label(figure), y.form.labelCells, column.cells))
		}
	}
}

func (y yearDrawn) height() int {
	if dots := len(y.familyDots()); dots > 0 {
		return y.dotsRow() + dots
	}
	return y.laid.byMonth.last() + 1
}

func (y yearDrawn) dotsRow() int {
	return y.laid.byMonth.last() + 2
}

func (y yearDrawn) ofVersion() bool {
	return y.page.Version.Name != ""
}

func (y yearDrawn) grid(c *canvas, x, top int, weeks []views.GridWeek, first int, name func(time.Weekday) string) {
	for _, l := range y.page.Months {
		if l.Week < first {
			continue
		}
		k := faintInk
		if l.Current {
			k = secondaryInk
		}
		at := x + 2*(l.Week-first)
		c.line(at, top, line{{monthName(l.Month, false), k}}.fit(y.Width-at))
	}
	if len(weeks) == 0 {
		return
	}
	if start, ok := dayfile.Civil(weeks[0].First); ok {
		for _, i := range []int{0, 2, 4} {
			c.line(0, top+1+i, line{{name(start.AddDate(0, 0, i).Weekday()), dimInk}}.fit(y.Width))
		}
	}
	for w, week := range weeks {
		for i, day := range week.Days {
			if !day.LeftOut {
				c.line(x+2*w, top+1+i, line{y.square(day.Level)})
			}
		}
	}
}

func (y yearDrawn) square(level int) span {
	k := dayInk(level)
	if y.ofVersion() {
		k = stepInk(versionHue(y.page.Version), level)
	}
	return y.daySquare(k, level)
}

func (f Frame) daySquare(k ink, level int) span {
	if !f.Look.blends() {
		return span{shadeGlyph(level), k}
	}
	return span{"■", k}
}

type keyForm struct {
	x                 int
	gap               string
	number            func(int) string
	none, under, over string
}

var (
	keyWide   = keyForm{x: yearGridX, gap: "   ", number: prose.Grouped, none: "none", under: "under ", over: "over "}
	keyNarrow = keyForm{gap: " ", number: prose.Thousands, none: "0", under: "<", over: ">"}
)

func (y yearDrawn) key(c *canvas, row int, form keyForm) {
	c.line(form.x, row, fitParts(y.Width-form.x, y.keyParts(form, y.page.KeyCuts, y.unit("requests a day"))...))
}

const reckonedCut = 9_950

func (y yearDrawn) keyParts(form keyForm, cuts []int, unit string) []part {
	var parts []part
	for level, bound := range form.bounds(cuts) {
		if level > 0 {
			parts = append(parts, wordsIn(form.gap, dimInk))
		}
		parts = append(parts, wordsPart(line{y.square(level), {" ", dimInk}}), figureIn(bound, dimInk))
	}
	return append(parts, wordsIn("  "+unit, faintInk))
}

func (form keyForm) bounds(cuts []int) []string {
	words := make([]string, len(cuts))
	for i, cut := range cuts {
		words[i] = form.number(cut)
	}
	return form.boundsOf(words)
}

func (form keyForm) boundsOf(cuts []string) []string {
	bounds := []string{form.none}
	if len(cuts) == 0 {
		return bounds
	}
	bounds = append(bounds, form.under+cuts[0])
	for i := 1; i < len(cuts); i++ {
		bounds = append(bounds, cuts[i-1]+"–"+cuts[i])
	}
	return append(bounds, form.over+cuts[len(cuts)-1])
}

func (y yearDrawn) shown() string {
	return y.alone
}

func (y yearDrawn) unit(what string) string {
	return strings.TrimSpace(y.shown() + " " + what)
}

func (y yearDrawn) heading(c *canvas, x, row int) {
	const period = "12 MONTHS"
	name, apart, least := "LAST", " ", ansi.StringWidth("LAST")
	if y.shown() != "" {
		name, apart, least = strings.ToUpper(y.shown()), " · ", 1
	}
	width, lead, tail := y.Width-x, line{{name, headingInk}}, line{{apart, headingInk}, {period, headingInk}}
	s, _ := flex.Lay(width, flex.Part{Least: least, Natural: lead.width(), Leaves: 1}, flex.Part{Least: tail.width(), Natural: tail.width()})
	if !s[0].Left {
		c.line(x, row, append(lead.fit(s[0].Size), tail...))
		return
	}
	c.line(x, row, fitParts(width, figureIn(period, headingInk)))
}

type yearFigure struct {
	label, short string
	value        line
	shorter      []line
	changes      bool
	number       Number
	// widest is the most cells its format draws, 0 for a count or a sum of dollars,
	// which the ledger doesn't bound.
	widest int
}

func (figure yearFigure) drawn(label string, labelCells, width int) line {
	said := figure.value
	for _, form := range figure.shorter {
		if max(labelCells, ansi.StringWidth(label))+said.width() <= width {
			break
		}
		said = form
	}
	return fitParts(width, wordsIn(padded(label, labelCells), dimInk), figurePart(said, figure.number))
}

func (y yearDrawn) figures() []yearFigure {
	return y.figuresOf(y.ofVersion())
}

func (y yearDrawn) figuresOf(version bool) []yearFigure {
	n := y.page.Numbers
	figures := []yearFigure{
		{label: "requests", short: "requests", value: line{{prose.Grouped(n.Requests), secondaryInk}}, changes: true},
		{label: "sessions", short: "sessions", value: line{{prose.Grouped(n.Sessions), secondaryInk}}, changes: true},
	}
	if version {
		figures = append(figures,
			yearFigure{label: "worth", short: "worth", value: worthSaid(n.Worth, secondaryInk), changes: true},
			yearFigure{label: "of all use", short: "share", value: shareSaid(n.Share, secondaryInk), changes: true, widest: widestShare},
			yearFigure{label: "first used", short: "first", value: daySaid(n.FirstUsed), changes: true, widest: widestDay},
			yearFigure{label: "busiest day", short: "busiest", value: daySaid(n.BusiestDay), changes: true, widest: widestDay},
		)
	} else {
		figures = append(figures,
			y.limitsFigure(n.Limits),
			yearFigure{label: "worth", short: "worth", value: worthSaid(n.Worth, secondaryInk), changes: true},
			yearFigure{label: "plans cost", short: "plans", value: costSaid(n.Cost)},
			againstFigure(n.Against),
			yearFigure{label: "busiest day", short: "busiest", value: daySaid(n.BusiestDay), changes: true, widest: widestDay},
			yearFigure{label: "longest run", short: "longest", value: runSaid(n.LongestRun), changes: true, widest: widestRun},
		)
	}
	for i, figure := range figures {
		if n.Requests == 0 {
			figures[i].value, figures[i].shorter = line{noFigure}, nil
		}
		if figure.changes {
			figures[i].number = y.number(figure.label)
		}
	}
	return figures
}

func againstFigure(a views.Against) yearFigure {
	figure := yearFigure{label: "against it", short: "against", value: againstSaid(a.Ratio), changes: true}
	if a.Ratio == nil {
		return figure
	}
	ratio := figure.value
	var forms []line
	for _, known := range knownForms(a.Plans) {
		forms = append(forms, append(slices.Clone(ratio), span{known, dimInk}))
	}
	if len(forms) > 0 {
		figure.value, figure.shorter = forms[0], append(forms[1:], ratio)
	}
	return figure
}

func (y yearDrawn) number(of string) Number {
	return Number{Kind: NumberYear, Account: y.ask.Account, Of: strings.TrimSpace(y.ask.Version + " " + of)}
}

func (y yearDrawn) limitsFigure(limits map[string]int) yearFigure {
	figure := yearFigure{label: "limits hit", short: "limits", value: line{{"none", secondaryInk}}, changes: true}
	if len(limits) == 0 {
		return figure
	}
	var forms []line
	for i, hit := range views.LimitsHit(limits, y.windowName) {
		var l line
		if i > 0 {
			l = append(slices.Clone(forms[i-1]), span{" · ", faintInk})
		}
		forms = append(forms, append(l, span{hit, errorInk}))
	}
	slices.Reverse(forms)
	figure.value, figure.shorter = forms[0], forms[1:]
	return figure
}

func (y yearDrawn) windowName(key string) string {
	if y.WindowName != nil {
		return y.WindowName(key)
	}
	return status.NameOfKey(key)
}

func costSaid(cost *ledger.Picodollars) line {
	if cost == nil {
		return line{noFigure}
	}
	return line{{cost.GroupedDollars(), secondaryInk}}
}

func daySaid(date string) line {
	return figureOr(views.DateNamed(date))
}

func runSaid(days int) line {
	return figureOr(views.DaysInARow(days))
}

func figureOr(said string) line {
	if said == "" {
		return line{noFigure}
	}
	return line{{said, secondaryInk}}
}

func ordinal(day int) string {
	suffix := "th"
	if day/10 != 1 {
		switch day % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(day) + suffix
}

type byMonthPlaced struct {
	heads  int
	before bool
	first  int
	months []views.MonthRow
}

func (y yearDrawn) monthsFrom(heads int) byMonthPlaced {
	p := byMonthPlaced{heads: heads, before: y.page.Before != nil && !y.form.narrow, months: y.page.ByMonth}
	if p.first = heads + 1; p.before {
		p.first++
	}
	return p
}

func (p byMonthPlaced) last() int {
	return p.first + len(p.months) - 1
}

type monthColumn struct {
	head    string
	x       int
	of      func(views.MonthRow) line
	changes bool
}

const (
	byMonthWorthX       = 26
	byMonthThirdX       = 38
	byMonthLimitsX      = 48
	byMonthNarrowWorthX = 12
	byMonthNarrowThirdX = 22
)

func (y yearDrawn) monthColumns() []monthColumn {
	third := monthColumn{head: "against", of: monthAgainst}
	if y.ofVersion() {
		third = monthColumn{head: "share", of: func(m views.MonthRow) line { return shareSaid(m.Share, secondaryInk) }, changes: true}
	}
	worth := monthColumn{head: "worth", of: func(m views.MonthRow) line { return worthSaid(m.Worth, secondaryInk) }, changes: true}
	if y.form.narrow {
		worth.x, third.x = byMonthNarrowWorthX, byMonthNarrowThirdX
		return []monthColumn{worth, third}
	}
	worth.x, third.x = byMonthWorthX, byMonthThirdX
	columns := []monthColumn{{head: "requests", x: yearGridX, of: monthRequests, changes: true}, worth, third}
	if !y.ofVersion() {
		columns = append(columns, monthColumn{head: "limits", x: byMonthLimitsX, of: monthLimits, changes: true})
	}
	return columns
}

func (y yearDrawn) months(c *canvas, top int) {
	f, at := y.form, y.laid.byMonth
	columns := y.monthColumns()
	for i := range columns {
		c.line(columns[i].x, top+at.heads, line{{columns[i].head, dimInk}}.fit(y.columnCells(columns, i)))
	}
	c.line(f.barX, top+at.heads, line{{y.barHead(), dimInk}}.fit(y.Width-f.barX))
	if at.before {
		monthsBefore(c, top+at.heads+1, *y.page.Before, y.Width)
	}
	largest := largestWorth(y.page.ByMonth)
	for i, m := range at.months {
		y.month(c, top+at.first+i, m, i == 0 && !at.before, columns, largest)
	}
}

func (y yearDrawn) barHead() string {
	if y.ofVersion() {
		return "worth"
	}
	return "by model"
}

func (y yearDrawn) byMonthSaid(cells int) line {
	said := line{{y.byMonthSays(), faintInk}}
	if said.width() > cells {
		return nil
	}
	return y.knownAfter(said, cells)
}

func (y yearDrawn) knownAfter(said line, cells int) line {
	if y.ofVersion() {
		return said
	}
	for _, known := range knownForms(y.page.Numbers.Plans) {
		if said.width()+ansi.StringWidth(known) <= cells {
			return append(said, span{known, faintInk})
		}
	}
	return said
}

func (y yearDrawn) byMonthSays() string {
	if y.ofVersion() {
		return y.page.Version.Name + " only: its worth at API prices, and its share of the month"
	}
	return "worth at API prices; against what the plans cost that month"
}

func (y yearDrawn) month(c *canvas, row int, m views.MonthRow, withYear bool, columns []monthColumn, largest ledger.Picodollars) {
	f := y.form
	name := secondaryInk
	if m.SoFar {
		name = strongInk
	}
	c.line(f.nameX, row, fitParts(min(columns[0].x-1, y.Width)-f.nameX, figureIn(monthName(m.Month.Month, withYear), name)))
	for i, col := range columns {
		var n Number
		if m.SoFar && col.changes {
			n = y.number(m.Month.Month + " " + col.head)
		}
		c.line(col.x, row, fitParts(y.columnCells(columns, i), figurePart(col.of(m), n)))
	}
	if y.laid.bar < 1 {
		return
	}
	c.line(f.barX, row, y.monthBar(m, largest, y.laid.bar))
	if at, fits := y.noteAt(m, largest, y.laid.bar); fits {
		c.line(at, row, fitParts(y.Width-at, monthNote(m)...))
	}
}

func (y yearDrawn) columnCells(columns []monthColumn, i int) int {
	next := y.form.barX
	if i+1 < len(columns) {
		next = columns[i+1].x
	}
	return min(next-1, y.Width) - columns[i].x
}

func monthRequests(m views.MonthRow) line {
	return line{{prose.Grouped(m.Requests), secondaryInk}}
}

func monthAgainst(m views.MonthRow) line {
	if m.SoFar {
		return line{noFigure}
	}
	return againstSaid(m.Ratio)
}

func monthLimits(m views.MonthRow) line {
	n := m.LimitCount()
	if n == 0 {
		return line{{"0", faintInk}}
	}
	return line{{prose.Grouped(n), errorInk}}
}

func monthNote(m views.MonthRow) []part {
	if day, ok := dayfile.Civil(m.From); ok {
		return []part{wordsIn("from the ", faintInk), figureIn(ordinal(day.Day()), faintInk)}
	}
	if m.SoFar {
		return []part{wordsIn("so far", faintInk)}
	}
	return nil
}

func monthsBefore(c *canvas, row int, b views.MonthsBefore, width int) {
	months, then := beforeSaid(b)
	c.line(byMonthNameX, row, fitParts(min(byMonthWorthX-1, width)-byMonthNameX, figureIn(months, faintInk)))
	c.line(byMonthWorthX, row, line{{then, faintInk}}.fit(width-byMonthWorthX))
}

func beforeSaid(b views.MonthsBefore) (months, then string) {
	months = monthName(b.From, true)
	if b.To != b.From {
		months += " – " + monthName(b.To, false)
	}
	then = "none"
	if b.Then != "" {
		then += ": " + b.Then + " then"
	}
	return months, then
}

func (y yearDrawn) monthBar(m views.MonthRow, largest ledger.Picodollars, most int) line {
	cells := barUnits(amountOf(m.Worth), largest, most)
	if y.ofVersion() {
		return line{{strings.Repeat("▅", cells), versionHue(y.page.Version).ink()}}
	}
	return familySplit(m.ByFamily, cells)
}

func familySplit(families []views.FamilyWorth, cells int) line {
	amounts, hues := familyParts(families)
	var bar line
	for i, n := range splitCells(amounts, cells) {
		if n > 0 {
			bar = append(bar, span{strings.Repeat("▅", n), hues[i].ink()})
		}
	}
	return bar
}

func familyParts(families []views.FamilyWorth) ([]ledger.Picodollars, []hue) {
	amounts, hues := make([]ledger.Picodollars, len(families)), make([]hue, len(families))
	for i, f := range families {
		amounts[i], hues[i] = amountOf(f.Worth), familyHue(f.Family)
	}
	return amounts, hues
}

// Each run ends where the cumulative share rounds to, so the runs fill the cells.
func splitCells(amounts []ledger.Picodollars, cells int) []int {
	runs := make([]int, len(amounts))
	var whole ledger.Picodollars
	var fits bool
	for _, a := range amounts {
		if whole, fits = whole.Plus(a); !fits {
			return runs
		}
	}
	if whole <= 0 {
		return runs
	}
	var sum ledger.Picodollars
	end := 0
	for i, a := range amounts {
		if sum, fits = sum.Plus(a); !fits {
			return make([]int, len(amounts))
		}
		next := int(math.RoundToEven(float64(cells) * float64(sum) / float64(whole)))
		runs[i], end = next-end, next
	}
	return runs
}

func largestWorth(months []views.MonthRow) ledger.Picodollars {
	var largest ledger.Picodollars
	for _, m := range months {
		largest = max(largest, amountOf(m.Worth))
	}
	return largest
}

func amountOf(w views.Worth) ledger.Picodollars {
	if w.Amount == nil {
		return 0
	}
	return *w.Amount
}

func (y yearDrawn) dots(c *canvas, x, row int) {
	for i, l := range y.familyDots() {
		c.line(x, row+i, l.fit(y.Width-x))
	}
}

func (y yearDrawn) familyDots() []line {
	dots := make([]line, len(y.page.Families))
	for i, family := range y.page.Families {
		dots[i] = familyDot(family, dimInk)
	}
	return wrapped(span{"   ", dimInk}, y.Width-y.form.barX, dots)
}
