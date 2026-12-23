package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// listed is set once the List's first read has landed, and the store then holds it for
// the run. moves is how many moves the last build read, so a frame builds again only
// when one comes to show. logOf is what the log was built of.
type sessionsTab struct {
	shown   dashboard.SessionsShown
	listed  bool
	reading bool
	awaited awaitedReads
	moves   int
	logOf   periodBuiltOf
	logs    int
}

type listReadMsg struct {
	held views.HeldSessions
}

// A frame builds nothing, unless a move comes to show at it. A choice in view stays in
// view. After a step of the period, the scroll moves only at the look that builds the
// new log, however many looks its read takes. Stepping back before the read lands
// leaves the List where it was.
func (m Model) sessionsLooked(msg tea.Msg) Model {
	if m.view != dashboard.Sessions || m.session != nil {
		return m
	}
	now := m.now()
	s := m.traffic.stream(now)
	if _, frame := msg.(frameMsg); frame && len(s.Moves) == m.sessionsTab.moves {
		return m
	}
	sighted := m.sessionsTab.shown.Chosen != (dashboard.Plug{}) && chosenShows(m.frame(now), m.doc, now, m.scroll)
	stepped := m.sessionsTab.logOf.period != m.period
	mo := m.moment(now)
	m = m.logBuilt(now, s)
	t := m.sessionsTab
	t.shown.Calls = views.CallsOf(mo, m.listLive(now, s), m.held)
	t.shown.Patched = views.Patch(t.shown.Patched, t.shown.Calls, views.StubsOf(mo))
	t.shown = t.shown.Following(accountIDs(mo))
	t.moves = len(s.Moves)
	m.sessionsTab = t
	switch {
	case stepped && t.logOf.period == m.period && t.shown.Chosen == (dashboard.Plug{}):
		m.scroll = 0
	case sighted || stepped && t.logOf.period == m.period:
		m = m.revealing(now)
	}
	return m
}

// While the router doesn't answer, the sessions are those it last listed.
func (m Model) listLive(now time.Time, s views.Stream) views.ListLive {
	return views.ListLive{Running: m.sessions, Unlisted: m.unlisted(), Stream: s, Projects: m.cfg.Projects, Now: now}
}

// The log is built again only if the days or the sessions listed changed, so a session
// ending builds it. What running sessions are doing goes into the log as it is.
func (m Model) logBuilt(now time.Time, s views.Stream) Model {
	t := m.sessionsTab
	if t.shown.Shown != dashboard.SessionsList || !t.listed && m.cfg.Ledger != nil {
		return m
	}
	if !m.daysReady(now) {
		waited, kept := m.daysWaited(now, t.shown.Log != nil, t.logOf.period)
		if !kept {
			waited.sessionsTab.shown.Log = nil
		}
		return waited
	}
	list := m.held.List(m.listLive(now, s))
	of := m.daysBuiltOf(now, listingKeys(list, func(views.ListedSession) bool { return true }))
	if t.shown.Log != nil && t.logOf.same(of) {
		return m.logLive(list)
	}
	log := m.joinedDays().SessionLog(m.periodInput(now, list))
	m.sessionsTab.shown.Log, m.sessionsTab.shown.Measured, m.sessionsTab.logOf = &log, dashboard.MeasureLog(&log, now, m.dial(now)), of
	m.sessionsTab.logs++
	return m
}

// A request starting or ending builds nothing. Live never changes the words of ended
// sessions, so what was measured of them stands.
func (m Model) logLive(list views.SessionList) Model {
	s := &m.sessionsTab.shown
	log, changed := s.Log.Live(list)
	if !changed {
		return m
	}
	s.Log, s.Measured = &log, s.Measured.Of(&log)
	return m
}

func (m Model) listShown() bool {
	return m.shownView() == dashboard.Sessions && m.sessionsTab.shown.Shown == dashboard.SessionsList
}

func (m Model) unlisted() bool {
	return !m.answering()
}

// Reads the List whole first, then what the ledger gained at each look, once no other
// read of it is under way.
func (m Model) readSessions() (Model, tea.Cmd) {
	switch t := m.sessionsTab; {
	case !m.namesSessions() || m.cfg.Ledger == nil || t.reading:
		return m, nil
	case !t.listed:
		return m.readList()
	case !m.tail.due || m.tail.busy() || m.log.reading || m.pending != "":
		return m, nil
	}
	return m.readTail(m.now())
}

func (m Model) namesSessions() bool {
	switch m.view {
	case dashboard.Sessions, dashboard.Projects:
		return true
	case dashboard.Overview:
		return m.sections.Has(dashboard.SectionSessions)
	}
	return m.detailShown()
}

// The List's first read and the tail's never run together, as the tail's mark could
// move past where this read of today ended, and the store would miss the lines
// between.
func (m Model) readList() (Model, tea.Cmd) {
	if m.tail.reading {
		return m, nil
	}
	l, prices, now := m.ledgerSessions(), m.cfg.Prices, m.now()
	want := views.ListWanted(m.sessions, m.traffic.stream(now))
	m.sessionsTab.reading, m.tail = true, m.tail.wholeAsked()
	return m, func() tea.Msg {
		held, _ := views.HoldSessions(prices).Fed(l, views.Taken{}, want, now)
		return listReadMsg{held: held}
	}
}

func (m Model) listRead(msg listReadMsg) Model {
	m.tail = m.tail.wholeLanded()
	m = m.heldWith(msg.held)
	m.sessionsTab.reading, m.sessionsTab.listed = false, true
	return m
}

// Every reader's own read joins the store here, in Update. While the tail is being
// read, what joins is also kept in merged, because the store that read fed is a copy
// from before and replaces this one as it lands.
func (m Model) heldWith(found views.HeldSessions) Model {
	if m.tail.reading {
		m.merged, m.mergedAny = m.merged.With(found.Without(m.held)), true
	}
	return m.holding(m.held.With(found), true)
}

// changed is whether the store tells otherwise of what it held.
func (m Model) holding(h views.HeldSessions, changed bool) Model {
	m.held = h
	if changed {
		m.stored++
	}
	return m
}

// The late days go in first, oldest first, then what today gained.
type heldFold struct {
	held    views.HeldSessions
	want    views.SessionsWanted
	late    []string
	awaited awaitedReads
}

// nil if nothing wants the store and it holds nothing. If it holds something nobody
// wants, the fold wants nothing, which lets it go.
func (m Model) heldFold(now time.Time) *heldFold {
	switch {
	case m.sessionsTab.listed || m.log.opened || m.paged():
		return m.storeFold(now, m.log.opened)
	case m.held.Len() > 0:
		return &heldFold{held: m.held, awaited: m.sessionsTab.awaited}
	}
	return nil
}

// The late days are those the tail missed that the store lacks lines of. For the List
// and the Log, which show every request the stream tells of, they're also those
// awaiting a line that could have come since they were last read. A page's own awaited
// days are left to the page.
func (m Model) storeFold(now time.Time, logs bool) *heldFold {
	t := m.sessionsTab
	live := m.listLive(now, m.traffic.stream(now))
	f := &heldFold{held: m.held, want: views.StreamWanted(live.Stream), awaited: t.awaited}
	if t.listed {
		f.want = views.ListWanted(live.Running, live.Stream)
	}
	var due []string
	if t.listed || logs {
		due, f.awaited = t.awaited.due(m.held.Awaited(live), live.Stream, now, m.tail.at)
	}
	if m.paged() {
		f.want = f.want.Paging(m.session.held, live.Stream)
	}
	late := slices.Concat(due, m.held.Unread(m.tail.missed(views.Today(now))))
	f.late = slices.Compact(slices.Sorted(slices.Values(late)))
	return f
}

// Not while its first read is under way.
func (m Model) paged() bool {
	return m.session != nil && m.session.asked != 0
}

func (m Model) heldAwaiting(f *heldFold) Model {
	if f != nil {
		m.sessionsTab.awaited = f.awaited
	}
	return m
}

// logged are the sessions of the Log's lines, which it wants held too.
func (f heldFold) fed(r logReaders, read tailLines, logged []string, now time.Time) (views.HeldSessions, views.SessionGains) {
	days := make(map[string][]ledger.Held, len(f.late))
	for _, date := range f.late {
		days[date] = read.days[date]
	}
	want := f.want
	want.Log = logged
	return f.held.Fed(r.sessions(), r.pool.Took(read.gained, days), want, now)
}

const noSessionChosen = "no session is chosen"

var sessionsSteps = map[string]int{"[": -1, "]": 1, "up": -1, "down": 1}

func (m Model) sessionsKey(key string) (Model, tea.Cmd, bool) {
	if m.view != dashboard.Sessions {
		return m, nil, false
	}
	s := m.sessionsTab.shown
	if s.Shown == dashboard.SessionsList {
		if stepped, ok := m.periodStepped(key); ok {
			return stepped, nil, true
		}
	}
	var next dashboard.SessionsShown
	var changed, chose bool
	switch key {
	case "[", "]":
		next, changed = s.Turned(sessionsSteps[key], m.boardAccounts())
	case "up", "down":
		next, changed = s.Choosing(sessionsSteps[key], m.boardAccounts())
		chose = true
	case "enter":
		if !s.Opens() {
			noted, cmd := m.noting(noSessionChosen)
			return noted, cmd, true
		}
		opened, cmd := m.openSession(s.Chosen.Session)
		return opened, cmd, true
	case "esc":
		next, changed = s.Unchosen()
	default:
		return m, nil, false
	}
	if changed {
		m = m.showSessions(next)
	}
	if chose && m.listShown() {
		now := m.now()
		m.scroll = m.frame(now).ListStepScroll(m.doc, now)
	}
	return m, nil, true
}

func (m Model) boardAccounts() []string {
	return accountIDs(m.moment(m.now()))
}

func accountIDs(mo status.Moment) []string {
	ids := make([]string, len(mo.Accounts))
	for i, a := range mo.Accounts {
		ids[i] = a.ID
	}
	return ids
}

func (m Model) showSessions(s dashboard.SessionsShown) Model {
	was := m.sessionsTab.shown
	if s.Shown != was.Shown {
		m.scroll = 0
	}
	m.sessionsTab.shown = s
	m = m.revealing(m.now())
	if kept := s.Kept(); kept != was.Kept() {
		m = m.keepPrefs("what Sessions shows", func(prefs *theme.Prefs) { prefs.Sessions = kept }, "sessions", kept)
	}
	return m
}

func (m Model) revealing(now time.Time) Model {
	if m.sessionsTab.shown.Chosen == (dashboard.Plug{}) {
		return m
	}
	f := m.frame(now)
	if m.listShown() {
		m.scroll = f.ListScroll(m.doc, now)
		return m
	}
	m.scroll = revealed(m.scroll, f.Scrolling(m.doc, now), func(offset int) bool { return chosenShows(f, m.doc, now, offset) })
	return m
}

// Asked of the click targets, so it's true of whichever form draws the page.
func chosenShows(f dashboard.Frame, doc status.Document, now time.Time, offset int) bool {
	f.Scroll = offset
	chosen := f.SessionsTab.Chosen
	return slices.ContainsFunc(f.Targets(doc, now), func(t dashboard.Target) bool {
		return t.On == dashboard.OnSession && t.Session == chosen.Session && t.Account == chosen.Account
	})
}

// The nearest offset that shows it, or at itself if none does.
func revealed(at int, s dashboard.Scrolling, shows func(offset int) bool) int {
	from := min(max(at, 0), s.Most)
	for d := range s.Most + 1 {
		if up := from - d; up >= 0 && shows(up) {
			return up
		}
		if down := from + d; d > 0 && down <= s.Most && shows(down) {
			return down
		}
	}
	return at
}

// A click opens a page without going through enter, which the theme picker takes while
// it's open.
func (m Model) sessionsClick(t dashboard.Target) (tea.Model, tea.Cmd, bool) {
	if m.view != dashboard.Sessions || m.session != nil {
		return m, nil, false
	}
	s := m.sessionsTab.shown
	switch t.On {
	case dashboard.OnSubTab:
		if next, ok := s.Showing(t.SubTab, m.boardAccounts()); ok {
			return m.acting().showSessions(next), nil, true
		}
		return m, nil, true
	case dashboard.OnSession:
		row := dashboard.Plug{Session: t.Session, Account: t.Account}
		if row == s.Chosen {
			opened, cmd := m.openSession(t.Session)
			return opened, cmd, true
		}
		return m.acting().showSessions(s.ChosenOn(row)), nil, true
	}
	return m, nil, false
}
