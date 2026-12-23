package watch

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

// A zero from, and nil events, found or held, change nothing.
type logGrown struct {
	read   views.LogRead
	from   views.LedgerDay
	events *views.EventsRead
	found  *views.EventsFiled
	totals []views.DayTotals
	// The sessions its lines wanted that the store lacked, read whole, for the
	// watch's store to take in.
	held *views.HeldSessions
	logBounds
}

// A read of the tail that gained nothing must change neither this nor changes, or
// each look would build the Log afresh.
func (g logGrown) lines(held views.LogRead) bool {
	return !g.read.Same(held) || len(g.totals) > 0 || !g.from.Start.IsZero() || g.oldest != nil
}

func (g logGrown) changes(held views.LogRead) bool {
	return g.lines(held) || g.events != nil || g.found != nil || g.filed != nil
}

type logBounds struct {
	// nil if it couldn't be told, err saying why.
	oldest, filed *views.OldestDay
	err           error
	asked         string
}

type logReaders struct {
	// The whole ledger, which pool narrows to the pool shown. filed is the pool's
	// already.
	ledger views.Ledger
	pool   views.PoolRead
	filed  views.Events
	prices ledger.Table
	keep   time.Duration
}

func (m Model) logReaders() logReaders {
	return logReaders{ledger: m.cfg.Ledger, pool: m.cfg.PoolRead, filed: m.cfg.Events, prices: m.cfg.Prices, keep: m.cfg.LedgerKeep}
}

func (r logReaders) totalsOn(dates []string, now time.Time) []views.DayTotals {
	return views.TotalsOn(r.pool.Dates(r.ledger), dates, now, r.prices)
}

func (r logReaders) sessions() views.Ledger {
	return r.pool.Ledger(r.ledger)
}

func (m Model) ledgerSessions() views.Ledger {
	return m.logReaders().sessions()
}

type logReadMsg struct {
	grown logGrown
	// What the read that opens the Log found for the tail's other readers.
	tailed *tailedMsg
	// The read held when a refilter's was asked: nil for any other.
	refiltered *views.LogGen
}

// A guard only. Nothing changes the Log's read while another for it is under way,
// so only a message a test holds back gets here.
func (msg logReadMsg) dropped(read views.LogRead) bool {
	return msg.refiltered != nil && *msg.refiltered != read.Gen()
}

// One read of the ledger at a time, in this order; what else is wanted waits for
// it to land. A session's page asked to open goes first. Days that don't serve the
// filter are read again before any earlier one is read back.
func (m Model) readLog() (Model, tea.Cmd) {
	if m.cfg.Ledger == nil {
		return m, nil
	}
	if m.view != dashboard.Log {
		return m.keptHidden(m.now()), nil
	}
	now := m.now()
	m = m.builtLog(now)
	if m.tail.busy() || m.log.reading || m.events.reading || m.pending != "" {
		return m, nil
	}
	if !m.log.opened {
		return m.openLog(now)
	}
	if events, from, ok := m.events.refiling(m.answering(), m.news.router); ok {
		m.events = events
		return m.refiledFrom(from, now)
	}
	switch {
	case m.tail.due:
		return m.readTail(now)
	case !m.log.served():
		return m.readRefiltered(now)
	case m.log.wantsReach(m.logRows()):
		return m.readReach()
	case m.log.wantsFiledReach(m.logRows()):
		return m.readFiledReach()
	case m.log.wantsDayBefore(m.logRows()), m.log.wantsFactsBack(), m.reaching(), m.log.awaitsBefore():
		return m.readBack(now)
	}
	return m, nil
}

// The tail grows the Log's read whatever tab shows. So it's built once a read
// while hidden too, only to let go of the days it no longer needs.
func (m Model) keptHidden(now time.Time) Model {
	if !m.log.opened || m.log.read.Gen() == m.log.kept {
		return m
	}
	m = m.builtLog(now)
	m.log.kept = m.log.read.Gen()
	return m
}

// Reads all of today's lines, from no mark, for every reader of the tail, and
// moves its mark to where they end. So the store and the Log are fed the same
// lines, and the tail gives neither any of them again.
func (m Model) openLog(now time.Time) (Model, tea.Cmd) {
	stream, held := m.logStream(now), m.events.opened
	m.log.reading = true
	m, t := m.askingTail(now, true)
	return m, func() tea.Msg {
		r := t.r
		read, next := readLines(r.ledger, t.mark, t.late)
		read.afresh = true
		today, opened := views.RecordsOf(r.pool.Held(read.gained)), views.ReadLog(r.prices)
		tailed, _ := t.took(read, next, opened.Wanted(stream, today))
		g := logGrown{
			read: opened.Taken(today, true, views.LogTaking{Held: *tailed.held, Stream: stream, Now: now}), from: t.today, logBounds: r.bounds(now),
		}
		if !held {
			events := views.ReadEvents(r.filed, t.today.Start, now)
			g.events = &events
		}
		return logReadMsg{grown: g, tailed: &tailed}
	}
}

// The router whose document the events last took in, by when its run started, and
// when that document was built. Zero before the first, and once its files are to
// be read again.
type logTold struct {
	run, at time.Time
}

func (m Model) refiledFrom(from, now time.Time) (Model, tea.Cmd) {
	read, events, filed := m.log.read, m.events.read, m.cfg.Events
	m.log.reading = true
	return m, func() tea.Msg {
		refiled := events.Refiled(filed, from, now)
		return logReadMsg{grown: logGrown{read: read, found: &refiled}}
	}
}

type logFold struct {
	read    views.LogRead
	late    []string
	stream  views.Stream
	awaited awaitedReads
	asks    bool
}

// A line is filed on the day its request arrived, so the line of one that ran
// across midnight can come on a day already gone. late is the days awaiting such a
// line, and those the tail missed as the day turned. Days before the Log's first
// are left to a read back.
func (m Model) logFold(now time.Time) logFold {
	today := views.Today(now)
	due, awaited := m.log.awaited.due(m.log.spanned(m.log.page.Requests.Awaited(today)), m.logStream(now), now, m.tail.at)
	late := m.log.spanned(slices.Concat(due, m.tail.missed(today)))
	return logFold{
		read: m.log.read, late: slices.Compact(slices.Sorted(slices.Values(late))), stream: m.logStream(now), awaited: awaited, asks: !m.log.bounded(today.Date),
	}
}

type loggedLines struct {
	gained views.LogDay
	afresh bool
	days   map[string]views.LogDay
}

func (f *logFold) logged(r logReaders, read tailLines) loggedLines {
	if f == nil {
		return loggedLines{}
	}
	logged := loggedLines{gained: f.read.RecordsToTake(r.pool.Held(read.gained)), afresh: read.afresh, days: make(map[string]views.LogDay, len(f.late))}
	for _, date := range f.late {
		logged.days[date] = f.read.RecordsToTake(r.pool.Held(read.days[date]))
	}
	return logged
}

func (f *logFold) wants(read loggedLines) []string {
	if f == nil {
		return nil
	}
	days := []views.LogDay{read.gained}
	for _, date := range f.late {
		days = append(days, read.days[date])
	}
	return f.read.Wanted(f.stream, days...)
}

func (t logTab) spanned(dates []string) []string {
	return slices.DeleteFunc(slices.Clone(dates), func(date string) bool { return date < t.from.Date })
}

// A request sent just after midnight that arrived before it is filed on the day
// before. Its row isn't let go of without its line, so the tables read back for
// it.
func (t logTab) awaitsBefore() bool {
	return len(t.page.Requests.Awaited(t.from)) > 0
}

func (f logFold) grown(r logReaders, read loggedLines, t views.LogTaking) *logGrown {
	now := t.Now
	g := logGrown{read: f.read.Taken(read.gained, read.afresh, t), totals: r.totalsOn(f.late, now)}
	// The gains were told with today's lines, so they aren't told again for each
	// late day.
	t.Gains = nil
	for _, date := range f.late {
		g.read = g.read.Taken(read.days[date], true, t)
	}
	if f.asks {
		g.logBounds = r.bounds(now)
	}
	return &g
}

// When each day awaiting a line was last read whole for it, by date.
type awaitedReads map[string]time.Time

// The router writes a line moments after the stream tells its request ended, so
// the read at the next look nearly always has it. This bounds the wait for one
// written later.
const awaitedEvery = time.Minute

// A day not yet read for its line is due only once a request filed on it ends.
func (r awaitedReads) due(dates []string, s views.Stream, now, tailed time.Time) ([]string, awaitedReads) {
	next := make(awaitedReads, len(dates))
	var due []string
	for _, date := range dates {
		read := r[date]
		if !read.IsZero() && now.Sub(read) >= awaitedEvery || endedSince(s, date, read, tailed) {
			due, read = append(due, date), now
		}
		next[date] = read
	}
	return due, next
}

// A request sent just after midnight is nearly always filed on the new day. So the
// day before is read for it only once the tail has read today's lines since it
// ended and not found it. Otherwise, at 25,000 requests a day, that whole day
// would be read again at nearly every look for two minutes.
func endedSince(s views.Stream, date string, since, tailed time.Time) bool {
	for _, t := range s.Requests {
		if day, ok := t.FiledOn(); ok && day.Date == date && t.Ended.After(since) && (t.FiledSurely() || t.Ended.Before(tailed)) {
			return true
		}
	}
	return false
}

func foldedTotals(held, read []views.DayTotals) []views.DayTotals {
	if len(read) == 0 {
		return held
	}
	folded := slices.Clone(held)
	for _, t := range read {
		i, found := slices.BinarySearchFunc(folded, t.Date, func(d views.DayTotals, date string) int { return strings.Compare(d.Date, date) })
		if found {
			folded[i] = t
		} else {
			folded = slices.Insert(folded, i, t)
		}
	}
	return folded
}

func (m Model) readBack(now time.Time) (Model, tea.Cmd) {
	t := m.log
	day, ok := t.oldest.DayBefore(t.from)
	if !ok {
		return m, nil
	}
	b := logBack{
		readers: m.logReaders(), tab: t, events: m.events.read, held: m.held, stream: m.logStream(now), readsOn: m.readsOn(), whole: m.cfg.readsWhole, now: now,
	}
	m.log.reading = true
	return m, func() tea.Msg {
		return logReadMsg{grown: b.from(day)}
	}
}

// A day that adds nothing leaves the table wanting the one before it, so they're
// all read in one go.
func (m Model) readsOn() bool {
	return m.log.page.Shown == dashboard.LogRequests && (m.log.wantsDayBefore(m.logRows()) || m.reaching())
}

type logBack struct {
	readers logReaders
	tab     logTab
	events  views.EventsRead
	held    views.HeldSessions
	stream  views.Stream
	readsOn bool
	whole   bool
	now     time.Time
}

// It stops at a day that reads a session whole, as the next day's read would
// replace held.
func (b logBack) from(day views.LedgerDay) logGrown {
	g := logGrown{read: b.tab.read}
	var dates []string
	for {
		was := g.read.Len()
		g, dates = b.took(g.read, day), append(dates, day.Date)
		before, ok := b.tab.pastDay(day)
		if !b.readsOn || !ok || g.held != nil || g.read.Len() > was {
			break
		}
		day = before
	}
	back := b.events.Back(b.readers.filed, day.Start)
	g.from, g.found, g.totals = day, &back, b.readers.totalsOn(dates, b.now)
	return g
}

func (b logBack) took(read views.LogRead, day views.LedgerDay) logGrown {
	r := b.readers
	grown, found := read.TakenBack(r.sessions(), views.ReadDay(r.ledger, day.Date, b.through(day.Date), r.pool), b.held, b.stream, b.now)
	return logGrown{read: grown, held: found}
}

func (b logBack) through(date string) views.LogFilter {
	if b.whole {
		return views.LogFilter{}
	}
	return b.tab.serving().ThroughOn(b.stream, date)
}

func (t logTab) pastDay(day views.LedgerDay) (views.LedgerDay, bool) {
	t.from = day
	before, ok := t.oldest.DayBefore(day)
	return before, ok && !t.atReach()
}

// While the Events show, every day is wanted whole: an event's card reads the
// lines held, and a move's row its session's story.
func (t logTab) serving() views.LogFilter {
	if t.page.Shown == dashboard.LogEvents {
		return views.LogFilter{}
	}
	return t.page.Filter
}

func (t logTab) served() bool {
	return t.read.Serves(t.serving())
}

func (t logTab) unserved() []views.LedgerDay {
	return t.read.Unserved(t.serving())
}

func (m Model) readRefiltered(now time.Time) (Model, tea.Cmd) {
	r := logRefilter{readers: m.logReaders(), read: m.log.read, serving: m.log.serving(), held: m.held, stream: m.logStream(now), now: now}
	date := m.log.unserved()[0].Date
	m.log.reading = true
	return m, func() tea.Msg {
		return r.of(date)
	}
}

type logRefilter struct {
	readers logReaders
	read    views.LogRead
	serving views.LogFilter
	held    views.HeldSessions
	stream  views.Stream
	now     time.Time
}

// The day is read through a filter wide enough for the one it's held through and
// the one wanted. Refiltered refuses a day the read doesn't hold and gives the
// read back unchanged, so its result needs no check.
func (r logRefilter) of(date string) logReadMsg {
	l := r.readers
	through := r.read.RefilterThrough(date, r.serving, r.stream)
	read, found, _ := r.read.Refiltered(l.sessions(), views.ReadDay(l.ledger, date, through, l.pool), r.held, r.stream, r.now)
	from := r.read.Gen()
	return logReadMsg{grown: logGrown{read: read, held: found}, refiltered: &from}
}

// With no files to read, it's as if no events were ever filed.
func (r logReaders) bounds(now time.Time) logBounds {
	lines, linesErr := r.ledger.FirstLinesDay(now)
	filed, filedErr := time.Time{}, error(fs.ErrNotExist)
	if r.filed != nil {
		filed, filedErr = r.filed.FirstDay()
	}
	b := logBounds{asked: views.Today(now).Date}
	b.oldest, linesErr = keptFrom(lines, linesErr, r.keep, now)
	b.filed, filedErr = keptFrom(filed, filedErr, r.keep, now)
	b.err = errors.Join(linesErr, filedErr)
	return b
}

func keptFrom(first time.Time, err error, keep time.Duration, now time.Time) (*views.OldestDay, error) {
	begun := views.BegunOf(first, err, now)
	if !begun.Known() {
		return nil, err
	}
	oldest := begun.Oldest(keep, now)
	return &oldest, nil
}

// The events on screen's document are taken in after the files'. No look has taken
// them in the first time, and after that the router's versions replace the files'.
func (m Model) logRead(msg logReadMsg) Model {
	if msg.dropped(m.log.read) {
		m.log.reading = false
		return m
	}
	if msg.tailed != nil {
		m = m.tailed(*msg.tailed)
	}
	if msg.grown.held != nil {
		m = m.heldWith(*msg.grown.held)
	}
	m.log = m.log.grown(msg.grown)
	m.log.opened = true
	m.events = m.events.took(msg.grown.events, msg.grown.found).looked(m.moment(m.now()), m.news.router, m.answering())
	return m
}

// The date asked is kept only if both bounds were told, so a failure is asked
// again at the next read.
func (t logTab) grown(g logGrown) logTab {
	if g.lines(t.read) {
		t.lined++
	}
	if g.changes(t.read) {
		t.held++
	}
	t.reading, t.read = false, g.read
	if !g.from.Start.IsZero() {
		t.from = g.from
	}
	t.totals = foldedTotals(t.totals, g.totals)
	if g.oldest != nil {
		t.oldest = *g.oldest
	}
	if g.filed != nil {
		t.filed = *g.filed
	}
	if g.asked != "" && g.err == nil {
		t.boundedOn = g.asked
	}
	if g.err != nil && !t.warned {
		logger.Warn("couldn't read where the request ledger's lines, or the router's events, begin", "error", g.err)
		t.warned = true
	}
	return t
}

// The oldest day kept moves on each day, so it's asked again on a new one.
func (t logTab) bounded(today string) bool {
	return t.oldest.Day.Date != "" && t.filed.Day.Date != "" && t.boundedOn == today
}
