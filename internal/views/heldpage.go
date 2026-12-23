package views

import (
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// HeldPage is a session's page held between looks, so a look, a stream event
// or a tick works out only what it changes. What changes it returns afresh,
// sharing the rest, which nothing changes.
type HeldPage struct {
	id     string
	day    LedgerDay
	prices ledger.Table
	keep   time.Duration
	record *heldSession
	read   time.Time
	joined int
	turn   *turnLines
}

// The turn is known by its prompt, as its number changes if a request sent
// before it turns up later.
type turnLines struct {
	prompt string
	read   bool
	lines  []lineRecord
}

type HeldTurn struct {
	prompt string
	lines  []lineRecord
}

type lineKey struct {
	request string
	at      instant
}

type PageLive struct {
	Routed   *status.Session
	Unlisted bool
	Stream   Stream
	Projects status.Projects
	Now      time.Time
}

// Kept copies the listing, so a change in place to the router's own doesn't
// change l.
func (l PageLive) Kept() PageLive {
	if l.Routed != nil {
		routed := keptListing(*l.Routed)
		l.Routed = &routed
	}
	return l
}

// Same ignores the clock and what an answer has streamed: Until and Live cover
// those.
func (l PageLive) Same(o PageLive) bool {
	return sameListing(l.Routed, o.Routed) && l.Unlisted == o.Unlisted && l.Stream.SameRows(o.Stream)
}

// HoldPage holds every request open, whatever the stream tells later. So a
// state that sealed some is read again whole.
func HoldPage(id string, read SessionsRead, prices ledger.Table, keep time.Duration, now time.Time) HeldPage {
	return holdPage(id, read, prices, keep, unsealed, now)
}

var unsealed = instant{sec: math.MinInt64}

// ReadPage seals behind the store's own horizon, so the store can take the
// session in as the page holds it.
func ReadPage(l LedgerSessions, id string, s Stream, prices ledger.Table, keep time.Duration, now time.Time) HeldPage {
	return holdPage(id, ReadSession(l, now, id), prices, keep, horizonAt(now, pinsOf(s)[id]), now)
}

// What the read rests on may not hold, as heldResting says. Then the session is
// read whole.
func holdPage(id string, read SessionsRead, prices ledger.Table, keep time.Duration, horizon instant, now time.Time) HeldPage {
	day := Today(now)
	record, err := heldAsOf(id, read.sessions[id], read.answers, prices, day, horizon, true)
	if err != nil {
		whole := read.whole(id)
		record = readOf(whole.sessions[id].Lines, whole.answers.of(id, ""), prices, day, horizon, true)
	}
	return HeldPage{id: id, day: day, prices: prices, keep: ledgerKept(keep), record: record, read: now}
}

func (h HeldPage) Found() HeldSessions {
	read := fedOn(h.read)
	return HeldSessions{prices: h.prices, fed: read, unread: read, sessions: map[string]*heldSession{h.id: h.record}}
}

// Joined marks how many feeds the store had had, so Held takes only later
// ones.
func (h HeldPage) Joined(store HeldSessions) HeldPage {
	h.joined = store.feeds
	return h
}

func (h HeldPage) Held(store HeldSessions) (HeldPage, bool) {
	s, ok := store.sessions[h.id]
	if !ok || s.page == nil || s == h.record || store.feeds <= h.joined {
		return h, false
	}
	h.record = s
	return h, true
}

// On never rolls back, as for a ledger yet to turn its day.
func (h HeldPage) On(date string) (HeldPage, bool) {
	if date <= h.day.Date {
		return h, false
	}
	h.day = dayOf(date)
	return h, true
}

// TurnOf carries was's open turn over, as a page grown off the event loop may
// be a copy from before the turn opened.
func (h HeldPage) TurnOf(was HeldPage, read ...[]ledger.Held) HeldPage {
	h.turn = was.turn
	if h.turn == nil {
		return h
	}
	var held map[turnKey]int
	var mine []lineRecord
	for _, lines := range read {
		for i := range lines {
			l := &lines[i].Line
			if !h.mine(turnFactsOf(l), false) {
				continue
			}
			if held == nil {
				held = h.turn.held()
			}
			if !heldID(held, flightOf(l)) {
				mine = append(mine, lineRecordOf(l))
			}
		}
	}
	if len(mine) > 0 {
		h.turn = h.turn.withHeld(mine, held)
	}
	return h
}

type turnFacts struct {
	session, agentID, prompt string
	request                  bool
}

func turnFactsOf(l *ledger.Line) turnFacts {
	return turnFacts{session: l.Session, agentID: l.AgentID, prompt: l.Prompt, request: isRequest(l)}
}

func (r *lineRecord) turnFacts() turnFacts {
	return turnFacts{session: r.session, agentID: r.agentID, prompt: r.prompt, request: r.isRequest()}
}

// Every subagent request may be the turn's: its first names the turn, may land
// late, and may have arrived before the turn began. Build tells which are.
// This runs before a line is decoded, so keep it to the facts.
func (h HeldPage) mine(f turnFacts, early bool) bool {
	switch {
	case f.session != h.id || !f.request:
		return false
	case f.agentID != "":
		return true
	}
	return !early && f.prompt == h.turn.prompt
}

func (t *turnLines) with(lines []lineRecord) *turnLines {
	return t.withHeld(lines, t.held())
}

// held counts t's own keys. A line both read and gained is kept once, and one
// without an id as often as the files hold it.
func (t *turnLines) withHeld(lines []lineRecord, held map[turnKey]int) *turnLines {
	grown := *t
	grown.lines = slices.Clip(t.lines)
	read := countedOnceOf(len(lines))
	for i := range lines {
		rec := &lines[i]
		if k := turnKeyOf(rec); !read.again(k, held[k]) {
			grown.lines = append(grown.lines, *rec)
		}
	}
	return &grown
}

func (t *turnLines) held() map[turnKey]int {
	held := make(map[turnKey]int, len(t.lines))
	for i := range t.lines {
		held[turnKeyOf(&t.lines[i])]++
	}
	return held
}

// Tells by id alone. A line without one is known by its record's sum, so it
// must be decoded first.
func heldID(held map[turnKey]int, f flight) bool {
	k, _ := f.idKey()
	return idHeld(k, held[k])
}

type turnKey struct {
	lineKey
	sum uint64
}

func turnKeyOf(r *lineRecord) turnKey {
	k, ok := r.idKey()
	if !ok {
		k.sum = r.summed()
	}
	return k
}

func (f flight) idKey() (turnKey, bool) {
	k, ok := f.key()
	return turnKey{lineKey: k}, ok
}

func (h HeldPage) Opening(n int, live PageLive) HeldPage {
	h = h.Closing()
	if n < 1 {
		return h
	}
	if turns := h.worked(live).tally.turns; n <= len(turns) {
		h.turn = &turnLines{prompt: turns[n-1].prompt}
	}
	return h
}

func (h HeldPage) Closing() HeldPage {
	h.turn = nil
	return h
}

// ReadTurn reads back to arrivesWithin before the turn began, as a line may
// arrive that long before its request was sent. Further back, to the horizon,
// it reads only subagent lines the store has yet to be fed.
func (h HeldPage) ReadTurn(l LedgerSession, live PageLive) HeldTurn {
	if h.turn == nil {
		return HeldTurn{}
	}
	read := HeldTurn{prompt: h.turn.prompt}
	w := h.worked(live)
	i, ok := w.tally.prompts[read.prompt]
	if l == nil || !ok {
		return read
	}
	from := instantOf(w.tally.turns[i].started.Add(-arrivesWithin))
	for line := range w.linesOfTurn(l, w.tally.turns[i]) {
		early := line.at.compare(from) < 0
		switch {
		case early && line.at.compare(w.rec.horizon) < 0:
			return read
		case !h.mine(line.facts, early), early && w.rec.linedAt(line.request, line.arrived()):
			continue
		}
		read.lines = append(read.lines, line.record())
	}
	return read
}

// The end is never before the start, as a hand-edited line may time a request
// below zero. nil reads every day.
func (w worked) turnSpans(t *turnTally) []ledger.Span {
	if w.rec.horizon == unsealed {
		return nil
	}
	turn := ledger.Span{From: t.started.Add(-arrivesWithin), To: w.live.Now}
	if !t.pending {
		turn.To = later(instantOf(t.last.end), instantOf(t.started)).time()
	}
	return []ledger.Span{turn, {From: w.rec.horizon.time(), To: w.live.Now}}
}

// The ledger may have gained lines of the turn while t was read, which h
// already holds.
func (h HeldPage) Turned(t HeldTurn) HeldPage {
	if h.turn == nil || h.turn.prompt != t.prompt {
		return h
	}
	read := (&turnLines{prompt: t.prompt, read: true}).with(t.lines)
	h.turn = read.with(h.turn.lines)
	return h
}

type BuiltPage struct {
	Page            SessionPage
	Story           Story
	Open            int
	Requests        []LogLine
	RequestsLoading bool
	// ReadsWhole means the next feed reads the session whole, and nothing else is
	// built.
	ReadsWhole bool
	// Until is when the page next changes by the clock alone.
	Until time.Time
}

func (h HeldPage) Build(live PageLive) (BuiltPage, bool) {
	if h.readsWhole(live) {
		return BuiltPage{ReadsWhole: true}, true
	}
	w := h.worked(live)
	page, ok := w.page()
	if !ok {
		return BuiltPage{Until: w.until()}, false
	}
	open := w.open()
	requests, loading := w.turnRequests(open)
	return BuiltPage{Page: page, Story: w.story(page), Open: open, Requests: requests, RequestsLoading: loading, Until: w.until()}, true
}

func (h HeldPage) readsWhole(live PageLive) bool {
	return joinedLate(live.Now, pinsOf(live.Stream)[h.id], h.record.horizon)
}

func (w worked) open() int {
	if w.h.turn == nil {
		return 0
	}
	if i, ok := w.tally.prompts[w.h.turn.prompt]; ok {
		return i + 1
	}
	return 0
}

func (w worked) until() time.Time {
	now := w.live.Now
	until := now.Truncate(time.Minute).Add(time.Minute)
	sooner := func(at time.Time) {
		if at.After(now) && at.Before(until) {
			until = at
		}
	}
	for _, s := range w.by.running {
		for _, a := range s.Assignments {
			sooner(stops(a))
		}
	}
	for _, k := range w.by.h.sat[w.h.id] {
		sooner(lapsed(w.by.h.seats[k].last))
	}
	if s := w.rec.story; w.by.unlisted && s.begun {
		sooner(lapsed(s.last.arrived()))
	}
	if _, _, cold := w.rec.story.moving(); !cold.IsZero() {
		sooner(cold)
	}
	return until
}

type worked struct {
	h     HeldPage
	rec   *heldSession
	live  PageLive
	by    lister
	told  []Told
	tally *pageTally
}

func (h HeldPage) worked(live PageLive) worked {
	rec := h.record
	if day := Today(live.Now); rec.day().Date < day.Date {
		rec = rec.on(day, h.prices)
	}
	var running []status.Session
	if live.Routed != nil {
		running = []status.Session{*live.Routed}
	}
	w := worked{h: h, rec: rec, live: live, by: newLister(running, live.Unlisted, live.Stream, live.Projects, live.Now)}
	w.told = w.by.h.told[h.id]
	w.tally = rec.page.told(sentOf(rec.open, w.told, rec.lined))
	return w
}

func (h HeldPage) Page(live PageLive) (SessionPage, bool) {
	return h.worked(live).page()
}

func (w worked) page() (SessionPage, bool) {
	h, rec, p, live, by := w.h, w.rec, w.tally, w.live, w.by
	routed, running := by.routed[h.id]
	if !rec.story.begun && !running {
		return SessionPage{}, false
	}
	priced := pricing{prices: h.prices, date: rec.day().Date}
	listed := by.listed(h.id, rec.story)
	page := SessionPage{
		Session: listed.Session, Dir: listed.Dir, Account: listed.Account, Model: listed.Model, Running: listed.Running, LastSeen: listed.LastSeen,
		Models: listed.Models, State: listed.State, MoveCost: listed.MoveCost, Ended: listed.Ended, Started: listed.Started,
		Resumed: p.resumed, Accounts: p.accountsSaid(priced), Moves: movesOf(rec.story), Activity: listed.Activity,
	}
	page.namedAs(listed)
	unplaced := running && by.h.unplaced(routed)
	page.Turns = turnsOf(p.turns, p.inNone, page.Runs(), unplaced, priced)
	page.Goes = by.goesOf(h.id, live.Stream, p)
	if running {
		page.Pin = routed.Pin
		if !live.Unlisted {
			page.Auto = autoOf(routed, page.Model)
		}
	}
	if !page.Running && rec.story.begun {
		page.KeptUntil, _ = dayfile.KeptUntil(Today(rec.story.first.arrived()).Date, h.keep)
	}
	page.Totals = p.totalsOf(len(page.Turns), priced)
	return page, true
}

func (h HeldPage) TurnRequests(n int, live PageLive) []LogLine {
	w := h.worked(live)
	if n != w.open() {
		return nil
	}
	requests, _ := w.turnRequests(n)
	return requests
}

func (w worked) turnRequests(n int) ([]LogLine, bool) {
	t := w.h.turn
	switch {
	case n == 0:
		return nil, false
	case !t.read:
		return nil, true
	}
	tally := w.membership()
	prompt := t.prompt
	var lines []*lineRecord
	for i := range t.lines {
		if rec := &t.lines[i]; rec.isRequest() && tally.member(rec.agentID, rec.prompt, prompt) {
			lines = append(lines, rec)
		}
	}
	slices.SortStableFunc(lines, func(a, b *lineRecord) int { return a.compare(b.flight) })
	var told []Told
	for _, r := range w.told {
		if !w.lined(r) && tally.member(r.AgentID, r.Prompt, prompt) {
			told = append(told, r)
		}
	}
	return w.rowsOf(lines, told), false
}

// A subagent's turn is the one its first request names, which may be a line
// the store hasn't been fed. So those lines join the tally first.
func (w worked) membership() *pageTally {
	var unfed []heldRequest
	for i := range w.h.turn.lines {
		if rec := &w.h.turn.lines[i]; rec.isRequest() && rec.at.compare(w.rec.horizon) >= 0 && !w.rec.linedAt(rec.request, rec.arrived()) {
			unfed = append(unfed, newHeldRequest(rec.decodedRequest))
		}
	}
	if len(unfed) == 0 {
		return w.tally
	}
	return w.rec.page.told(sentOf(withRequests(w.rec.open, unfed), w.told, w.lined))
}

func (w worked) lined(t Told) bool {
	return w.rec.lined(t) || w.h.turn != nil && w.h.turn.holds(t)
}

func (t *turnLines) holds(r Told) bool {
	for i := range t.lines {
		if r.filedAs(t.lines[i].flight) {
			return true
		}
	}
	return false
}

func (w worked) rowsOf(lines []*lineRecord, told []Told) []LogLine {
	rows := make([]LogLine, 0, len(lines)+len(told))
	date := Today(w.live.Now).Date
	next := 0
	line := func() {
		rec := lines[next]
		row := LogLine{Row: lineRow(&rec.rowRecord, w.rec.story), record: rec}
		row.Row.Worth = rec.worth(w.h.prices, date)
		rows, next = append(rows, row), next+1
	}
	for _, t := range told {
		for next < len(lines) && !lines[next].arrived().After(t.Sent) {
			line()
		}
		rows = append(rows, LogLine{Row: toldRow(t, w.live.Now)})
	}
	for next < len(lines) {
		line()
	}
	for i := range rows {
		rows[i].Row.Mark = NoMark
	}
	return rows
}

// Awaited are earlier days a line is still to be filed on, which a later day's
// tail never reads. It's asked at every look, and one is only so around
// midnight, so it looks for one before going through them.
func (h HeldPage) Awaited(live PageLive) []string {
	today := Today(live.Now)
	awaits := func(t Told) (LedgerDay, bool) {
		if toldRow(t, live.Now).Stage != RowEnded {
			return LedgerDay{}, false
		}
		day, ok := t.FiledOn()
		return day, ok && day.Start.Before(today.Start)
	}
	told := live.Stream.hearing().told[h.id]
	if !slices.ContainsFunc(told, func(t Told) bool { _, ok := awaits(t); return ok }) {
		return nil
	}
	var dates []string
	for _, t := range told {
		if day, ok := awaits(t); ok && !h.record.lined(t) && !slices.Contains(dates, day.Date) {
			dates = append(dates, day.Date)
		}
	}
	return dates
}

// h read or took in every line filed before its day, so only that day and those
// after are read again.
func (h HeldPage) Unread(missed []string) []string {
	return slices.DeleteFunc(slices.Clone(missed), func(date string) bool { return date < h.day.Date })
}

func (h hearing) unplaced(s status.Session) bool {
	return slices.ContainsFunc(s.Assignments, func(a status.Assignment) bool {
		_, told := h.seats[Seat{Session: s.ID, Model: a.Model, Account: a.Account}]
		return a.InFlight != "" && (!h.live || !told)
	})
}

func (by lister) goesOf(id string, s Stream, p *pageTally) []SessionModel {
	kept := p.kept
	if _, listed := by.routed[id]; listed {
		var goes []SessionModel
		for _, a := range by.goes[id] {
			goes = append(goes, SessionModel{Model: a.Model, Account: a.Account, Reason: kept[a.Model].why(a.Account, a.Reason), Since: cameAt(a)})
		}
		for _, m := range newestMoves(s.unlisted()) {
			if i := slices.IndexFunc(goes, func(g SessionModel) bool { return m.Session == id && g.Model == m.Model && g.Account == m.To }); i >= 0 {
				goes[i].Reason, goes[i].Since = m.Reason, m.At
			}
		}
		return goes
	}
	goes := slices.Clone(p.goes)
	for i, g := range goes {
		goes[i].Reason = kept[g.Model].why(g.Account, kept[g.Model].came)
	}
	return goes
}

type keptLines struct {
	account, came, kept string
}

// A model that came by starting there takes why a later request kept it, as
// the router never says.
func (k keptLines) why(account, came string) string {
	if k.kept != "" && k.account == account && (came == "" || status.MovedNothing(came)) {
		return k.kept
	}
	return came
}
