package views

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// Four seeds that between them meet every hard moment in any zone.
var spreadSeeds = []uint64{8, 11, 12, 13}

// Not the sessions' second day, as s's page held across that midnight would
// rest on no state.
const spreadRepriced = "2026-10-10"

const (
	onYesterdayLate  = "at 23:59, sessions resting on the day before's digest"
	yesterdayRaw     = "past midnight, the day before read raw, sessions resting on an older digest"
	onYesterdayEarly = "at 01:30, sessions resting on the day before's digest"
	idleThenActive   = "a run of days broken and resumed: a session idle for days, then active today, resting on its old state"
	pageOnState      = "a page open in the store on a session a digest holds a state of, resting on it and its chain of parts"
	givenAgain       = "a line of the day before given again once its digest stands, its session read whole"
	zoneEarly        = "a zone change's early line in a near day's file, its session resting on none"
	zoneLate         = "a zone change's late line in a day's file, arrived the day after, its session resting on none or an older state"
	pinnedAcross     = "a request in flight across midnight, its session's state at the day before's end"
	wantedAgain      = "a session the store held across the moments let go, then wanted again, resting on its state"
	fedAcrossOne     = "the store held across one in the morning, fed as the day before's digest comes to stand"
)

var spreadMoments = slices.Concat([]string{
	onYesterdayLate, yesterdayRaw, onYesterdayEarly, idleThenActive, pageOnState, givenAgain, zoneEarly, zoneLate, pinnedAcross, wantedAgain,
	fedAcrossOne, settledAfter, flightAcross, agentAcross, idlessStored, idlessLater, turnStoppedShort,
}, pageMoments, findMoments, logMoments, filteredMoments, turnMoments(), upsetMoments())

// Every view read over digests must be the view read raw.
func TestEveryViewOverDigestsIsTheViewReadRaw(t *testing.T) {
	t.Parallel()
	prices := digestPrices(t, changingPricesFrom(spreadRepriced))
	met := metOfEachSeed(t, spreadSeeds, func(t *testing.T, seed uint64, met map[string]bool) {
		w := newSpread(t, seed, prices[seed%uint64(len(prices))], met)
		for i, at := range w.moments() {
			w.by(at)
			w.upset(at)
			w.check(i, at)
		}
	})
	for _, moment := range slices.Concat(spreadMoments, costedEither(prices), pagePricedEither(prices), loggedPricedEither(prices)) {
		if !met[moment] {
			t.Errorf("no spread world meets %s", moment)
		}
	}
}

func costedEither(prices []pricedAs) []string {
	var moments []string
	for _, p := range prices {
		moments = append(moments, costedOtherwise(p.name))
	}
	return moments
}

func spreadWorld(seed uint64) (lines []ledger.Line, early, late ledger.Line) {
	lines = twiceGiven(idlessOnce(againRun(seed)))
	k := renamed(generatedRun(seed+1), "k")
	for i := range k {
		k[i] = movedOn(k[i], 2)
	}
	idle := renamed(generatedSession(seed+2), "idle")
	half := idle[arrivalOrder(idle)[len(idle)/2]].At
	for i := range idle {
		if !idle[i].At.Before(half) {
			idle[i] = movedOn(idle[i], 3)
		}
	}
	lines = slices.Concat(lines, k, idle)
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	if seed == crowdedSeed {
		lines = crowded(lines, dayfile.DateOf(idle[arrivalOrder(idle)[len(idle)-1]].At))
	}
	early = k[arrivalOrder(k)[0]]
	early.Request, early.At = "zone-early", dayfile.DayStart(early.At.Local(), 1).Add(-30*time.Minute)
	late = idle[arrivalOrder(idle)[len(idle)-1]]
	late.Request, late.At = "zone-late", dayfile.DayStart(late.At.Local(), 1).Add(30*time.Minute)
	return lines, early, late
}

func idlessOnce(lines []ledger.Line) []ledger.Line {
	order := arrivalOrder(lines)
	first := lines[order[slices.IndexFunc(order, func(i int) bool { return lines[i].Session == pageSession })]]
	second := dayfile.DayStart(first.At.Local(), 1)
	if i := slices.IndexFunc(order, func(i int) bool {
		return lines[i].Session == pageSession && isRequest(&lines[i]) && !lines[i].At.Before(second)
	}); i >= 0 {
		lines[order[i]].Request = ""
	}
	return lines
}

func twiceGiven(lines []ledger.Line) []ledger.Line {
	idless := slices.IndexFunc(lines, func(l ledger.Line) bool { return l.Session == pageSession && l.Request == "" && isRequest(&l) })
	if idless < 0 {
		return lines
	}
	day := dayfile.DateOf(lines[idless].At)
	twice := []int{idless}
	if i := slices.IndexFunc(lines, func(l ledger.Line) bool {
		return l.Session == pageSession && l.Request != "" && isRequest(&l) && dayfile.DateOf(l.At) == day
	}); i >= 0 {
		twice = append(twice, i)
	}
	slices.Sort(twice)
	for _, i := range slices.Backward(twice) {
		lines = slices.Insert(lines, i+1, lines[i])
	}
	return lines
}

// Its idle session ends early enough for the crowd to be done by evening.
const crowdedSeed = 11

// With the three given twice, one short of the Follower's read-back stop, and
// more than three chunks of rows. No more, as each slows every read.
const crowdRun = readBackRun - 4

func crowded(lines []ledger.Line, date string) []ledger.Line {
	var last time.Time
	for _, l := range lines {
		if end := ended(&l); dayfile.DateOf(l.At) == date && end.After(last) {
			last = end
		}
	}
	first := ledger.Line{
		At: dayfile.DayStart(last, -2).Add(12 * time.Hour).UTC(), Request: "crowded-1", Kind: ledger.KindMessage, Session: "crowded", Model: foldOpus,
		Account: "work", Reason: "new", Status: 200, Attempts: 1, TotalMS: 3000, Class: ledger.ClassMain, Prompt: "c1",
	}
	again := first
	again.At, again.Request, again.Reason, again.Prompt = last.Add(time.Minute).UTC(), "crowded-2", "sticky", "c2"
	check := ledger.Line{
		At: last.Add(30 * time.Second).UTC(), Request: "crowded-check", Kind: ledger.KindCheck, Session: "crowded", Model: foldOpus, Account: "work",
		Status: 200, TotalMS: 500,
	}
	lines = append(lines, first, check, again)
	for i := range crowdRun {
		lines = append(lines, ledger.Line{
			At: ended(&again).Add(time.Minute + time.Duration(i)*20*time.Second).UTC(), Request: fmt.Sprintf("crowd-%04d", i), Kind: ledger.KindMessage,
			Status: 200, TotalMS: 1000,
		})
	}
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	return givenLater(givenElsewhere(givenAcross(givenAcross(lines, date, 2, false), date, 3, true), date, 4, "work", "personal"), date)
}

func givenAcross(lines []ledger.Line, date string, chunk int, idless bool) []ledger.Line {
	i := onDay(lines, date)[chunk*rowsAChunk-1]
	lines[i].Status = 500
	if idless {
		lines[i].Request = ""
	}
	return slices.Insert(lines, i+1, lines[i])
}

func givenElsewhere(lines []ledger.Line, date string, chunk int, first, again string) []ledger.Line {
	i := onDay(lines, date)[(chunk-1)*rowsAChunk+rowsAChunk/2]
	lines[i].Account = first
	copied := lines[i]
	copied.Account = again
	return slices.Insert(lines, i+1, copied)
}

func givenLater(lines []ledger.Line, date string) []ledger.Line {
	start, _, _ := dayfile.Day(date)
	late := ledger.Line{At: start.Add(23*time.Hour + 30*time.Minute).UTC(), Request: "crowd-late", Kind: ledger.KindMessage, Status: 200, TotalMS: 1000}
	copied := late
	copied.TotalMS = (72 * time.Hour).Milliseconds()
	i, _ := slices.BinarySearchFunc(lines, ended(&late), func(l ledger.Line, end time.Time) int { return ended(&l).Compare(end) })
	return slices.Insert(lines, i, late, copied)
}

func onDay(lines []ledger.Line, date string) []int {
	var on []int
	for i := range lines {
		if dayfile.DateOf(lines[i].At) == date {
			on = append(on, i)
		}
	}
	return on
}

func renamed(lines []ledger.Line, id string) []ledger.Line {
	named := slices.Clone(lines)
	for i := range named {
		named[i].Session = id
	}
	return named
}

func movedOn(l ledger.Line, days int) ledger.Line {
	l.At = l.At.In(time.Local).AddDate(0, 0, days)
	return l
}

type spread struct {
	*digestChain
	early, late ledger.Line
	beside      map[string]string
	based, raw  *ledger.Follower
	prices      pricedAs
	held        across
	paging      *pageAcross
	upsets      int
	pageUpsets  int
	headUpsets  int
	rowsUpsets  int
	planted     int
	made        *upsetMade
	rowsMade    *upsetMade
	filedLate   []ledger.Line
	headMade    *headUpset
	spoiled     map[string]ledger.Member
	relogged    map[string]bool
	met         map[string]bool
}

type across struct {
	based, raw HeldSessions
	tail       ledgerTail
	restsOn    map[string]string
	ever       map[string]bool
}

func newSpread(t *testing.T, seed uint64, prices pricedAs, met map[string]bool) *spread {
	t.Helper()
	lines, early, late := spreadWorld(seed)
	c := newDigestChain(t, fmt.Sprintf("spread world %d, %s", seed, prices.name), seed, lines)
	clock := func() time.Time { return c.at }
	w := &spread{
		digestChain: c, early: early, late: late, prices: prices, met: met,
		based:  ledger.NewFollower(c.state, clock, ledger.CapsOf(nil, nil), DigestVersion, quiet),
		raw:    ledger.NewFollower(c.state, clock, ledger.CapsOf(nil, nil), DigestVersion+1, quiet),
		held:   across{based: HoldSessions(prices.read), raw: HoldSessions(prices.read), restsOn: make(map[string]string), ever: make(map[string]bool)},
		beside: make(map[string]string), spoiled: make(map[string]ledger.Member), relogged: make(map[string]bool),
	}
	w.fileBeside(dayfile.DateOf(dayfile.DayStart(early.At, 1)), early)
	w.fileBeside(dayfile.DateOf(dayfile.DayStart(late.At, -1)), late)
	w.held.tail = ledgerTail{l: w.raw, day: Today(w.moments()[0]).Date}
	return w
}

func (w *spread) filedUnder(l ledger.Line) string {
	if date, beside := w.beside[l.Request]; beside {
		return date
	}
	return dayfile.DateOf(l.At)
}

func (w *spread) fileLine(l ledger.Line) {
	w.file(w.filedUnder(l), l)
	w.lines = append(w.lines, l)
}

func (w *spread) fileBeside(date string, l ledger.Line) {
	w.beside[l.Request] = date
	w.fileLine(l)
}

func (w *spread) moments() []time.Time {
	last := slices.MaxFunc(w.lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) }).At
	var moments []time.Time
	for _, day := range w.days() {
		if day.Start.Before(dayfile.DayStart(last, 2)) {
			moments = append(moments, day.Start.Add(-time.Minute), day.Start.Add(time.Minute), day.Start.Add(59*time.Minute), day.Start.Add(90*time.Minute))
		}
	}
	return moments
}

// Flights up to the day a session rests on are set aside, as a restored session
// holds none.
func (w *spread) check(i int, now time.Time) {
	w.t.Helper()
	m := w.momentAt(i, now)
	w.same(m, "the List, as the sessions verb prints it", func(l Ledger) any {
		return ListSessions(SessionSources{Unlisted: true, Ledger: l, Prices: w.prices.read, Now: now})
	})
	listed := readingThrough(w.based)
	dashboards := func(l Ledger) SessionList {
		return ListSessions(SessionSources{Running: m.running, Stream: m.stream, Ledger: l, Prices: w.prices.read, Now: now})
	}
	w.alike(now, "the List, as the dashboard's first read lists it", dashboards(listed), dashboards(m.raw))
	m.based.got.add(listed.got)
	w.same(m, "the routing card's costs", func(l Ledger) any {
		return ListSessions(SessionSources{Running: m.running, Ledger: l, Prices: w.prices.read, Now: now}).Sessions
	})
	w.same(m, "the Log's sessions", func(l Ledger) any { return w.logSessions(l, m) })
	w.sameFind(m)
	w.sameLog(m)
	w.sameFiltered(m)

	paged := ListWanted(m.running, m.stream)
	paged.Page = pageSession
	based, raw := w.fresh(m.based, paged, now), w.fresh(m.raw, paged, now)
	w.sameStores(m, "the store, as the List's first read holds it, s's page open", based, raw, m.based.got.dates(), paged.Page)
	w.givenAgain(m, "the store, as the List's first read holds it", based, raw, paged)
	w.feedHeld(m)
	pages := w.checkPages(m)
	w.checkTurns(m, pages)
	w.checkStopped(m)
	w.noteRested(m, raw)
	w.note(m, listed.got.dates())
	w.judgeUpset(m, pages)
	if len(m.raw.got.states) > 0 {
		w.t.Errorf("%s at %v: the Follower reading raw gave %v resting on a digest's state, want none", w.name, now, m.raw.got.dates())
	}
}

type moment struct {
	i          int
	now        time.Time
	running    []status.Session
	stream     Stream
	based, raw reading
	found      *sidesRead
	logged     *rowsNoted
	today      []ledger.Held
	again      *Taken
}

func (w *spread) momentAt(i int, now time.Time) moment {
	day := Today(now)
	m := moment{
		i: i, now: now, running: w.running(now), stream: w.pinning(now), today: w.raw.Day(day.Date),
		based: readingThrough(w.based), raw: readingThrough(w.raw), found: readingSides(w.based), logged: readingRows(w.based),
	}
	if now.Hour() == 1 {
		yesterday := yesterdayOf(day)
		again := Took(nil, map[string][]ledger.Held{yesterday: w.raw.Day(yesterday)})
		m.again = &again
	}
	return m
}

func (w *spread) feedHeld(m moment) {
	w.t.Helper()
	want, held := w.heldWants(m), &w.held
	t := held.tail.at(m.now)
	fed := readingThrough(w.based)
	based, gains := held.based.Fed(fed, t, want, m.now)
	raw, _ := held.raw.Fed(m.raw, t, want, m.now)
	m.based.got.add(fed.got)
	rested := fed.got.dates()
	yesterday := yesterdayOf(Today(m.now))
	for id, gain := range gains {
		if !gain.whole {
			continue
		}
		if _, was := held.based.sessions[id]; !was && held.ever[id] && rested[id] != "" {
			w.met[wantedAgain] = true
		}
		held.restsOn[id], held.ever[id] = rested[id], true
	}
	if m.now.Hour() == 1 && len(held.based.sessions) > 0 && slices.Contains(slices.Collect(maps.Values(rested)), yesterday) {
		w.met[fedAcrossOne] = true
	}
	w.sameStores(m, "the store held across the moments", based, raw, held.restsOn, want.Page)
	held.based, held.raw = w.givenAgain(m, "the store held across the moments", based, raw, want)
}

func (w *spread) heldWants(m moment) SessionsWanted {
	shift, running := m.i+int(w.seed), m.running
	if shift%3 == 2 {
		running = nil
	}
	want := ListWanted(running, m.stream)
	if shift%4 < 2 {
		want.Page = pageSession
	}
	return want
}

func (w *spread) givenAgain(m moment, what string, based, raw HeldSessions, want SessionsWanted) (HeldSessions, HeldSessions) {
	w.t.Helper()
	if m.again == nil {
		return based, raw
	}
	based, basedGains := based.Fed(m.based, *m.again, want, m.now)
	raw, rawGains := raw.Fed(m.raw, *m.again, want, m.now)
	w.sameStores(m, what+", given the day before's lines again", based, raw, nil, want.Page)
	for id, gain := range basedGains {
		if id != want.Page && gain.whole && !rawGains[id].whole {
			w.met[givenAgain] = true
		}
	}
	return based, raw
}

func (w *spread) running(now time.Time) []status.Session {
	var running []status.Session
	for _, id := range sessionsIn(w.lines) {
		running = append(running, status.Session{ID: id, Assignments: []status.Assignment{{Model: foldOpus, Account: "work", Reason: "sticky", LastSeen: now}}})
	}
	return running
}

func (w *spread) pinning(now time.Time) Stream {
	sent := dayfile.DayStart(now, 0).Add(-30 * time.Minute)
	var last *ledger.Line
	for i := range w.lines {
		if l := &w.lines[i]; isRequest(l) && l.At.Before(sent) && (last == nil || l.At.After(last.At)) {
			last = l
		}
	}
	if last == nil {
		return Stream{}
	}
	pinned := Told{Request: "pinned", Session: last.Session, Model: last.Model, Account: last.Account, Class: ledger.ClassMain, Sent: sent, Heard: sent}
	return Stream{Requests: map[string]Told{pinned.Request: pinned}}
}

func (w *spread) fresh(l LedgerSessions, want SessionsWanted, now time.Time) HeldSessions {
	held, _ := HoldSessions(w.prices.read).Fed(l, Taken{}, want, now)
	return held
}

func (w *spread) logSessions(l Ledger, m moment) []LogSession {
	read, today := ReadLog(w.prices.read), RecordsOf(m.today)
	held, gains := HoldSessions(w.prices.read).Fed(l, Took(m.today, nil), SessionsWanted{Log: read.Wanted(Stream{}, today)}, m.now)
	read = read.Taken(today, true, LogTaking{Held: held, Gains: gains, Now: m.now})
	lines := make(map[string]int)
	for _, h := range m.today {
		lines[h.Session]++
	}
	return LogSessions(LogSessionSources{Read: read, Held: held, Lines: lines, Unlisted: true, Now: m.now})
}

func (w *spread) same(m moment, view string, read func(l Ledger) any) {
	w.t.Helper()
	w.alike(m.now, view, read(m.based), read(m.raw))
}

func (w *spread) alike(now time.Time, view string, got, want any) {
	w.t.Helper()
	if !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s at %v: %s, over digests, is\n%+v\nwant, as read raw\n%+v", w.name, now, view, got, want)
	}
}

func (w *spread) sameStores(m moment, what string, got, want HeldSessions, through map[string]string, page string) {
	w.t.Helper()
	now := m.now
	either := cloneOrMake(got.sessions)
	maps.Copy(either, want.sessions)
	for _, id := range slices.Sorted(maps.Keys(either)) {
		g, h := got.sessions[id], want.sessions[id]
		switch {
		case g == nil || h == nil:
			w.t.Errorf("%s at %v: %s holds session %s %t, want %t, as read raw", w.name, now, what, id, g != nil, h != nil)
		case !sameHeld(unpaged(g, id == page), unpaged(h, id == page), through[id]):
			q := queryOf(w.lines)
			w.t.Errorf("%s at %v: %s holds session %s\n%s\nflights %v\nwant, as read raw\n%s\nflights %v", w.name, now, what, id,
				heldSaid(g, q), flightsSaid(g, through[id]), heldSaid(h, q), flightsSaid(h, through[id]))
		}
	}
	if page != "" {
		w.alike(now, what+", "+page+"'s page", pageShown(got, page, m), pageShown(want, page, m))
	}
	live := ListLive{Unlisted: true, Stream: m.stream, Now: now}
	if g, h := got.List(live), want.List(live); !reflect.DeepEqual(g, h) {
		w.t.Errorf("%s at %v: %s lists\n%+v\nwant, as read raw\n%+v", w.name, now, what, g, h)
	}
}

func unpaged(s *heldSession, aside bool) *heldSession {
	if !aside {
		return s
	}
	without := *s
	without.page = nil
	return &without
}

func flightsSaid(s *heldSession, through string) map[string]int {
	said := make(map[string]int)
	for date, flights := range flightsAfter(s.flights, through) {
		for layer := flights; layer != nil; layer = layer.under {
			for _, f := range layer.top {
				said[date] += len(f)
			}
		}
	}
	return said
}

func pageShown(h HeldSessions, id string, m moment) shownPage {
	s := h.sessions[id]
	if s == nil || s.page == nil {
		return shownPage{}
	}
	page := HeldPage{id: id, day: Today(m.now), prices: h.prices, keep: ledgerKept(0), record: s, read: m.now}
	return shownPageOf(page, PageLive{Unlisted: true, Stream: m.stream.Of(id), Now: m.now})
}

func (w *spread) restingOn() map[string]*ledger.SessionBase {
	bases := make(map[string]*ledger.SessionBase)
	for id, from := range w.based.SessionsOf(nil, sessionsIn(w.lines), nil, nil) {
		if from.Base != nil {
			bases[id] = from.Base
		}
	}
	return bases
}

// Each take is passed on as given, so the ledger decodes what it would for the
// view.
type reading struct {
	Ledger
	got *basesGot
}

func readingThrough(f *ledger.Follower) reading {
	return reading{Ledger: f, got: &basesGot{
		states: make(map[string]*ledger.SessionBase), pages: make(map[string]ledger.SessionFrom), none: make(map[string]bool), paged: make(map[string]bool),
	}}
}

func (r reading) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return r.got.noted(r.Ledger.Sessions(in, ids, r.got.asking(rest), take))
}

func (r reading) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return r.got.noted(r.Ledger.SessionsOf(in, ids, r.got.asking(rest), take))
}

type basesGot struct {
	states map[string]*ledger.SessionBase
	pages  map[string]ledger.SessionFrom
	none   map[string]bool
	paged  map[string]bool
}

func (g *basesGot) asking(rest func(string) ledger.Rest) func(string) ledger.Rest {
	return func(id string) ledger.Rest {
		on := ledger.RestOnState
		if rest != nil {
			on = rest(id)
		}
		if on == ledger.RestOnPage {
			g.paged[id] = true
		}
		return on
	}
}

func (g *basesGot) noted(sessions map[string]ledger.SessionFrom) map[string]ledger.SessionFrom {
	for id, from := range sessions {
		if from.Base == nil {
			g.none[id] = true
			continue
		}
		if was := g.states[id]; was == nil || from.Base.Date > was.Date {
			g.states[id] = from.Base
		}
		if was := g.pages[id].Base; len(from.Parts) > 0 && (was == nil || from.Base.Date > was.Date) {
			g.pages[id] = ledger.SessionFrom{Base: from.Base, Parts: from.Parts}
		}
	}
	return sessions
}

func (g *basesGot) add(o *basesGot) {
	for id, base := range o.states {
		g.noted(map[string]ledger.SessionFrom{id: {Base: base}})
	}
	g.noted(o.pages)
	maps.Copy(g.none, o.none)
	maps.Copy(g.paged, o.paged)
}

func (g *basesGot) restedPage(id string) (ledger.SessionFrom, bool) {
	from := g.pages[id]
	return from, from.Base != nil && !g.none[id]
}

func (g *basesGot) refusedPage(id string) bool {
	return g.pages[id].Base != nil && g.none[id]
}

func (g *basesGot) dates() map[string]string {
	dates := make(map[string]string, len(g.states))
	for id, base := range g.states {
		dates[id] = base.Date
	}
	return dates
}

func (w *spread) noteRested(m moment, whole HeldSessions) {
	w.t.Helper()
	for id, base := range m.based.got.states {
		held := whole.sessions[id]
		if held == nil {
			continue
		}
		start, _, _ := dayfile.Day(base.Date)
		built, err := restoredFrom(ledger.SessionFrom{Base: base}, ledger.Pricing, Today(dayfile.DayStart(start, 1)), pageNone)
		if err != nil {
			w.t.Fatalf("%s at %v: session %s rests on a state that won't restore: %v", w.name, m.now, id, err)
		}
		lines := slices.DeleteFunc(slices.Clone(w.lines), func(l ledger.Line) bool { return l.Session != id || l.At.After(m.now) })
		r := &restoring{t: w.t, name: w.name, seed: w.seed, prices: w.prices, lines: lines, requests: heldRequestsOf(lines), met: w.met}
		r.note(trip{r: r, from: dayState{day: Today(start), held: built}, on: Today(m.now), whole: held})
	}
}

func (w *spread) note(m moment, listed map[string]string) {
	now, stream, bases, none := m.now, m.stream, m.based.got.dates(), m.based.got.none
	ids := sessionsIn(w.lines)
	today := Today(now)
	yesterday := yesterdayOf(today)
	onYesterday := slices.ContainsFunc(ids, func(id string) bool { return listed[id] == yesterday })
	onOlder := slices.ContainsFunc(ids, func(id string) bool { return listed[id] != "" && listed[id] < yesterday })
	for _, moment := range []struct {
		name string
		met  bool
	}{
		{name: onYesterdayLate, met: now.Hour() == 23 && onYesterday},
		{name: yesterdayRaw, met: now.Hour() == 0 && onOlder && !onYesterday},
		{name: onYesterdayEarly, met: now.Hour() == 1 && onYesterday},
		{name: idleThenActive, met: bases["idle"] != "" && bases["idle"] < yesterday && w.arrivedOn("idle", today, now)},
		{name: pageOnState, met: m.based.got.paged[pageSession] && m.based.got.pages[pageSession].Base != nil},
		{name: zoneEarly, met: !w.early.At.After(now) && none[w.early.Session] && bases[w.early.Session] == "" && w.digestHolds(dayfile.DateOf(w.early.At), w.early.Session)},
		{name: zoneLate, met: !w.late.At.After(now) && (none[w.late.Session] || bases[w.late.Session] != "") && bases[w.late.Session] < w.filedUnder(w.late) && w.digested(w.filedUnder(w.late))},
		{name: pinnedAcross, met: now.Hour() == 1 && slices.ContainsFunc(slices.Collect(maps.Values(stream.Requests)), func(t Told) bool {
			return bases[t.Session] == yesterday
		})},
	} {
		w.met[moment.name] = w.met[moment.name] || moment.met
	}
}

func (w *spread) arrivedOn(id string, day LedgerDay, now time.Time) bool {
	return slices.ContainsFunc(w.lines, func(l ledger.Line) bool { return l.Session == id && day.Holds(l.At) && !l.At.After(now) })
}

func (w *spread) digested(date string) bool {
	_, handed := w.digests.handed[date]
	return handed
}

func (w *spread) digestHolds(date, id string) bool {
	return w.digests.states[date][id] != nil
}

const (
	lateOnDigested     = "a late line onto the day before, after its digest, of a session resting on its state of it, its page opened then falling back behind the day"
	lateCascading      = "a late line onto D-2, after D-1's and D's digests, of a session resting on a state of one of them, its page opened then falling back behind D-2"
	lateNeverRan       = "a late line of a session onto a day before its state's, a day it never ran on"
	digestGone         = "a digest deleted, a session resting on the day after's state and on none of the day's lines, its page opened then falling back behind the day"
	digestOtherVersion = "the day before's digest of the version before the views'"
	dayPruned          = "the first day's lines pruned under a state resting on them"
)

type upsetting struct {
	moment string
	upset  func(w *spread, now time.Time) (upsetJudged, string)
}

type upsetJudged func(m moment, pages map[string]openedPage) bool

type upsetMade struct {
	moment string
	judged upsetJudged
	page   string
}

func madeMeets(upset func(w *spread, now time.Time) bool) func(w *spread, now time.Time) (upsetJudged, string) {
	return func(w *spread, now time.Time) (upsetJudged, string) {
		if !upset(w, now) {
			return nil, ""
		}
		return func(moment, map[string]openedPage) bool { return true }, ""
	}
}

var upsets = []upsetting{
	{moment: lateOnDigested, upset: lateOnto(1)},
	{moment: lateCascading, upset: lateOnto(3)},
	{moment: lateNeverRan, upset: madeMeets((*spread).lateNeverRan)},
	{moment: digestGone, upset: (*spread).digestGone},
	{moment: digestOtherVersion, upset: madeMeets((*spread).digestOtherVersion)},
	{moment: dayPruned, upset: madeMeets((*spread).dayPruned)},
}

func upsetMoments() []string {
	var moments []string
	for _, u := range slices.Concat(upsets, pageUpsets, rowsUpsets) {
		moments = append(moments, u.moment)
	}
	return moments
}

func (w *spread) upset(now time.Time) {
	w.made, w.rowsMade, w.filedLate, w.headMade = nil, nil, nil, nil
	switch {
	case headsUpsetAt(now):
		w.upsetHead(now)
	case yesterdayStands(now):
		w.made = upsets[(w.upsets+int(w.seed))%len(upsets)].made(w, now)
		w.upsets++
	case pagesOpenAt(now):
		w.rowsMade = w.madeUnmet(rowsUpsets, &w.rowsUpsets, now)
		w.made = w.madeUnmet(pageUpsets, &w.pageUpsets, now)
	}
}

func (w *spread) madeUnmet(us []upsetting, n *int, now time.Time) *upsetMade {
	for range us {
		u := us[(*n+int(w.seed))%len(us)]
		*n++
		if w.met[u.moment] {
			continue
		}
		if made := u.made(w, now); made != nil {
			return made
		}
	}
	return nil
}

func (u upsetting) made(w *spread, now time.Time) *upsetMade {
	judged, page := u.upset(w, now)
	if judged == nil {
		return nil
	}
	return &upsetMade{moment: u.moment, judged: judged, page: page}
}

func yesterdayStands(now time.Time) bool {
	return now.Hour() == 23 || now.Hour() == 1
}

func (w *spread) judgeUpset(m moment, pages map[string]openedPage) {
	for _, u := range []*upsetMade{w.made, w.rowsMade} {
		if u != nil && u.judged(m, pages) {
			w.met[u.moment] = true
		}
	}
}

func lateOnto(back int) func(w *spread, now time.Time) (upsetJudged, string) {
	return func(w *spread, now time.Time) (upsetJudged, string) {
		date := dayfile.DateOf(dayfile.DayStart(now, -back))
		states := w.restingOn()
		for _, id := range pageFirst(slices.Collect(maps.Keys(states))) {
			base := states[id]
			if _, rests := base.RestsOn[date]; !rests || back > 1 && base.Date == date {
				continue
			}
			if i := slices.IndexFunc(w.lines, func(l ledger.Line) bool { return l.Session == id && w.filedUnder(l) == date }); i >= 0 {
				w.fileLate(w.another(w.lines[i]))
				return fellBehind(id, date), id
			}
		}
		return nil, ""
	}
}

func pageFirst(ids []string) []string {
	slices.Sort(ids)
	if i := slices.Index(ids, pageSession); i > 0 {
		ids = slices.Insert(slices.Delete(ids, i, i+1), 0, pageSession)
	}
	return ids
}

func fellBehind(id, date string) upsetJudged {
	return func(_ moment, pages map[string]openedPage) bool {
		o, opened := pages[id]
		if !opened {
			return false
		}
		from, rested := o.got.restedPage(id)
		return o.got.none[id] || rested && from.Base.Date < date
	}
}

func (w *spread) another(l ledger.Line) ledger.Line {
	l.Request = fmt.Sprintf("upset-%d", w.upsets)
	return l
}

func (w *spread) lateNeverRan(time.Time) bool {
	states := w.restingOn()
	for _, id := range slices.Sorted(maps.Keys(states)) {
		date, never := w.neverRanBefore(states[id])
		i := slices.IndexFunc(w.lines, func(l ledger.Line) bool { return l.Session == id })
		if !never || i < 0 {
			continue
		}
		l := w.another(w.lines[i])
		start, _, _ := dayfile.Day(date)
		l.At = start.Add(12 * time.Hour).UTC()
		w.fileLate(l)
		return true
	}
	return false
}

func (w *spread) neverRanBefore(base *ledger.SessionBase) (string, bool) {
	for _, date := range slices.Sorted(maps.Keys(w.digests.handed)) {
		if _, ran := base.RestsOn[date]; !ran && date < base.Date && w.filedOn(date) {
			return date, true
		}
	}
	return "", false
}

func (w *spread) digestGone(now time.Time) (upsetJudged, string) {
	w.t.Helper()
	states := w.restingOn()
	for back := 2; ; back++ {
		gap, after := dayfile.DayStart(now, -back), dayfile.DayStart(now, -back+1)
		if !w.digestsHeld(gap, after) {
			return nil, ""
		}
		id, across := acrossGap(states, dayfile.DateOf(gap), dayfile.DateOf(after))
		if !across {
			continue
		}
		if err := os.Remove(w.digestPath(dayfile.DateOf(gap))); err != nil {
			w.t.Fatal(err)
		}
		l := w.another(w.lines[slices.IndexFunc(w.lines, func(l ledger.Line) bool { return l.Session == id })])
		l.At = after.Add(12 * time.Hour).UTC()
		w.fileBeside(dayfile.DateOf(gap), l)
		return fellBehind(id, dayfile.DateOf(gap)), id
	}
}

func (w *spread) digestsHeld(starts ...time.Time) bool {
	return !slices.ContainsFunc(starts, func(start time.Time) bool {
		_, err := os.Stat(w.digestPath(dayfile.DateOf(start)))
		return err != nil
	})
}

func acrossGap(states map[string]*ledger.SessionBase, gap, after string) (string, bool) {
	ids := pageFirst(slices.Collect(maps.Keys(states)))
	i := slices.IndexFunc(ids, func(id string) bool {
		_, rests := states[id].RestsOn[gap]
		return states[id].Date == after && !rests
	})
	if i < 0 {
		return "", false
	}
	return ids[i], true
}

// Not a later version, which the raw Follower reads.
func (w *spread) digestOtherVersion(now time.Time) bool {
	w.t.Helper()
	path := w.digestPath(dayfile.DateOf(dayfile.DayStart(now, -1)))
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		w.t.Fatal(err)
	}
	was, is := fmt.Appendf(nil, `"body":%d,`, DigestVersion), fmt.Appendf(nil, `"body":%d,`, DigestVersion-1)
	plain := gunzipped(w.t, data)
	if !bytes.Contains(plain, was) {
		w.t.Fatalf("%s: the digest at %s names no body of version %d:\n%s", w.name, path, DigestVersion, plain)
	}
	if err := os.WriteFile(path, gzipped(w.t, bytes.Replace(plain, was, is, 1)), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return true
}

func (w *spread) dayPruned(time.Time) bool {
	w.t.Helper()
	first := slices.MinFunc(w.lines, func(a, b ledger.Line) int { return strings.Compare(w.filedUnder(a), w.filedUnder(b)) })
	date := w.filedUnder(first)
	if !slices.ContainsFunc(slices.Collect(maps.Values(w.restingOn())), func(b *ledger.SessionBase) bool { _, rests := b.RestsOn[date]; return rests }) {
		return false
	}
	if err := os.Remove(w.dayPath(date)); err != nil {
		w.t.Fatal(err)
	}
	w.lines = slices.DeleteFunc(w.lines, func(l ledger.Line) bool { return w.filedUnder(l) == date })
	return true
}
