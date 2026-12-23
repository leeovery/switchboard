package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	firstLabelCells = windowLabelCells + 1
	// Room for "5-hour".
	secondLabelCells = 7
	oneRowBar        = 14
)

const oneRowStep = 4

// The widest of standingLeads' short leads, ● under pressure, so a name narrows
// before a lead is cut and the name column holds still as states change. A model's
// own lead may be wider, and is cut if need be.
const leastStanding = 16

const (
	lineNamePart = iota
	lineMeterPart
	lineWordsPart
)

const (
	lineBesidePart = iota
	lineBarsPastPart
	lineBarsPart
	lineSaidPart
)

// The parts aren't in screen order: the label, percentage and gaps are all in the
// first, ahead of the bars they sit among.
func lineParts(beside int) []flex.Part {
	return []flex.Part{
		lineBesidePart:   {Least: beside, Natural: beside},
		lineBarsPastPart: {Natural: lineBar - leastWideBar, Narrows: barsToLeastWide},
		lineBarsPart:     {Least: leastBar, Natural: leastWideBar, Narrows: barsToLeast},
		lineSaidPart:     {Least: lineWords, Natural: lineWords, Leaves: wordsShortened, Kept: lineShortWords},
	}
}

var stepThreeLabels = []int{firstLabelCells, secondLabelCells}

const widestLines = lineBeside + lineBar + lineWords

var outOfPoolSpan = span{"✕ out of the pool", faintInk}

type linesDrawn struct {
	f       Frame
	m       status.Moment
	laid    boardLayout
	names   []accountName
	column  int
	windows []shownWindow
	beside  []shownWindow
}

func (f Frame) linesDrawn(m status.Moment, laid boardLayout) linesDrawn {
	d := linesDrawn{f: f, m: m, laid: laid, names: namesOf(m), windows: f.listedWindows(m), beside: f.besideWindows(m)}
	d.column = d.nameColumn()
	return d
}

func (d linesDrawn) nameColumn() int {
	s, _ := flex.Lay(d.width(), d.nameParts()...)
	return s[lineNamePart].Size
}

func (d linesDrawn) nameParts() []flex.Part {
	meter := 0
	if d.laid.step >= oneRowStep {
		meter = oneRowBar + afterBar
	}
	return []flex.Part{
		lineNamePart:  accountsColumn(nameGap, d.names),
		lineMeterPart: {Least: meter, Natural: meter},
		lineWordsPart: {Least: leastStanding, Grows: true},
	}
}

func (d linesDrawn) draw(c *canvas) {
	for _, ln := range d.laid.lines {
		if i := slices.IndexFunc(d.m.Accounts, func(a status.AccountNow) bool { return a.ID == ln.account }); i >= 0 {
			d.line(c, d.m.Accounts[i], d.names[i], ln.top)
		}
	}
}

func (d linesDrawn) x() int {
	return d.laid.columns.lines
}

func (d linesDrawn) width() int {
	return d.f.Width - d.x()
}

func (d linesDrawn) line(c *canvas, a status.AccountNow, n accountName, y int) {
	switch d.laid.step {
	case 1, 2:
		d.nameRow(c, a, n, y, d.laid.columns.shortWords)
		d.stacked(c, a, y+1)
	case 3:
		d.nameRow(c, a, n, y, d.laid.columns.shortWords)
		d.sideBySide(c, a, y+1)
	default:
		d.oneRow(c, a, n, y)
	}
}

func (d linesDrawn) nameRow(c *canvas, a status.AccountNow, n accountName, y int, short bool) {
	c.line(d.x(), y, n.line(d.column))
	d.stands(c, a, d.x()+d.column, y, short)
}

func (d linesDrawn) stacked(c *canvas, a status.AccountNow, y int) {
	apart := 2
	if d.laid.step == 2 {
		apart = 1
	}
	for j, w := range d.windowsShown() {
		d.window(c, a, w, y+j*apart)
	}
}

func (d linesDrawn) stands(c *canvas, a status.AccountNow, x, y int, short bool) {
	end := d.f.Width
	mark, said := pinShown(a, x, end, short)
	if mark != nil {
		end = c.right(end, y, mark) - wordsGap
	}
	drawn := c.line(x, y, standingWords(said, short, end-x))
	d.f.cueStanding(c, a.ID, x, y, drawn-x)
}

func pinMark(a status.AccountNow) line {
	switch {
	case a.Pinned:
		return line{pinnedSpan}
	case a.OutOfPool:
		return line{outOfPoolSpan}
	}
	return nil
}

// The pin is said once: by the mark where it's drawn, else in the words.
func pinShown(a status.AccountNow, x, end int, short bool) (line, status.Routing) {
	mark := pinMark(a)
	if mark == nil || !pinFits(a, mark, x, end, short) {
		return nil, a.Routing
	}
	return mark, saidBeside(a.Routing, a.Pinned)
}

// The mark gives way to the words' first clause.
func pinFits(a status.AccountNow, mark line, x, end int, short bool) bool {
	return end-mark.width()-wordsGap-x >= standingLeads(a.Routing, short).width()
}

func (d linesDrawn) window(c *canvas, a status.AccountNow, w shownWindow, y int) {
	x := d.x() + 1
	bar := x + firstLabelCells
	c.line(x, y, windowLabel(w, windowLabelCells))
	d.wordsBlock().gauge(c, d.gauge(a, w.key).besideLabel(), bar, y, d.laid.columns.bar, bar+d.laid.columns.bar+afterBar+d.laid.columns.words)
}

func (d linesDrawn) barDrawn() int {
	switch d.laid.step {
	case 1, 2:
		return d.laid.columns.bar
	case 3:
		return sideBySideBar(d.width(), stepThreeLabels)
	}
	return oneRowBar
}

func (d linesDrawn) sideBySide(c *canvas, a status.AccountNow, y int) {
	shown := d.windowsShown()
	gauges := make([]gauge, len(shown))
	for i, w := range shown {
		gauges[i] = d.gauge(a, w.key)
	}
	windowsBeside(c, d.f.Look, d.x()+1, y, d.barDrawn(), stepThreeLabels, shown, gauges)
}

func (f Frame) besideWindows(m status.Moment) []shownWindow {
	return usageWindows(BesideKeys(m), f.windowNamer(m))
}

// BesideKeys are the windows drawn side by side: the first two every model shares.
func BesideKeys(m status.Moment) []string {
	shared := m.SharedWindows()
	return shared[:min(len(shared), len(stepThreeLabels))]
}

func sideBySideCells(labels []int) int {
	cells := 1 + (len(labels)-1)*groupGap
	for _, l := range labels {
		cells += l + 1 + percentCells
	}
	return cells
}

func sideBySideBar(width int, labels []int) int {
	return max((width-sideBySideCells(labels))/len(labels), 0)
}

func windowsBeside(c *canvas, look Look, x, y, bar int, labels []int, windows []shownWindow, gauges []gauge) {
	for i, g := range gauges[:min(len(gauges), len(windows), len(labels))] {
		c.line(x, y, windowLabel(windows[i], labels[i]-1))
		x = meter(c, look, g.besideLabel(), x+labels[i], y, bar) + groupGap
	}
}

func (d linesDrawn) oneRow(c *canvas, a status.AccountNow, n accountName, y int) {
	x := d.x() + d.column
	c.line(d.x(), y, n.line(d.column))
	for _, w := range d.windowsShown() {
		meter(c, d.f.Look, d.gauge(a, w.key), x, y, oneRowBar)
	}
	d.stands(c, a, x+oneRowBar+afterBar, y, d.width() < widestLines)
}

func (d linesDrawn) drawKey(c *canvas, y int) {
	b := blockOf(d.m, d.f.Width, d.f.Look, ByAccount, d.windows, d.names).uncapped()
	b.marks = keyMarks(d.names)
	pace, forms := b.keyParts(d.barDrawn())
	for i, l := range []line{pace, firstFit(d.f.Width, keyForms(forms)...)} {
		c.line(0, y+i, l.fit(d.f.Width))
	}
}

func windowLabel(w shownWindow, cells int) line {
	return line{{prose.Cut(status.Short(w.name), cells), dimInk}}
}

func (d linesDrawn) gauge(a status.AccountNow, key string) gauge {
	return d.f.overviewGauge(accountGauge(a, key, d.m.Now).uncapped(), a.OutOfPool)
}

func (b usageBlock) uncapped() usageBlock {
	rows := make([]usageRow, len(b.rows))
	for i, r := range b.rows {
		r.cap, r.gauges = "", slices.Clone(r.gauges)
		for j, g := range r.gauges {
			r.gauges[j] = g.uncapped()
		}
		rows[i] = r
	}
	b.rows = rows
	return b
}

// No cap's mark on a bar: the line's state words say the cap.
func (g gauge) uncapped() gauge {
	g.bar.capAt = 1
	return g
}

func meter(c *canvas, look Look, g gauge, x, y, bar int) int {
	end := x + bar + 1 + percentCells
	if g.none {
		c.line(x, y, usageBlock{laid: true}.wordsIn(g, end-x))
		return end
	}
	g.bar.draw(c, look, x, y, bar)
	c.barred(x, y, bar, g.of)
	c.right(end, y, g.percentage())
	return end
}

// The words go short when the board's own turns say, not by usage's rule of
// width. A block of no width draws the short words.
func (d linesDrawn) wordsBlock() usageBlock {
	b := usageBlock{look: d.f.Look, width: fullWords}
	if d.laid.columns.shortWords {
		b.width = 0
	}
	return b
}

func (d linesDrawn) windowsShown() []shownWindow {
	switch d.laid.step {
	case 1, 2:
		return d.windows
	case 3:
		return d.beside
	}
	return d.windows[:min(len(d.windows), 1)]
}

func (d linesDrawn) windowsDrawn() []string {
	var keys []string
	for _, w := range d.windowsShown() {
		keys = append(keys, w.key)
	}
	return keys
}
