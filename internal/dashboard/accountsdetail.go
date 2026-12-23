package dashboard

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	leastNames   = 14
	mostNames    = 24
	listAt       = 1
	litPastDot   = 2
	rulePastDot  = 5
	panelPastDot = 9
)

const (
	listApart   = 2
	chooseUnder = 3
)

const (
	panelCX      = 12
	latelyBeside = 48
)

const (
	usageUnder        = 2
	windowsApart      = 2
	thisWeekLeastRows = 5
	byModelGap        = 2
	ruleUnder         = 3
	goneRuleUnder     = 2
)

const (
	weeksUnderDays = 3
	factsUnderDays = 5
	oneWeeksRows   = factsUnderDays + 1
)

const (
	detailWorthChart = 6
	detailWorthRows  = detailWorthChart + 2
)

const (
	thisWeekLabels  = 10
	thisWeekFigures = 10
	thisWeekApart   = 1
	headApart       = 3
)

// Two cells fewer than the stack's, so the wide form keeps four weeks at 108
// columns beside THIS WEEK at its widest.
const wideBarLeast = 16

const (
	sessionRows = 4
	sessionLit  = 45
	enterUnder  = 6
	enterIn     = 2
)

const (
	sixWeeks       = 6
	weeksGapMost   = 4
	weeksGapLeast  = 2
	dayCellsWide   = swatchCells
	dayCellsNarrow = 1
)

const (
	detailIndent = iota
	detailNames
	detailToPanel
	detailHeadings
	detailWeeks
	detailWeeksPast
)

const (
	namesNarrowed = 1 + iota
	weeksNarrowed
)

type detailLayout struct {
	list        bool
	names       int
	panel, into int
	dw, gap     int
	weeks       int
	thisWeek    int
}

// The list gives way first, the owner's choice: its names narrow before the weeks
// do, and take their most before the weeks grow.
func (f Frame) detailLaid(m status.Moment) (detailLayout, bool) {
	l := detailLayout{into: panelCX, thisWeek: f.thisWeekCells(m)}
	natural := detailLayout{dw: dayCellsWide, gap: weeksGapMost, weeks: sixWeeks}.weeksCells()
	parts := []flex.Part{
		detailIndent:    {},
		detailNames:     {},
		detailToPanel:   {},
		detailHeadings:  {Least: panelCX, Natural: panelCX},
		detailWeeks:     {Least: weeksLeast(f.usageWide(m).leastCells() + thisWeekApart + l.thisWeek), Natural: natural, Narrows: weeksNarrowed},
		detailWeeksPast: {Grows: true},
	}
	if !f.Accounts.Alone() {
		l.list = true
		parts[detailIndent] = flex.Part{Least: listAt, Natural: listAt}
		parts[detailNames] = flex.Part{Least: leastNames, Natural: mostNames, Narrows: namesNarrowed}
		parts[detailToPanel] = flex.Part{Least: panelPastDot, Natural: panelPastDot}
	}
	s, ok := flex.Lay(f.edge(), parts...)
	room := s[detailWeeks].Size + s[detailWeeksPast].Size
	if l.list {
		l.names = min(f.listNames(), s[detailNames].Size)
		room += s[detailNames].Size - l.names
	}
	l = l.wideWeeks(room, f.Period.Length().WeeksLeast())
	if l.list {
		l.names = min(f.listNames(), l.names+room-l.weeksCells())
		l.panel = l.dotAt() + panelPastDot
	}
	return l, ok
}

func (f Frame) usageWide(m status.Moment) detailUsageRow {
	names := f.windowNames(m)
	return detailUsageRow{bar: wideBarLeast, least: names, names: names, words: usageBlock{width: f.Width}.widestWords()}
}

// Days of either width, as the period picks the width and the form must hold as
// the dial turns.
func weeksLeast(reach int) int {
	room := max(reach-panelCX, 0)
	for !reachesWhateverTheDays(room, reach-panelCX) {
		room++
	}
	return room
}

func reachesWhateverTheDays(room, cells int) bool {
	for _, dw := range []int{dayCellsWide, dayCellsNarrow} {
		if (detailLayout{}).weeksAt(room, dw).weeksCells() < cells {
			return false
		}
	}
	return true
}

func (l detailLayout) wideWeeks(room, least int) detailLayout {
	return l.weeksAt(room, daysFitting(room, least, weeksGapLeast))
}

func (l detailLayout) weeksAt(room, dw int) detailLayout {
	l.dw = dw
	l.weeks = weeksFitting(room, 7*dw, weeksGapLeast)
	l.gap = weeksGapMost
	for l.gap > weeksGapLeast && weeksFitting(room, 7*dw, l.gap) < l.weeks {
		l.gap--
	}
	return l
}

func daysFitting(room, least, gap int) int {
	if weeksFitting(room, 7*dayCellsWide, gap) >= least {
		return dayCellsWide
	}
	return dayCellsNarrow
}

func weeksFitting(room, cells, gap int) int {
	return max((room+gap)/(cells+gap), 0)
}

func (f Frame) listNames() int {
	widest := 0
	for _, a := range f.Accounts.Accounts {
		n := accountName{label: labelled(a.Label, a.ID), primary: a.Primary, unrouted: true}
		widest = max(widest, n.cells(ansi.StringWidth(n.label)))
	}
	return min(max(widest+nameGap, leastNames), mostNames)
}

func (l detailLayout) dotAt() int {
	return listAt + l.names
}

func (l detailLayout) lit() int {
	return l.dotAt() + litPastDot
}

func (l detailLayout) ruleAt() int {
	return l.dotAt() + rulePastDot
}

func (l detailLayout) cx() int {
	return l.panel + l.into
}

func (l detailLayout) step() int {
	return 7*l.dw + l.gap
}

func (l detailLayout) weeksCells() int {
	return max(l.weeks*l.step()-l.gap, 0)
}

func (l detailLayout) edge() int {
	return l.cx() + l.weeksCells()
}

func (l detailLayout) thisWeekAt() int {
	return l.edge() - l.thisWeek
}

// 5 is the peak's cells.
func (l detailLayout) weekBar() int {
	return l.step() - l.gap - 5
}

func (f Frame) detailIn(m status.Moment) (detailLayout, bool) {
	if l, wide := f.detailLaid(m); wide {
		return l, true
	}
	return f.stackLaid(), false
}

// The bars fill alike in either layout, so filled needn't choose one.
func (f Frame) detailForm(doc status.Document, now time.Time) accountsForm {
	chosen := sync.OnceValue(func() accountsForm {
		l, wide := f.detailIn(f.Moment(doc, now))
		if !wide {
			return f.detailStackedBody(doc, now)
		}
		d := f.detailDrawn(doc, now, l)
		return accountsForm{draw: d.draw, scrolling: d.scrolling, scrolls: d.scrolls, targets: d.targets, sessions: d.laidSessions}
	})
	return accountsForm{
		draw:      func(c *canvas, top int) { chosen().draw(c, top) },
		scrolling: func(offset int) Scrolling { return chosen().scrolling(offset) },
		scrolls:   func() (x, y, width, rows int) { return chosen().scrolled(f) },
		targets:   func() []Target { return chosen().targets() },
		filled:    func() map[Ref]float64 { return f.detailDrawn(doc, now, detailLayout{}).filled() },
		sessions:  func() detailSessions { return chosen().sessions() },
	}
}

func (f Frame) detailDays() int {
	if f.held == nil {
		return f.stackLaid().dw
	}
	l, _ := f.detailIn(f.held.Moment())
	return l.dw
}

type detailDrawn struct {
	f        Frame
	m        status.Moment
	l        detailLayout
	gone     bool
	accounts []status.AccountNow
	id       string
	account  status.AccountNow
	known    bool
	page     *views.AccountsPage
	row      views.AccountsRow
	running  []views.Running
	drawn    func() *canvas
}

func (f Frame) detailDrawn(doc status.Document, now time.Time, l detailLayout) detailDrawn {
	m := f.Moment(doc, now)
	d := detailDrawn{f: f, m: m, l: l, gone: f.Dial.Gone(), accounts: m.Configured(f.Accounts.Accounts)}
	if i := slices.IndexFunc(d.accounts, func(a status.AccountNow) bool { return a.ID == f.Accounts.Account() }); i >= 0 {
		d.id, d.account = d.accounts[i].ID, d.accounts[i]
		_, d.known = m.Account(d.id)
		d.running = views.RunningIn(f.running(doc, now), d.id, f.Dial)
	}
	d.page, d.row = pageRowOf(f.Accounts.Page, d.id)
	d.drawn = sync.OnceValue(d.panel)
	return d
}

func pageRowOf(page *views.AccountsPage, id string) (*views.AccountsPage, views.AccountsRow) {
	switch {
	case page == nil:
		return nil, views.AccountsRow{}
	case id == "":
		return page, page.All
	}
	i := slices.IndexFunc(page.Rows, func(r views.AccountsRow) bool { return r.Totals.Account == id })
	if i < 0 {
		return nil, views.AccountsRow{}
	}
	return page, page.Rows[i]
}

var listOut = []outForm{{noun: "account", gap: " · ", inks: keyedOut}, {gap: " · ", inks: keyedOut}}

func (d detailDrawn) draw(c *canvas, top int) {
	panel := d.drawn()
	rows, y := d.f.viewRows(), d.f.Height-underView
	paged := pagedWhole(panel, rows)
	from, to := paged.shown(d.f.Scroll)
	c.paste(panel, from, top, to-from)
	c.line(d.l.panel, y, outOfView(from, paged.content-to, d.f.edge()-d.l.panel, compareOut))
	if !d.l.list {
		return
	}
	d.list(c.within(bounds{y: top, width: d.l.ruleAt() + 1, rows: rows}), top, rows)
	first, shown := d.listShown()
	c.line(listAt, y, outOfView(first, len(d.f.Accounts.Accounts)-first-shown, d.l.ruleAt()-listAt, listOut...))
}

func (d detailDrawn) scrolling(offset int) Scrolling {
	return pagedWhole(d.drawn(), d.f.viewRows()).scrolling(offset)
}

func (d detailDrawn) laidSessions() detailSessions {
	var laid detailSessions
	if len(d.running) > 0 {
		laid = d.sessionsAt(d.latelyAt())
	}
	laid.paged = pagedWhole(d.drawn(), d.f.tabViewRows())
	return laid
}

// The rows are in the order they're revealed: the session selected last, so it
// shows at any height.
func (d detailDrawn) sessionsAt(y int) detailSessions {
	selected := d.selected()
	first, _ := sessionsScrolled(len(d.running), selected)
	return detailSessions{rows: []int{y + enterUnder, y, y + 1 + selected - first}, selected: d.running[selected].Session}
}

func (d detailDrawn) scrolls() (x, y, width, rows int) {
	return d.l.panel, d.f.top(), d.f.Width - d.l.panel, d.f.viewRows()
}

func (d detailDrawn) windows() []shownWindow {
	return d.f.listedWindows(d.m)
}

// Over every window that may be listed, so the row doesn't move as the windows
// shown change.
func (f Frame) windowNames(m status.Moment) int {
	names := 0
	for _, w := range usageWindows(m.Reported(), f.windowNamer(m)) {
		names = max(names, ansi.StringWidth(status.Short(w.name)))
	}
	return names
}

func (d detailDrawn) windowNames() int {
	return d.f.windowNames(d.m)
}

func (d detailDrawn) byModelAt() int {
	at := d.usageAt()
	if d.gone {
		return at
	}
	return max(at+len(d.windows())*windowsApart-1, at+d.thisWeekRows()) + byModelGap
}

func (d detailDrawn) usageAt() int {
	return len(d.noteLines(d.f.edge()-d.noteAt())) + usageUnder
}

func (d detailDrawn) noteLines(width int) []line {
	if d.id == "" || !d.known || d.gone {
		return nil
	}
	note, noted := views.TokenNoteOf(d.account)
	return tokenNoteLines(note, noted, width)
}

func (d detailDrawn) noteAt() int {
	return d.standsAt() + stateWordsAt
}

func (d detailDrawn) standsAt() int {
	return d.l.panel + d.headName().width() + headApart
}

func (d detailDrawn) headName() line {
	if d.id == "" {
		return allAccountsNamed
	}
	return listName(d.account).said(d.f.edge() - d.l.panel)
}

func (d detailDrawn) versionLines() []line {
	if d.page == nil {
		return nil
	}
	return versionsOver(versionsUsed(d.row, d.page.Versions), d.byModelCells())
}

func (d detailDrawn) byModelCells() int {
	if d.gone {
		return d.thisWeekTitleAt() - thisWeekApart - d.l.cx()
	}
	return d.l.weeksCells()
}

func (d detailDrawn) underModels() int {
	return d.byModelAt() + max(len(d.versionLines())-1, 0)
}

func (d detailDrawn) ruleRow() int {
	if d.gone {
		return max(d.underModels()+1, d.byModelAt()+d.thisWeekRows()) + goneRuleUnder
	}
	return d.underModels() + ruleUnder
}

func (d detailDrawn) latelyAt() int {
	return d.worthAt() + detailWorthRows + 1
}

func (d detailDrawn) panel() *canvas {
	c := growing(d.f.Width)
	d.head(c, 0)
	usage := d.usageAt()
	if !d.gone {
		d.usage(c, usage)
	}
	if d.page != nil {
		d.thisWeek(c, usage)
		d.byModel(c, d.byModelAt())
		d.rule(c, d.ruleRow())
		c.heading(d.ruleRow(), d.weeksAt())
		d.weeksSection(c, d.weeksAt())
		d.worth(c, d.worthAt())
	}
	y, x := d.latelyAt(), d.l.cx()
	if len(d.running) == 0 {
		c.line(d.l.panel, y, line{{"LATELY", headingInk}})
		d.lately(c, y, x, d.f.edge()-x)
		return c
	}
	d.sessions(c, y)
	x = d.l.panel + latelyBeside
	c.line(x, y, line{{"LATELY", headingInk}})
	d.lately(c, y+1, x, d.f.edge()-x)
	return c
}

func (d detailDrawn) head(c *canvas, y int) {
	c.line(d.l.panel, y, d.headName())
	if d.gone {
		return
	}
	d.stands(c, d.standsAt(), y, false)
	x := d.noteAt()
	for i, l := range d.noteLines(d.f.edge() - x) {
		c.line(x, y+1+i, l)
	}
}

func (d detailDrawn) stands(c *canvas, x, y int, short bool) {
	switch {
	case d.id == "":
		c.line(x, y, countedStates(d.m.CountStatesOf(d.f.Accounts.Accounts.IDs()), NumberAccountStates, d.f.edge()-x))
	case !d.known:
		c.line(x, y, stateWord(status.StateNotRead).fit(d.f.edge()-x))
	default:
		end := c.line(x, y, standingWords(d.account.Headed(), short, d.f.edge()-x))
		d.f.cueState(c, d.id, x, y, end-x)
	}
}

func (d detailDrawn) usage(c *canvas, y int) {
	c.line(d.l.panel, y, line{{"USAGE", headingInk}})
	c.heading(y, y+1)
	b := usageBlock{width: d.f.Width, look: d.f.Look}
	end := d.l.thisWeekAt() - thisWeekApart
	l, _ := d.f.usageWide(d.m).laid(end - d.l.panel)
	for i, w := range d.windows() {
		row := y + 1 + i*windowsApart
		c.line(d.l.panel, row, line{{prose.Cut(status.Short(w.name), l.names), dimInk}})
		b.gauge(c, d.gauge(w.key).besideLabel(), d.l.panel+l.at, row, l.bar, end)
	}
}

func (d detailDrawn) gauge(key string) gauge {
	switch {
	case d.id == "":
		return d.f.overviewGauge(allGauge(d.m, key), false)
	case !d.known:
		return gauge{of: Ref{Account: d.id, Window: key}, bar: usageBar{empty: true}}
	}
	return d.f.overviewGauge(accountGauge(d.account, key, d.m.Now), false)
}

func allGauge(m status.Moment, key string) gauge {
	g := gauge{of: Ref{Window: key}, all: true, bar: usageBar{empty: true}}
	all := m.All().Windows
	if i := slices.IndexFunc(all, func(w status.AllWindowNow) bool { return w.Key == key }); i >= 0 {
		w := all[i]
		g.bar = usageBar{used: w.Used, capAt: 1, pace: w.Pace, stale: w.Stale}
		g.words = poolWords(w.Room, w.Of, false)
	}
	return g
}

func (d detailDrawn) extra() status.AllExtra {
	if d.id == "" {
		return d.m.ExtraOf(d.f.Accounts.Accounts.IDs())
	}
	return d.m.ExtraOf([]string{d.id})
}

func (d detailDrawn) byModel(c *canvas, y int) {
	c.line(d.l.panel, y, line{{"BY MODEL", headingInk}})
	versions := d.page.Versions
	stackedBar(c, d.f.Look, d.l.cx(), y, splitCells(shareAmounts(d.row, versions), d.byModelCells()), versionHues(versions))
	for i, l := range d.versionLines() {
		c.line(d.l.cx(), y+1+i, l)
	}
}

const everyEvent = math.MaxInt

// A past period's events are never fresh: their ids, read back, may match other
// events of now's.
func (d detailDrawn) lately(c *canvas, y, x, words int) {
	sentences := d.latelySentences()
	if len(sentences) == 0 {
		c.line(x, y, d.latelyQuiet().fit(d.f.edge()-x))
		return
	}
	for i, l := range accountLatelyLines(d.m, sentences, words) {
		end := c.line(x, y+i, l.fit(d.f.edge()-x))
		if !d.gone {
			d.f.freshen(c, sentences[i].ID, x, y+i, end)
		}
	}
}

func (d detailDrawn) latelySentences() []views.Sentence {
	if d.gone {
		return d.f.Accounts.Lately
	}
	return views.AccountLately(d.m, d.id, everyEvent, d.f.sessionDirs())
}

func (d detailDrawn) latelyQuiet() line {
	switch {
	case !d.gone:
		return d.f.quiet(d.m)
	case d.f.Accounts.LatelyHeld:
		return nothingLately
	}
	return nil
}

func accountLatelyLines(m status.Moment, sentences []views.Sentence, words int) []line {
	lines := latelyLeads(m, sentences)
	for i, s := range sentences {
		var told line
		for _, p := range slices.Concat(s.Full.Subject, s.Full.Words, s.Full.Object, s.Full.Rest) {
			said := span{p.Text, mutedInk}
			if p.Kind == status.PartAccount {
				said = detailNamed(m, p.Text)
			}
			told = append(told, said)
		}
		lines[i] = append(lines[i], told.fit(words)...)
	}
	return lines
}

func detailNamed(m status.Moment, id string) span {
	return span{named(m, id), namedInk(m.Named(id))}
}

func namedInk(n status.AccountName) ink {
	if n.Other {
		return faintInk
	}
	return mutedInk
}

func (d detailDrawn) sessions(c *canvas, y int) {
	x := d.l.panel
	c.line(x, y, line{panelHeading("SESSIONS", d.f.Accounts.sessionsFocused()), {"  now", faintInk}})
	c.heading(y, y+1)
	selected := d.selected()
	first, shown := sessionsScrolled(len(d.running), selected)
	for i, r := range d.running[first : first+shown] {
		d.session(c, r, x, y+1+i, first+i == selected)
	}
	if more := len(d.running) - first - shown; more > 0 {
		c.line(x+enterIn, y+1+shown, outOfView(0, more, sessionLit, runningOut))
	}
	opens := d.running[selected].Session
	c.line(x+enterIn, y+enterUnder, line{{"enter", keyInk}, {" opens " + status.ShownID(opens) + "'s page", mutedInk}})
}

func (d detailDrawn) selected() int {
	ids := make([]string, len(d.running))
	for i, r := range d.running {
		ids[i] = r.Session
	}
	return max(slices.Index(ids, d.f.Accounts.Selection(ids)), 0)
}

func sessionsScrolled(n, selected int) (first, shown int) {
	if n <= sessionRows {
		return 0, n
	}
	first = min(max(selected-(sessionRows-2), 0), n-sessionRows)
	if first == n-sessionRows {
		return first, sessionRows
	}
	return first, sessionRows - 1
}

func (d detailDrawn) session(c *canvas, r views.Running, x, y int, selected bool) {
	now := d.m.Now
	busy := r.Activity.Busy(now)
	dot, id, doing := span{"○", dimInk}, ink{token: theme.TextMuted, bold: true}, dimInk
	if busy {
		dot, id, doing = span{"●", positiveInk}, titleInk, nameInk
	}
	seen := runningSeen(r.Activity.LastSeen, now)
	named := sessionIn(r.Session, r.Dir, id, idDirCells)
	c.line(x+2, y, slices.Concat(line{dot, spaces(1)}, named, line{
		spaces(idDirCells - named.width() + 2),
		{padded(prose.Cut(r.Family, 8), 8), secondaryInk},
		{padded(r.Activity.Short(), 9), asKnown(r.Activity, doing)},
		{fmt.Sprintf("%3s", seen), dimInk},
	}))
	if selected {
		c.line(x, y, line{{"▸", keyInk}})
		chosenRow(c, x-1, y, sessionLit, d.f.Accounts.sessionsFocused())
	}
}

func panelHeading(name string, focused bool) span {
	if focused {
		return span{name, titleInk}
	}
	return span{name, headingInk}
}

func chosenRow(c *canvas, x, y, width int, focused bool) {
	if focused {
		c.surfaceUnder(x, y, width, hue{token: theme.BgSelection})
		return
	}
	c.emboldened(x, y, width)
}

func (d detailDrawn) list(c *canvas, top, rows int) {
	d.listRow(c, top, allAccountsNamed, d.id == "")
	first, shown := d.listShown()
	y := top
	for _, a := range d.accounts[first : first+shown] {
		y += listApart
		if !d.gone {
			c.line(d.l.dotAt(), y, line{stateMark(d.m.StateInAWord(a.ID))})
		}
		d.listRow(c, y, listName(a).line(d.l.names), a.ID == d.id)
		if !d.gone {
			d.f.cueState(c, a.ID, d.l.dotAt(), y, 1)
		}
	}
	c.line(listAt, y+chooseUnder, line{{"↑↓", keyInk}, {" choose", dimInk}})
	for row := range rows {
		c.line(d.l.ruleAt(), top+row, line{{"│", borderInk}})
	}
}

// Bold alone barely shows on a bold name, so ▸ marks the chosen row while the
// list lacks the focus.
func (d detailDrawn) listRow(c *canvas, y int, name line, chosen bool) {
	c.line(listAt, y, name)
	if !chosen {
		return
	}
	focused := !d.f.Accounts.sessionsFocused()
	if !focused {
		c.line(listAt-1, y, line{{"▸", keyInk}})
	}
	chosenRow(c, 0, y, d.l.lit(), focused)
}

func (d detailDrawn) listShown() (first, shown int) {
	return d.f.DetailListScroll(d.id), listScrolling(len(d.f.Accounts.Accounts), d.f.viewRows()).Page
}

func listScrolling(n, rows int) Scrolling {
	page := min(max((rows-1-chooseUnder)/listApart, 1), n)
	return Scrolling{Most: n - page, Page: page}
}

func (f Frame) DetailListScroll(id string) int {
	configured := f.Accounts.Accounts
	i := slices.IndexFunc(configured, func(a config.Account) bool { return a.ID == id })
	return listScrolling(len(configured), f.viewRows()).revealing(f.Accounts.ListScroll, i)
}

func listName(a status.AccountNow) accountName {
	return accountName{label: name(a), primary: a.Primary, unrouted: true}
}

var allAccountsNamed = line{{"all accounts", strongInk}}

func (d detailDrawn) targets() []Target {
	return append(d.listTargets(), d.sessionTargets()...)
}

func (d detailDrawn) listTargets() []Target {
	if !d.l.list {
		return nil
	}
	top := d.f.top()
	targets := []Target{{X: 0, Y: top, Width: d.l.lit(), On: OnAccount}}
	first, shown := d.listShown()
	for i, a := range d.f.Accounts.Accounts[first : first+shown] {
		targets = append(targets, Target{X: 0, Y: top + (i+1)*listApart, Width: d.l.lit(), On: OnAccount, Account: a.ID})
	}
	return targets
}

func (d detailDrawn) sessionTargets() []Target {
	if len(d.running) == 0 {
		return nil
	}
	top := d.f.top()
	from, to := pagedWhole(d.drawn(), d.f.viewRows()).shown(d.f.Scroll)
	at := d.latelyAt() + 1 - from
	first, shown := sessionsScrolled(len(d.running), d.selected())
	var targets []Target
	for i, r := range d.running[first : first+shown] {
		if y := at + i; y >= 0 && y < to-from {
			targets = append(targets, Target{X: max(d.l.panel-1, 0), Y: top + y, Width: sessionLit, On: OnSession, Session: r.Session})
		}
	}
	return targets
}

// Every account's, whichever is chosen, so a bar chosen between reads eases from
// where it stood.
func (d detailDrawn) filled() map[Ref]float64 {
	filled := windowsFilled(d.m, func(w status.WindowNow) bool { return !drawsEmpty(w) })
	for _, w := range d.m.All().Windows {
		filled[Ref{Window: w.Key}] = w.Used
	}
	return filled
}
