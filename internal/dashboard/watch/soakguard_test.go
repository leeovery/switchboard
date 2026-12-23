package watch

import (
	"encoding/json"
	"encoding/json/jsontext"
	"iter"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

// The soak's guard: a soak over a quiet world, run across midnight, that holds what
// each reader reads and holds to what it shows, exactly, at every read of the ledger.
// The heap isn't held to a number. The full soak, behind -soak, reports it.

// Sessions are listed for three minutes, so most of the day before's are let go of as
// the day turns. One request is in flight as the guard starts, one arrives moments
// before midnight and is filed on the day before after it, and the long session's
// first request of the new day moves it.
var guardPace = soakPace{rate: 600, step: 5 * time.Second, listed: 3 * time.Minute}

// The guard starts two minutes before midnight, and ends once the day before is no
// longer read again.
const guardDays = 2

var (
	guardStart = soakAt(23, 58)
	guardEnd   = guardStart.Add(8*time.Minute + 30*time.Second)
)

// The store's rule for keeping requests open, written again here so a change to it is
// caught. A request stays open for openFor after it arrived, or from arrivesWithin
// before the earliest the stream tells of, if that's within pinnedFor. lateFor is how
// long into a day the readers read the day before again.
const (
	guardOpenFor   = time.Hour
	guardArrives   = time.Minute
	guardPinnedFor = 6 * time.Hour
	guardLateFor   = 5 * time.Minute
)

// was is the model before it took the message in.
type soakGuard interface {
	reads(s *soak, l views.Ledger) views.Ledger
	took(msg tea.Msg, was Model)
}

// Each read of sessions gets a take of its own, so the ledger decodes every line with
// lineIn. Production's reads decode the sessions' own alone, with keptLineIn, so a
// fault of that decoding alone passes the guard.
type countingLedger struct {
	views.Ledger
	read func(ledgerRead)
}

// days are the sessions of the lines read, by date. rests is the date of the digest
// each session given rests on, "" for none. stood is whether a day's side or rows
// stood.
type ledgerRead struct {
	method string
	asked  []string
	days   map[string]map[string]bool
	rests  map[string]string
	stood  bool
}

func sessionsRead(method string, asked []string) ledgerRead {
	return ledgerRead{method: method, asked: asked, days: make(map[string]map[string]bool), rests: make(map[string]string)}
}

func (r ledgerRead) readsDay() bool {
	return r.method == "Day" || r.method == "DayRows" && r.stood
}

func (r ledgerRead) taking(take func(string, ledger.Line)) func(string, ledger.Line) {
	return func(date string, l ledger.Line) {
		if r.days[date] == nil {
			r.days[date] = make(map[string]bool)
		}
		r.days[date][l.Session] = true
		if take != nil {
			take(date, l)
		}
	}
}

func (r ledgerRead) gave(sessions map[string]ledger.SessionFrom) ledgerRead {
	for id, from := range sessions {
		r.rests[id] = ""
		if from.Base != nil {
			r.rests[id] = from.Base.Date
		}
	}
	return r
}

// A session given resting on a day's state, or a later one's, holds that day's lines
// already. A day with no line of a session given is never behind: a near day is read
// for every session.
func (r ledgerRead) behindBases() []string {
	var behind []string
	for date, sessions := range r.days {
		given, needed := false, false
		for id := range sessions {
			base, ok := r.rests[id]
			given = given || ok
			needed = needed || ok && base < date
		}
		if given && !needed {
			behind = append(behind, date)
		}
	}
	slices.Sort(behind)
	return behind
}

func (c *countingLedger) Today(mark ledger.Mark) ([]ledger.Held, ledger.Mark, bool) {
	c.read(ledgerRead{method: "Today"})
	return c.Ledger.Today(mark)
}

func (c *countingLedger) Day(date string) []ledger.Held {
	c.read(ledgerRead{method: "Day", asked: []string{date}})
	return c.Ledger.Day(date)
}

func (c *countingLedger) DaySide(date string, body int) (json.RawMessage, bool) {
	side, ok := c.Ledger.DaySide(date, body)
	c.read(ledgerRead{method: "DaySide", asked: []string{date}, stood: ok})
	return side, ok
}

func (c *countingLedger) DayRows(date string, body int) (ledger.DayRows, bool) {
	rows, ok := c.Ledger.DayRows(date, body)
	c.read(ledgerRead{method: "DayRows", asked: []string{date}, stood: ok})
	return rows, ok
}

func (c *countingLedger) RowChunk(date string, chunk ledger.RowsChunk) ([]byte, error) {
	c.read(ledgerRead{method: "RowChunk", asked: []string{date}})
	return c.Ledger.RowChunk(date, chunk)
}

func (c *countingLedger) Session(id string, within ...ledger.Span) iter.Seq[ledger.Held] {
	c.read(ledgerRead{method: "Session", asked: []string{id}})
	return c.Ledger.Session(id, within...)
}

func TestAReadOfSessionsIsBehindItsBasesWhereNoSessionItGaveNeedsTheDay(t *testing.T) {
	const day = "2026-10-08"
	tests := []struct {
		name   string
		lines  []string
		rests  map[string]string
		behind bool
	}{
		{name: "a session resting on none", lines: []string{"a"}, rests: map[string]string{"a": ""}},
		{name: "a session resting on an earlier day's state", lines: []string{"a"}, rests: map[string]string{"a": "2026-10-07"}},
		{name: "a session resting on the day's own state", lines: []string{"a"}, rests: map[string]string{"a": day}, behind: true},
		{name: "a session resting on a later day's state", lines: []string{"a"}, rests: map[string]string{"a": "2026-10-09"}, behind: true},
		{name: "one resting on a later day's, another on none", lines: []string{"a", "b"}, rests: map[string]string{"a": "2026-10-09", "b": ""}},
		{name: "one resting on a later day's, another not given", lines: []string{"a", "c"}, rests: map[string]string{"a": "2026-10-09"}, behind: true},
		{name: "none given, as a near day's other sessions", lines: []string{"c"}, rests: map[string]string{"a": "2026-10-09"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := sessionsRead("Sessions", nil)
			take := r.taking(nil)
			for _, id := range tt.lines {
				take(day, ledger.Line{Session: id})
			}
			maps.Copy(r.rests, tt.rests)
			if got := len(r.behindBases()) > 0; got != tt.behind {
				t.Errorf("reads %s behind its bases %t, want %t", day, got, tt.behind)
			}
		})
	}
}

func (c *countingLedger) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	r := sessionsRead("Sessions", ids)
	sessions := c.Ledger.Sessions(in, ids, rest, r.taking(take))
	c.read(r.gave(sessions))
	return sessions
}

func (c *countingLedger) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	r := sessionsRead("SessionsOf", ids)
	sessions := c.Ledger.SessionsOf(in, ids, rest, r.taking(take))
	c.read(r.gave(sessions))
	return sessions
}

// Guards that the store is fed each line of today once, reads a session whole only if
// it doesn't hold it, reads a day before today only as the day turns, and holds only
// today's sessions and those running. Its List, and Projects' page, are then those of
// one read whole.
func TestTheStoreHoldsOnlyWhatTheListShows(t *testing.T) {
	t.Parallel()
	midnight := dayfile.DayStart(guardStart, 1)
	last := guardEnd.Add(-2 * lookEvery)
	g := &storeGuard{t: t, ids: make(map[int]string), held: []time.Time{guardStart, midnight.Add(guardLateFor), last},
		checks: []time.Time{midnight, midnight.Add(90 * time.Second), last}}
	s := newSoak(t, soakSetup{start: guardStart, days: guardDays, pace: guardPace, guard: g})
	s.show("projects")
	s.typed("+", "-", "+")
	s.show("trends")
	if s.h.model.trends.year == nil || s.h.model.trends.days == nil {
		t.Fatal("Trends shows YEAR, BY MONTH and MODELS BY DAY, but built no page of their days")
	}
	s.show("sessions")
	if !s.h.model.sessionsTab.listed {
		t.Fatal("Sessions shows no List held, its first read landed")
	}
	s.runUntil(guardEnd)
	g.judged(s.h.model)
	crossed := func(r soakRequest) bool { return r.arrived().Before(midnight) && r.done.After(midnight) }
	if !slices.ContainsFunc(s.w.filedFrom(guardStart), crossed) {
		t.Fatal("the world filed no request that arrived before midnight and ended after it, want one, its line read late")
	}
	if len(g.checks) > 0 || len(g.held) > 0 {
		t.Errorf("no read of the tail landed after %v to compare the store at, nor after %v to see what it holds", g.checks, g.held)
	}
	if g.listed != 1 || g.fed == 0 || g.late == 0 {
		t.Errorf("today's sessions were read whole %d times, the store fed %d and the day before read again %d; "+
			"want them read once, by the List's first read, the store fed at each read of the tail, and the day before read again as the day turned",
			g.listed, g.fed, g.late)
	}
	if day := s.h.model.held.Holding().Day; day != dayfile.DateOf(midnight) {
		t.Errorf("the store was last fed on %s, want the day after midnight, %s", day, dayfile.DateOf(midnight))
	}
	if !g.letGo {
		t.Error("the store let go of no session by the end, want those that stopped running before midnight let go")
	}
	if g.rested == 0 {
		t.Error("no read of sessions gave one resting on a digest's state, want the long session on its state at the end of the day before")
	}
	if g.projected < 2 || g.further == 0 {
		t.Errorf("Projects' reads judged were %d, %d of them further back, want its first read and one as the dial stepped further back, each held to its own rule", g.projected, g.further)
	}
}

// unjudged are the reads since one last landed, and running those of the command
// running, until it's told whose they are. want is what the read under way wants of
// the store. listed counts the reads of every session of today, and late those of the
// day before.
type storeGuard struct {
	t         *testing.T
	s         *soak
	running   []ledgerRead
	unjudged  []ledgerRead
	projected int
	further   int
	today     map[string]bool
	want      views.SessionsWanted
	checks    []time.Time
	held      []time.Time
	holding   []string
	listed    int
	fed       int
	late      int
	rested    int
	letGo     bool
	ids       map[int]string
}

func (g *storeGuard) reads(s *soak, l views.Ledger) views.Ledger {
	g.s = s
	return &countingLedger{Ledger: l, read: g.read}
}

// Held until ran tells whose they are.
func (g *storeGuard) read(r ledgerRead) {
	m := g.s.h.model
	now := m.now()
	switch r.method {
	case "Sessions":
		g.want = views.ListWanted(m.sessions, m.traffic.stream(now))
	case "Today":
		if f := m.heldFold(now); f != nil {
			g.want = f.want
		}
	}
	g.running = append(g.running, r)
}

// Only Projects' read has rules of its own. The rest are judged once the read they
// were made for lands.
func (g *storeGuard) ran(msg tea.Msg) {
	if read, ok := msg.(daysReadMsg); ok {
		g.projectsRead(read)
	} else {
		g.unjudged = append(g.unjudged, g.running...)
	}
	g.running = nil
}

// Projects reads a past day's lines only if its side doesn't stand, and never today's,
// which are the tail's.
func (g *storeGuard) projectsRead(msg daysReadMsg) {
	g.t.Helper()
	m := g.s.h.model
	now, p := m.now(), m.sessionDays
	at := now.Format(time.DateTime)
	if !p.reading || msg.asked != p.asked || p.days != nil && !msg.from.Before(p.from) {
		g.t.Errorf("at %s Projects read the days from %s, holding them from %s, want a read only as it's first shown, or further back", at, msg.from.Format(time.DateTime),
			p.from.Format(time.DateTime))
	}
	if !m.readsDays() || !msg.from.Equal(m.period.From(now, m.cfg.WeekStarts)) {
		g.t.Errorf("at %s the sessions' days were read from %s on %s, the dial at %s, want a read of the dial's period while Projects or the List shows",
			at, msg.from.Format(time.DateTime), m.view, m.period.Length().Name())
	}
	if p.days != nil {
		g.further++
	}
	today := dayfile.DateOf(now)
	read := make(map[string]map[string]bool)
	mark := func(key, date string) {
		if read[key] == nil {
			read[key] = make(map[string]bool)
		}
		read[key][date] = true
	}
	for _, r := range g.running {
		date := r.asked[0]
		switch {
		case r.method != "Day" && r.method != "DaySide":
			g.t.Errorf("at %s Projects read %s, want the days alone", at, r.method)
		case date >= today:
			g.t.Errorf("at %s Projects read %s of %s, want the days before today alone, today's lines the tail's", at, r.method, date)
		case read[r.method][date]:
			g.t.Errorf("at %s Projects read %s of %s twice", at, r.method, date)
		case r.method == "Day" && !read["unstood"][date]:
			g.t.Errorf("at %s Projects read %s whole, want only a day whose side doesn't stand", at, date)
		}
		mark(r.method, date)
		if r.method == "DaySide" && !r.stood {
			mark("unstood", date)
		}
	}
	g.projected++
}

func (g *storeGuard) took(msg tea.Msg, was Model) {
	g.unjudged, g.running = append(g.unjudged, g.running...), nil
	switch msg := msg.(type) {
	case listReadMsg:
		g.judged(was)
	case tailedMsg:
		g.tailed(msg, was)
	}
}

// Without's own tests hold what it lets go of.
func (g *storeGuard) tailed(msg tailedMsg, was Model) {
	g.t.Helper()
	g.judged(was)
	g.todays(msg, was.tail)
	now, p := g.s.h.model.now(), g.s.h.model.sessionDays
	if owed := p.tailed.Owed(now); len(owed) > 0 {
		g.t.Errorf("at %s the sessions' days the tail fed owe %v, want each day they owed read whole in the read that found the day turned", now.Format(time.DateTime), owed)
	}
	if p.days != nil && p.tailed.Told(p.tailed.Without(*p.days)) {
		g.t.Errorf("at %s the sessions' days the tail fed hold what Without lets go of against Projects' read, want the watch to have let go of it", now.Format(time.DateTime))
	}
	if msg.held == nil {
		return
	}
	g.fed++
	g.fedFrom(was.held.Holding(), now)
	if len(g.held) > 0 && !now.Before(g.held[0]) {
		g.holds(now)
		g.held = g.held[1:]
	}
	if len(g.checks) > 0 && !now.Before(g.checks[0]) {
		g.sameAsOneRead(now)
		g.sameProjectsAsOneRead(now)
		g.checks = g.checks[1:]
	}
}

// Every one of today's sessions is read whole only by the List's first read.
func (g *storeGuard) judged(was Model) {
	g.t.Helper()
	now := g.s.h.model.now()
	held := was.held.Holding().Open
	read := make(map[string]bool)
	for _, r := range g.unjudged {
		switch r.method {
		case "Day":
			g.late++
			if r.asked[0] != dayfile.DateOf(dayfile.DayStart(now, -1)) || now.Sub(dayfile.DayStart(now, 0)) >= guardLateFor {
				g.t.Errorf("at %s the day %s was read again, want only the day before today, in the first %s of the day", now.Format(time.DateTime), r.asked[0],
					guardLateFor)
			}
			if read[r.asked[0]] {
				g.t.Errorf("at %s the day %s was read again twice in one read, want once for every reader", now.Format(time.DateTime), r.asked[0])
			}
			read[r.asked[0]] = true
		case "Sessions":
			g.listed++
			fallthrough
		case "SessionsOf", "Session":
			for _, id := range r.asked {
				if _, ok := held[id]; ok {
					g.t.Errorf("at %s %s read %s whole, which the store holds", now.Format(time.DateTime), r.method, id)
				}
			}
			g.restedOn(r, now)
		}
	}
	g.unjudged = nil
}

func (g *storeGuard) restedOn(r ledgerRead, now time.Time) {
	g.t.Helper()
	readNoneBehind(g.t, r, now)
	for _, base := range r.rests {
		if base != "" {
			g.rested++
		}
	}
}

func readNoneBehind(t *testing.T, r ledgerRead, now time.Time) {
	t.Helper()
	if behind := r.behindBases(); len(behind) > 0 {
		t.Errorf("at %s %s read the lines of %v, each a day the state every session of it given rests on holds, %v", now.Format(time.DateTime), r.method, behind, r.rests)
	}
}

// A tail of another day, or none, has read none of today's.
func (g *storeGuard) todays(msg tailedMsg, was ledgerTail) {
	g.t.Helper()
	if g.today == nil || was.day.Date != msg.day.Date {
		g.today = make(map[string]bool)
	}
	for _, h := range msg.lines.gained {
		if g.today[h.Request] || dayfile.DateOf(h.At) != msg.day.Date {
			g.t.Errorf("on %s the tail was handed %s, filed %s, again or of another day", msg.day.Date, h.Request, h.At.Format(time.DateTime))
		}
		g.today[h.Request] = true
	}
	if filed := g.s.w.filedOn[msg.day.Date]; len(g.today) != filed {
		g.t.Errorf("on %s the tail has read %d of today's lines, want the %d the world has filed", msg.day.Date, len(g.today), filed)
	}
}

// It folds only what it gained and what it held open, keeps open none past the
// horizon, and holds the keys of none before yesterday.
func (g *storeGuard) fedFrom(was views.Holding, now time.Time) {
	g.t.Helper()
	is := g.s.h.model.held.Holding()
	open := 0
	for _, n := range was.Open {
		open += n
	}
	if is.Folded > is.Gained+open {
		g.t.Errorf("at %s the store folded %d requests, more than the %d it gained and the %d it held open", now.Format(time.DateTime), is.Folded, is.Gained, open)
	}
	yesterday := dayfile.DayStart(now, -1)
	recent := 0
	for _, r := range g.s.w.filedFrom(yesterday) {
		if _, held := is.Open[g.idOf(r.g)]; held {
			recent++
		}
	}
	if is.Keys > recent {
		g.t.Errorf("at %s the store holds the keys of %d requests, more than the %d the world filed of its sessions since %s", now.Format(time.DateTime), is.Keys, recent,
			yesterday.Format(time.DateTime))
	}
	horizons := make(map[string]time.Time, len(is.Open))
	earliest := now
	for id := range is.Open {
		horizons[id] = g.horizonOf(id, now)
		if horizons[id].Before(earliest) {
			earliest = horizons[id]
		}
	}
	past := make(map[string]int)
	for _, r := range g.s.w.filedFrom(earliest) {
		if id := g.idOf(r.g); !r.arrived().Before(horizons[id]) {
			past[id]++
		}
	}
	for id, n := range is.Open {
		if n > past[id] {
			g.t.Errorf("at %s the store holds %d of %s's requests open, more than the %d the world filed at or past %s", now.Format(time.DateTime), n, id, past[id],
				horizons[id].Format(time.DateTime))
		}
	}
}

// The earliest pin within guardPinnedFor holds the horizon back.
func (g *storeGuard) horizonOf(id string, now time.Time) time.Time {
	horizon := now.Add(-guardOpenFor)
	for _, pin := range g.want.Pins[id] {
		if now.Sub(pin) <= guardPinnedFor && pin.Add(-guardArrives).Before(horizon) {
			horizon = pin.Add(-guardArrives)
		}
	}
	return horizon
}

func (g *storeGuard) idOf(n int) string {
	id, ok := g.ids[n]
	if !ok {
		id = busySession(n)
		g.ids[n] = id
	}
	return id
}

func (g *storeGuard) holds(now time.Time) {
	g.t.Helper()
	heldRaw(g.t, g.s.h.model, now)
	want := make(map[string]bool)
	for _, r := range g.s.w.filedFrom(dayfile.DayStart(now, 0)) {
		want[g.idOf(r.g)] = true
	}
	for _, id := range g.want.Running {
		want[id] = true
	}
	got := slices.Sorted(maps.Keys(g.s.h.model.held.Holding().Open))
	if wanted := slices.Sorted(maps.Keys(want)); !slices.Equal(got, wanted) {
		g.t.Errorf("at %s the store holds %v, want today's sessions and those running, %v", now.Format(time.DateTime), got, wanted)
	}
	g.letGo = g.letGo || slices.ContainsFunc(g.holding, func(id string) bool { return !slices.Contains(got, id) })
	g.holding = got
}

// A line's raw JSON, a map of its limits, and a line itself, which readers must decode
// once and drop. Two are allowed: a page's tally's map of prompts, which has the
// limits' type, and the open turn's lines.
func rawHeld(v any) []string {
	var held []string
	prompts := make(map[uintptr]bool)
	walked(v, func(v reflect.Value) bool {
		switch t := v.Type(); {
		case t.PkgPath() == viewsPkg && t.Name() == "pageTally":
			if agents := v.FieldByName("agents").Pointer(); agents != 0 {
				prompts[agents] = true
			}
		case t == limitsType && v.Pointer() != 0 && prompts[v.Pointer()]:
		case slices.Contains(rawTypes, t):
			held = append(held, t.String())
			return false
		case t.PkgPath() == viewsPkg && t.Name() == "turnLines":
			return false
		}
		return true
	})
	return held
}

var (
	limitsType = reflect.TypeOf(ledger.Reply{}.Limits)
	rawTypes   = []reflect.Type{reflect.TypeFor[json.RawMessage](), reflect.TypeFor[jsontext.Value](), limitsType, reflect.TypeFor[ledger.Line]()}
)

func heldRaw(t *testing.T, m Model, now time.Time) {
	t.Helper()
	held := map[string]any{"the store": m.held, "the Log": m.log}
	if m.session != nil {
		held["the page"] = m.session.held
	}
	for name, v := range held {
		if raw := rawHeld(v); len(raw) > 0 {
			t.Errorf("at %s %s holds %d of %v, want what it holds decoded once in their place", now.Format(time.DateTime), name, len(raw), slices.Compact(slices.Sorted(slices.Values(raw))))
		}
	}
}

// Wants what the store's last feed wanted.
func (g *storeGuard) sameAsOneRead(now time.Time) {
	g.t.Helper()
	m := g.s.h.model
	whole, _ := views.HoldSessions(m.cfg.Prices).Fed(g.s.follower, views.Taken{}, g.want, now)
	live := m.listLive(now, m.traffic.stream(now))
	if got, want := m.held.List(live), whole.List(live); !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		g.t.Errorf("at %s the List of the store fed read by read is\n%s\nwant the List of one read whole\n%s", now.Format(time.DateTime), gotJSON, wantJSON)
	}
}

// Read afresh from the day Projects' read reached back to.
func (g *storeGuard) sameProjectsAsOneRead(now time.Time) {
	g.t.Helper()
	m, l := g.s.h.model, g.s.follower
	if !m.daysReady(now) {
		g.t.Errorf("at %s Projects has no days to build its page of, want its read's joined to the tail's", now.Format(time.DateTime))
		return
	}
	fresh := views.ReadSessionDays(l, m.sessionDays.from, now, views.PoolRead{}).Tailed(l.Day(dayfile.DateOf(now)), true, nil, nil, now, views.PoolRead{})
	in := m.periodInput(now, m.held.List(m.listLive(now, m.traffic.stream(now))))
	if got, want := drawnOf(m.joinedDays().Projects(in)), drawnOf(fresh.Projects(in)); !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		g.t.Errorf("at %s Projects' page of the days read and the tail's is\n%s\nwant the page of its days read afresh\n%s", now.Format(time.DateTime), gotJSON, wantJSON)
	}
}

type projectsDrawn struct {
	All      views.ProjectTotals
	Projects []views.ProjectPage
}

func drawnOf(page views.ProjectsPage) projectsDrawn {
	drawn := projectsDrawn{All: page.All}
	for _, r := range page.Rows {
		p, _ := page.Project(r.Path)
		drawn.Projects = append(drawn.Projects, p)
	}
	return drawn
}
