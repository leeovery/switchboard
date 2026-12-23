package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type logTab struct {
	page  dashboard.LogPage
	lines views.LogLines
	built logBuilt
	// Set once the first read has landed.
	opened bool
	read   views.LogRead
	// The read last built of while the Log was hidden.
	kept   views.LogGen
	totals []views.DayTotals
	// held counts every change to what the Log holds, and lined those to what its
	// Requests read.
	held       int
	lined      int
	awaited    awaitedReads
	reach      keptReach
	filedReach filedReach
	// The first day the tables span.
	from views.LedgerDay
	// oldest is the oldest day the ledger keeps, and filed the oldest the Events
	// read back to. boundedOn is the date they were last asked for on.
	oldest    views.OldestDay
	filed     views.OldestDay
	boundedOn string
	reading   bool
	// A failure to say how far back the tables read is logged once.
	warned bool
	card   logCarding
	panel  dashboard.LogPanel
	find   findWalk
}

func openingLog(columns dashboard.LogTicks) logTab {
	return logTab{page: dashboard.LogPage{Columns: columns, Filter: views.LogOpening()}}
}

// Each table is made again only if its basis has changed. Once built, the Log lets
// go of the days its tables no longer show, then of the events before them, and
// builds again of what's left.
func (m Model) builtLog(now time.Time) Model {
	if !m.log.opened {
		return m
	}
	m = m.requestsBuilt(now)
	t := m.log
	p := t.page
	p.Read, p.From, p.Today, p.Totals = true, t.from, views.Today(now), t.totals
	p.Live, p.Stream, p.Written, p.AtReach = m.answering(), m.logStream(now), t.read.WrittenTo(), t.atReach()
	mo := m.moment(now)
	if basis := m.eventsBasis(p.Shows, mo.HeldByReadIDs(), now); !t.built.events.same(basis) {
		p.Events, m.log.built.events = views.LogEvents(m.logEventSources(p.Shows, mo.HeldByRead, now)), &basis
	}
	rows := m.logRows()
	m.log.page = p.Lined()
	if m.log.fills() {
		m.log.page = m.log.page.Filling(rows)
	}
	m = m.followedByLogCard().builtLogPanel(mo)
	if day, ok := m.log.lettingGo(rows); ok {
		m.log = m.log.spanningFrom(day)
		return m.eventsLetGo(now).builtLog(now)
	}
	return m
}

// None go while the user holds a place in the Log, as a pause, a card or the find
// does, nor while a read for it is under way.
func (t logTab) lettingGo(rows int) (views.LedgerDay, bool) {
	p := t.page
	if t.reading || p.Stands[dashboard.LogRequests].Paused() || p.Stands[dashboard.LogEvents].Paused() || t.card.request != nil || t.card.event != nil ||
		p.Finding.Open {
		return views.LedgerDay{}, false
	}
	day, ok := t.goingFrom(rows)
	return day, ok && !t.holdsBack(day)
}

// Every day held should serve the filter shown. If one doesn't, the Log lets go of
// all up to the last such day, and reads back to fill the table again. It does so
// only where a Log read whole would come to hold the same days: the filter has a
// reach to stop the read back at, and nothing the stream tells of holds the days
// back. Otherwise it's false, and each such day is read again. It's false while
// the find lands too, as that may reach further back.
func (t logTab) goingFrom(rows int) (views.LedgerDay, bool) {
	if day, unserved := t.read.ServedFrom(t.serving()); unserved {
		_, reaches := t.page.Filter.Reach()
		return day, reaches && !t.holdsBack(t.page.Today)
	}
	if t.find.landing != nil {
		return views.LedgerDay{}, false
	}
	return t.page.KeptFrom(rows)
}

// The row of a request the stream tells of would await its line on a day let go,
// and have it read back again.
func (t logTab) holdsBack(day views.LedgerDay) bool {
	return len(t.page.Requests.Awaited(day)) > 0 || t.read.HoldsTold(t.page.Stream, day)
}

// A table still built through a filter no longer shown must not mark the view
// filled for the one that is.
func (t logTab) fills() bool {
	return t.page.Shown != dashboard.LogRequests || t.served()
}

// A table that filled its view from a day let go is unfilled, so it reads back to
// fill it again.
func (t logTab) spanningFrom(day views.LedgerDay) logTab {
	t.page = t.page.Unfilled(day)
	t.from, t.read = day, t.read.From(day)
	t.totals = slices.DeleteFunc(slices.Clone(t.totals), func(d views.DayTotals) bool { return d.Date < day.Date })
	t.lined++
	t.held++
	return t
}

// The lines are placed apart from the rows, so what the stream tells never places
// them afresh.
func (m Model) requestsBuilt(now time.Time) Model {
	filter, ok := m.log.requestsFilter()
	if !ok {
		return m
	}
	m = m.linesPlaced(filter, now)
	p := &m.log.page
	if basis := m.requestsBasis(filter, now); !m.log.built.requests.same(basis) {
		p.Requests, m.log.built.requests = m.log.lines.Rows(m.logSources(filter, now)), &basis
	}
	return m
}

// While days that don't serve the page's filter are read again, the Requests keep
// the filter they were last tabled through, which every day still serves. It's
// false if they never were.
func (t logTab) requestsFilter() (views.LogFilter, bool) {
	f := t.page.Filter
	if t.built.lines == nil && !t.read.Serves(f) {
		return views.LogFilter{}, false
	}
	return t.read.Through(f, t.lines.Filter()), true
}

func (m Model) linesPlaced(filter views.LogFilter, now time.Time) Model {
	if basis := m.linesBasis(filter, now); !m.log.built.lines.same(basis) {
		m.log.lines, m.log.built.lines = views.LogLinesOf(m.log.lines, m.logSources(filter, now)), &basis
	}
	return m
}

func (m Model) logSources(filter views.LogFilter, now time.Time) views.LogSources {
	t := m.log
	return views.LogSources{
		From: t.from.Start, Oldest: t.oldest, Read: t.read, Stream: m.logStream(now), Totals: t.totals, Filter: filter, Now: now,
	}
}

// heldNow is nil if nothing built reads an event's card.
func (m Model) logEventSources(filter views.EventFilter, heldNow func(id string) bool, now time.Time) views.LogEventSources {
	t := m.log
	return views.LogEventSources{
		From: t.from.Start, Events: m.events.read, Held: m.held, Read: t.read, Filter: filter, Names: m.cfg.WindowName, PoolNamed: m.cfg.PoolNamed,
		HeldNow: heldNow, Totals: t.totals, Oldest: t.oldest, Filed: t.filed, Now: now,
	}
}

func (m Model) logStream(now time.Time) views.Stream {
	if !m.answering() {
		return views.Stream{}
	}
	return m.traffic.stream(now)
}

// The events are taken in whatever tab shows. The page is built at the look's
// moment, so a number the look changes brightens.
func (m Model) lookedLog(look status.Moment, from router.Health) Model {
	m.events = m.events.looked(look, from, m.answering())
	m = m.eventsLetGo(look.Now)
	if m.view != dashboard.Log {
		return m
	}
	return m.builtLog(look.Now)
}

func (m Model) logFrame() dashboard.Frame {
	return dashboard.Frame{Width: m.size.Width, Height: m.size.Height, View: dashboard.Log, Log: m.log.page}
}

func (m Model) logRows() int {
	return m.logFrame().LogRows()
}

func (m Model) logKey(key string) (Model, tea.Cmd, bool) {
	if m.shownView() != dashboard.Log {
		return m, nil, false
	}
	p, rows := m.log.page, m.logRows()
	switch {
	case key == "[":
		p = p.Turned(-1)
	case key == "]":
		p = p.Turned(1)
	case key == "up":
		p = p.Chose(-1, rows)
	case key == "down":
		p = p.Chose(1, rows)
	case key == "end", key == "esc" && p.Paused():
		p = p.Followed()
	case key == "esc" && p.Filtered():
		p = p.Unfiltered()
	case key == "enter":
		next, cmd := m.openLogCard()
		return next, cmd, true
	case key == "s":
		next, cmd := m.openLineSession()
		return next, cmd, true
	case key == "f":
		next, cmd := m.openLogPanel()
		return next, cmd, true
	case key == "/":
		next, cmd := m.openLogFind()
		return next, cmd, true
	default:
		return m, nil, false
	}
	m.log.page = p
	return m, nil, true
}

func (m Model) scrollLog(by scrollStep) Model {
	rows := m.logRows()
	m.log.page = m.log.page.Scrolled(by.rows+by.pages*rows, rows)
	return m
}

func (m Model) logListings() []keyListing {
	log, p := m.shownView() == dashboard.Log, m.log.page
	paused := p.Paused()
	return []keyListing{
		{Key: logViewKey, works: log, apart: true},
		{Key: m.logChooseKey(), works: log, apart: true},
		{Key: logOpenKey, works: log},
		{Key: dashboard.Key{Key: "s", Does: "its session"}, works: log && p.ChosenSession() != "", wide: true},
		{Key: logFollowKey, works: log && paused},
		{Key: dashboard.Key{Key: "esc", Does: "follow"}, works: log && paused, helpful: true},
		{Key: dashboard.Key{Key: "f", Does: "what it shows"}, works: log, apart: paused, wide: true},
		{Key: dashboard.Key{Key: "/", Does: "find"}, works: log && m.logFrame().LogFinds(), wide: true},
		{Key: dashboard.Key{Key: "esc", Does: "clear the filter"}, works: log && !paused && p.Filtered(), helpful: true},
	}
}

var (
	logViewKey   = dashboard.Key{Key: "[ ]", Does: "view"}
	logOpenKey   = dashboard.Key{Key: "enter", Does: "open"}
	logFollowKey = dashboard.Key{Key: "end", Does: "follow"}
)

func (m Model) logChooseKey() dashboard.Key {
	if m.log.page.Shown == dashboard.LogEvents {
		return dashboard.Key{Key: "↑↓", Does: "event"}
	}
	return dashboard.Key{Key: "↑↓", Does: "request"}
}

// In the design's order for a phone, not the wide line's.
func (m Model) logPhoneKeys() []dashboard.Key {
	keys := []dashboard.Key{m.logChooseKey(), logOpenKey}
	if m.log.page.Paused() {
		keys = append(keys, logFollowKey)
	}
	return append(keys, logViewKey)
}

func (m Model) openLineSession() (Model, tea.Cmd) {
	id := m.log.page.ChosenSession()
	if id == "" {
		return m, nil
	}
	return m.openSession(id)
}
