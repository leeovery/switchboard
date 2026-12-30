package pace

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

// The largest account is ten Pro weeks, so a point of its week is a tenth of one,
// and here worth $50.
const (
	largest = 10.0
	point   = largest / 100
	dollars = 50.0
)

func near(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(1, math.Abs(b))
}

// asker is a session's main conversation, or one of its subagents.
type asker struct{ session, subagent string }

// uses is in points an hour.
type uses map[asker]float64

func main(session string) asker { return asker{session: session} }

type played struct {
	*Pool
	at time.Time
}

// play starts with four points used the day before, so a point's worth is known.
func play() *played {
	p := &played{Pool: NewPool(), at: now}
	for i := range 5 {
		at := now.Add(-20*time.Hour + time.Duration(i)*time.Minute)
		p.Spent(Request{At: at, Dollars: dollars})
		p.Rose(point, at)
	}
	return p
}

// run spends evenly for so long, judging each minute against what the pool can
// take, in points an hour.
func (p *played) run(long time.Duration, u uses, can float64) {
	for range int(long / time.Minute) {
		for a, points := range u {
			p.Spent(Request{At: p.at, Session: a.session, Subagent: a.subagent, Dollars: points * dollars / 60})
			p.Rose(points*point/60, p.at)
		}
		p.at = p.at.Add(time.Minute)
		p.Judge(Capacity{Rate: can * point, Largest: largest}, p.at)
	}
}

func (p *played) ask(session string) (Telling, bool) {
	return p.Ask(session, p.at)
}

func (p *played) checkAsk(t *testing.T, session string, want Advice) {
	t.Helper()
	if got, ok := p.ask(session); got.Advice != want || ok != (want != AdviceNone) {
		t.Errorf("at %v, Ask(%q) = %+v, %t, want advice %q", p.at, session, got, ok, want)
	}
}

func TestAProWeeksWorthIsTheDollarsBetweenItsRises(t *testing.T) {
	type event struct {
		ago     time.Duration
		dollars float64
		points  float64
	}
	// Each point is of the $50 spent in its minute and the one before.
	steady := func(from time.Duration, points int, worth float64) []event {
		var events []event
		for i := range points {
			at := from - time.Duration(2*i)*time.Minute
			events = append(events, event{ago: at, dollars: worth / 2, points: 1}, event{ago: at + time.Minute, dollars: worth / 2})
		}
		return events
	}
	tests := []struct {
		name    string
		events  []event
		largest float64
		// In dollars a point, 0 if it isn't known.
		want float64
	}{
		{name: "even use", events: steady(5*time.Hour, 8, 50), largest: largest, want: 50},
		{
			name:   "dollars before the first rise, and after the last",
			events: slices.Concat([]event{{ago: 6 * time.Hour, dollars: 900}}, steady(5*time.Hour, 8, 50), []event{{ago: time.Hour, dollars: 900}}),
			// The first rise only marks where they start.
			largest: largest, want: 50,
		},
		{name: "a first rise of more than its dollars", events: append(steady(5*time.Hour, 8, 50), event{ago: 6 * time.Hour, points: 7}), largest: largest, want: 8 * 50.0 / 8},
		{name: "a change of price ten points back", events: append(steady(9*time.Hour, 20, 100), steady(5*time.Hour, 11, 50)...), largest: largest, want: 50},
		{name: "a change of price five points back", events: append(steady(9*time.Hour, 20, 100), steady(5*time.Hour, 5, 50)...), largest: largest, want: 75},
		{name: "three points after the first rise", events: steady(5*time.Hour, 4, 50), largest: largest, want: 50},
		{name: "two points after the first rise", events: steady(5*time.Hour, 3, 50), largest: largest},
		{name: "rises over a day old", events: append(steady(25*time.Hour, 8, 50), steady(5*time.Hour, 3, 50)...), largest: largest},
		{name: "no use at all", largest: largest},
		{name: "points of a larger account than these are of", events: steady(5*time.Hour, 8, 50), largest: 3 * largest},
		{name: "no account's size known", events: steady(5*time.Hour, 8, 50)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewPool()
			for _, e := range tt.events {
				p.Spent(Request{At: now.Add(-e.ago), Dollars: e.dollars})
				p.Rose(e.points*point, now.Add(-e.ago))
			}

			p.Judge(Capacity{Rate: 1, Largest: tt.largest}, now)

			if got := p.Reading().ProWeek * point; !near(got, tt.want) {
				t.Errorf("Reading() has a point worth $%v, want $%v", got, tt.want)
			}
		})
	}
}

func TestUseIsOverTheLastHourByPoolSessionAndSubagent(t *testing.T) {
	p := play()
	p.run(2*time.Hour, uses{main("api-build"): 6, main("ended"): 1}, 2)
	p.Spent(Request{At: p.at.Add(-time.Minute), Session: "api-build", Name: "Build the API", Dollars: 0.0001})
	p.run(time.Hour, uses{
		main("api-build"): 0.5, {"api-build", "a1"}: 0.4, {"api-build", "a2"}: 0.6,
		{"docs-build", "b1"}: 0.3, main(""): 0.2,
	}, 2)

	got := p.Reading()

	want := Reading{
		At: p.at, Capacity: Capacity{Rate: 2 * point, Largest: largest}, Used: 2 * point, Recent: 2 * point, ProWeek: dollars / point,
		Sessions: []SessionUse{
			{
				ID: "api-build", Name: "Build the API", Used: 1.5 * point, Kind: SessionLongRunning, Main: 0.5 * point, Dollars: 1.5 * dollars,
				Subagents: []SubagentUse{{ID: "a2", Dollars: 0.6 * dollars, Used: 0.6 * point}, {ID: "a1", Dollars: 0.4 * dollars, Used: 0.4 * point}},
			},
			{ID: "docs-build", Dollars: 0.3 * dollars, Used: 0.3 * point, Kind: SessionNew, Subagents: []SubagentUse{{ID: "b1", Dollars: 0.3 * dollars, Used: 0.3 * point}}},
			{ID: "ended", Kind: SessionSmall},
		},
	}
	if !reflect.DeepEqual(rounded(got), rounded(want)) {
		t.Errorf("Reading() = %+v, want %+v", got, want)
	}
}

func rounded(r Reading) Reading {
	round := func(v *float64) { *v = math.Round(*v*1e5) / 1e5 }
	round(&r.Used)
	round(&r.Recent)
	r.ProWeek = math.Round(r.ProWeek*100) / 100
	r.Sessions = slices.Clone(r.Sessions)
	for i := range r.Sessions {
		s := &r.Sessions[i]
		round(&s.Dollars)
		round(&s.Used)
		round(&s.ComeTo)
		round(&s.Main)
		s.Subagents = slices.Clone(s.Subagents)
		for j := range s.Subagents {
			round(&s.Subagents[j].Dollars)
			round(&s.Subagents[j].Used)
		}
	}
	return r
}

func TestUseCountsWhereItBelongsInWhateverOrderItComes(t *testing.T) {
	type noted struct {
		Request
		rose float64
	}
	var history []noted
	for i := range 23 * 60 {
		at := now.Add(-time.Duration(i) * time.Minute)
		history = append(history, noted{
			At: at, Session: fmt.Sprintf("s%d", i%3), Subagent: fmt.Sprintf("a%d", i%2), Name: at.Format(time.TimeOnly), Dollars: float64(1 + i%7),
			rose: float64(i%5) * point / 50,
		})
	}
	reading := func(history []noted) Reading {
		p := NewPool()
		for _, n := range history {
			p.Spent(n.Request)
			p.Rose(n.rose, n.At)
		}
		p.Judge(Capacity{Rate: point, Largest: largest}, now)
		return p.Reading()
	}
	want := reading(history)
	if want.ProWeek == 0 || len(want.Sessions) != 3 {
		t.Fatalf("Reading() = %+v, want a worth and three sessions", want)
	}

	shuffled := slices.Clone(history)
	rand.New(rand.NewPCG(1, 2)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	oldestFirst := slices.Clone(history)
	slices.Reverse(oldestFirst)

	for name, order := range map[string][]noted{"shuffled": shuffled, "oldest first": oldestFirst} {
		t.Run(name, func(t *testing.T) {
			if got := reading(order); !reflect.DeepEqual(rounded(got), rounded(want)) {
				t.Errorf("Reading() = %+v, want %+v", got, want)
			}
		})
	}
}

// Four points an hour, so the tenth last is some two and a half hours back.
func TestWhatWasSpentFromWhereAPoolNeedsItReadsAsAllOfItDoes(t *testing.T) {
	type noted struct {
		Request
		points float64
	}
	history := func(from time.Duration, points float64) []noted {
		var all []noted
		for i := range int(from / time.Minute) {
			n := noted{At: now.Add(-from + time.Duration(i)*time.Minute), Session: "api-build", Dollars: float64(1 + i%7)}
			if i%15 == 0 {
				n.points = points
			}
			all = append(all, n)
		}
		return all
	}
	tests := []struct {
		name    string
		history []noted
		// How far back it needs.
		want time.Duration
	}{
		{name: "ten points in the last three hours", history: history(23*time.Hour, 1), want: 164 * time.Minute},
		{name: "ten points in the last hour", history: history(23*time.Hour, 5), want: 2 * time.Hour},
		{name: "fewer than ten points in the day", history: history(23*time.Hour, 0.1), want: 23*time.Hour - time.Minute},
		{name: "rises over a day old", history: history(30*time.Hour, 0.05), want: 24*time.Hour - time.Minute},
		{name: "no rise", history: history(23*time.Hour, 0), want: 2 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			whole, taken := NewPool(), NewPool()
			for _, n := range tt.history {
				whole.Rose(n.points*point, n.At)
				taken.Rose(n.points*point, n.At)
			}
			from := taken.NeedsFrom(largest, now)
			for _, n := range tt.history {
				whole.Spent(n.Request)
				if !n.At.Before(from) {
					taken.Spent(n.Request)
				}
			}
			c := Capacity{Rate: point, Largest: largest}
			whole.Judge(c, now)
			taken.Judge(c, now)

			if got := now.Sub(from); got != tt.want {
				t.Errorf("NeedsFrom() is %v back, want %v", got, tt.want)
			}
			if got, want := taken.Reading(), whole.Reading(); !reflect.DeepEqual(rounded(got), rounded(want)) {
				t.Errorf("Reading() = %+v, want %+v, as of all that was spent", got, want)
			}
		})
	}
}

func TestAPoolIsSpendingWhileItUsedAnythingInTheHourBefore(t *testing.T) {
	p := NewPool()
	p.Spent(Request{At: now, Dollars: 1})
	for ago, want := range map[time.Duration]bool{0: false, time.Minute: true, time.Hour: true, 61 * time.Minute: false} {
		if got := p.Spending(now.Add(ago)); got != want {
			t.Errorf("Spending() = %t %v after its one request, want %t", got, ago, want)
		}
	}
}

func TestWhatIsntAPositiveAmountCountsForNothing(t *testing.T) {
	p := play()
	p.run(time.Hour, uses{main("api-build"): 1}, 1)
	for _, v := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		p.Spent(Request{At: p.at.Add(-2 * time.Minute), Session: "docs-build", Dollars: v})
		p.Rose(v, p.at.Add(-2*time.Minute))
	}
	p.Judge(p.capacity, p.at)

	if got := p.Reading(); !near(got.Used, point) || len(got.Sessions) != 1 {
		t.Errorf("Reading() = %+v, want api-build's point an hour alone", got)
	}
}

func TestALongRunningSessionUsedEnoughInEachOfTheLastTwoHours(t *testing.T) {
	tests := []struct {
		name string
		// In points an hour.
		before, last float64
		want         SessionKind
	}{
		{name: "enough in both", before: 0.2, last: 0.2, want: SessionLongRunning},
		{name: "a burst in the last hour alone", before: 0, last: 5, want: SessionNew},
		{name: "a little under in the hour before", before: 0.19, last: 5, want: SessionNew},
		{name: "a little under in the last hour", before: 5, last: 0.19, want: SessionSmall},
		{name: "under in both", before: 0.1, last: 0.1, want: SessionSmall},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := play()
			p.run(time.Hour, uses{main("docs-build"): 3, main("api-build"): tt.before}, 20)
			p.run(time.Hour, uses{main("docs-build"): 3, main("api-build"): tt.last}, 20)

			i := slices.IndexFunc(p.Reading().Sessions, func(s SessionUse) bool { return s.ID == "api-build" })
			if i < 0 {
				t.Fatal("Reading() has no api-build")
			}
			if got := p.Reading().Sessions[i]; got.Kind != tt.want || (got.ComeTo > 0) != (tt.want == SessionLongRunning) {
				t.Errorf("Reading() has api-build %+v, want kind %d, with what to come to only if it's long-running", got, tt.want)
			}
			if _, ok := p.ask("api-build"); ok != (tt.want == SessionLongRunning) {
				t.Errorf("Ask() told api-build %t, want only a long-running session told", ok)
			}
		})
	}
}

func TestWithoutWhatAPointIsWorthSessionsAreInOrderOfTheirDollars(t *testing.T) {
	p, at := NewPool(), now.Add(-time.Minute)
	p.Spent(Request{At: at, Session: "api-build", Dollars: 10})
	p.Spent(Request{At: at, Session: "docs-build", Dollars: 5})
	p.Spent(Request{At: at, Session: "docs-build", Subagent: "b1", Dollars: 10})
	p.Spent(Request{At: at, Session: "docs-build", Subagent: "b2", Dollars: 20})
	p.Judge(Capacity{Rate: point, Largest: largest}, now)

	got := p.Reading()

	want := Reading{At: now, Capacity: Capacity{Rate: point, Largest: largest}, Sessions: []SessionUse{
		{ID: "docs-build", Dollars: 35, Subagents: []SubagentUse{{ID: "b2", Dollars: 20}, {ID: "b1", Dollars: 10}}},
		{ID: "api-build", Dollars: 10},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Reading() = %+v, want %+v", got, want)
	}
}

// The pool uses 2 points an hour throughout, against more or less it can take.
func TestTheVerdictStandsOnceThePoolHasLeanedOneWayForHalfAnHour(t *testing.T) {
	const none = 0
	type spell struct {
		minutes int
		// The use over what the pool can take, none if that isn't known.
		ratio float64
	}
	tests := []struct {
		name   string
		spells []spell
		want   Advice
	}{
		{name: "over for 30 minutes", spells: []spell{{31, 1.06}}, want: AdviceEase},
		{name: "over for 29 minutes", spells: []spell{{30, 1.06}}},
		{name: "well over", spells: []spell{{60, 1.11}}, want: AdviceEase},
		{name: "over by less than the gap", spells: []spell{{60, 1.04}}},
		{name: "under by half the gap", spells: []spell{{60, 0.94}}},
		{name: "under for 30 minutes", spells: []spell{{31, 0.89}}, want: AdviceRoom},
		{name: "under for 29 minutes", spells: []spell{{30, 0.89}}},
		{name: "under by less than the gap", spells: []spell{{60, 0.91}}},
		{name: "standing over, then a minute inside the gap", spells: []spell{{40, 1.2}, {1, 1.04}}},
		{name: "standing under, then a minute inside the gap", spells: []spell{{40, 0.8}, {1, 0.91}}},
		{name: "over for 29 minutes since a minute inside the gap", spells: []spell{{40, 1.2}, {1, 1.04}, {30, 1.2}}},
		{name: "over for 30 minutes since a minute inside the gap", spells: []spell{{40, 1.2}, {1, 1.04}, {31, 1.2}}, want: AdviceEase},
		{name: "under for 29 minutes since a minute inside the gap", spells: []spell{{40, 0.8}, {1, 0.91}, {30, 0.8}}},
		{name: "under for 30 minutes since a minute inside the gap", spells: []spell{{40, 0.8}, {1, 0.91}, {31, 0.8}}, want: AdviceRoom},
		{name: "wobbling across the gap", spells: []spell{{20, 1.07}, {5, 1.03}, {20, 1.07}, {5, 1.03}, {20, 1.07}}},
		{name: "straight from over to under", spells: []spell{{40, 1.2}, {30, 0.8}}},
		{name: "straight from over to under for 30 minutes", spells: []spell{{40, 1.2}, {31, 0.8}}, want: AdviceRoom},
		{name: "what it can take not known", spells: []spell{{40, 1.2}, {1, none}}},
		{name: "what it can take not known for a minute, then over for 29", spells: []spell{{40, 1.2}, {1, none}, {30, 1.2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := play()
			at := uses{main("api-build"): 2}
			p.run(2*time.Hour, at, none)
			for _, s := range tt.spells {
				can := 0.0
				if s.ratio != none {
					can = 2 / s.ratio
				}
				p.run(time.Duration(s.minutes)*time.Minute, at, can)
			}

			if got := p.Reading().Advice; got != tt.want {
				t.Errorf("Reading().Advice = %q, want %q", got, tt.want)
			}
			p.checkAsk(t, "api-build", tt.want)
		})
	}
}

func TestAPoolLeansByItsHourAndEasesOnlyWhileItsLast20MinutesAreOverToo(t *testing.T) {
	tests := []struct {
		name         string
		used, recent float64
		want         Advice
		slowing      bool
	}{
		{name: "4% over", used: 1.04, recent: 2},
		{name: "6% over", used: 1.06, recent: 1.06, want: AdviceEase},
		{name: "11% over", used: 1.11, recent: 1.11, want: AdviceEase},
		{name: "over, the last 20 minutes under", used: 1.4, recent: 0.9, slowing: true},
		{name: "over, the last 20 minutes just at what it can take", used: 1.4, recent: 1, slowing: true},
		{name: "over, the last 20 minutes just over", used: 1.4, recent: 1.001, want: AdviceEase},
		{name: "over, nothing used in the last 20 minutes", used: 1.4, slowing: true},
		{name: "6% under", used: 0.94, recent: 0.94},
		{name: "11% under", used: 0.89, recent: 0.89, want: AdviceRoom},
		{name: "11% under, the last 20 minutes over", used: 0.89, recent: 2, want: AdviceRoom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Leans(tt.used, tt.recent, 1); got != tt.want {
				t.Errorf("Leans(%v, %v, 1) = %q, want %q", tt.used, tt.recent, got, tt.want)
			}
			if got := Slowing(tt.used, tt.recent, 1); got != tt.slowing {
				t.Errorf("Slowing(%v, %v, 1) = %t, want %t", tt.used, tt.recent, got, tt.slowing)
			}
		})
	}
}

func TestRecentUseIsTheLast20MinutesAsAnHoursRate(t *testing.T) {
	p := play()
	p.run(time.Hour, uses{main("api-build"): 3}, 2)
	p.run(5*time.Minute, uses{main("api-build"): 1}, 2)
	if got := p.Reading(); !near(got.Recent, 2.5*point) {
		t.Errorf("Reading().Recent = %v points an hour, want 2.5, from 15 minutes at 3 and 5 at 1", got.Recent/point)
	}
	p.run(15*time.Minute, uses{main("api-build"): 1}, 2)
	if got := p.Reading(); !near(got.Recent, point) {
		t.Errorf("Reading().Recent = %v points an hour, want the 1 of the last 20 minutes", got.Recent/point)
	}
}

// At 3 points an hour, of the 2 the pool can take, the hour passes the gap 11
// minutes in.
func TestABurstIsToldOfOnceThePoolHasLeanedForHalfAnHour(t *testing.T) {
	burst := func(long time.Duration) *played {
		p := play()
		p.run(2*time.Hour, uses{main("api-build"): 1.9}, 2)
		p.run(long, uses{main("api-build"): 3}, 2)
		return p
	}
	t.Run("ended after 25 minutes", func(t *testing.T) {
		p := burst(25 * time.Minute)
		for range 60 {
			p.run(time.Minute, uses{main("api-build"): 1}, 2)
			p.checkAsk(t, "api-build", AdviceNone)
		}
	})
	// The last 20 minutes are an average, still over 6 minutes after it ends.
	t.Run("ended after 35 minutes", func(t *testing.T) {
		p := burst(35 * time.Minute)
		p.run(5*time.Minute, uses{main("api-build"): 1}, 2)
		p.checkAsk(t, "api-build", AdviceNone)
		p.run(time.Minute, uses{main("api-build"): 1}, 2)
		p.checkAsk(t, "api-build", AdviceEase)
	})
	t.Run("going on", func(t *testing.T) {
		p := burst(25 * time.Minute)
		p.run(15*time.Minute, uses{main("api-build"): 3}, 2)
		p.checkAsk(t, "api-build", AdviceNone)
		p.run(time.Minute, uses{main("api-build"): 3}, 2)
		p.checkAsk(t, "api-build", AdviceEase)
	})
}

func TestAVerdictThatStoodIsntToldOnceThePoolHasSlowed(t *testing.T) {
	p := play()
	p.run(3*time.Hour, uses{main("api-build"): 3}, 2)
	if got := p.Reading().Advice; got != AdviceEase {
		t.Fatalf("Reading().Advice = %q after three hours too fast, want %q", got, AdviceEase)
	}

	p.run(10*time.Minute, uses{main("api-build"): 0.5}, 2)

	got := p.Reading()
	if got.Used <= 2*(1+overGap)*point {
		t.Fatalf("Reading().Used = %v points, want the hour still past the gap", got.Used/point)
	}
	if use := got.Sessions[0]; use.ComeTo != 0 || use.Lighter {
		t.Errorf("Reading() has api-build %+v with the pool slowing, want it asked nothing", use)
	}
	p.checkAsk(t, "api-build", AdviceNone)

	// The last 20 minutes are over again 4 minutes in, and the half hour runs from
	// then.
	p.run(33*time.Minute, uses{main("api-build"): 4.5}, 2)
	p.checkAsk(t, "api-build", AdviceNone)
	p.run(time.Minute, uses{main("api-build"): 4.5}, 2)
	p.checkAsk(t, "api-build", AdviceEase)
}

func TestATellingHasThePoolsUseTheSessionsAndItsSubagents(t *testing.T) {
	p := play()
	p.run(3*time.Hour, uses{
		main("api-build"): 0.5, {"api-build", "a1"}: 0.2, {"api-build", "a2"}: 0.8, {"api-build", "a3"}: 0.5,
		main("docs-build"): 2,
	}, 2)

	got, ok := p.ask("api-build")
	if !ok {
		t.Fatal("Ask() told api-build nothing")
	}
	figures := []struct {
		name      string
		got, want float64
	}{
		{"PoolUsed", got.PoolUsed, 4}, {"Capacity.Rate", got.Capacity.Rate, 2}, {"Used", got.Used, 2}, {"ComeTo", got.ComeTo, 1.5},
		{"Lowest", got.Lowest, 0.2}, {"Highest", got.Highest, 0.8},
	}
	for _, f := range figures {
		if !near(f.got, f.want*point) {
			t.Errorf("Ask().%s = %v points an hour, want %v", f.name, f.got/point, f.want)
		}
	}
	if got.Advice != AdviceEase || got.Capacity.Largest != largest || got.Subagents != 3 {
		t.Errorf("Ask() = %+v, want to ease, of an account of %v, and three subagents", got, largest)
	}
	if alone, ok := p.ask("docs-build"); !ok || alone.Subagents != 0 || alone.Lowest != 0 || alone.Highest != 0 {
		t.Errorf("Ask() = %+v, %t for a session without subagents, want none of their uses", alone, ok)
	}
}

func TestAJudgementOverTwoMinutesOldIsntTold(t *testing.T) {
	p := play()
	p.run(3*time.Hour, uses{main("api-build"): 4}, 2)

	if told, ok := p.Ask("api-build", p.at.Add(2*time.Minute+time.Second)); ok {
		t.Errorf("Ask() = %+v just over two minutes after the last Judge, want nothing", told)
	}
	if _, ok := p.Ask("api-build", p.at.Add(2*time.Minute)); !ok {
		t.Error("Ask() told nothing two minutes after the last Judge, want it told")
	}
}

func TestRoomIsGivenToEveryLongRunningSessionInTheSameProportion(t *testing.T) {
	p := play()
	p.run(3*time.Hour, uses{main("api-build"): 3, {"docs-build", "b1"}: 1}, 6)

	for _, session := range []string{"api-build", "docs-build"} {
		if got, ok := p.ask(session); !ok || !near(got.ComeTo/got.Used, 1.5) {
			t.Errorf("Ask(%q) = %+v, %t, want it to come to half as much again", session, got, ok)
		}
	}
}

// Of what the pool can take, the sessions that aren't long-running keep all they
// used, and the long-running ones are cut from the most down to share the rest.
func TestTheBiggestUsersAreAskedToEaseFirst(t *testing.T) {
	type asked map[string]float64
	const lighter = 0
	tests := []struct {
		name string
		// Each session's points an hour: long for three hours, late in the last alone.
		long, late asked
		can        float64
		want       asked
	}{
		{name: "one session", long: asked{"a": 2}, can: 1.8, want: asked{"a": 1.8}},
		{name: "one session, a quarter less at most", long: asked{"a": 2}, can: 1, want: asked{"a": 1.5}},
		{name: "two, one within its share", long: asked{"a": 3, "b": 1}, can: 3.5, want: asked{"a": 2.5, "b": lighter}},
		{name: "two over the level", long: asked{"a": 2.2, "b": 2}, can: 3.6, want: asked{"a": 1.8, "b": 1.8}},
		{name: "two over the level, the bigger by more than a quarter", long: asked{"a": 4, "b": 2}, can: 3.6, want: asked{"a": 3, "b": 1.8}},
		{name: "three, two over the level", long: asked{"a": 3, "b": 2.5, "c": 1}, can: 5.4, want: asked{"a": 2.25, "b": 2.2, "c": lighter}},
		{name: "one far over the rest", long: asked{"a": 10, "b": 1, "c": 0.5}, can: 5, want: asked{"a": 7.5, "b": lighter, "c": lighter}},
		{name: "two alike, just past the gap", long: asked{"a": 1, "b": 1}, can: 1.9, want: asked{"a": 0.95, "b": 0.95}},
		{name: "three alike", long: asked{"a": 1, "b": 1, "c": 1}, can: 2.4, want: asked{"a": 0.8, "b": 0.8, "c": 0.8}},
		{name: "a cut of just under 3%", long: asked{"a": 3, "b": 2}, can: 3.9, want: asked{"a": 2.25, "b": lighter}},
		{name: "a cut of 3%", long: asked{"a": 3, "b": 2}, can: 3.88, want: asked{"a": 2.25, "b": 1.94}},
		{name: "a new session's use, off the budget", long: asked{"a": 6, "b": 1}, late: asked{"new": 1}, can: 6.6, want: asked{"a": 4.6, "b": lighter}},
		{name: "a new session's use, bringing the lighter one over", long: asked{"a": 2, "b": 1}, late: asked{"new": 1.5}, can: 3.3, want: asked{"a": 1.5, "b": 0.9}},
		{name: "a small session's use, off the budget", long: asked{"a": 2, "small": 0.1}, can: 1.7, want: asked{"a": 1.6}},
		{name: "use of no session, off the budget", long: asked{"a": 2, "": 0.5}, can: 2.2, want: asked{"a": 1.7}},
		{name: "others using all the pool can take", long: asked{"a": 2, "b": 0.5}, late: asked{"new": 3}, can: 2, want: asked{"a": 1.5, "b": 0.375}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, use := play(), make(uses)
			for session, points := range tt.long {
				use[main(session)] = points
			}
			p.run(2*time.Hour, use, tt.can)
			for session, points := range tt.late {
				use[main(session)] = points
			}
			p.run(time.Hour, use, tt.can)

			for _, s := range p.Reading().Sessions {
				want, long := tt.want[s.ID]
				if !near(s.ComeTo, want*point) || s.Lighter != (long && want == lighter) {
					t.Errorf("Reading() has %s come to %v points an hour, lighter %t, want %v", s.ID, s.ComeTo/point, s.Lighter, want)
				}
				if told, ok := p.ask(s.ID); ok != (want > 0) || told.ComeTo != s.ComeTo {
					t.Errorf("Ask(%q) = %+v, %t, want told what Reading() has, %v", s.ID, told, ok, s.ComeTo/point)
				}
			}
		})
	}
}

func TestSomeoneIsAskedToEaseHoweverTheUseIsSpread(t *testing.T) {
	spread := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		p := Pool{leans: AdviceEase}
		sessions := make([]SessionUse, 1+spread.IntN(12))
		for i := range sessions {
			sessions[i] = SessionUse{Kind: SessionLongRunning, Used: 0.02 + spread.ExpFloat64()}
			p.used += sessions[i].Used
		}
		slices.SortFunc(sessions, func(a, b SessionUse) int { return cmp.Compare(b.Used, a.Used) })
		p.capacity.Rate = p.used / (1 + overGap + 1e-6)

		p.share(sessions)

		if most := sessions[0]; most.ComeTo <= 0 || most.Lighter {
			t.Fatalf("share() leaves the biggest user of %+v unasked, of a pool that can take %v", sessions, p.capacity.Rate)
		}
	}
}

func TestALighterSessionIsNeverAskedForOneThatIgnoresTheLine(t *testing.T) {
	p, use := play(), uses{main("api-build"): 5, main("docs-build"): 1}
	p.run(3*time.Hour, use, 4)
	for range 6 {
		if told, ok := p.ask("api-build"); !ok || !near(told.ComeTo, 3.75*point) {
			t.Errorf("at %v, Ask() = %+v, %t for the session that ignores it, want it told again to come to 3.75 points", p.at, told, ok)
		}
		p.checkAsk(t, "docs-build", AdviceNone)
		p.run(time.Hour, use, 4)
	}
	use[main("docs-build")] = 5
	p.run(time.Hour, use, 4)
	p.checkAsk(t, "docs-build", AdviceEase)
}

func TestATellingSaysWhereTheSessionStandsAmongTheLongRunningOnes(t *testing.T) {
	p, use := play(), uses{main("a"): 3, main("b"): 2.8, main("c"): 1}
	p.run(2*time.Hour, use, 5)
	use[main("new")] = 6
	p.run(time.Hour, use, 5)

	for i, session := range []string{"a", "b", "c"} {
		if told, ok := p.ask(session); !ok || told.Rank != i+1 || told.LongRunning != 3 {
			t.Errorf("Ask(%q) = %+v, %t, want it number %d of 3, the new session left out", session, told, ok, i+1)
		}
	}
}

func TestEasingIsSaidAgainEachHourWhileItStands(t *testing.T) {
	p, use := play(), uses{main("api-build"): 3, main("docs-build"): 3}
	p.run(3*time.Hour, use, 2)
	p.checkAsk(t, "api-build", AdviceEase)
	p.checkAsk(t, "api-build", AdviceNone)
	p.run(30*time.Minute, use, 2)
	p.checkAsk(t, "docs-build", AdviceEase)
	p.run(29*time.Minute, use, 2)
	p.checkAsk(t, "api-build", AdviceNone)
	p.run(time.Minute, use, 2)
	p.checkAsk(t, "api-build", AdviceEase)
	p.run(time.Hour, use, 2)
	p.checkAsk(t, "api-build", AdviceEase)
}

func TestRoomIsSaidOnceInEachSpellOfIt(t *testing.T) {
	p, use := play(), uses{main("api-build"): 2}
	p.run(3*time.Hour, use, 4)
	p.checkAsk(t, "api-build", AdviceRoom)
	p.run(5*time.Hour, use, 4)
	p.checkAsk(t, "api-build", AdviceNone)

	// Neither not knowing for a while nor coming inside the gap is the pace coming
	// back.
	p.run(time.Hour, use, 0)
	p.run(time.Hour, use, 2.1)
	p.run(time.Hour, use, 4)
	p.checkAsk(t, "api-build", AdviceNone)

	p.run(time.Minute, use, 1.99)
	p.run(31*time.Minute, use, 4)
	p.checkAsk(t, "api-build", AdviceRoom)
}

func TestTheHourBetweenTellingsHoldsWhicheverKindTheyAre(t *testing.T) {
	p, use := play(), uses{main("api-build"): 2}
	p.run(3*time.Hour, use, 1)
	p.checkAsk(t, "api-build", AdviceEase)
	p.run(59*time.Minute, use, 4)
	if got := p.Reading().Advice; got != AdviceRoom {
		t.Fatalf("Reading().Advice = %q, want %q", got, AdviceRoom)
	}
	p.checkAsk(t, "api-build", AdviceNone)
	p.run(time.Minute, use, 4)
	p.checkAsk(t, "api-build", AdviceRoom)
}

func TestASessionNotToldIsntCountedAsTold(t *testing.T) {
	p := play()
	p.run(3*time.Hour, uses{main("docs-build"): 3, main("api-build"): 1}, 3)
	p.checkAsk(t, "nobody", AdviceNone)
	p.checkAsk(t, "api-build", AdviceNone)
	p.run(30*time.Minute, uses{main("docs-build"): 3, main("api-build"): 3}, 3)
	p.checkAsk(t, "api-build", AdviceEase)
}

func TestWhatNoLongerCountsIsForgotten(t *testing.T) {
	p := play()
	p.run(3*time.Hour, uses{main("api-build"): 3, {"api-build", "a1"}: 1}, 2)
	p.checkAsk(t, "api-build", AdviceEase)

	p.run(2*time.Hour, uses{main("api-build"): 3}, 2)
	if got := len(p.sessions["api-build"].spent); got != 1 {
		t.Errorf("api-build has %d askers two hours after its subagent ended, want its main conversation alone", got)
	}
	p.run(25*time.Hour, nil, 2)
	if len(p.sessions) != 0 || len(p.told) != 0 || len(p.spent) != 0 || len(p.risen) != 0 {
		t.Errorf("a day later, the pool still holds %d sessions, %d told, %d minutes and %d rises, want none", len(p.sessions), len(p.told), len(p.spent), len(p.risen))
	}
}

const (
	busySessions  = 5
	busySubagents = 40
	busyAnHour    = 2500
)

// A day at 2,500 requests an hour, from 40 subagents of 5 sessions.
func busy() *Pool {
	p := NewPool()
	start := now.Add(-24 * time.Hour)
	for i := range 24 * busyAnHour {
		at := start.Add(time.Duration(i) * time.Hour / busyAnHour)
		p.Spent(busyRequest(i, at))
		if i%(busyAnHour/4) == 0 {
			p.Rose(point, at)
		}
		if i%(busyAnHour/60) == 0 {
			p.Judge(Capacity{Rate: point, Largest: largest}, at)
		}
	}
	return p
}

var busyNames = func() [busySubagents][2]string {
	var names [busySubagents][2]string
	for i := range names {
		names[i] = [2]string{fmt.Sprintf("session-%d", i%busySessions), fmt.Sprintf("subagent-%d", i)}
	}
	return names
}()

func busyRequest(i int, at time.Time) Request {
	name := busyNames[i%busySubagents]
	return Request{At: at, Session: name[0], Subagent: name[1], Name: "Build the API", Dollars: 0.05}
}

func heap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func BenchmarkHeldForABusyPool(b *testing.B) {
	var held int64
	for b.Loop() {
		before := heap()
		p := busy()
		held = int64(heap()) - int64(before)
		runtime.KeepAlive(p)
	}
	b.ReportMetric(float64(held), "held-B")
}

func BenchmarkSpent(b *testing.B) {
	p, i := busy(), 0
	b.ReportAllocs()
	for b.Loop() {
		at := now.Add(time.Duration(i) * time.Hour / busyAnHour)
		p.Spent(busyRequest(i, at))
		if i++; i%(busyAnHour/60) == 0 {
			p.forgetAt(at)
		}
	}
}

func (p *Pool) forgetAt(at time.Time) {
	p.at = at
	p.forget()
}

func BenchmarkJudge(b *testing.B) {
	p := busy()
	b.ReportAllocs()
	for b.Loop() {
		p.Judge(Capacity{Rate: point, Largest: largest}, now)
	}
}

func BenchmarkAsk(b *testing.B) {
	p := busy()
	b.ReportAllocs()
	for b.Loop() {
		clear(p.told)
		p.Ask("session-0", now)
	}
}
