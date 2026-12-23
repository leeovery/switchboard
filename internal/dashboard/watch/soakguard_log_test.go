package watch

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

// Busy enough that the new day's rows fill the Log's view a few minutes after
// midnight.
var logGuardPace = soakPace{rate: 1000, step: 5 * time.Second, listed: 3 * time.Minute}

// Short, so its view holds a few rows.
var logGuardSize = tea.WindowSizeMsg{Width: 160, Height: 12}

const logGuardDays = 1

// Guards that the Log reads and holds no more than it shows, and shows what one read
// whole shows, as it follows across midnight, sits under a page, is filtered and paged
// back, and follows again. A day before today is read only as it reads back, or in the
// first guardLateFor of the day, for the lines of requests that ended across midnight.
func TestTheLogHoldsOnlyWhatItShows(t *testing.T) {
	t.Parallel()
	midnight := dayfile.DayStart(guardStart, 1)
	at := logGuardAtOf(midnight)
	covered, paged, end := at.covered, at.paged, at.end
	g := &logGuard{t: t, midnight: midnight, checks: []time.Time{covered.Add(20 * time.Second), paged.Add(10 * time.Second), end.Add(-2 * lookEvery)}}
	s := newSoak(t, soakSetup{start: guardStart, days: logGuardDays, pace: logGuardPace, guard: g})
	s.resized(logGuardSize)
	s.show("log")
	page := &pageGuard{t: t, s: s, checks: []time.Time{covered.Add(20 * time.Second)}}
	through := 0
	s.schedule = append(s.schedule, logGuardSchedule(s, at, func(when time.Time) {
		switch when {
		case at.covered:
			page.id, g.page = s.h.model.log.page.ChosenSession(), page
		case at.paged:
			g.pagedFrom = len(g.daysRead)
		case at.held:
			through = heldThrough(t, s.h.model, dayfile.DateOf(guardStart), s.h.model.now())
		case at.followed:
			g.followedFrom = len(g.daysRead)
		}
	})...)
	s.runUntil(end)
	whole := newSoak(t, soakSetup{start: guardStart, days: logGuardDays, pace: logGuardPace, whole: true})
	whole.resized(logGuardSize)
	whole.show("log")
	whole.schedule = append(whole.schedule, logGuardSchedule(whole, at, func(time.Time) {})...)
	whole.runUntil(end)
	today, yesterday := dayfile.DateOf(midnight), dayfile.DateOf(guardStart)
	m := s.h.model
	if filed := s.w.filedOn[yesterday]; through == 0 || through >= filed {
		t.Errorf("filtered to the long session and paged back, the Log holds %d of the day before's %d lines, want those of the long session alone", through, filed)
	}
	if g.letGo.IsZero() || !g.letGo.Before(paged) {
		t.Errorf("the Log let go of the day before at %v, want it let go once today's rows filled its view, before %v", g.letGo, paged)
	}
	if !g.underPage {
		t.Error("no read of the ledger landed with the page open over the Log to hold its Requests to one read whole at")
	}
	if page.id == "" || page.wholes != 1 || page.fed == 0 || len(page.checks) > 0 || m.session != nil {
		t.Errorf("over the Log, a page opened of %q, its session read whole %d times, the store fed for it %d times, %d of its compares to one read whole left, still open %t; "+
			"want a page opened of the chosen line's session, read whole once as it opened, the store fed at each read of the tail, compared once, closed by esc",
			page.id, page.wholes, page.fed, len(page.checks), m.session != nil)
	}
	if !slices.Contains(g.daysRead[g.pagedFrom:g.followedFrom], yesterday) {
		t.Errorf("paged back, the Log read the days %v, want the day before, %s, among them", g.daysRead[g.pagedFrom:g.followedFrom], yesterday)
	}
	if m.log.page.Stands[dashboard.LogRequests].Paused() || m.log.from.Date != today || held(m.log.read, "days") != 1 ||
		m.events.read.Since().Before(views.EventsFrom(midnight)) {
		t.Errorf("following again, the Log is paused %t, spans from %s, its read holding %d days, its Events since %v; want it following, from %s, "+
			"its read holding today's alone, its Events none before %v",
			m.log.page.Stands[dashboard.LogRequests].Paused(), m.log.from.Date, held(m.log.read, "days"), m.events.read.Since(), today, views.EventsFrom(midnight))
	}
	if len(g.checks) > 0 {
		t.Errorf("no read of the ledger landed after %v to hold the Log's Requests to one read whole at", g.checks)
	}
	if unwanted := unwantedHeld(m); len(unwanted) > 0 {
		t.Errorf("following again, its page closed, the store holds %v, which neither the Log's days nor the sessions running want", unwanted)
	}
	sameLogAsReadWhole(t, m, whole.h.model, s.follower, m.now())
}

// The page opens at covered and closes at uncovered. The Requests are filtered and
// paged back at paged, what's held is judged at held, and they follow again at
// followed.
type logGuardAt struct {
	covered, uncovered, paged, held, followed, end time.Time
}

func logGuardAtOf(midnight time.Time) logGuardAt {
	paged := midnight.Add(4 * time.Minute)
	return logGuardAt{
		covered: midnight.Add(3*time.Minute + 10*time.Second), uncovered: midnight.Add(3*time.Minute + 40*time.Second),
		paged: paged, held: paged.Add(15 * time.Second), followed: midnight.Add(4*time.Minute + 20*time.Second), end: midnight.Add(5 * time.Minute),
	}
}

// marked is called after ↑ at covered, first at paged and followed, and alone at held.
func logGuardSchedule(s *soak, at logGuardAt, marked func(time.Time)) []soakAction {
	return []soakAction{
		{at: at.covered, do: func() {
			s.keyed(tea.KeyPressMsg{Code: tea.KeyUp})
			marked(at.covered)
			s.typed("s")
		}},
		{at: at.uncovered, do: func() {
			s.keyed(tea.KeyPressMsg{Code: tea.KeyEscape})
			s.keyed(tea.KeyPressMsg{Code: tea.KeyEnd})
		}},
		{at: at.paged, do: func() {
			marked(at.paged)
			s.filtered(func(f *views.LogFilter) { f.Sessions = []string{s.w.longest()} })
			s.pagedBack()
		}},
		{at: at.held, do: func() { marked(at.held) }},
		{at: at.followed, do: func() {
			marked(at.followed)
			s.keyed(tea.KeyPressMsg{Code: tea.KeyEnd})
			s.keyed(tea.KeyPressMsg{Code: tea.KeyEscape})
		}},
	}
}

func (s *soak) filtered(tick func(*views.LogFilter)) {
	s.typed("f")
	tick(&s.h.model.log.panel.Filter)
	s.keyed(enter)
}

// A line held but not kept by the filter must be of a request the stream tells of.
func heldThrough(t *testing.T, m Model, date string, now time.Time) int {
	t.Helper()
	through := m.log.page.Filter
	through.Kinds = views.RowKinds()
	kept := make(map[string]bool)
	for _, row := range rowsOn(m, through, date, now) {
		kept[row.Request] = true
	}
	held, told := rowsOn(m, views.LogFilter{}, date, now), m.logStream(now).Requests
	for _, row := range held {
		if _, ok := told[row.Request]; !ok && !kept[row.Request] {
			t.Errorf("at %s the Log holds %s of %s, of %s on %s, which neither its filter keeps nor the stream tells of", now.Format(time.DateTime), row.Request, date,
				row.Session, row.Account)
		}
	}
	return len(held)
}

// None that only the stream tells of.
func rowsOn(m Model, filter views.LogFilter, date string, now time.Time) []views.RequestRow {
	src := m.logSources(filter, now)
	src.Stream = views.Stream{}
	var rows []views.RequestRow
	for _, l := range views.LogRows(src).All() {
		if l.IsRow() && views.Today(l.Row.At).Date == date {
			rows = append(rows, l.Row)
		}
	}
	return rows
}

// The List isn't open, so today's lines aren't wanted.
func unwantedHeld(m Model) []string {
	wanted := m.log.read.Wanted(views.Stream{})
	for _, s := range m.sessions {
		wanted = append(wanted, s.ID)
	}
	var unwanted []string
	for id := range m.held.Holding().Open {
		if !slices.Contains(wanted, id) {
			unwanted = append(unwanted, id)
		}
	}
	return unwanted
}

// unjudged are the reads since one last landed. letGo is when the Log first let go of
// the day before.
type logGuard struct {
	t            *testing.T
	s            *soak
	midnight     time.Time
	unjudged     []ledgerRead
	daysRead     []string
	pagedFrom    int
	followedFrom int
	letGo        time.Time
	checks       []time.Time
	underPage    bool
	page         *pageGuard
}

func (g *logGuard) reads(s *soak, l views.Ledger) views.Ledger {
	g.s = s
	return &countingLedger{Ledger: l, read: func(r ledgerRead) {
		if g.page == nil {
			g.unjudged = append(g.unjudged, r)
			return
		}
		g.page.counted(r)
		if !g.pageOpening(r) {
			g.unjudged = append(g.unjudged, r)
		}
	}}
}

// The page guard counts this one.
func (g *logGuard) pageOpening(r ledgerRead) bool {
	return g.s.h.model.session == nil && slices.Equal(r.asked, []string{g.page.id})
}

func (g *logGuard) took(msg tea.Msg, was Model) {
	g.t.Helper()
	m := g.s.h.model
	now := m.now()
	if g.letGo.IsZero() && was.log.from.Date < m.log.from.Date && m.log.from.Date == dayfile.DateOf(g.midnight) {
		g.letGo = now
		g.checks = append([]time.Time{now}, g.checks...)
	}
	switch msg := msg.(type) {
	case tailedMsg:
		if g.page != nil {
			g.page.tailed(msg)
		}
	case logReadMsg, listReadMsg:
	default:
		return
	}
	g.judged(was)
	if len(g.checks) > 0 && !now.Before(g.checks[0]) && !m.log.reading {
		sameLogAsOneRead(g.t, m, g.s.follower, now)
		g.checks, g.underPage = g.checks[1:], g.underPage || m.session != nil
	}
}

func (g *logGuard) judged(was Model) {
	g.t.Helper()
	now := g.s.h.model.now()
	held := was.held.Holding().Open
	for _, r := range g.unjudged {
		switch {
		case r.readsDay():
			date := r.asked[0]
			g.daysRead = append(g.daysRead, date)
			late := date == dayfile.DateOf(dayfile.DayStart(now, -1)) && now.Sub(dayfile.DayStart(now, 0)) < guardLateFor
			if date >= was.log.from.Date && !late {
				g.t.Errorf("at %s the day %s was read whole, the Log spanning from %s, want only a day before it, or the day before today late", now.Format(time.DateTime), date,
					was.log.from.Date)
			}
		case r.method == "SessionsOf" || r.method == "Session":
			for _, id := range r.asked {
				if _, ok := held[id]; ok {
					g.t.Errorf("at %s %s read %s whole, which the store holds", now.Format(time.DateTime), r.method, id)
				}
			}
		}
	}
	g.unjudged = nil
}

// The one read whole takes each day's lines raw, whatever filter the Log holds each
// day through, from the day the Log spans from.
func sameLogAsOneRead(t *testing.T, m Model, l views.Ledger, now time.Time) {
	t.Helper()
	sameLogThrough(t, m, l, m.log.page.Filter, now)
}

// Beside sameLogAsOneRead, holds the day the Log spans from to that of whole, the same
// history with each past day read whole. Only two differences are allowed,
// pickLandedLater and eventsLetRequestsDaysGo.
func sameLogAsReadWhole(t *testing.T, m, whole Model, l views.Ledger, now time.Time) {
	t.Helper()
	if !whole.cfg.readsWhole {
		t.Fatal("the Log is held to a twin that reads through its filters, want one that reads each past day whole")
	}
	if m.log.from.Date != whole.log.from.Date && !pickLandedLater(m, whole) && !eventsLetRequestsDaysGo(m, whole) {
		t.Errorf("at %s the Log spans from %s, want %s, as the same history read whole does", now.Format(time.DateTime), m.log.from.Date, whole.log.from.Date)
	}
	sameNewSince(t, m, whole, now)
	sameLogAsOneRead(t, m, l, now)
}

// Counted since the Requests paused.
func sameNewSince(t *testing.T, m, whole Model, now time.Time) {
	t.Helper()
	got, paused := m.log.page.RequestsNew()
	want, wholePaused := whole.log.page.RequestsNew()
	if paused != wholePaused || got != want {
		t.Errorf("at %s the Log's Requests are paused %t, %d rows come since; want paused %t, %d, as the same history read whole has them",
			now.Format(time.DateTime), paused, got, wholePaused, want)
	}
}

// Allowed: a pick first lets go of the days held through the last pick's filter, then
// reads back only to its own line. Read whole, the Log still holds those days.
func pickLandedLater(m, whole Model) bool {
	picked := m.log.find.picked
	if picked == nil || !slices.Equal(m.log.page.Filter.Sessions, []string{picked.ID}) || !m.log.page.Filter.Equal(whole.log.page.Filter) ||
		!m.log.page.Paused() || !whole.log.page.Paused() {
		return false
	}
	row, _, chosen := m.log.page.Chosen()
	held, _, holds := whole.log.page.Chosen()
	newest, last := lastRequest(m)
	heldNewest, heldLast := lastRequest(whole)
	return chosen && holds && last && heldLast && row.Request == newest.Request && held.Request == heldNewest.Request && row.Request == held.Request &&
		m.log.from.Date == views.Today(row.At).Date && whole.log.from.Date < m.log.from.Date
}

func lastRequest(m Model) (views.RequestRow, bool) {
	var last views.RequestRow
	found := false
	for _, l := range m.log.page.Requests.All() {
		if l.IsRow() {
			last, found = l.Row, true
		}
	}
	return last, found
}

// Allowed: the Events showing let go of the days held through the Requests' filter,
// which a Log read whole keeps for the Requests hidden. Once let go, it can't be known
// that they were held through that filter, so this checks as close to it as the guard
// can.
func eventsLetRequestsDaysGo(m, whole Model) bool {
	p, w := m.log.page, whole.log.page
	if p.Shown != dashboard.LogEvents || w.Shown != dashboard.LogEvents || !followingLog(m) || !followingLog(whole) || !p.Filter.Equal(w.Filter) ||
		!p.Shows.Equal(w.Shows) || whole.log.from.Date >= m.log.from.Date {
		return false
	}
	from := m.log.from
	filled, fills := p.Events.FilledFrom(m.logRows())
	kept, _ := w.KeptFrom(whole.logRows())
	_, reaches := p.Filter.Reach()
	return fills && filled.Date >= from.Date && reflect.DeepEqual(p.Events.Rows, eventsFrom(w.Events.Rows, from)) && heldBetween(whole, from) &&
		kept.Date < from.Date && reaches && keepsSome(p.Filter)
}

func followingLog(m Model) bool {
	return !m.log.page.Stands[dashboard.LogRequests].Paused() && !m.log.page.Stands[dashboard.LogEvents].Paused()
}

func eventsFrom(rows []views.LogEvent, day views.LedgerDay) []views.LogEvent {
	return slices.DeleteFunc(slices.Clone(rows), func(e views.LogEvent) bool { return e.At.Before(day.Start) })
}

func heldBetween(m Model, before views.LedgerDay) bool {
	held := daysHeld(m.log.read, before.Date)
	for day := m.log.from; day.Date < before.Date; day = views.Today(dayfile.DayStart(day.Start, 1)) {
		if !slices.Contains(held, "loggedDay "+day.Date) {
			return false
		}
	}
	return true
}

func keepsSome(f views.LogFilter) bool {
	return len(f.Sessions)+len(f.Accounts)+len(f.Models) > 0 || f.Failed
}

// Through the filter the lines are tabled through, not the page's, so no table is
// drawn through one its days don't serve.
func servedAsOneRead(t *testing.T, m Model, l views.Ledger, now time.Time) {
	t.Helper()
	tabled := m.log.lines.Filter()
	if !m.log.read.Serves(tabled) {
		t.Errorf("at %s the Log's Requests are tabled through %+v, which the days its read holds don't all serve, its days unserved %v", now.Format(time.DateTime),
			tabled, m.log.read.Unserved(tabled))
	}
	sameLogThrough(t, m, l, tabled, now)
}

func sameLogThrough(t *testing.T, m Model, l views.Ledger, filter views.LogFilter, now time.Time) {
	t.Helper()
	heldRaw(t, m, now)
	if held := daysHeld(m.log, m.log.from.Date); len(held) > 0 {
		t.Errorf("at %s the Log, spanning from %s, still reaches %v", now.Format(time.DateTime), m.log.from.Date, held)
	}
	stream := m.logStream(now)
	read := viewstest.ReadingLog(m.cfg.Prices)
	for day := views.Today(now); !day.Start.Before(m.log.from.Start); day = views.Today(day.Start.Add(-time.Hour)) {
		read = read.Took(l, l.Day(day.Date), true, stream, now)
	}
	src := m.logSources(filter, now)
	tabled := m.log.lines.Rows(src)
	src.Read = read.Read
	today := views.Today(now).Date
	got, want := shownOf(tabled, today), shownOf(views.LogRows(src), today)
	if reflect.DeepEqual(got, want) {
		return
	}
	first := ""
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			first = fmt.Sprintf(": the first unlike is\n%+v\nwant\n%+v", got[i], want[i])
			break
		}
	}
	t.Errorf("at %s the Log's Requests, read by read, show %d lines, want the %d of one read whole, alike%s", now.Format(time.DateTime), len(got), len(want), first)
}

// Only today's count is compared: a day held through a filter counts only the lines it
// holds, which nothing draws.
func shownOf(table views.LogTable, today string) []any {
	var shown []any
	for _, l := range table.All() {
		shown = append(shown, views.LogLine{Row: l.Row, Rule: l.Rule, Oldest: l.Oldest})
		if l.IsRow() {
			details, _ := l.Details()
			shown = append(shown, details)
		}
	}
	return append(shown, table.Count(today))
}
