package dashboard

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	compareNameLeast, compareNameMost = 8, 24
	labelIndent                       = 2
	versionAt                         = labelIndent + 2
	labelsGap                         = 2
	// leastColumn is a floor: the rows' shortest forms at their bounds set the least
	// where they need more.
	leastColumn    = 19
	barMost        = 40
	shareSpare     = 4
	compareHeads   = 3
	goneHeads      = 2
	compareByModel = 2
	groupApart     = 2
)

var compareLabels = sync.OnceValue(func() int {
	widest := max(weekLabel(views.LengthThirtyDays.Now()).width(), compareByModelHead(false).width())
	for _, g := range (compared{page: &views.AccountsPage{}}).groups() {
		widest = max(widest, ansi.StringWidth(g.name))
		for _, r := range g.rows {
			widest = max(widest, labelIndent+ansi.StringWidth(r.label))
		}
	}
	return widest
})

const compareByModelSays = "share of use"

func compareByModelHead(turned bool) line {
	return groupHead("BY MODEL", compareByModelSays, turned)
}

type compareLayout struct {
	labels int
	slots  []flex.Span
	share  int
	week   int
}

func (l compareLayout) shown() int {
	return len(l.slots) - 1
}

func (l compareLayout) narrowest() int {
	return slices.MinFunc(l.slots, func(a, b flex.Span) int { return a.Size - b.Size }).Size - 1
}

const comparedAlways = 2

func (f Frame) compareParts() []flex.Part {
	n, least := len(f.Accounts.Accounts), f.leastCompared()
	labels := compareLabels()
	parts := []flex.Part{{Least: labels, Natural: labels}}
	for i := range n {
		slot := flex.Part{Least: least, Natural: least, Grows: true, Leaves: n - i}
		if i < comparedAlways {
			slot.Leaves = 0
		}
		if i == 0 {
			slot.Gap = labelsGap
		}
		parts = append(parts, slot)
	}
	return append(parts, flex.Part{Least: least, Natural: least, Grows: true, Odd: true})
}

// It's judged on the configured accounts alone, so it never flips as reads land.
func (f Frame) CompareWide() bool {
	if len(f.Accounts.Accounts) < comparedAlways {
		return false
	}
	_, wide := flex.Lay(f.Width, f.compareParts()...)
	return wide
}

func (f Frame) compareLaid() compareLayout {
	spans, _ := flex.Lay(f.Width, f.compareParts()...)
	l := compareLayout{labels: spans[0].Size}
	for _, s := range spans[1:] {
		if !s.Left {
			l.slots = append(l.slots, s)
		}
	}
	l.share, l.week = compareBars(slices.MinFunc(l.slots, func(a, b flex.Span) int { return a.Size - b.Size }).Size)
	return l
}

func compareBars(column int) (share, week int) {
	bars, _ := flex.Lay(column, flex.Part{Grows: true, Most: barMost}, flex.Part{Least: shareSpare, Natural: shareSpare})
	weekly, _ := flex.Lay(bars[0].Size, flex.Part{Grows: true}, flex.Part{Least: percentCells, Natural: percentCells, Gap: 1})
	return bars[0].Size, weekly[0].Size
}

func (f Frame) leastCompared() int {
	n, widest := len(f.Accounts.Accounts), 0
	for _, a := range f.Accounts.Accounts {
		named := accountName{label: labelled(a.Label, a.ID), primary: a.Primary}
		widest = max(widest, min(wholeName(named), compareNameMost))
	}
	for _, figure := range compareFigures(n) {
		widest = max(widest, partsWidth(figure))
	}
	return max(leastColumn, widest+1)
}

// The most of each of one account's figures over 12 months, which a column's
// least is measured at.
const (
	requestsMost = 9_999_999
	sessionsMost = 99_999
	movesMost    = requestsMost
	limitsMost   = 9_999
	planMost     = 9_999
	worthMost    = 999_999
	periodMost   = 366 * 24 * 60
	// The ledger rounds to the dollar by adding half of one, so the most it can say
	// is a dollar short of what it counts.
	dollarsMost = math.MaxInt64/int64(ledger.Dollar) - 1
)

func compareFigures(n int) [][]part {
	account := compareBound(1, false)
	all := compareBound(n, true)
	k := secondaryInk
	on := status.AccountNow{Extra: quota.ExtraUsage{Status: quota.StatusAllowed}}
	return append(append(boundFigures(account, k), extraForms(on, k).shortest()),
		append(boundFigures(all, k), extraOfAllForms(status.AllExtra{State: status.ExtraOn, On: max(n-1, 1), Of: n}, k).shortest())...)
}

func boundFigures(row views.AccountsRow, k ink) [][]part {
	col := compareColumn{row: row, all: row.Totals.All}
	return [][]part{
		col.requests(),
		col.sessions(),
		col.moved().shortest(),
		limitsForms(row.Totals, func(key string) string { return key }, k).shortest(),
		col.atCap(),
		leftForms(row, k).shortest(),
		planForms(row, k).shortest(),
		col.worth(),
		againstForms(views.AccountsPage{}, row).shortest(),
	}
}

func compareBound(accounts int, all bool) views.AccountsRow {
	dollars := func(n int) *ledger.Picodollars {
		return new(ledger.Picodollars(min(int64(n), dollarsMost)) * ledger.Dollar)
	}
	return views.AccountsRow{
		Totals: views.AccountTotals{
			All: all, Requests: accounts * requestsMost, Sessions: accounts * sessionsMost,
			MovedOn: accounts * movesMost, MovedOff: movesMost, Limits: map[string]int{"5h": accounts * limitsMost},
			MinutesAtCap: new(accounts * periodMost), MinutesAtLimit: new(0),
			Worth: views.Worth{Amount: dollars(accounts * worthMost), Unpriced: []string{"unpriced"}},
		},
		Plan: views.PlanCost{
			All: all, Price: dollars(accounts * planMost),
			Against: views.Against{Ratio: new(float64(tokensRatioMost)), Plans: views.PlansKnown{Known: accounts - 1, Of: accounts}},
		},
		WeekLeft: new(1.0),
	}
}

func wholeName(n accountName) int {
	return ansi.StringWidth(n.label) + n.marks().width()
}

func weekLabel(period views.Period) line {
	label := line{{"WEEK USED", headingInk}}
	if period.Length() != views.LengthThisWeek {
		label = append(label, span{"  now", faintInk})
	}
	return label
}

var compareOut = outForm{above: " above", below: " below", gap: " · ", keys: "j/k", inks: keyedOut}

type compared struct {
	f        Frame
	m        status.Moment
	accounts []status.AccountNow
	now      time.Time
	page     *views.AccountsPage
	first    int
	shown    int
	week     string
	gone     bool
	laid     compareLayout
	rows     func() *canvas
}

type compareColumn struct {
	x, width, head int
	all            bool
	id             string
	account        status.AccountNow
	known          bool
	note           views.TokenNote
	noted          bool
	row            views.AccountsRow
}

func (f Frame) compareForm(doc status.Document, now time.Time) accountsForm {
	switch {
	case len(f.Accounts.Accounts) == 0:
		return accountsForm{}
	case !f.CompareWide():
		cp := f.turned(doc, now)
		return f.stackForm(cp.turnedWhole, cp.filled)
	}
	cp := f.comparing(doc, now)
	return accountsForm{draw: cp.draw, scrolling: cp.scrolling, scrolls: cp.scrolls, targets: cp.targets, filled: cp.filled}
}

func (f Frame) comparing(doc status.Document, now time.Time) compared {
	m, laid := f.Moment(doc, now), f.compareLaid()
	cp := compared{
		f: f, m: m, accounts: m.Configured(f.Accounts.Accounts), now: now, page: f.Accounts.Page, first: f.compareFirst(), shown: laid.shown(),
		week: f.WeekWindow, gone: f.Dial.Gone(), laid: laid,
	}
	cp.rows = sync.OnceValue(func() *canvas { return cp.body(cp.columns()) })
	return cp
}

func (f Frame) compareShows() int {
	return f.compareLaid().shown()
}

func (f Frame) compareFirst() int {
	return min(max(f.Accounts.First, 0), len(f.Accounts.Accounts)-f.compareShows())
}

func (f Frame) CompareFirst(id string) int {
	n, shown := len(f.Accounts.Accounts), f.compareShows()
	i := slices.IndexFunc(f.Accounts.Accounts, func(a config.Account) bool { return a.ID == id })
	return Scrolling{Most: max(n-shown, 0), Page: shown}.revealing(f.Accounts.First, i)
}

func (f Frame) compareState() []line {
	return f.compareStateAt(f.compareFirst())
}

func (f Frame) compareLast() int {
	return max(len(f.Accounts.Accounts)-f.compareShows(), 0)
}

func (f Frame) compareStateAt(first int) []line {
	n, shown := len(f.Accounts.Accounts), f.compareShows()
	if !f.CompareWide() || shown >= n {
		return nil
	}
	which := line{{comparedShown(n, first, shown), faintInk}}
	moves := slices.Concat(which, line{{"  ·  ", faintInk}, {"←→", keyInk}, {" moves along them", faintInk}})
	return []line{slices.Concat(moves, line{{"; all accounts stays put", faintInk}}), moves, which}
}

func comparedShown(configured, first, shown int) string {
	return fmt.Sprintf("accounts %d–%d of %d", first+1, first+shown, configured)
}

func (cp compared) columns() []compareColumn {
	columns := make([]compareColumn, 0, cp.shown+1)
	for i := range cp.shown {
		columns = append(columns, cp.column(cp.first+i))
	}
	columns = append(columns, cp.allColumn())
	for i, s := range cp.laid.slots {
		columns[i].x, columns[i].head, columns[i].width = s.At, s.Size-1, s.Size-1
	}
	if last := len(cp.laid.slots) - 1; last >= 0 {
		columns[last].width = cp.f.Width - columns[last].x
	}
	return columns
}

func (cp compared) column(i int) compareColumn {
	a := cp.accounts[i]
	col := compareColumn{id: a.ID, account: a}
	_, col.known = cp.m.Account(a.ID)
	if col.known && !cp.gone {
		col.note, col.noted = views.TokenNoteOf(a)
	}
	if cp.page != nil {
		if j := slices.IndexFunc(cp.page.Rows, func(r views.AccountsRow) bool { return r.Totals.Account == a.ID }); j >= 0 {
			col.row = cp.page.Rows[j]
		}
	}
	return col
}

func (cp compared) allColumn() compareColumn {
	all := compareColumn{all: true}
	if cp.page != nil {
		all.row = cp.page.All
	}
	return all
}

func (col compareColumn) ink() ink {
	if col.all {
		return strongInk
	}
	return secondaryInk
}

func (cp compared) draw(c *canvas, top int) {
	columns := cp.columns()
	cp.heads(c, top, columns)
	body := cp.rows()
	paged := pagedWhole(body, cp.bodyRows())
	from, to := paged.shown(cp.f.Scroll)
	c.paste(body, from, top+cp.headsOf(columns), to-from)
	c.line(0, cp.f.Height-underView, outOfView(from, paged.content-to, cp.f.edge(), compareOut))
}

func (cp compared) bodyRows() int {
	return max(cp.f.viewRows()-cp.headRows(), 0)
}

func (cp compared) headRows() int {
	return cp.headsOf(cp.columns())
}

func (cp compared) headsOf(columns []compareColumn) int {
	switch {
	case cp.gone:
		return goneHeads
	case slices.ContainsFunc(columns, func(col compareColumn) bool { return col.noted }):
		return compareHeads + 1
	}
	return compareHeads
}

func (cp compared) scrolling(offset int) Scrolling {
	return pagedWhole(cp.rows(), cp.bodyRows()).scrolling(offset)
}

func (cp compared) scrolls() (x, y, width, rows int) {
	return 0, cp.f.top() + cp.headRows(), cp.f.Width, cp.bodyRows()
}

func (cp compared) targets() []Target {
	top := cp.f.top()
	var targets []Target
	columns := cp.columns()
	for _, col := range columns {
		for y := range cp.headsOf(columns) - 1 {
			targets = append(targets, Target{X: col.x, Y: top + y, Width: col.head, On: OnColumn, Account: col.id})
		}
	}
	return targets
}

// Every account's, shown or not, so a column scrolled into view eases from where
// its bar stood. A past period fills them too, so returning to now within the
// ease doesn't raise them from empty.
func (cp compared) filled() map[Ref]float64 {
	filled := make(map[Ref]float64)
	columns := []compareColumn{cp.allColumn()}
	for i := range cp.f.Accounts.Accounts {
		columns = append(columns, cp.column(i))
	}
	for _, col := range columns {
		if g := cp.weekGauge(col); !g.bar.empty {
			filled[g.of] = g.bar.used
		}
	}
	return filled
}

// The cue goes over the focus, so a warning shows through it.
func (cp compared) heads(c *canvas, top int, columns []compareColumn) {
	s := cp.f.Accounts
	rows := cp.headsOf(columns)
	for _, col := range columns {
		c.line(col.x, top, cp.named(col, col.head))
		stands := cp.stands(col, col.head)
		c.line(col.x, top+1, stands)
		if col.noted {
			c.line(col.x, top+2, fitParts(col.head, tokenShortForms(col.note).fitting(col.head)...))
		}
		if s.Focused && s.Focus == col.id {
			for y := range rows - 1 {
				c.surface(col.x, top+y, col.head, hue{token: theme.BgSelection})
			}
		}
		if !cp.gone {
			cp.f.cueState(c, col.id, col.x, top+1, stands.width())
		}
	}
}

func (cp compared) named(col compareColumn, cells int) line {
	if col.all {
		return allAccountsNamed.fit(cells)
	}
	named := accountName{label: name(col.account), primary: col.account.Primary}
	return named.labelIn(min(cells, compareNameMost) - named.marks().width())
}

func (cp compared) stands(col compareColumn, cells int) line {
	switch {
	case cp.gone:
		return nil
	case col.all:
		return countedStates(cp.m.CountStatesOf(cp.f.Accounts.Accounts.IDs()), NumberAccountStates, cells)
	}
	return stateWord(cp.m.StateInAWord(col.id)).fit(cells)
}

func stateWord(s status.AccountState) line {
	word := stateInk(s)
	if s == status.StateOpen {
		word = secondaryInk
	}
	return line{stateMark(s), {" " + s.Word(), word}}.inked()
}

func stateMark(s status.AccountState) span {
	if s == status.StateOpen {
		return span{s.Glyph(), positiveInk}
	}
	return span{s.Glyph(), stateInk(s)}
}

func (cp compared) body(columns []compareColumn) *canvas {
	if cp.page == nil {
		c := newCanvas(cp.f.Width, 1)
		cp.weekUsed(c, 0, columns)
		return c
	}
	groups := cp.groups()
	rows := cp.weekUsedRows() + 1 + len(cp.page.Versions) + groupApart + compareWeeksUnder + groupApart + compareWorthUnder
	for _, g := range groups {
		rows += groupApart + len(g.rows)
	}
	foot := cp.noLongerHere()
	if foot != nil {
		rows += groupApart
	}
	c := newCanvas(cp.f.Width, rows)
	cp.weekUsed(c, 0, columns)
	y := cp.byModel(c, cp.weekUsedRows(), columns)
	y = cp.weeksSection(c, y+groupApart, columns)
	y = cp.worthSection(c, y+groupApart, columns)
	for _, g := range groups {
		y += groupApart
		c.line(0, y, line{{g.name, headingInk}})
		c.heading(y, y+1)
		for _, r := range g.rows {
			y++
			c.line(labelIndent, y, line{{r.label, secondaryInk}})
			for _, col := range columns {
				c.line(col.x, y, fitParts(col.width, periodNumbered(r.said(col).fitting(col.width), col.id, r.label)...))
			}
		}
	}
	if foot != nil {
		cp.drawNoLongerHere(c, y+groupApart, foot)
	}
	return c
}

func (cp compared) noLongerHere() partForms {
	if cp.page == nil || cp.page.NoLongerHere == 0 {
		return nil
	}
	short := "totals include " + prose.Counted(cp.page.NoLongerHere, "account") + " no longer here"
	return partForms{{wordsIn("all accounts' "+short, faintInk)}, {wordsIn(short, faintInk)}}
}

func (cp compared) drawNoLongerHere(c *canvas, y int, foot partForms) {
	cells := cp.f.edge() - labelIndent
	c.line(labelIndent, y, fitParts(cells, foot.fitting(cells)...))
}

func (cp compared) weekUsedRows() int {
	if cp.gone {
		return 0
	}
	return compareByModel
}

func (cp compared) weekUsed(c *canvas, y int, columns []compareColumn) {
	if cp.gone {
		return
	}
	c.line(0, y, weekLabel(cp.f.Period))
	bar := cp.laid.week
	for _, col := range columns {
		g := cp.weekGauge(col)
		g.bar.draw(c, cp.f.Look, col.x, y, bar)
		c.barred(col.x, y, bar, g.of)
		c.right(col.x+bar+1+percentCells, y, g.percentage())
	}
}

func (cp compared) weekGauge(col compareColumn) gauge {
	g := gauge{of: Ref{Account: col.id, Window: cp.week}, bar: usageBar{empty: true}}
	switch {
	case col.all:
		g = allGauge(cp.m, cp.week)
	case col.known:
		g = recordedGauge(col.account, cp.week, cp.now)
	}
	if used, ok := cp.f.Eased[g.of]; ok {
		g.bar.eased = &used
	}
	return g
}

func (cp compared) byModel(c *canvas, y int, columns []compareColumn) int {
	c.line(0, y, compareByModelHead(false))
	versions := cp.page.Versions
	hues := versionHues(versions)
	for _, col := range columns {
		stackedBar(c, cp.f.Look, col.x, y, splitCells(shareAmounts(col.row, versions), cp.laid.share), hues)
	}
	for _, v := range versions {
		y++
		versionHead(c, 0, y, v, cp.laid.labels-versionAt)
		for _, col := range columns {
			var share *float64
			if s, ok := shareOf(col.row, v); ok {
				share = s.Share
			}
			c.rightFit(col.x+percentCells, col.x+col.width, y, periodNumbered(shareParts(share, col.ink()), col.id, shareNamed(v))...)
		}
	}
	return y
}

func versionHead(c *canvas, x, y int, v ledger.Version, cells int) {
	c.text(x+labelIndent, y, "●", versionHue(v).ink())
	c.line(x+versionAt, y, line{{prose.Cut(v.Name, cells), secondaryInk}})
}

func shareOf(row views.AccountsRow, v ledger.Version) (views.ModelShare, bool) {
	i := slices.IndexFunc(row.Totals.ByModel, func(s views.ModelShare) bool { return slices.Contains(v.IDs, s.Model) })
	if i < 0 {
		return views.ModelShare{}, false
	}
	return row.Totals.ByModel[i], true
}

func stackedBar(c *canvas, look Look, x, y int, runs []int, hues []hue) {
	for i, n := range runs {
		glyph, k := "█", hues[i].ink()
		if look.blends() {
			glyph, k = " ", ink{on: hues[i]}
		}
		c.text(x, y, strings.Repeat(glyph, n), k)
		x += n
	}
}

type compareGroup struct {
	name string
	rows []compareRow
}

type compareRow struct {
	label string
	said  func(col compareColumn) partForms
}

func (cp compared) groups() []compareGroup {
	page, names := *cp.page, cp.f.windowNamer(cp.m)
	return []compareGroup{
		{name: "ACTIVITY", rows: []compareRow{
			{"requests", cp.recorded(figureForm(compareColumn.requests))},
			{"sessions served", cp.recorded(figureForm(compareColumn.sessions))},
			{"sessions moved", cp.recorded(compareColumn.moved)},
		}},
		{name: "LIMITS", rows: []compareRow{
			{"limits hit", cp.recorded(func(col compareColumn) partForms { return limitsForms(col.row.Totals, names, col.ink()) })},
			{"at cap or limit", cp.recorded(figureForm(compareColumn.atCap))},
			{"left at its last reset", func(col compareColumn) partForms { return leftForms(col.row, col.ink()) }},
		}},
		{name: "VALUE", rows: []compareRow{
			{"plan", func(col compareColumn) partForms { return planForms(col.row, col.ink()) }},
			{"extra usage", cp.extra},
			{"worth at API prices", cp.recorded(figureForm(compareColumn.worth))},
			{"against its price", cp.recorded(func(col compareColumn) partForms { return againstForms(page, col.row) })},
		}},
	}
}

func (col compareColumn) requests() []part {
	return []part{figureIn(prose.Grouped(col.row.Totals.Requests), col.ink())}
}

func (col compareColumn) sessions() []part {
	return []part{figureIn(prose.Grouped(col.row.Totals.Sessions), col.ink())}
}

func (col compareColumn) moved() partForms {
	return movedForms(col.row.Totals, col.ink())
}

func (col compareColumn) atCap() []part {
	return atCapParts(col.row.Totals, col.ink())
}

func (col compareColumn) worth() []part {
	return worthParts(col.row, col.ink())
}

func figureForm(said func(col compareColumn) []part) func(col compareColumn) partForms {
	return func(col compareColumn) partForms { return partForms{said(col)} }
}

func (cp compared) recorded(said func(col compareColumn) partForms) func(col compareColumn) partForms {
	return func(col compareColumn) partForms {
		if !cp.page.Recorded {
			return partForms{noneOf(noFigure.text, col.ink())}
		}
		return said(col)
	}
}

func (cp compared) extra(col compareColumn) partForms {
	if col.all {
		return extraOfAllForms(cp.m.ExtraOf(cp.f.Accounts.Accounts.IDs()), col.ink())
	}
	if !col.known {
		return partForms{noneOf(noFigure.text, col.ink())}
	}
	return extraForms(col.account, col.ink())
}
