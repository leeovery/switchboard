package views

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

const (
	foldOpus   = "claude-opus-5-5"
	foldHaiku  = "claude-haiku-4-5"
	foldSonnet = "claude-sonnet-5-5"
)

var foldUsages = []string{
	"",
	`null`,
	`{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":100000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":1000},"output_tokens":500}`,
	`{"input_tokens":10,"cache_creation_input_tokens":2000,"cache_read_input_tokens":90000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":2000,"ephemeral_1h_input_tokens":0},"output_tokens":300}`,
	`{"input_tokens":4,"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":120,"ephemeral_1h_input_tokens":3000},"output_tokens":80}`,
	`{"input_tokens":12,"cache_creation_input_tokens":3120,"cache_read_input_tokens":5000,"output_tokens":40}`,
	`{"input_tokens":3,"cache_read_input_tokens":120000,"output_tokens":700}`,
	`{"input_tokens":100,"output_tokens":10}`,
}

// Opus 5.5's cache writes cost twice as much from the second day.
func changingPrices() ledger.Table {
	return changingPricesFrom("2026-10-08")
}

func changingPricesFrom(date string) ledger.Table {
	t := ledger.Pricing
	t.Models = slices.Clone(t.Models)
	for i, m := range t.Models {
		if slices.Contains(m.IDs, foldOpus) {
			later := m.Prices[len(m.Prices)-1]
			later.From, later.CacheWrite5m, later.CacheWrite1h = date, 2*later.CacheWrite5m, 2*later.CacheWrite1h
			t.Models[i].Prices = append(slices.Clone(m.Prices), later)
		}
	}
	return t
}

func generatedSession(seed uint64) []ledger.Line {
	r := rand.New(rand.NewPCG(seed, 0x5e551011))
	at := time.Date(2026, 10, 7, 20, 0, 0, 0, time.Local).Add(time.Duration(r.IntN(240)) * time.Minute)
	goes := make(map[string]string)
	var lines []ledger.Line
	for range 10 + r.IntN(50) {
		at = foldStep(r, at)
		l := foldLine(r, at, goes)
		if n := len(lines); n > 0 && lines[n-1].At.Equal(l.At) && r.IntN(2) == 0 {
			l.TotalMS = lines[n-1].TotalMS
		}
		lines = append(lines, l)
	}
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	return lines
}

func foldStep(r *rand.Rand, at time.Time) time.Time {
	switch p := r.IntN(100); {
	case p < 15:
		return at
	case p < 25:
		return at.Add(time.Duration(6+r.IntN(70)) * time.Minute)
	}
	return at.Add(time.Duration(r.IntN(90_000)) * time.Millisecond)
}

func foldLine(r *rand.Rand, at time.Time, goes map[string]string) ledger.Line {
	model := []string{foldOpus, foldOpus, foldOpus, foldHaiku, foldSonnet}[r.IntN(5)]
	l := ledger.Line{
		At: at.UTC(), Request: fmt.Sprintf("%08x", r.Uint32()), Kind: ledger.KindMessage, Session: "s", Model: model,
		Account: cmp.Or(goes[model], "work"), Reason: "sticky", Status: 200, Attempts: 1, TotalMS: int64(200 + r.IntN(20_000)),
	}
	switch p := r.IntN(100); {
	case p < 45:
		l.Class = ledger.ClassMain
	case p < 60:
	case p < 75:
		l.Class, l.AgentID = "subagent", []string{"a1", "a2", "a3"}[r.IntN(3)]
	case p < 80:
		l.Class = ledger.ClassCompaction
	default:
		l.Class = "title"
	}
	if goes[model] == "" {
		l.Reason = "new"
	} else if r.IntN(100) < 12 {
		l.From, l.Account, l.Reason = goes[model], []string{"work", "side", "personal"}[r.IntN(3)], "moved: work hit its limit"
		if r.IntN(3) == 0 {
			l.Tried = []ledger.Tried{{Account: l.From, Why: "hit its limit"}}
		}
	}
	goes[model] = l.Account
	if r.IntN(5) == 0 {
		l.TotalMS = int64(60_000 + r.IntN(540_000))
	}
	l.Dir = []string{"", "", "", "/code/app", "/code/other"}[r.IntN(5)]
	if r.IntN(10) == 0 {
		l.Shape.InferenceGeo = "us"
	}
	if usage := foldUsages[r.IntN(len(foldUsages))]; usage != "" {
		l.Usage = json.RawMessage(usage)
	} else {
		l.CutOff, l.Status = true, 0
	}
	if r.IntN(30) == 0 {
		l.Kind = []string{ledger.KindCheck, ledger.KindCount}[r.IntN(2)]
	}
	return l
}

func linesInOrder(lines []ledger.Line) []ledger.Line {
	ordered := slices.Clone(lines)
	slices.SortStableFunc(ordered, func(a, b ledger.Line) int {
		return cmp.Or(a.At.Compare(b.At), ended(&a).Compare(ended(&b)), strings.Compare(a.Request, b.Request))
	})
	return ordered
}

func sameStory(a, b *story) bool {
	x, y := *a, *b
	x.prices, y.prices = ledger.Table{}, ledger.Table{}
	return reflect.DeepEqual(x, y)
}

type storyTold struct {
	First, Last, Main, Latest, Dir, Used, UsedMain string
	Classed                                        bool
	Requests                                       int
	Worth                                          Worth
	Moves                                          []moveTold
	Ends                                           map[string]int64
	Lives                                          map[string]time.Duration
	Told, Costs, Onto                              []string
}

type moveTold struct {
	By, Model, From, To, Reason, Rewrote string
	At                                   int64
	Settled                              bool
	Written                              int
	Cost                                 *ledger.Picodollars
	Routing                              RoutingSaid
}

type foldQuery struct {
	lines           []ledger.Line
	nows            []time.Time
	models, holders []string
}

func queryOf(lines []ledger.Line) foldQuery {
	last := slices.MaxFunc(lines, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	end := ended(&last)
	return foldQuery{
		lines: lines, nows: []time.Time{end, end.Add(time.Minute), end.Add(6 * time.Minute), end.Add(61 * time.Minute)},
		models: []string{foldOpus, foldHaiku, foldSonnet}, holders: []string{"work", "side", "personal"},
	}
}

type asked interface {
	toldSaid(l *ledger.Line) string
	moveCost(now time.Time, flying func(model string) bool) (ledger.Picodollars, bool)
	lasting() (life time.Duration, cold time.Time)
	latestSaid(model string) string
	ontoSaid(model, account string) string
}

func (q foldQuery) ask(s asked, told *storyTold) {
	for i := range q.lines {
		told.Told = append(told.Told, s.toldSaid(&q.lines[i]))
	}
	for _, now := range q.nows {
		for _, in := range []bool{false, true} {
			cost, ok := s.moveCost(now, func(string) bool { return in })
			told.Costs = append(told.Costs, fmt.Sprintf("at %d, flying %t: %d %t", now.UnixNano(), in, cost, ok))
		}
	}
	life, cold := s.lasting()
	told.Costs = append(told.Costs, fmt.Sprintf("lasting %v, cold at %d, %t", life, cold.UnixNano(), cold.IsZero()))
	for _, model := range q.models {
		told.Onto = append(told.Onto, model+" latest by "+s.latestSaid(model))
		for _, account := range q.holders {
			told.Onto = append(told.Onto, fmt.Sprintf("%s onto %s by %s", model, account, s.ontoSaid(model, account)))
		}
	}
}

func lineSaid(l *ledger.Line) string {
	if l == nil {
		return ""
	}
	return fmt.Sprintf("%s@%d+%d", l.Request, l.At.UnixNano(), ended(l).UnixNano())
}

func flightSaid(f flight) string {
	return fmt.Sprintf("%s@%d+%d", f.request, f.arrived().UnixNano(), f.ended().UnixNano())
}

func sightingSaid(s sighting) string {
	return fmt.Sprintf("%s on %s at %d", s.model, s.account, s.at.UnixNano())
}

func endsSaid(ends map[string]time.Time) map[string]int64 {
	said := make(map[string]int64, len(ends))
	for thread, end := range ends {
		said[thread] = end.UnixNano()
	}
	return said
}

func toldSaid[M any](first bool, moves []M, made func(M) bool, rewrote bool) string {
	return fmt.Sprintf("first %t, moved %d, rewrote %t", first, slices.IndexFunc(moves, made), rewrote)
}

type lineTelling struct{ *lineStory }

func (s lineTelling) toldSaid(l *ledger.Line) string {
	first, made, rewrote := s.toldOf(l)
	return toldSaid(first, s.moves, func(m lineMove) bool { return made != nil && m.by == made.by }, rewrote)
}

func (s lineTelling) lasting() (time.Duration, time.Time) {
	_, life, cold := s.moving()
	return life, cold
}

func (s lineTelling) latestSaid(model string) string { return lineMoveSaid(s.latestMove(model)) }

func (s lineTelling) ontoSaid(model, account string) string {
	return lineMoveSaid(s.moveOnto(model, account))
}

func lineMoveSaid(m *lineMove) string {
	if m == nil {
		return ""
	}
	return lineSaid(m.by)
}

type heldTelling struct{ *story }

func (s heldTelling) toldSaid(l *ledger.Line) string {
	first, made, rewrote := s.toldOf(l.Request, l.At)
	return toldSaid(first, s.moves, func(m move) bool { return made != nil && m.by == made.by }, rewrote)
}

func (s heldTelling) lasting() (time.Duration, time.Time) {
	_, life, cold := s.moving()
	return life, cold
}

func (s heldTelling) latestSaid(model string) string { return moveSaid(s.latestMove(model)) }

func (s heldTelling) ontoSaid(model, account string) string {
	return moveSaid(s.moveOnto(model, account))
}

func moveSaid(m *move) string {
	if m == nil {
		return ""
	}
	return flightSaid(m.by)
}

func toldOfLines(s *lineStory, q foldQuery) storyTold {
	told := storyTold{
		First: lineSaid(s.first), Last: lineSaid(s.last), Main: sightingSaid(s.naming.main), Latest: sightingSaid(s.naming.latest),
		Dir: s.dir, Used: lineSaid(s.used), UsedMain: lineSaid(s.usedMain), Classed: s.classed, Requests: s.requests, Worth: s.worth,
		Ends: endsSaid(s.ends), Lives: s.lives,
	}
	for _, m := range s.moves {
		by := lineRecordOf(m.by)
		routing := routedOf(&by.rowRecord, nil).said(m.by.Account, false, nil)
		routing.Cost, routing.Rewrote = m.cost, m.rewrote != nil
		told.Moves = append(told.Moves, moveTold{
			By: lineSaid(m.by), At: m.at.UnixNano(), Model: m.model, From: m.from, To: m.to, Reason: m.reason, Settled: m.settled,
			Written: m.written, Cost: m.cost, Rewrote: lineSaid(m.rewrote), Routing: routing,
		})
	}
	q.ask(lineTelling{s}, &told)
	return told
}

func toldOfHeld(s *story, q foldQuery) storyTold {
	begun := func(f flight) string {
		if !s.begun {
			return ""
		}
		return flightSaid(f)
	}
	metered := func(r heldRequest) string {
		if !r.metered() {
			return ""
		}
		return flightSaid(r.flight)
	}
	told := storyTold{
		First: begun(s.first), Last: begun(s.last), Main: sightingSaid(s.naming.main), Latest: sightingSaid(s.naming.latest),
		Dir: s.dir, Used: metered(s.used), UsedMain: metered(s.usedMain), Classed: s.classed, Requests: s.requests, Worth: s.worth,
		Ends: endsSaid(s.ends), Lives: s.lives,
	}
	for _, m := range s.moves {
		rewrote := ""
		if m.rewrote != nil {
			rewrote = flightSaid(m.rewrote.flight)
		}
		told.Moves = append(told.Moves, moveTold{
			By: flightSaid(m.by), At: m.at.UnixNano(), Model: m.model, From: m.from, To: m.to, Reason: m.reason, Settled: m.settled,
			Written: m.written, Cost: m.cost, Rewrote: rewrote, Routing: m.routing(),
		})
	}
	q.ask(heldTelling{s}, &told)
	return told
}

var foldDays = []time.Time{time.Date(2026, 10, 7, 12, 0, 0, 0, time.Local), time.Date(2026, 10, 8, 12, 0, 0, 0, time.Local)}

func TestAStoryOfHeldRequestsTellsWhatTheStoryOfLinesTold(t *testing.T) {
	t.Parallel()
	prices := changingPrices()
	for seed := range uint64(300) {
		filed := generatedSession(seed)
		ordered := linesInOrder(filed)
		q := queryOf(filed)
		for _, at := range foldDays {
			day := Today(at)
			t.Run(fmt.Sprintf("session %d told on %s", seed, day.Date), func(t *testing.T) {
				priced := requestsOf(ordered, prices, day.Date)
				want := toldOfLines(lineStoryOf(priced, prices, day), q)
				if got := toldOfHeld(storyOf(pricedRequestsOf(filed, prices, day.Date), prices, day), q); !reflect.DeepEqual(got, want) {
					t.Errorf("priced, the story tells\n%+v\nwant, as told over lines\n%+v", got, want)
				}
				unpriced := slices.Clone(priced)
				for i := range unpriced {
					unpriced[i].worth = Worth{}
				}
				want = toldOfLines(lineStoryOf(unpriced, prices, day), q)
				if got := toldOfHeld(storyOf(heldRequestsOf(filed), prices, day), q); !reflect.DeepEqual(got, want) {
					t.Errorf("unpriced, the story tells\n%+v\nwant, as told over lines\n%+v", got, want)
				}
			})
		}
	}
}

func TestTheGeneratedSessionsHoldTheStorysHardMoments(t *testing.T) {
	prices, day := changingPrices(), Today(foldDays[1])
	tied := func(filed []ledger.Line, i int, also func(a, b *ledger.Line) bool) bool {
		return slices.ContainsFunc(filed[:i], func(o ledger.Line) bool { return o.At.Equal(filed[i].At) && also(&o, &filed[i]) })
	}
	ofLines := map[string]func(filed []ledger.Line, i int) bool{
		"a request that ended after one that arrived after it": func(filed []ledger.Line, i int) bool { return i > 0 && filed[i].At.Before(filed[i-1].At) },
		"two arriving to the millisecond together": func(filed []ledger.Line, i int) bool {
			return tied(filed, i, func(*ledger.Line, *ledger.Line) bool { return true })
		},
		"two arriving and ending together": func(filed []ledger.Line, i int) bool {
			return tied(filed, i, func(a, b *ledger.Line) bool { return ended(a).Equal(ended(b)) })
		},
		"a quota check or a count of tokens": func(filed []ledger.Line, i int) bool { return !filed[i].Counted() },
		"a request without a class":          func(filed []ledger.Line, i int) bool { return filed[i].Class == "" },
		"a subagent's request":               func(filed []ledger.Line, i int) bool { return filed[i].AgentID != "" },
		"a compaction":                       func(filed []ledger.Line, i int) bool { return filed[i].Class == ledger.ClassCompaction },
		"a side request":                     func(filed []ledger.Line, i int) bool { return filed[i].Class == "title" },
		"a request after midnight":           func(filed []ledger.Line, i int) bool { return day.Holds(filed[i].At) },
	}
	ofMoves := map[string]func(m move) bool{
		"a move whose cache was warm":               func(m move) bool { return m.rewrote != nil },
		"a move whose cache had run out":            func(m move) bool { return m.settled && m.rewrote == nil && m.written > 0 },
		"a move after an account couldn't serve it": func(m move) bool { return len(m.tried) > 0 },
		"a move priced at the second day's prices":  func(m move) bool { return m.cost != nil && m.model == foldOpus },
	}
	held := make(map[string]bool)
	for seed := range uint64(300) {
		filed := generatedSession(seed)
		s := storyOf(pricedRequestsOf(filed, prices, day.Date), prices, day)
		for moment, holds := range ofLines {
			for i := range filed {
				held[moment] = held[moment] || holds(filed, i)
			}
		}
		for moment, holds := range ofMoves {
			held[moment] = held[moment] || slices.ContainsFunc(s.moves, holds)
		}
		for _, life := range s.lives {
			held["writes lasting "+life.String()] = true
		}
	}
	moments := slices.Concat(slices.Collect(maps.Keys(ofLines)), slices.Collect(maps.Keys(ofMoves)), []string{"writes lasting 5m0s", "writes lasting 1h0m0s"})
	for _, moment := range slices.Sorted(slices.Values(moments)) {
		if !held[moment] {
			t.Errorf("no generated session holds %s", moment)
		}
	}
}

func TestAStoryIsToldAlikeHoweverItsLinesWereRead(t *testing.T) {
	prices := changingPrices()
	day := Today(foldDays[1])
	for seed := range uint64(100) {
		filed := generatedSession(seed)
		q := queryOf(filed)
		want := toldOfHeld(storyOf(pricedRequestsOf(filed, prices, day.Date), prices, day), q)
		r := rand.New(rand.NewPCG(seed, 1))
		for read := range 3 {
			shuffled := slices.Clone(filed)
			r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			if got := toldOfHeld(storyOf(pricedRequestsOf(shuffled, prices, day.Date), prices, day), q); !reflect.DeepEqual(got, want) {
				t.Errorf("session %d read in order %d tells\n%+v\nwant, as read as filed\n%+v", seed, read, got, want)
			}
		}
	}
}

func TestRequestsTiedToTheMillisecondAreTakenInByTheirEndsThenTheirIDs(t *testing.T) {
	at := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	asked := func(id, account string, ms int64) ledger.Line {
		return ledger.Line{At: at, Request: id, Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: account, Class: ledger.ClassMain, Attempts: 1, TotalMS: ms}
	}
	tests := []struct {
		name  string
		lines []ledger.Line
		want  string
	}{
		{name: "the later to end last", lines: []ledger.Line{asked("a", "work", 5000), asked("b", "side", 2000)}, want: "work"},
		{name: "ending together, the later id last", lines: []ledger.Line{asked("b", "work", 2000), asked("a", "side", 2000)}, want: "work"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, lines := range [][]ledger.Line{tt.lines, {tt.lines[1], tt.lines[0]}} {
				s := storyOf(heldRequestsOf(lines), ledger.Pricing, Today(at))
				if account, _ := s.naming.names(nil); account != tt.want {
					t.Errorf("read as %s then %s, the session is on %s, want %s", lines[0].Request, lines[1].Request, account, tt.want)
				}
			}
		})
	}
}
