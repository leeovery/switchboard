package views

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

var digestWorlds = append(slices.Clip(storedWorlds), []struct {
	name  string
	lines func(seed uint64) []ledger.Line
}{
	{name: "unclassed", lines: func(seed uint64) []ledger.Line {
		return unclassedWhere(generatedSession(seed), func(*ledger.Line) bool { return true })
	}},
	{name: "classed from its second day", lines: func(seed uint64) []ledger.Line {
		second := Today(foldDays[1]).Start
		return unclassedWhere(generatedSession(seed), func(l *ledger.Line) bool { return l.At.Before(second) })
	}},
}...)

func unclassedWhere(lines []ledger.Line, unsaid func(l *ledger.Line) bool) []ledger.Line {
	for i := range lines {
		if unsaid(&lines[i]) {
			lines[i].Class, lines[i].AgentID = "", ""
		}
	}
	return lines
}

const digestSeeds = 30

type pricedAs struct {
	name        string
	built, read ledger.Table
}

func digestPrices(t *testing.T, dated ledger.Table) []pricedAs {
	t.Helper()
	overridden, passed := ledger.Pricing.With(config.Prices{Models: map[string]config.ModelPrices{foldOpus: {CacheWrite5m: new(7.5), CacheWrite1h: new(12.0)}}})
	if len(passed) > 0 {
		t.Fatalf("the config's prices pass over %q", passed)
	}
	return []pricedAs{
		{name: "a dated change", built: dated, read: dated},
		{name: "a config override", built: ledger.Pricing, read: overridden},
	}
}

func TestASessionRestoredFromItsStateIsTheSessionReadWhole(t *testing.T) {
	met := make(map[string]bool)
	prices := digestPrices(t, changingPrices())
	for _, w := range digestWorlds {
		for seed := range uint64(digestSeeds) {
			lines := w.lines(seed)
			for _, id := range sessionsIn(lines) {
				ofSession := slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return l.Session != id })
				requests := heldRequestsOf(ofSession)
				for _, p := range prices {
					r := &restoring{
						t: t, name: fmt.Sprintf("%s %d, session %s, %s", w.name, seed, id, p.name), seed: seed, prices: p,
						lines: ofSession, requests: requests, met: met,
					}
					r.roundTrips()
				}
			}
		}
	}
	moments := slices.Collect(maps.Keys(tripMoments))
	for _, p := range prices {
		moments = append(moments, costedOtherwise(p.name))
	}
	for _, moment := range slices.Sorted(slices.Values(moments)) {
		if !met[moment] {
			t.Errorf("no round trip meets %s", moment)
		}
	}
}

func sessionsIn(lines []ledger.Line) []string {
	var ids []string
	for i := range lines {
		if isRequest(&lines[i]) {
			ids = append(ids, lines[i].Session)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(ids)))
}

type restoring struct {
	t        *testing.T
	name     string
	seed     uint64
	prices   pricedAs
	lines    []ledger.Line
	requests []heldRequest
	met      map[string]bool
}

type dayState struct {
	day    LedgerDay
	held   *heldSession
	stored storedSession
}

func (r *restoring) roundTrips() {
	r.t.Helper()
	rng := rand.New(rand.NewPCG(r.seed, 12))
	var states []dayState
	for _, day := range r.days() {
		end := dayfile.DayStart(day.Start, 1)
		horizon := instantOf(day.Start.Add(time.Duration(rng.Int64N(int64(end.Sub(day.Start))))))
		whole := r.readWhole(end, r.prices.read, day, horizon)
		for _, from := range states {
			r.roundTrip(from, day, horizon, whole)
		}
		if len(r.arrived(day.Start, end)) > 0 {
			states = append(states, r.stateAt(day))
		}
	}
}

func (r *restoring) days() []LedgerDay {
	first, last := r.requests[0].arrived(), r.requests[len(r.requests)-1].arrived()
	var days []LedgerDay
	for at := dayfile.DayStart(first.Local(), 0); !at.After(dayfile.DayStart(last.Local(), 3)); at = dayfile.DayStart(at, 1) {
		days = append(days, Today(at))
	}
	return days
}

func (r *restoring) arrived(from, until time.Time) []heldRequest {
	return slices.DeleteFunc(slices.Clone(r.requests), func(q heldRequest) bool { return q.arrived().Before(from) || !q.arrived().Before(until) })
}

func (r *restoring) readWhole(until time.Time, prices ledger.Table, day LedgerDay, horizon instant) *heldSession {
	return heldSessionOf(pricedAt(distinct(r.arrived(time.Time{}, until)), prices, day.Date), nil, prices, day, horizon, false)
}

func (r *restoring) stateAt(day LedgerDay) dayState {
	r.t.Helper()
	end := dayfile.DayStart(day.Start, 1)
	held := r.readWhole(end, r.prices.built, day, instantOf(end))
	st, err := held.stored()
	if err != nil {
		r.t.Fatalf("%s, stored at the end of %s: %v", r.name, day.Date, err)
	}
	data, err := json.Marshal(st)
	if err != nil {
		r.t.Fatalf("%s, stored at the end of %s, written: %v", r.name, day.Date, err)
	}
	var back storedSession
	if err := json.Unmarshal(data, &back); err != nil {
		r.t.Fatalf("%s, stored at the end of %s, read back from %s: %v", r.name, day.Date, data, err)
	}
	return dayState{day: day, held: held, stored: back}
}

func (r *restoring) roundTrip(from dayState, day LedgerDay, horizon instant, whole *heldSession) {
	r.t.Helper()
	got, err := from.stored.restored(r.prices.read, day)
	if err != nil {
		r.t.Fatalf("%s, stored at the end of %s, restored on %s: %v", r.name, from.day.Date, day.Date, err)
	}
	if since := r.arrived(dayfile.DayStart(from.day.Start, 1), dayfile.DayStart(day.Start, 1)); len(since) > 0 {
		got = got.with(pricedAt(distinct(since), r.prices.read, day.Date))
	}
	got = got.sealedAt(horizon)
	if !sameHeld(got, whole, from.day.Date) {
		q := queryOf(r.lines)
		r.t.Errorf("%s, stored at the end of %s, restored on %s, holds\n%s\nwant, as read whole\n%s", r.name, from.day.Date, day.Date, heldSaid(got, q), heldSaid(whole, q))
	}
	r.note(trip{r: r, from: from, on: day, whole: whole})
}

func sameHeld(a, b *heldSession, through string) bool {
	x, y := *a, *b
	x.flights, y.flights = flightsAfter(a.flights, through), flightsAfter(b.flights, through)
	return reflect.DeepEqual(x, y)
}

func flightsAfter(flights map[string]heldFlights, date string) map[string]heldFlights {
	after := maps.Clone(flights)
	maps.DeleteFunc(after, func(d string, _ heldFlights) bool { return d <= date })
	return after
}

func heldSaid(s *heldSession, q foldQuery) string {
	return fmt.Sprintf("horizon %v, counts %v, open %v,\nsealed %+v,\ntold %+v", s.horizon.time(), s.counts, flightsOf(s.open), toldOfHeld(s.sealed, q), toldOfHeld(s.story, q))
}

type trip struct {
	r     *restoring
	from  dayState
	on    LedgerDay
	whole *heldSession
}

func (tr trip) next() LedgerDay {
	return Today(dayfile.DayStart(tr.from.day.Start, 1))
}

func (tr trip) onDay(day LedgerDay) []heldRequest {
	return tr.r.arrived(day.Start, dayfile.DayStart(day.Start, 1))
}

func (tr trip) stateMoves() []move {
	return tr.from.held.sealed.moves
}

func (tr trip) wholeMove(m move) *move {
	i := slices.IndexFunc(tr.whole.story.moves, func(w move) bool { return w.by == m.by })
	if i < 0 {
		return nil
	}
	return &tr.whole.story.moves[i]
}

const (
	settledAfter = "a move on D settled by a request after midnight"
	flightAcross = "a request in flight across midnight, arrived on D and ended on D+1"
	agentAcross  = "a subagent's thread first seen on D continuing on D+1"
	idlessStored = "a request without an id, stored"
	idlessLater  = "a request without an id, told on after D"
)

var tripMoments = map[string]func(tr trip) bool{
	settledAfter: func(tr trip) bool {
		return slices.ContainsFunc(tr.stateMoves(), func(m move) bool { w := tr.wholeMove(m); return !m.settled && w != nil && w.settled })
	},
	"a move whose rewriting request found the cache cold": func(tr trip) bool {
		return slices.ContainsFunc(tr.stateMoves(), func(m move) bool { return m.settled && m.rewrote == nil && m.written > 0 })
	},
	flightAcross: func(tr trip) bool {
		end := tr.next().Start
		return slices.ContainsFunc(tr.onDay(tr.from.day), func(q heldRequest) bool { return !q.ended().Before(end) })
	},
	agentAcross: func(tr trip) bool {
		before := tr.r.arrived(time.Time{}, tr.from.day.Start)
		return slices.ContainsFunc(tr.onDay(tr.from.day), func(q heldRequest) bool {
			continues := func(o heldRequest) bool { return o.agentID == q.agentID }
			return q.agentID.Value() != "" && !slices.ContainsFunc(before, continues) && slices.ContainsFunc(tr.onDay(tr.next()), continues)
		})
	},
	"a session whose requests never say their class": func(tr trip) bool { return tr.whole.story.begun && !tr.whole.story.classed },
	"a session whose requests start saying their class on D+1": func(tr trip) bool {
		return !tr.from.held.sealed.classed && slices.ContainsFunc(tr.onDay(tr.next()), func(q heldRequest) bool { return q.class.Value() != "" })
	},
	idlessStored: func(tr trip) bool {
		return slices.ContainsFunc(tr.r.arrived(time.Time{}, tr.next().Start), func(q heldRequest) bool { return q.request == "" })
	},
	idlessLater: func(tr trip) bool {
		return slices.ContainsFunc(tr.r.arrived(tr.next().Start, dayfile.DayStart(tr.on.Start, 1)), func(q heldRequest) bool { return q.request == "" })
	},
	"a session idle for days between D and T": func(tr trip) bool {
		return !tr.on.Start.Before(dayfile.DayStart(tr.from.day.Start, 3)) && len(tr.r.arrived(tr.next().Start, tr.on.Start)) == 0
	},
}

func costedOtherwise(prices string) string {
	return prices + ": a move costing otherwise on T than as built on D"
}

func (r *restoring) note(tr trip) {
	for moment, meets := range tripMoments {
		r.met[moment] = r.met[moment] || meets(tr)
	}
	otherwise := costedOtherwise(r.prices.name)
	r.met[otherwise] = r.met[otherwise] || slices.ContainsFunc(tr.stateMoves(), func(m move) bool {
		w := tr.wholeMove(m)
		return m.cost != nil && w != nil && w.cost != nil && *w.cost != *m.cost
	})
}

func digestDay() (day LedgerDay, end time.Time) {
	day = Today(foldDays[0])
	return day, dayfile.DayStart(day.Start, 1)
}

func arrivedBefore(lines []ledger.Line, until time.Time) []ledger.Line {
	return slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return !l.At.Before(until) })
}

func TestASessionsStateIsStoredOnlyAsItStandsAtItsDaysEnd(t *testing.T) {
	lines := generatedSession(2)
	day, end := digestDay()
	if len(arrivedBefore(lines, end)) == len(lines) {
		t.Fatalf("session 2 has no request after %v, to hold open", end)
	}
	tests := []struct {
		name            string
		through, sealed time.Time
		paged           bool
		refused         bool
	}{
		{name: "sealed at its day's end", through: end, sealed: end},
		{name: "sealed before its day's end", through: end, sealed: end.Add(-time.Nanosecond), refused: true},
		{name: "sealed after its day's end", through: end, sealed: end.Add(time.Nanosecond), refused: true},
		{name: "a request of the next day held open", through: end.Add(24 * time.Hour), sealed: end, refused: true},
		{name: "its page tallied", through: end, sealed: end, paged: true},
		{name: "its page tallied, sealed before its day's end", through: end, sealed: end.Add(-time.Nanosecond), paged: true, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held := readOf(arrivedBefore(lines, tt.through), nil, ledger.Pricing, day, instantOf(tt.sealed), tt.paged)
			st, err := held.stored()
			if (err != nil) != tt.refused {
				t.Errorf("stored with error %v, want it refused %t", err, tt.refused)
			}
			if paged := st.Page != nil; err == nil && paged != tt.paged {
				t.Errorf("stored holding what its page carries %t, want %t", paged, tt.paged)
			}
		})
	}
}

func TestASessionsStateIsRestoredOnlyOntoALaterDay(t *testing.T) {
	day, end := digestDay()
	tests := []struct {
		name    string
		date    string
		on      time.Time
		refused bool
	}{
		{name: "the day after", date: day.Date, on: end},
		{name: "days after", date: day.Date, on: end.AddDate(0, 0, 3)},
		{name: "its own day", date: day.Date, on: day.Start, refused: true},
		{name: "the day before", date: day.Date, on: day.Start.Add(-time.Hour), refused: true},
		{name: "a date that isn't one", date: "7 October", on: end, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := storedSession{Date: tt.date}
			if _, err := st.restored(ledger.Pricing, Today(tt.on)); (err != nil) != tt.refused {
				t.Errorf("restored on %s with error %v, want it refused %t", Today(tt.on).Date, err, tt.refused)
			}
		})
	}
}

func TestARestoredSessionGivenALineOfItsDayAgainIsReadWholeOrPlacedByItsCount(t *testing.T) {
	lines := generatedSession(2)
	day, end := digestDay()
	ofDay := pricedAt(heldRequestsOf(arrivedBefore(lines, end)), ledger.Pricing, day.Date)
	if len(ofDay) < 2 {
		t.Fatalf("session 2 has %d requests on %s, want two at least", len(ofDay), day.Date)
	}
	st, err := readOf(arrivedBefore(lines, end), nil, ledger.Pricing, day, instantOf(end), false).stored()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		after  int
		whole  bool
		short  int
		placed bool
	}{
		{name: "the day after, in its tail", after: 1},
		{name: "the day after, the day read again whole", after: 1, whole: true},
		{name: "days after, in its tail", after: 2},
		{name: "days after, the day read again whole", after: 2, whole: true, placed: true},
		{name: "days after, the day read again whole, a request short", after: 2, whole: true, short: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			on := Today(dayfile.DayStart(day.Start, tt.after))
			s, err := st.restored(ledger.Pricing, on)
			if err != nil {
				t.Fatal(err)
			}
			added, placed := s.gained(ofDay[tt.short:], tt.whole)
			if placed != tt.placed || len(added) > 0 {
				t.Errorf("restored on %s, given %d of its %d requests of %s again: %d taken in, placed %t; want none taken in, placed %t",
					on.Date, len(ofDay)-tt.short, len(ofDay), day.Date, len(added), placed, tt.placed)
			}
		})
	}
}

func TestASessionOfNoRequestRestoredFromItsStateIsTheSessionReadWhole(t *testing.T) {
	day, end := digestDay()
	counted := generatedSession(2)[0]
	counted.Kind = ledger.KindCount
	if !day.Holds(counted.At) {
		t.Fatalf("the count arrived at %v, want it on %s", counted.At, day.Date)
	}
	lines := []ledger.Line{counted}
	f, err := foldedAsOf(counted.Session, ledger.SessionFrom{Lines: lines}, nil, day)
	if err != nil {
		t.Fatal(err)
	}
	from := ledger.SessionFrom{Base: baseOf(day.Date, f.State), Parts: []ledger.SessionPart{{Date: day.Date, Part: f.Part, Times: f.Times}}}
	on, horizon := Today(end), instantOf(end.Add(9*time.Hour))
	for _, paged := range []bool{false, true} {
		t.Run(fmt.Sprintf("its page tallied %t", paged), func(t *testing.T) {
			got, err := heldAsOf(counted.Session, from, nil, ledger.Pricing, on, horizon, paged)
			if err != nil {
				t.Fatal(err)
			}
			want := readOf(lines, nil, ledger.Pricing, on, horizon, paged)
			if !sameHeld(unpaged(got, true), unpaged(want, true), day.Date) || paged && !samePage(got.page, want.page) {
				t.Errorf("restored, it holds open %#v, its page\n%s\nwant, as read whole, %#v, its page\n%s", got.open, pageSaid(got.page), want.open, pageSaid(want.page))
			}
		})
	}
}

func TestASessionsStoredStateIsItsStoryAndCountsNeverAWorth(t *testing.T) {
	at := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	request := func(id string, after time.Duration, model, account, from, class string, usage int) ledger.Line {
		l := ledger.Line{
			At: at.Add(after), Request: id, Kind: ledger.KindMessage, Session: "s", Dir: "/code/app/web", Project: "/code/app", Model: model, Account: account, Reason: "sticky",
			Status: 200, Attempts: 1, TotalMS: 3000, Class: class, Usage: json.RawMessage(foldUsages[usage]),
		}
		if from != "" {
			l.From, l.Reason, l.Tried = from, "moved: work hit its limit", []ledger.Tried{{Account: from, Why: "hit its limit"}}
		}
		return l
	}
	lines := []ledger.Line{
		request("r1", 0, foldOpus, "work", "", ledger.ClassMain, 2),
		request("r2", 5*time.Minute, foldOpus, "side", "work", ledger.ClassMain, 3),
		request("r3", 6*time.Minute, foldHaiku, "side", "work", "title", 7),
	}
	day := LedgerDay{Start: time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC), Date: "2026-10-07"}
	held := readOf(lines, nil, ledger.Pricing, day, instantOf(dayfile.DayStart(day.Start, 1)), false)
	st, err := held.stored()
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(st)
	r2 := `{"r":"r2","a":{"s":1791374700},"e":{"s":1791374703},"d":"/code/app/web","pj":"/code/app","m":"claude-opus-5-5","ac":"side","rs":"moved: work hit its limit",` +
		`"f":"work","c":"main","u":true,"t":[{"a":"work","w":"hit its limit"}],"sp":{"i":10,"5m":2000,"r":90000,"o":300,"w":2000,"b":2000,"d":true,"c":true}}`
	want := `{"d":"2026-10-07","s":{"b":true,"f":{"r":"r1","a":{"s":1791374400},"e":{"s":1791374403}},` +
		`"l":{"r":"r3","a":{"s":1791374760},"e":{"s":1791374763}},"mn":{"m":"claude-opus-5-5","a":"side","t":{"s":1791374700}},` +
		`"lt":{"m":"claude-haiku-4-5","a":"side","t":{"s":1791374760}},"d":"/code/app/web","pj":"/code/app",` +
		`"u":{"r":"r3","a":{"s":1791374760},"e":{"s":1791374763},"d":"/code/app/web","pj":"/code/app","m":"claude-haiku-4-5","ac":"side","rs":"moved: work hit its limit",` +
		`"f":"work","c":"title","u":true,"t":[{"a":"work","w":"hit its limit"}],"sp":{"i":100,"o":10,"d":true,"c":true}},` +
		`"um":` + r2 + `,"c":true,"mv":[{"b":{"r":"r2","a":{"s":1791374700},"e":{"s":1791374703}},"t":[{"a":"work","w":"hit its limit"}],` +
		`"m":"claude-opus-5-5","f":"work","to":"side","r":"moved: work hit its limit","s":true,"w":2000,"rw":` + r2 + `},` +
		`{"b":{"r":"r3","a":{"s":1791374760},"e":{"s":1791374763}},"t":[{"a":"work","w":"hit its limit"}],"m":"claude-haiku-4-5","f":"work","to":"side",` +
		`"r":"moved: work hit its limit"}],"e":{"conversation":{"s":1791374703},"title claude-haiku-4-5":{"s":1791374763}},` +
		`"lv":{"conversation":300000000000}},"c":{"2026-10-07":3}}`
	if err != nil || string(got) != want {
		t.Errorf("stored as\n%s, %v, want\n%s", got, err, want)
	}
}
