package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

const (
	groupGap = 3
	// Windows sit side by side only if every bar gets this many.
	leastUsageBar = 12
	mostMatrixBar = 90
	afterBar      = 1 + percentCells + 2
	afterWords    = 1
	// A narrow block's label starts a cell in and has a cell more.
	windowLabelCells = 10
	nameGap          = 2
	// A name column keeps markCells for ▲ on every account, so it holds still as ▲
	// moves.
	markCells = 2
)

type usageBlock struct {
	width   int
	look    Look
	by      By
	windows []shownWindow
	// The pool's row, if any, is last: split relies on it.
	rows  []usageRow
	names int
	// laid words go in full wherever they fit their cells; else wordsIn picks by the
	// block's width.
	laid bool
	// The rest are the Overview's alone, zero in the printout.
	big        bool
	accountBar int
	marks      [][]line
	markable   [][]line
	given      giving
	namesFrom  int
}

// giving is how far USAGE's block has given way to short rows, each step
// including those before. COMING UP and LATELY have only givenShort.
type giving int

const (
	givenNone giving = iota
	givenApart
	givenHeads
	givenKey
)

type shownWindow struct {
	key, name string
}

type usageRow struct {
	id         string
	named      accountName
	standalone line
	gauges     []gauge
	pool       bool
	cap        string
}

type gauge struct {
	// of.Account is "" for the pool's, and for all accounts' window, where all is set.
	of  Ref
	all bool
	// With none set there's no such window here, and the words are drawn alone.
	// labelled says a label beside them already names the window.
	none     bool
	labelled bool
	bar      usageBar
	words    usageWords
	runsOut  bool
	// cue is nil unless the words are cued.
	cue *float64
}

func newUsageBlock(m status.Moment, width int, look Look, by By, windows []shownWindow) usageBlock {
	return blockOf(m, width, look, by, windows, namesOf(m))
}

func blockOf(m status.Moment, width int, look Look, by By, windows []shownWindow, names []accountName) usageBlock {
	b := usageBlock{width: width, look: look, by: by, windows: windows, laid: true}
	b.names = nameColumn(names, width)
	for i, a := range m.Accounts {
		row := usageRow{id: a.ID, named: names[i], standalone: names[i].cut(b.names)}
		if a.Reserve > 0 {
			row.cap = name(a) + " at " + prose.Percent(a.Cap)
		}
		for _, w := range b.windows {
			row.gauges = append(row.gauges, accountGauge(a, w.key, m.Now))
		}
		b.rows = append(b.rows, row)
	}
	if row, ok := poolRow(m, names, b.windows); ok {
		b.rows = append(b.rows, row)
	}
	return b
}

func (w shownWindow) heading() string {
	return strings.ToUpper(status.Headed(w.name))
}

func usageWindows(keys []string, name func(key string) string) []shownWindow {
	shown := make([]shownWindow, 0, len(keys))
	for _, key := range keys {
		shown = append(shown, shownWindow{key: key, name: prose.Clean(name(key))})
	}
	return shown
}

func accountGauge(a status.AccountNow, key string, now time.Time) gauge {
	w, _ := a.Window(key)
	return windowGauge(a, key, w, now)
}

// recordedGauge is accountGauge for a record of weeks, where a model's own window
// the account hasn't used is a known 0%.
func recordedGauge(a status.AccountNow, key string, now time.Time) gauge {
	w, _ := a.Window(key)
	w.Unused = false
	return windowGauge(a, key, w, now)
}

func windowGauge(a status.AccountNow, key string, w status.WindowNow, now time.Time) gauge {
	bar := usageBar{used: w.Used, capAt: a.Cap, pace: w.Pace, stale: w.Kind == status.WindowStale}
	if drawsEmpty(w) {
		bar = usageBar{empty: true}
	}
	return gauge{
		of: Ref{Account: a.ID, Window: key}, none: w.Without(), bar: bar,
		words: wordsOf(w, now), runsOut: w.RunsOut,
	}
}

func drawsEmpty(w status.WindowNow) bool {
	return w.Kind == status.WindowTokenless || w.Kind == status.WindowUnread || w.Without()
}

func poolRow(m status.Moment, names []accountName, windows []shownWindow) (usageRow, bool) {
	pool := m.Pool()
	if len(names) < 2 || len(pool.Accounts) == 0 {
		return usageRow{}, false
	}
	row := usageRow{standalone: poolNamed, pool: true}
	pinned := pool.Pinned
	for _, w := range windows {
		j := slices.IndexFunc(pool.Windows, func(p status.PoolWindowNow) bool { return p.Key == w.key })
		if j < 0 {
			lacks := m.PoolLacks(w.key)
			row.gauges = append(row.gauges, gauge{none: lacks, bar: usageBar{empty: !lacks}})
			continue
		}
		p := pool.Windows[j]
		bar := usageBar{empty: true}
		if p.Used != nil {
			bar = usageBar{used: *p.Used, capAt: 1, pace: p.Pace}
		}
		row.gauges = append(row.gauges, gauge{of: Ref{Window: w.key}, bar: bar, words: poolWords(p.Room, p.Of, pinned)})
		pinned = false
	}
	return row, true
}

var poolSigma = span{"Σ", dimInk}

var poolNamed = line{poolSigma, {" pool", noteInk}}

func (b usageBlock) caps(bar int) line {
	return b.capsOf(func(r usageRow) bool {
		return slices.ContainsFunc(r.gauges, func(g gauge) bool { _, ok := g.bar.capCell(bar); return ok })
	})
}

func (b usageBlock) everyCap() line {
	return b.capsOf(func(usageRow) bool { return true })
}

func (b usageBlock) capsOf(drawn func(usageRow) bool) line {
	var caps []string
	for _, r := range b.rows {
		if r.cap != "" && drawn(r) {
			caps = append(caps, r.cap)
		}
	}
	if len(caps) == 0 {
		return nil
	}
	return line{{capMark, reserveInk}, {" cap: " + strings.Join(caps, ", "), mutedInk}}
}

type accountName struct {
	label   string
	primary bool
	best    bool
	out     bool
	// An unrouted name is named where nothing is routed, so it keeps no cell for ▲.
	unrouted bool
}

func namesOf(m status.Moment) []accountName {
	return namesAt(m.Accounts)
}

func namesAt(accounts []status.AccountNow) []accountName {
	names := make([]accountName, len(accounts))
	for i, a := range accounts {
		names[i] = accountName{label: name(a), primary: a.Primary, best: a.Next, out: a.OutOfPool}
	}
	return names
}

func (n accountName) cells(label int) int {
	return n.marksCells() + label
}

func (n accountName) marksCells() int {
	cells := 0
	if !n.unrouted {
		cells += markCells
	}
	if n.primary {
		cells += markCells
	}
	return cells
}

func (n accountName) line(column int) line {
	return n.lineFrom(column, 0)
}

func (n accountName) lineFrom(column, from int) line {
	return n.inColumn(column-nameGap-n.cells(0), markedCells(column, from))
}

func (n accountName) cut(column int) line {
	return n.labelIn(column - nameGap - n.cells(0))
}

func (n accountName) filled(column int) line {
	return n.inColumn(n.labelRoom(column), markedCells(column, 0))
}

func (n accountName) inColumn(label, cells int) line {
	text := labelledIn(n.label, label)
	marks := n.marks()
	if len(marks) == 0 {
		return line{{text, n.inked(titleInk)}}
	}
	return n.labelled(padded(text, cells-marks.width()))
}

func (n accountName) fitted(cells int) line {
	return n.labelIn(n.labelRoom(cells))
}

// Unlike fitted, the label is never cut at a label's most, only when cells run
// short.
func (n accountName) said(cells int) line {
	return n.labelled(prose.Cut(n.label, n.labelRoom(cells)))
}

func (n accountName) labelRoom(cells int) int {
	return cells - nameGap - n.besideCells()
}

func (n accountName) besideCells() int {
	return n.marks().width()
}

func (n accountName) labelIn(cells int) line {
	return n.labelled(labelledIn(n.label, cells))
}

func (n accountName) labelled(text string) line {
	return append(line{{text, n.inked(titleInk)}}, n.marks()...)
}

// ▲ keeps accent.mode out of the pool: the router sends new sessions there when no
// account of a pin's has room.
func (n accountName) marks() line {
	primary, best := primaryInk, accentInk
	if n.out {
		primary = faintInk
	}
	var l line
	if n.primary {
		l = append(l, span{" ◆", primary})
	}
	if n.best {
		l = append(l, span{" ▲", best})
	}
	return l
}

func (n accountName) inked(k ink) ink {
	if n.out {
		k.token = theme.TextFaint
	}
	return k
}

func namesPart(names []accountName) flex.Part {
	return accountsColumn(nameGap, names)
}

// ROUTING's and SESSIONS' name columns under the block are this one too.
func nameColumn(names []accountName, width int) int {
	row, _ := layGauges(width, namesPart(names), 1, afterBar+afterWords, 0)
	return row.names
}

const (
	gaugeNames = iota
	gaugeBars
	gaugeKept
	gaugeWords
)

const (
	usageWordsTurn = 1 + iota
	usageNamesTurn
)

type usageCells struct {
	names, bar, words int
}

// Each bar gets at least leastUsageBar, and words narrow before names, so bars
// only grow with the width. If even the leasts don't fit, it returns false, the
// bars taking what's left.
func layGauges(width int, names flex.Part, windows, kept, most int) (usageCells, bool) {
	names.Narrows = usageNamesTurn
	s, ok := flex.Lay(width, []flex.Part{
		gaugeNames: names,
		gaugeBars:  {Least: windows * leastUsageBar, Most: windows * most, Grows: true},
		gaugeKept:  {Least: kept, Natural: kept},
		gaugeWords: {Least: windows * shortCells, Natural: windows * fullCells, Narrows: usageWordsTurn},
	}...)
	bars := s[gaugeBars].Size
	if !ok {
		bars = max(bars-(s[gaugeWords].At+s[gaugeWords].Size-width), 0)
	}
	return usageCells{names: s[gaugeNames].Size, bar: bars / windows, words: s[gaugeWords].Size / windows}, ok
}

func (b usageBlock) cells() usageCells {
	switch {
	case b.by == ByAccount:
		labelAt, cells, _ := b.labels()
		row, _ := layGauges(b.width, flex.Part{}, 1, labelAt+cells+afterBar+afterWords, 0)
		return row
	case b.matrixed():
		row, _ := b.matrixCells()
		return row
	}
	row, _ := layGauges(b.width, b.column(), 1, afterBar+afterWords, 0)
	return row
}

func (b usageBlock) matrixCells() (usageCells, bool) {
	k := len(b.windows)
	if k == 0 {
		return usageCells{}, false
	}
	return layGauges(b.width, b.column(), k, k*afterBar+(k-1)*groupGap+afterWords, mostMatrixBar)
}

func (b usageBlock) column() flex.Part {
	return flex.Part{Least: b.names, Natural: b.names}
}

func (b usageBlock) wordCells() int {
	if b.width >= fullWords {
		return fullCells
	}
	return shortCells
}

func (b usageBlock) draw(c *canvas, y int) int {
	return b.lay(c, y).end
}

type laid struct {
	end    int
	placed []rowAt
	heads  []headed
	kept   []keptHeading
}

type rowAt struct {
	id      string
	y, rows int
}

func (b usageBlock) layout(y int) laid {
	var l laid
	switch {
	case b.by == ByAccount:
		l = b.byAccountLaid(y)
	case b.matrixed():
		l = b.matrixLaid(y)
	default:
		l = b.stackedLaid(y)
	}
	slices.SortFunc(l.heads, func(a, b headed) int { return a.at - b.at })
	return l
}

func (b usageBlock) lay(c *canvas, y int) laid {
	l := b.layout(y)
	switch {
	case b.by == ByAccount:
		b.byAccount(c, l)
	case b.matrixed():
		b.matrix(c, l)
	default:
		b.stacked(c, l)
	}
	return l
}

func (b usageBlock) nameAt() int {
	if b.by == ByWindow && !b.matrixed() {
		return max(1, b.namesFrom)
	}
	return b.namesFrom
}

func (b usageBlock) name(r usageRow) line {
	if r.pool {
		return poolNamed
	}
	return r.named.lineFrom(b.names, b.nameAt())
}

func (b usageBlock) matrixed() bool {
	return b.sideBySide() && !b.big
}

// It follows the width, the names configured and the windows shown, never what
// they say, so it holds still.
func (b usageBlock) sideBySide() bool {
	_, fits := b.matrixCells()
	return b.by == ByWindow && fits
}

func (b usageBlock) bar() int {
	if b.by == ByAccount && b.accountBar > 0 {
		return b.accountBar
	}
	return b.cells().bar
}

func (b usageBlock) matrixLaid(y int) laid {
	first := y + b.underHeading()
	l := b.each(first, 2, 1)
	l.heads = append(l.heads, headed{at: y, first: first})
	l.kept = []keptHeading{{at: y, end: l.end}}
	return l
}

func (b usageBlock) matrix(c *canvas, l laid) {
	row := b.cells()
	bar, group := row.bar, row.bar+afterBar+row.words+groupGap
	for i, w := range b.windows {
		c.line(b.names+i*group, l.kept[0].at, line{{w.heading(), dimInk}})
	}
	b.drawEach(c, l.placed, func(r usageRow, y int) {
		c.line(b.nameAt(), y, b.name(r))
		for i, g := range r.gauges {
			next := b.names + (i+1)*group
			b.gauge(c, g, next-group, y, bar, next-groupGap)
		}
	})
}

func (b usageBlock) underHeading() int {
	if b.given >= givenHeads {
		return 1
	}
	return 2
}

func (b usageBlock) stackedLaid(y int) laid {
	all := laid{end: y}
	for i := range b.windows {
		if i > 0 {
			y++
		}
		first := y + b.underHeading()
		section := b.having(i).each(first, 2, 1)
		all.placed = append(all.placed, section.placed...)
		all.heads = append(all.heads, headed{at: y, first: first})
		all.heads = append(all.heads, section.heads...)
		all.kept = append(all.kept, keptHeading{at: y, end: section.end})
		y, all.end = section.end, section.end
	}
	return all
}

func (b usageBlock) stacked(c *canvas, l laid) {
	bar, placed := b.bar(), l.placed
	for i, w := range b.windows {
		c.line(0, l.kept[i].at, line{{w.heading(), headingInk}})
		section := b.having(i)
		section.drawEach(c, placed[:len(section.rows)], func(r usageRow, y int) {
			c.line(b.nameAt(), y, b.name(r))
			b.gauge(c, r.gauges[i], b.names, y, bar, b.width-afterWords)
		})
		placed = placed[len(section.rows):]
	}
}

func (b usageBlock) having(i int) usageBlock {
	b.rows = slices.DeleteFunc(slices.Clone(b.rows), func(r usageRow) bool { return r.gauges[i].none })
	return b
}

func (b usageBlock) each(y, apart, rows int) laid {
	accounts, pool := b.split()
	between := apart
	if b.given >= givenApart {
		between--
	}
	var l laid
	last, next := y, y
	for _, r := range accounts {
		last = next + rows - 1
		l.placed = append(l.placed, rowAt{id: r.id, y: next, rows: rows})
		next = last + between
	}
	next = last + apart
	if pool != nil {
		last = next + rows - 1
		l.placed = append(l.placed, rowAt{id: pool.id, y: next, rows: rows})
		l.heads = append(l.heads, headed{at: next - 1, first: next})
	}
	l.end = last + 1
	return l
}

func (b usageBlock) drawEach(c *canvas, placed []rowAt, draw func(r usageRow, y int)) {
	for i, r := range b.rows {
		if r.pool {
			c.line(0, placed[i].y-1, line{{rule(b.width), borderInk}})
		}
		draw(r, placed[i].y)
	}
}

func (b usageBlock) split() ([]usageRow, *usageRow) {
	if n := len(b.rows); n > 0 && b.rows[n-1].pool {
		return b.rows[:n-1], &b.rows[n-1]
	}
	return b.rows, nil
}

func (b usageBlock) byAccountLaid(y int) laid {
	l := b.each(y, blocksApart, b.blockRows())
	if _, _, above := b.labels(); above {
		for _, p := range l.placed {
			l.heads = append(l.heads, headed{at: p.y, first: p.y + 1})
		}
	}
	return l
}

func (b usageBlock) byAccount(c *canvas, l laid) {
	labelAt, cells, above := b.labels()
	bar, end := b.bar(), b.width-afterWords
	if b.accountBar > 0 {
		end = b.besideAt() - besideCells
	}
	b.drawEach(c, l.placed, func(r usageRow, y int) {
		name := b.name(r)
		if above {
			name = r.standalone
		}
		c.line(b.nameAt(), y, name)
		for j, g := range r.gauges {
			if r.pool && g.none {
				continue
			}
			at := y + b.windowRow(j)
			c.line(labelAt, at, line{{prose.Cut(status.Short(b.windows[j].name), cells-1), dimInk}})
			b.gauge(c, g.besideLabel(), labelAt+cells, at, bar, end)
		}
	})
}

const blocksApart = 2

const windowApart = 2

func (b usageBlock) windowRow(j int) int {
	row := windowApart * j
	if _, _, above := b.labels(); above {
		row++
	}
	return row
}

func (b usageBlock) blockRows() int {
	return b.windowRow(len(b.windows)-1) + 1
}

func (b usageBlock) labels() (at, cells int, above bool) {
	if _, fits := layGauges(b.width, b.column(), 1, windowLabelCells+afterBar+afterWords, 0); fits {
		return b.names, windowLabelCells, false
	}
	return 1, windowLabelCells + 1, true
}

func (b usageBlock) gauge(c *canvas, g gauge, x, y, bar, end int) {
	if g.none {
		c.line(x, y, b.wordsIn(g, end-x))
		return
	}
	g.bar.draw(c, b.look, x, y, bar)
	c.barred(x, y, bar, g.of)
	at := x + bar + 1
	c.right(at+percentCells, y, g.percentage())
	words := at + percentCells + 2
	if drawn := c.line(words, y, b.wordsIn(g, end-words)); g.cue != nil {
		cue(c, b.look, words, y, drawn-words, *g.cue)
	}
}

func (b usageBlock) wordsIn(g gauge, room int) line {
	switch {
	case g.none && g.labelled:
		return g.words.shortIn(room)
	case b.laid:
		return g.led(g.words.fitted(room))
	}
	return g.said(b.width, room)
}

func (g gauge) besideLabel() gauge {
	g.labelled = true
	return g
}

func (g gauge) percentage() line {
	shown := g.bar.percentage()
	if g.bar.empty {
		return shown
	}
	return shown.numbered(g.number(NumberUsed))
}

func (g gauge) said(width, room int) line {
	return g.led(g.words.pick(width, room))
}

func (g gauge) led(said line) line {
	if g.words.leads == 0 || len(said) == 0 {
		return said
	}
	return slices.Concat(line{said[0].numbered(g.number(g.words.leads))}, said[1:])
}

func (g gauge) number(kind NumberKind) Number {
	switch {
	case g.all && kind == NumberUsed:
		kind = NumberAllUsed
	case g.all && kind == NumberRoom:
		kind = NumberAllRoom
	}
	return Number{Kind: kind, Account: g.of.Account, Of: g.of.Window}
}

func (b usageBlock) key(c *canvas, y int) {
	for i, k := range b.keyLines() {
		c.line(k.x, y+i, k.said)
	}
}

type keyLine struct {
	x    int
	said line
}

func (b usageBlock) keyLines() []keyLine {
	if b.given >= givenKey {
		return nil
	}
	pace, forms := b.keyParts(b.bar())
	if b.oneLineKey() {
		return []keyLine{{b.names, firstFit(b.width-b.names, keyForms(forms, pace)...)}}
	}
	lines := []keyLine{{0, pace.fit(b.width)}}
	if second := keyForms(forms); second[0] != nil {
		lines = append(lines, keyLine{0, firstFit(b.width, second...)})
	}
	return lines
}

func (b usageBlock) keyRows() int {
	rows := 0
	for i, k := range b.keyLines() {
		if k.x < b.width && k.said.width() > 0 {
			rows = i + 1
		}
	}
	return rows
}

// Judged at its widest, every cap and mark in, so one line or two doesn't change
// with what the bars draw or where ▲ is.
func (b usageBlock) oneLineKey() bool {
	pace, forms := keyPartsOf(b.everyCap(), b.markable)
	widest := keyForms(forms[:1], pace)
	return widest[len(widest)-1].width() <= b.width-b.names
}

// Gaps narrow before a part takes a narrower form, so the first form that fits
// never narrows as the line widens.
func keyForms(forms [][]line, lead ...line) []line {
	var lines []line
	for _, parts := range forms {
		for _, gap := range []int{keyApart, leastKeyApart} {
			lines = append(lines, joined(span{strings.Repeat(" ", gap), mutedInk}, slices.Concat(lead, parts)...))
		}
	}
	return lines
}

func (b usageBlock) keyParts(bar int) (pace line, forms [][]line) {
	return keyPartsOf(b.caps(bar), b.marks)
}

func keyPartsOf(caps line, marks [][]line) (pace line, forms [][]line) {
	pace = line{{paceMark, paceInk}, {" even pace: where you would be now, used evenly", mutedInk}}
	if len(marks) == 0 {
		return pace, [][]line{{caps}}
	}
	for _, m := range marks {
		forms = append(forms, slices.Concat([]line{caps}, m))
	}
	return pace, forms
}

const (
	keyApart      = 4
	leastKeyApart = 3
)

func (b usageBlock) height() int {
	return b.heightLaid(b.layout(0))
}

func (b usageBlock) heightLaid(l laid) int {
	if keyed := b.keyRows(); keyed > 0 {
		return l.end + 1 + keyed
	}
	return l.end
}
