package dashboard

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	wordsGap      = 2
	pinnedApart   = 3
	sessionsApart = 3
)

// wordsMost is what the words had at 173 columns before they flexed, so those
// rows read as they did.
const (
	wordsLeast = 20
	wordsMost  = 61
	traceLeast = 24
)

// narrowTail leaves an account's two-row trace room for its sessions and rate
// after it.
const narrowTail = 20

const (
	rowNames = iota
	rowWords
	rowSessions
	rowTrace
	rowTracePast
	rowTail
)

// The words' natural is the trace's least, so the two stand level before they
// share, the odd cell the trace's. Past wordsMost the trace grows in the part
// after it, which has no most.
func routingParts(names int) []flex.Part {
	sessions := sessionsCells()
	return []flex.Part{
		rowNames:     {Least: names, Natural: names},
		rowWords:     {Least: wordsLeast, Natural: traceLeast, Most: wordsMost, Grows: true},
		rowSessions:  {Least: sessions, Natural: sessions, Gap: wordsGap},
		rowTrace:     {Least: traceLeast, Natural: traceLeast, Most: wordsMost, Grows: true, Odd: true, Gap: sessionsApart},
		rowTracePast: {Grows: true},
		rowTail:      {Least: traceTail, Natural: traceTail},
	}
}

type routingColumns struct {
	oneRow            bool
	names, words      int
	sessions          int
	traceShare        int
	trace, traceCells int
}

func (f Frame) routingColumns(m status.Moment) routingColumns {
	return routingColumnsOf(f.Width, nameColumn(namesOf(m), f.Width))
}

func (c routingColumns) nameStart() int {
	if c.oneRow {
		return 0
	}
	return 1
}

func routingColumnsOf(width, names int) routingColumns {
	s, oneRow := flex.Lay(width, routingParts(names)...)
	if !oneRow {
		return routingColumns{names: names, traceShare: names, trace: names, traceCells: width - narrowTail - names}
	}
	t, _ := flex.Lay(s[rowTrace].Size+s[rowTracePast].Size, traceParts()...)
	return routingColumns{
		oneRow: true, names: names, words: s[rowWords].Size, sessions: s[rowSessions].At,
		traceShare: s[rowTrace].At, trace: s[rowTrace].At + t[traceDrawn].At, traceCells: t[traceDrawn].Size,
	}
}

const (
	traceCeded = iota
	traceDrawn
)

// An account's row starts its trace past dirRoom too, so it lines up with
// SESSIONS', whose trace gives up a session's directory cells before the
// reason it is there.
func traceParts() []flex.Part {
	return []flex.Part{
		traceCeded: {Natural: dirRoom, Narrows: 1},
		traceDrawn: {Least: traceLeast, Natural: traceLeast, Grows: true},
	}
}

// The column is held at a one-digit count's cells.
func sessionsCells() int {
	return ansi.StringWidth(sessionsSpan(0).text)
}

var pinnedSpan = span{"● pinned", ink{token: theme.AccentKey}}

const routingCaption = "requests a minute, last 30 minutes"

type accountRouting struct {
	id       string
	name     accountName
	standing status.Routing
	pinned   bool
	sessions int
	trace    views.Trace
	faded    bool
}

type routingTable struct {
	accounts     []accountRouting
	states       status.StateCounts
	poolSessions int
	poolTrace    views.Trace
	columns      routingColumns
	now          time.Time
}

func (f Frame) routingTableOf(doc status.Document, now time.Time) routingTable {
	m := f.Moment(doc, now)
	names := namesOf(m)
	t := routingTable{columns: f.routingColumns(m), now: now}
	var running map[string]int
	if f.Sessions != nil {
		running = views.RunningCounts(f.running(doc, now))
	}
	var pooled []status.AccountNow
	for i, a := range m.Accounts {
		r := accountRouting{
			id: a.ID, name: names[i], standing: a.Routing, pinned: a.Pinned,
			sessions: views.SessionsOn(a, running), trace: f.Traces.Accounts[a.ID], faded: a.OutOfPool,
		}
		t.accounts = append(t.accounts, r)
		if a.InPool {
			pooled = append(pooled, a)
		}
	}
	t.states = status.CountStates(pooled)
	t.poolSessions, t.poolTrace = views.PoolSessions(m, running), f.Traces.Pool(m)
	return t
}

func (f Frame) routingBesideUsage() bool {
	return f.By == ByAccount && f.Width >= besideWidth && f.Sections.Has(SectionUsage) && f.Sections.Has(SectionRouting)
}

func (f Frame) besideUsage(doc status.Document, now time.Time) func(c *canvas, at blocksBeside) {
	if !f.routingBesideUsage() {
		return nil
	}
	routing := sync.OnceValue(func() routingTable { return f.routingTableOf(doc, now) })
	return func(c *canvas, at blocksBeside) { f.routingBeside(c, routing(), at) }
}

// At size 1 it's a row an account and the caption, a+3 rows; at size 2, two
// rows of trace and a blank row an account, 3a+2.
func (f Frame) routingSection(doc status.Document, now time.Time) section {
	m := f.Moment(doc, now)
	if f.routingBesideUsage() {
		return routingAside(m)
	}
	a, columns := len(m.Accounts), f.routingColumns(m)
	least, most := a+3, 3*a+2
	if !columns.oneRow {
		least, most = 3*a+1, 3*a+1
	}
	t := sync.OnceValue(func() routingTable { return f.routingTableOf(doc, now) })
	s := section{
		Section: SectionRouting, least: least, most: most,
		description: func(cells int) line { return routingMode(m, cells) },
		folded:      oneForm(func() line { return modeAlone(m) }),
	}
	return s.namedFrom(func(bounds) int { return columns.nameStart() }, func(c *canvas, body bounds, at int) {
		f.drawRouting(c, t(), body, at)
	})
}

// routingAside draws nothing itself: USAGE's draw calls routingBeside where
// its blocks lie.
func routingAside(m status.Moment) section {
	mode := oneForm(func() line { return modeAlone(m) })
	return section{
		Section: SectionRouting, description: mode, folded: mode,
		draw:    func(*canvas, bounds) {},
		targets: func(bounds) []Target { return nil },
	}
}

// It measures with the time at prose.DatedWidth, so a pin set today says as
// much as one set on an earlier day.
func routingMode(m status.Moment, cells int) line {
	mode := modeAlone(m)
	if !m.Routed || m.Pin.IsZero() {
		return mode
	}
	back := line{spaces(3), {"p", keyInk}, {" back to auto", faintInk}}
	var since line
	widest := mode.width() + back.width()
	if !m.Pin.Since.IsZero() {
		since = line{{pinnedSince + prose.Dated(m.Now, m.Pin.Since), dimInk}}
		widest += len(pinnedSince) + prose.DatedWidth()
	}
	if widest > cells {
		return mode
	}
	return slices.Concat(mode, since, back)
}

const pinnedSince = " since "

func modeAlone(m status.Moment) line {
	switch {
	case !m.Routed:
		return nil
	case m.Pin.IsZero():
		return line{{"auto", strongInk}}
	}
	return line{{"pinned to " + names(m, m.Pin.Accounts), alertInk}}
}

func (f Frame) drawRouting(c *canvas, t routingTable, body bounds, namesFrom int) {
	if !t.columns.oneRow {
		for i, r := range t.accounts {
			f.narrowRouting(c, t, r, body.y+3*i, namesFrom)
		}
		return
	}
	rows, step := 1, 1
	if routingSized(len(t.accounts), body) {
		rows, step = 2, 3
	}
	for i, r := range t.accounts {
		f.wideRouting(c, t, r, body.y+step*i, rows, namesFrom)
	}
	c.line(t.columns.traceShare, body.y+step*(len(t.accounts)-1)+rows, line{{routingCaption, faintInk}}.fit(f.Width-t.columns.traceShare))
}

func routingSized(a int, body bounds) bool {
	return body.rows >= 3*a
}

func (f Frame) wideRouting(c *canvas, t routingTable, r accountRouting, y, rows, namesFrom int) {
	at := t.columns
	c.line(namesFrom, y, r.name.lineFrom(at.names, namesFrom))
	words, pinned := rowState(r, at.words)
	if pinned {
		c.line(at.sessions-pinnedApart-pinnedCells(), y, line{pinnedSpan})
	}
	f.drawStanding(c, r, at.names, y, words)
	c.line(at.sessions, y, line{r.sessionsCounted()})
	trace := bounds{x: at.trace, y: y, width: at.traceCells, rows: rows}
	f.drawTrace(c, r.trace, t.now, trace, r.faded)
	c.right(f.rateEdge(trace), y+rows-1, line{r.rate(t.now)})
}

func (f Frame) narrowRouting(c *canvas, t routingTable, r accountRouting, y, namesFrom int) {
	c.line(namesFrom, y, r.name.lineFrom(t.columns.names, namesFrom))
	end := f.Width
	if r.pinned {
		end = c.right(f.Width, y, line{pinnedSpan})
	}
	at := t.columns
	f.drawStanding(c, r, at.names, y, standingWords(saidBeside(r.standing, r.pinned), true, end-wordsGap-at.names))
	trace := bounds{x: at.trace, y: y + 1, width: at.traceCells, rows: 1}
	f.drawTrace(c, r.trace, t.now, trace, r.faded)
	c.right(f.rateEdge(trace), y+1, line{r.sessionsCounted(), spaces(2), r.rate(t.now)})
}

func (f Frame) drawStanding(c *canvas, r accountRouting, x, y int, words line) {
	end := c.line(x, y, words)
	f.cueStanding(c, r.id, x, y, end-x)
}

// A model's own lead, wider than wordsLeast, is cut until the words reach its
// width. ● pinned shows only where the words beside it keep their lead and any
// time, so a wider row never says less.
func rowState(r accountRouting, cells int) (line, bool) {
	words, _ := rowStanding(r.standing, cells)
	if !r.pinned {
		return words, false
	}
	beside, said := cells-pinnedCells()-pinnedApart, saidBeside(r.standing, true)
	marked, markedTimed := rowStanding(said, beside)
	if standingLeads(said, false).width() > beside || (said.Timed() && !markedTimed) {
		return words, false
	}
	return marked, true
}

func saidBeside(r status.Routing, marked bool) status.Routing {
	if marked {
		return r.Unpinned()
	}
	return r
}

func pinnedCells() int {
	return line{pinnedSpan}.width()
}

type rowForm struct {
	words line
	timed bool
}

// No form is wider than the one before, so the first to fit is the widest; of two
// as wide, the words come first.
func rowForms(r status.Routing) []rowForm {
	var forms []rowForm
	for n := len(r.Clauses); n >= 0; n-- {
		cut := r
		cut.Clauses = r.Clauses[:n]
		forms = append(forms, rowForm{standingWords(cut, false, math.MaxInt), r.Timed() && n > 0})
	}
	forms = append(forms, rowForm{standingWords(r, true, math.MaxInt), r.Timed() && len(r.Short) > 1})
	slices.SortStableFunc(forms, func(a, b rowForm) int { return cmp.Compare(b.words.width(), a.words.width()) })
	return forms
}

func rowStanding(r status.Routing, width int) (line, bool) {
	forms := rowForms(r)
	if i := slices.IndexFunc(forms, func(f rowForm) bool { return f.words.width() <= width }); i >= 0 {
		return forms[i].words, forms[i].timed
	}
	return forms[len(forms)-1].words.fit(width), false
}

func standingWords(r status.Routing, short bool, width int) line {
	parts := standingParts(r, short)
	if len(parts) == 0 {
		return nil
	}
	words := standingLead(r.Kind, parts[0])
	for _, clause := range parts[1:] {
		more := append(slices.Clone(words), span{" · " + clause, mutedInk})
		if more.width() > width {
			break
		}
		words = more
	}
	return words.fit(width)
}

func standingParts(r status.Routing, short bool) []string {
	if short {
		return r.Short
	}
	return slices.Concat([]string{r.Says}, r.Clauses)
}

func standingLeads(r status.Routing, short bool) line {
	if parts := standingParts(r, short); len(parts) > 0 {
		return standingLead(r.Kind, parts[0])
	}
	return nil
}

func standingLead(kind status.RoutingKind, says string) line {
	if kind == status.RoutingOpen || kind == status.RoutingNext {
		return line{{kind.Glyph(), positiveInk}, {" " + says, secondaryInk}}
	}
	return line{{kind.Glyph() + " " + says, routingInk(kind)}}
}

func routingInk(kind status.RoutingKind) ink {
	switch kind {
	case status.RoutingTokenless, status.RoutingLimited, status.RoutingLapsed, status.RoutingRefused, status.RoutingUnreadable:
		return errorInk
	case status.RoutingModelLimited, status.RoutingModelRefused, status.RoutingCapped, status.RoutingCappedPinned, status.RoutingModelCapped, status.RoutingPressed:
		return warningInk
	case status.RoutingUnread, status.RoutingIdle:
		return dimInk
	default:
		return secondaryInk
	}
}

func (f Frame) cueStanding(c *canvas, id string, x, y, width int) {
	if fade, ok := f.Changed[id]; ok {
		cue(c, f.Look, x, y, width, fade)
	}
}

func cue(c *canvas, look Look, x, y, width int, fade float64) {
	c.surface(x, y, width, hue{token: theme.BgAttention, fade: fade})
	c.cued(x, y, width)
	if !look.coloured {
		c.emboldened(x, y, width)
	}
}

func (r accountRouting) sessionsCounted() span {
	return sessionsSpan(r.sessions).numbered(Number{Kind: NumberSessions, Account: r.id})
}

func (r accountRouting) rate(now time.Time) span {
	return traceRate(r.trace, now, r.faded).numbered(Number{Kind: NumberRate, Account: r.id})
}

func sessionsSpan(n int) span {
	k := mutedInk
	if n == 0 {
		k = faintInk
	}
	return span{prose.Counted(n, "session"), k}
}

// A block with id "" is the pool's.
type blocksBeside struct {
	x      int
	blocks []rowAt
}

func (f Frame) routingBeside(c *canvas, t routingTable, at blocksBeside) {
	for i, block := range at.blocks {
		rows := besideRows(block.rows, at.ruled(i))
		for i := range rows {
			rows[i] += block.y
		}
		if i := slices.IndexFunc(t.accounts, func(r accountRouting) bool { return r.id == block.id }); i >= 0 {
			f.besideAccount(c, t, t.accounts[i], at.x, rows)
			continue
		}
		f.besidePool(c, t, at.x, rows)
	}
}

func (f Frame) besideAccount(c *canvas, t routingTable, r accountRouting, x int, rows []int) {
	said := saidBeside(r.standing, r.pinned && len(rows) > 1)
	drawLines(rows,
		func(y int) { f.drawStanding(c, r, x, y, standingWords(said, false, f.Width-wordsGap-x)) },
		func(y int) { c.line(x, y, besideSessions(r)) },
		func(y int) {
			trace := f.besideTrace(x, y)
			f.drawTrace(c, r.trace, t.now, trace, r.faded)
			c.right(f.rateEdge(trace), y, line{r.rate(t.now)})
		})
}

func (f Frame) besidePool(c *canvas, t routingTable, x int, rows []int) {
	drawLines(rows,
		func(y int) { c.line(x, y, countedStates(t.states, NumberStates, f.Width-wordsGap-x)) },
		func(y int) {
			c.line(x, y, line{sessionsSpan(t.poolSessions).numbered(Number{Kind: NumberSessions})})
		},
		func(y int) {
			trace := f.besideTrace(x, y)
			f.drawCells(c, t.poolTrace.Cells(trace.width, t.now), trace, false)
			c.right(f.rateEdge(trace), y, line{rateOf(t.poolTrace.Rate(t.now), false).numbered(Number{Kind: NumberRate})})
		})
}

func drawLines(rows []int, lines ...func(y int)) {
	for i, y := range rows {
		lines[i](y)
	}
}

func (f Frame) besideTrace(x, y int) bounds {
	return bounds{x: x, y: y, width: f.Width - traceTail - x, rows: 1}
}

func (at blocksBeside) ruled(i int) bool {
	if i+1 == len(at.blocks) {
		return false
	}
	block, next := at.blocks[i], at.blocks[i+1]
	return next.id == "" && next.y == block.y+block.rows+1
}

var besideParts = []flex.Part{
	{Least: 1, Natural: 1},
	{Least: 1, Natural: 1, Leaves: 1},
	{Least: 1, Natural: 1},
	{Least: 1, Natural: 1, Leaves: 1},
	{Least: 1, Natural: 1},
}

// besideRows leaves off a line past the row after the block, which is the next
// block's, and on that row too where it's the pool's rule.
func besideRows(rows int, ruled bool) []int {
	s, _ := flex.Lay(rows, besideParts...)
	lines := []int{s[0].At, s[2].At, s[4].At}
	last := rows
	if ruled {
		last--
	}
	return slices.DeleteFunc(lines, func(down int) bool { return down > last })
}

func besideSessions(r accountRouting) line {
	if !r.pinned {
		return line{r.sessionsCounted()}
	}
	return line{pinnedSpan, {"  ·  ", faintInk}, r.sessionsCounted()}
}

func countedStates(counts status.StateCounts, kind NumberKind, width int) line {
	var counted line
	for _, c := range counts {
		counted = joined(span{" · ", faintInk}, counted, line{statesCounted(c.N, c.State.Word(), stateInk(c.State), kind)})
	}
	if counted.width() <= width {
		return counted
	}
	open, of := counts.OpenOf()
	return line{statesCounted(open, fmt.Sprintf("of %d open", of), secondaryInk, kind)}.fit(width)
}

func stateInk(s status.AccountState) ink {
	switch s {
	case status.StatePressure, status.StateAtCap:
		return warningInk
	case status.StateLimit, status.StateRefused, status.StateLapsed:
		return errorInk
	case status.StateNotRead:
		return dimInk
	}
	return secondaryInk
}

func statesCounted(n int, words string, k ink, kind NumberKind) span {
	return span{fmt.Sprintf("%d %s", n, words), k}.numbered(Number{Kind: kind, Of: words})
}
