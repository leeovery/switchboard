package views

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// openFor is past any request's length, so a line that arrived longer ago has
// come or never will. pinnedFor caps how long a stream's request holds its
// session open, as a lost one may never have a line.
const (
	openFor   = time.Hour
	pinnedFor = 6 * time.Hour
)

// HeldSessions are sessions held between reads of the ledger's tail. Requests
// behind a session's horizon are sealed into its story. Those past it are held
// open and told again each feed, so a late line reads as if it came in order. A
// line that can't be placed has its session read whole. What changes it returns
// afresh, so it can be fed off the event loop.
type HeldSessions struct {
	prices ledger.Table
	// fed goes by the latest read, to notice the clock set back. unread is how far
	// back the tail's reads must go again (fedWith).
	fed, unread fedAt
	// feeds survives a clock reset, as Joined tells what was fed later by it.
	feeds    int
	listing  bool
	sessions map[string]*heldSession
	last     feedCounts
}

type fedAt struct {
	at  time.Time
	day LedgerDay
}

func fedOn(now time.Time) fedAt {
	return fedAt{at: now, day: Today(now)}
}

// flights and counts let a line given again be known. page is nil for all but
// the session whose page is open.
type heldSession struct {
	horizon instant
	sealed  *story
	open    []heldRequest
	story   *story
	flights map[string]heldFlights
	counts  map[string]int
	page    *pageTally
}

type heldFlights = *stacked[map[string][]knownLine]

type knownLine struct {
	flight
	sum uint64
}

type feedCounts struct {
	gained, folded, read int
}

// Pins are when the stream says each session's requests went upstream. Each
// holds later requests open, as an earlier one's line may yet come.
type SessionsWanted struct {
	List    bool
	Running []string
	Page    string
	Log     []string
	Pins    map[string][]time.Time
	paged   *heldSession
}

// Paging takes the page's record where the store has no tally. The page read it
// after the tail's last read, or took it from the store, so the next read of
// the tail gives every line since.
func (w SessionsWanted) Paging(h HeldPage, s Stream) SessionsWanted {
	w.Page, w.paged = h.id, h.record
	if w.Pins == nil {
		w.Pins = pinsOf(s)
	}
	return w
}

func ListWanted(running []status.Session, s Stream) SessionsWanted {
	return SessionsWanted{List: true, Running: runningIDs(running), Pins: pinsOf(s)}
}

// A request not yet sent is pinned by when the stream last told of it.
func pinsOf(s Stream) map[string][]time.Time {
	pins := make(map[string][]time.Time)
	for _, t := range s.Requests {
		session := t.countedSession()
		if session == "" {
			continue
		}
		sent := t.Sent
		if sent.IsZero() {
			sent = t.Heard
		}
		pins[session] = append(pins[session], sent)
	}
	return pins
}

type SessionGains map[string]SessionGain

type SessionGain struct {
	whole  bool
	sealed []heldRequest
	retold []flight
}

func (g SessionGains) Retell() bool {
	for _, gain := range g {
		if gain.whole || len(gain.retold) > 0 {
			return true
		}
	}
	return false
}

type Holding struct {
	Day                  string
	Open                 map[string]int
	Keys                 int
	Gained, Folded, Read int
}

func HoldSessions(prices ledger.Table) HeldSessions {
	return HeldSessions{prices: prices}
}

// The late days go in oldest first, then today's gain, and seal comes once
// every line is in. Sessions to read whole are read after the batches, so they
// hold every line those gave.
func (h HeldSessions) Fed(l LedgerSessions, t Taken, want SessionsWanted, now time.Time) (HeldSessions, SessionGains) {
	f := h.feeding(want, now)
	for _, date := range slices.Sorted(maps.Keys(t.days)) {
		f.take(t.days[date], true)
	}
	f.take(t.gained, false)
	f.answer(t)
	f.read(l)
	f.seal()
	f.letGo()
	return f.HeldSessions, f.gains
}

type feed struct {
	HeldSessions
	want    SessionsWanted
	running map[string]bool
	now     time.Time
	today   map[string]bool
	whole   map[string]bool
	before  map[string]*heldSession
	gains   SessionGains
}

func (h HeldSessions) feeding(want SessionsWanted, now time.Time) *feed {
	if h.turnedBack(now) {
		h = HeldSessions{prices: h.prices, feeds: h.feeds}
	}
	f := &feed{
		HeldSessions: h, want: want, running: make(map[string]bool, len(want.Running)), now: now,
		today: make(map[string]bool), whole: make(map[string]bool), before: make(map[string]*heldSession), gains: make(SessionGains),
	}
	for _, id := range want.Running {
		f.running[id] = true
	}
	f.fed, f.last, f.feeds = fedOn(now), feedCounts{}, h.feeds+1
	f.unread = f.fed
	f.sessions = cloneOrMake(h.sessions)
	if s, held := f.sessions[want.Page]; held && s.page == nil && want.paged != nil {
		f.change(want.Page, want.paged)
	}
	for id, s := range f.sessions {
		if s.day().Date < f.fed.day.Date {
			f.change(id, s.on(f.fed.day, f.prices))
		}
	}
	if s, held := f.sessions[want.Page]; held && joinedLate(f.now, want.Pins[want.Page], s.horizon) {
		f.whole[want.Page] = true
	}
	return f
}

// A request heard of only after the horizon passed it has the page tallied
// again whole.
func joinedLate(now time.Time, pins []time.Time, horizon instant) bool {
	return pinnedSince(now, pins).compare(horizon) < 0
}

func pinnedSince(now time.Time, pins []time.Time) instant {
	since := endless
	for _, pin := range pins {
		if now.Sub(pin) <= pinnedFor {
			since = earlier(since, instantOf(pin.Add(-arrivesWithin)))
		}
	}
	return since
}

// A clock set back or a zone changed drops every session, as each is sealed and
// counted by days that no longer hold.
func (h HeldSessions) turnedBack(now time.Time) bool {
	return !h.fed.at.IsZero() && (now.Before(h.fed.at) || !Today(h.fed.at).Start.Equal(h.fed.day.Start))
}

func (f *feed) change(id string, s *heldSession) {
	if _, ok := f.before[id]; !ok {
		f.before[id] = f.sessions[id]
	}
	f.sessions[id] = s
}

func (f *feed) take(batch takenLines, whole bool) {
	for _, id := range slices.Sorted(maps.Keys(batch)) {
		requests := batch[id]
		s, held := f.sessions[id]
		switch {
		case !held:
			f.today[id] = f.today[id] || slices.ContainsFunc(requests, func(r heldRequest) bool { return f.fed.day.Holds(r.arrived()) })
			continue
		case f.whole[id]:
			continue
		}
		added, placed := s.gained(requests, whole)
		switch {
		case !placed:
			f.whole[id] = true
		case len(added) > 0:
			f.change(id, s.with(pricedAt(added, f.prices, f.fed.day.Date)))
			f.last.gained += len(added)
		}
	}
}

func (f *feed) answer(t Taken) {
	id := f.want.Page
	s, held := f.sessions[id]
	if !held || s.page == nil || f.whole[id] {
		return
	}
	points, ok := s.page.points, true
	for _, date := range slices.Sorted(maps.Keys(t.read.days)) {
		if points, ok = points.took(date, answersIn(t.read.days[date], id), true, f.fed.day); !ok {
			break
		}
	}
	if ok {
		points, ok = points.took(f.fed.day.Date, answersIn(t.read.gained, id), false, f.fed.day)
	}
	switch {
	case !ok:
		f.whole[id] = true
	case points != s.page.points:
		paged := *s
		paged.page = s.page.pointed(points)
		f.change(id, &paged)
	}
}

// What can't be held on its state is read again whole. That read takes its
// answers afresh, as the first took only the days after each base.
func (f *feed) read(l LedgerSessions) {
	ids := f.unheld()
	listing := f.want.List && !f.listing
	if len(ids) == 0 && !listing {
		return
	}
	answers, take := f.answering(ids)
	sessions := l.SessionsOf
	if listing {
		sessions, f.listing = l.Sessions, true
	}
	if unrestored := f.holdFound(ids, sessions(nil, ids, f.rest, take), answers); len(unrestored) > 0 {
		answers, take = f.answering(unrestored)
		f.holdFound(unrestored, l.SessionsOf(nil, unrestored, eachWhole, take), answers)
	}
}

// An unplaceable line is read whole: its state would leave it just as
// unplaced, feed after feed.
func (f *feed) rest(id string) ledger.Rest {
	switch {
	case f.whole[id]:
		return ledger.RestWhole
	case id == f.want.Page:
		return ledger.RestOnPage
	}
	return ledger.RestOnState
}

func (f *feed) answering(ids []string) (takenAnswers, func(string, ledger.Line)) {
	if !slices.Contains(ids, f.want.Page) {
		return nil, nil
	}
	answers := make(takenAnswers)
	return answers, answers.take
}

func (f *feed) holdFound(ids []string, read map[string]ledger.SessionFrom, answers takenAnswers) []string {
	found := make(map[string]ledger.SessionFrom, len(read))
	for id, from := range read {
		if _, held := f.sessions[id]; !held {
			found[id] = from
		}
	}
	for _, id := range ids {
		found[id] = read[id]
	}
	var unrestored []string
	for id, from := range found {
		if f.hold(id, from, answers) != nil {
			unrestored = append(unrestored, id)
		}
	}
	slices.Sort(unrestored)
	return unrestored
}

func (f *feed) unheld() []string {
	var ids []string
	add := func(id string) {
		s, held := f.sessions[id]
		if id != "" && (!held || f.whole[id] || id == f.want.Page && s.page == nil) {
			ids = append(ids, id)
		}
	}
	for id := range f.whole {
		add(id)
	}
	for _, id := range slices.Concat(f.want.Running, f.want.Log, []string{f.want.Page}) {
		add(id)
	}
	for id, today := range f.today {
		if f.want.List && today {
			add(id)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(ids)))
}

func (f *feed) hold(id string, from ledger.SessionFrom, answers takenAnswers) error {
	s, err := f.heldOf(id, from, answers)
	if err != nil {
		return err
	}
	f.sessions[id] = s
	delete(f.before, id)
	f.gains[id] = SessionGain{whole: true}
	f.last.read += s.held()
	return nil
}

func (f *feed) heldOf(id string, from ledger.SessionFrom, answers takenAnswers) (*heldSession, error) {
	return heldAsOf(id, from, answers, f.prices, f.fed.day, f.horizonOf(id), id == f.want.Page)
}

func readOf(lines []ledger.Line, answers map[string][]answered, prices ledger.Table, d LedgerDay, horizon instant, paged bool) *heldSession {
	return heldSessionOf(pricedAt(distinct(requestsIn(lines)), prices, d.Date), answers, prices, d, horizon, paged)
}

func heldAsOf(id string, from ledger.SessionFrom, answers takenAnswers, prices ledger.Table, d LedgerDay, horizon instant, paged bool) (*heldSession, error) {
	page := pageNone
	if paged {
		page = pageWhole
	}
	s, _, err := heldResting(id, from, answers, prices, d, horizon, page)
	return s, err
}

// heldResting's points take only answers after the base's day, as the base
// holds the rest. It fails, for its caller to read the session whole, if the
// base won't restore, its points can't place the answers since, or the horizon
// is before the base's end: the base holds sealed what a whole read would hold
// open.
func heldResting(id string, from ledger.SessionFrom, answers takenAnswers, prices ledger.Table, d LedgerDay, horizon instant, page pageRead) (*heldSession, *pageTally, error) {
	var since map[string][]answered
	if page != pageNone {
		since = answers.of(id, from.BaseDate())
	}
	if from.Base == nil {
		return readOf(from.Lines, since, prices, d, horizon, page != pageNone), nil, nil
	}
	s, err := restoredFrom(from, prices, d, page)
	if err != nil {
		return nil, nil, err
	}
	if horizon.compare(s.horizon) < 0 {
		return nil, nil, fmt.Errorf("hold a session of the digest of %s behind %v: before the end of its day", from.Base.Date, horizon.time())
	}
	base := s.page
	if page != pageNone {
		points, ok := base.points.tookDays(since, d)
		if !ok {
			return nil, nil, fmt.Errorf("hold the page of a session of the digest of %s on %s: its points can't place the answers since", from.Base.Date, d.Date)
		}
		s.page = base.pointed(points)
	}
	if since := requestsIn(from.Lines); len(since) > 0 {
		s = s.with(pricedAt(distinct(since), prices, d.Date))
	}
	return s.sealedAt(horizon), base, nil
}

func (s *heldSession) held() int {
	n := 0
	for _, c := range s.counts {
		n += c
	}
	return n
}

func (f *feed) horizonOf(id string) instant {
	return horizonAt(f.now, f.want.Pins[id])
}

func horizonAt(now time.Time, pins []time.Time) instant {
	return earlier(instantOf(now.Add(-openFor)), pinnedSince(now, pins))
}

// A session's horizon never moves back, as what's behind it is sealed.
func (f *feed) seal() {
	for id, s := range f.sessions {
		if f.gains[id].whole {
			continue
		}
		horizon := later(s.horizon, f.horizonOf(id))
		before, changed := f.before[id]
		if !changed && (len(s.open) == 0 || s.open[0].at.compare(horizon) >= 0) {
			continue
		}
		sealed := s.sealedAt(horizon)
		f.sessions[id], f.last.folded = sealed, f.last.folded+len(s.open)
		gain := SessionGain{sealed: s.open[:len(s.open)-len(sealed.open)]}
		if changed {
			gain.retold = retold(before.story, sealed.story)
		}
		f.gains[id] = gain
	}
}

func (f *feed) letGo() {
	logged := make(map[string]bool, len(f.want.Log))
	for _, id := range f.want.Log {
		logged[id] = true
	}
	for id, s := range f.sessions {
		list := f.want.List && (s.story.requests > 0 || f.running[id])
		switch {
		case !list && id != f.want.Page && !logged[id]:
			delete(f.sessions, id)
			delete(f.gains, id)
		case id != f.want.Page && s.page != nil:
			unpaged := *s
			unpaged.page = nil
			f.sessions[id] = &unpaged
		}
	}
	f.listing = f.listing && f.want.List
}

func cloneOrMake[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return make(map[K]V)
	}
	return maps.Clone(m)
}

func later(a, b instant) instant {
	if a.compare(b) >= 0 {
		return a
	}
	return b
}

func heldSessionOf(requests []heldRequest, answers map[string][]answered, prices ledger.Table, d LedgerDay, horizon instant, paged bool) *heldSession {
	s := &heldSession{horizon: horizon, sealed: newStory(prices, d), flights: make(map[string]heldFlights), counts: make(map[string]int)}
	if paged {
		s.page = newPageTally()
		s.page.points = pointingOf(answers, d)
	}
	s.open = requests
	s.taking(requests)
	return s.sealedAt(horizon)
}

func (s *heldSession) day() LedgerDay {
	return s.sealed.day
}

// The day before too, so a line that arrived before midnight is known when
// read again as the day turns.
func (s *heldSession) since() string {
	return dayfile.DateOf(dayfile.DayStart(s.day().Start, -1))
}

// gained reports false, for the session to be read whole, if it can't place a
// line: no id, decoded otherwise than the one held, new but behind the horizon,
// or of a day before since unless a whole read of it gives as many as were
// counted.
func (s *heldSession) gained(requests []heldRequest, whole bool) ([]heldRequest, bool) {
	since := s.since()
	counted := make(map[string]int)
	var added []heldRequest
	for i := range requests {
		r := &requests[i]
		date := dateOf(r)
		sum, held := s.heldSum(r, date)
		switch {
		case r.request == "":
			return nil, false
		case date < since:
			counted[date]++
		case held && sum == r.sum:
		case held, r.at.compare(s.horizon) < 0:
			return nil, false
		default:
			added = append(added, *r)
		}
	}
	for date, n := range counted {
		if !whole || s.counts[date] != n {
			return nil, false
		}
	}
	return added, true
}

func dateOf(r *heldRequest) string {
	return dayfile.DateOf(r.arrived())
}

func (s *heldSession) heldSum(r *heldRequest, date string) (uint64, bool) {
	f, held := heldFlight(s.flights[date], r.request, func(f flight) bool { return f.at == r.at })
	return f.sum, held
}

func heldFlight(held heldFlights, id string, is func(flight) bool) (knownLine, bool) {
	for ; held != nil; held = held.under {
		if i := slices.IndexFunc(held.top[id], func(f knownLine) bool { return is(f.flight) }); i >= 0 {
			return held.top[id][i], true
		}
	}
	return knownLine{}, false
}

func (s *heldSession) lined(t Told) bool {
	return s.linedAt(t.Request, t.Sent)
}

func (s *heldSession) linedAt(id string, at time.Time) bool {
	for _, flights := range s.flights {
		if _, held := heldFlight(flights, id, func(f flight) bool { return f.is(id, at) }); held {
			return true
		}
	}
	return false
}

func (s *heldSession) with(added []heldRequest) *heldSession {
	grown := *s
	grown.open = withRequests(s.open, added)
	grown.flights, grown.counts = maps.Clone(s.flights), maps.Clone(s.counts)
	grown.taking(added)
	return &grown
}

func (s *heldSession) taking(requests []heldRequest) {
	since := s.since()
	byDate := make(map[string]map[string][]knownLine)
	for i := range requests {
		r := &requests[i]
		date := dateOf(r)
		s.counts[date]++
		if date < since {
			continue
		}
		if byDate[date] == nil {
			byDate[date] = make(map[string][]knownLine)
		}
		byDate[date][r.request] = append(byDate[date][r.request], knownLine{flight: r.flight, sum: r.sum})
	}
	for date, flights := range byDate {
		s.flights[date] = s.flights[date].with(flights, len(flights), mergedFlights)
	}
}

func mergedFlights(under, over map[string][]knownLine) map[string][]knownLine {
	merged := maps.Clone(under)
	for id, flights := range over {
		merged[id] = append(slices.Clip(merged[id]), flights...)
	}
	return merged
}

func (s *heldSession) sealedAt(horizon instant) *heldSession {
	i, _ := slices.BinarySearchFunc(s.open, horizon, func(r heldRequest, h instant) int { return r.at.compare(h) })
	sealed := *s
	sealed.horizon = horizon
	if i > 0 {
		sealed.sealed = s.sealed.told(s.open[:i])
	}
	if s.page != nil {
		page := s.page
		if i > 0 {
			page = page.took(s.open[:i])
		}
		sealed.page = page.pointedAt(horizon, s.day())
	}
	sealed.open = slices.Clone(s.open[i:])
	sealed.story = sealed.sealed.told(sealed.open)
	return &sealed
}

// Old flights can go, as counts are enough for a day read again whole.
func (s *heldSession) on(day LedgerDay, prices ledger.Table) *heldSession {
	rolled := *s
	rolled.sealed = s.sealed.on(day)
	rolled.open = pricedAt(s.open, prices, day.Date)
	since := rolled.since()
	rolled.flights = maps.Clone(s.flights)
	maps.DeleteFunc(rolled.flights, func(date string, _ heldFlights) bool { return date < since })
	rolled.story = rolled.sealed.told(rolled.open)
	return &rolled
}

func retold(was, is *story) []flight {
	var flights []flight
	if was.begun != is.begun || was.first != is.first {
		flights = append(flights, firstOf(was)...)
		flights = append(flights, firstOf(is)...)
	}
	made := make(map[flight]move, len(was.moves))
	for _, m := range was.moves {
		made[m.by] = m
	}
	for _, m := range is.moves {
		if before, ok := made[m.by]; !ok || !before.same(m) {
			flights = append(flights, m.flights()...)
			flights = append(flights, before.flights()...)
		}
		delete(made, m.by)
	}
	for _, m := range made {
		flights = append(flights, m.flights()...)
	}
	return flights
}

func firstOf(s *story) []flight {
	if !s.begun {
		return nil
	}
	return []flight{s.first}
}

func (m move) flights() []flight {
	var flights []flight
	if m.by != (flight{}) {
		flights = append(flights, m.by)
	}
	if m.rewrote != nil {
		flights = append(flights, m.rewrote.flight)
	}
	return flights
}

func (m move) same(o move) bool {
	sameCost := m.cost == o.cost || m.cost != nil && o.cost != nil && *m.cost == *o.cost
	sameRewrote := (m.rewrote == nil) == (o.rewrote == nil) && (m.rewrote == nil || m.rewrote.flight == o.rewrote.flight)
	return m.by == o.by && slices.Equal(m.tried, o.tried) && m.at.Equal(o.at) && m.model == o.model && m.from == o.from && m.to == o.to &&
		m.reason == o.reason && m.settled == o.settled && m.written == o.written && sameCost && sameRewrote
}

// With adds only the sessions h doesn't hold, priced as h is. It's fed as of
// the later of the two, so a clock set back behind either is noticed.
func (h HeldSessions) With(found HeldSessions) HeldSessions {
	if h.fed.at.IsZero() {
		h.last = found.last
	}
	if h.fedWith(found) {
		h.unread = found.unread
	}
	if found.fed.at.After(h.fed.at) {
		h.fed = found.fed
	}
	sessions := cloneOrMake(h.sessions)
	for id, s := range found.sessions {
		if _, held := sessions[id]; !held {
			sessions[id] = s
		}
	}
	h.sessions, h.listing, h.feeds = sessions, h.listing || found.listing, max(h.feeds, found.feeds)
	return h
}

// Only a session held can have missed lines, so of two holding some, the
// earlier fed wins.
func (h HeldSessions) fedWith(found HeldSessions) bool {
	if found.unread.at.IsZero() || h.unread.at.IsZero() {
		return h.unread.at.IsZero()
	}
	holds, finds := len(h.sessions) > 0, len(found.sessions) > 0
	switch {
	case holds != finds:
		return finds
	case holds:
		return found.unread.at.Before(h.unread.at)
	}
	return h.unread.at.Before(found.unread.at)
}

func (h HeldSessions) Without(held HeldSessions) HeldSessions {
	h.sessions = maps.Clone(h.sessions)
	maps.DeleteFunc(h.sessions, func(id string, _ *heldSession) bool { _, ok := held.sessions[id]; return ok })
	return h
}

// at rolls sessions to now's day, for a look before the feed that would.
func (h HeldSessions) at(now time.Time) HeldSessions {
	day := Today(now)
	var rolled map[string]*heldSession
	for id, s := range h.sessions {
		if s.day().Date >= day.Date {
			continue
		}
		if rolled == nil {
			rolled = maps.Clone(h.sessions)
		}
		rolled[id] = s.on(day, h.prices)
	}
	if rolled != nil {
		h.sessions = rolled
	}
	return h
}

func (h HeldSessions) List(live ListLive) SessionList {
	h = h.at(live.Now)
	stories := make(map[string]*story, len(h.sessions))
	for id, s := range h.sessions {
		stories[id] = s.story
	}
	return listOf(stories, newLister(live.Running, live.Unlisted, live.Stream, live.Projects, live.Now), h.prices)
}

// Awaited are the days before today that requests the stream says ended are
// filed on, their lines still to come. Today's tail never reads those days, so
// each must be read again.
func (h HeldSessions) Awaited(live ListLive) []string {
	today := Today(live.Now)
	var dates []string
	for id, told := range live.Stream.hearing().told {
		s := h.sessions[id]
		for _, t := range told {
			if s != nil && s.lined(t) || toldRow(t, live.Now).Stage != RowEnded {
				continue
			}
			if day, ok := t.FiledOn(); ok && day.Start.Before(today.Start) {
				dates = append(dates, day.Date)
			}
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(dates)))
}

// Every line filed before the day of its last feed was taken in, so only that
// day and those after are read again.
func (h HeldSessions) Unread(missed []string) []string {
	return slices.DeleteFunc(slices.Clone(missed), func(date string) bool { return date < h.unread.day.Date })
}

func (h HeldSessions) Len() int {
	return len(h.sessions)
}

func (h HeldSessions) Holding() Holding {
	held := Holding{Day: h.fed.day.Date, Open: make(map[string]int, len(h.sessions)), Gained: h.last.gained, Folded: h.last.folded, Read: h.last.read}
	for id, s := range h.sessions {
		held.Open[id] = len(s.open)
		for _, flights := range s.flights {
			for layer := flights; layer != nil; layer = layer.under {
				for _, f := range layer.top {
					held.Keys += len(f)
				}
			}
		}
	}
	return held
}

func (h HeldSessions) storyOf(id string) *story {
	if s, ok := h.sessions[id]; ok {
		return s.story
	}
	return newStory(h.prices, h.fed.day)
}

func (h HeldSessions) namingOf(id string) naming {
	if s, ok := h.sessions[id]; ok {
		return s.story.naming
	}
	return naming{}
}

func (h HeldSessions) dirOf(id string) string {
	if s, ok := h.sessions[id]; ok {
		return s.story.dir
	}
	return ""
}

func StreamWanted(s Stream) SessionsWanted {
	return SessionsWanted{Pins: pinsOf(s)}
}

func (h HeldSessions) Unheld(ids []string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { _, held := h.sessions[id]; return held })
}
