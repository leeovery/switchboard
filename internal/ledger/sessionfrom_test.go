package ledger_test

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs/logstest"
)

const digestBody = 4

func dayOf(days int) string {
	return on(days, 12, 0).Format(time.DateOnly)
}

// The lines are at most two days before at. filler is how many bytes each state carries, as a busy
// session's runs to kilobytes. writer is opened Digesting with fold.
type lookupWorld struct {
	t                   testing.TB
	state, dir, history string
	at                  time.Time
	fold                *folding
	writer              *ledger.Ledger
	filler              int
}

func newLookupWorld(t testing.TB) *lookupWorld {
	t.Helper()
	state, dir, history := stateDirs(t)
	w := &lookupWorld{t: t, state: state, dir: dir, history: history, at: on(3, 10, 0), fold: &folding{}}
	w.writer = w.opened(w.fold)
	return w
}

func (w *lookupWorld) file(days int, lines ...ledger.Line) {
	w.t.Helper()
	holdLines(w.t, w.dir, dayOf(days), lines...)
}

// Its file then holds only kept.
func (w *lookupWorld) damage(days int, kept ...ledger.Line) {
	w.t.Helper()
	removeFile(w.t, w.dir, "requests-"+dayOf(days)+".jsonl")
	w.file(days, kept...)
}

func (w *lookupWorld) summarise() {
	summariseAt(w.dir, w.history, w.at)
}

// It writes what the router's digester would, from the writer's own lookup.
func (w *lookupWorld) digest(days int, ids ...string) {
	w.t.Helper()
	w.digestResting(days, nil, ids...)
}

// One read whole is folded on no state.
func (w *lookupWorld) digestResting(days int, rest func(id string) ledger.Rest, ids ...string) {
	w.t.Helper()
	date := dayOf(days)
	lines, known := w.writer.Kept(date)
	if !known {
		w.t.Fatalf("the digest of %s: the ledger can't tell the lines it keeps of the day", date)
	}
	start, end, _ := dayfile.Day(date)
	early, late := w.arrivals(date)
	digest := ledger.Digest{
		Head:     ledger.DigestHead{Body: digestBody, Day: date, Start: start, End: end, SummaryLines: lines, Lines: lines, Early: early, Late: late},
		Sessions: make(map[string]ledger.DigestEntry),
	}
	parts, on := make(map[string]json.RawMessage), make(map[string]string)
	sessions := w.writer.SessionsAsOf(ids, dayOf(days+1), w.at, rest)
	for _, id := range ids {
		from, ok := sessions[id]
		if !ok || from.RestsOn() == nil {
			w.t.Fatalf("the digest of %s: session %s is found %t, resting on %v; want it found, resting on days it can tell", date, id, ok, from.RestsOn())
		}
		folded := foldedFrom(w.t, id, date, from)
		folded.Filler = fillerOf(w.filler, uint64(len(digest.Sessions)))
		digest.Sessions[id] = ledger.DigestEntry{RestsOn: from.RestsOn(), State: marshalled(w.t, folded)}
		parts[id] = marshalled(w.t, partFrom(id, date, from))
		if from.Base != nil {
			on[id] = from.Base.Date
		}
	}
	if _, err := ledger.WriteDigestWithParts(w.dir, digest, parts, on); err != nil {
		w.t.Fatal(err)
	}
}

func marshalled(t testing.TB, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (w *lookupWorld) arrivals(date string) (early, late int) {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(w.dir, "requests-"+date+".jsonl"))
	if err != nil {
		w.t.Fatal(err)
	}
	start, end, _ := dayfile.Day(date)
	for text := range strings.Lines(string(data)) {
		var line ledger.Line
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			w.t.Fatal(err)
		}
		if line.At.Before(start) {
			early++
		}
		if !line.At.Before(end) {
			late++
		}
	}
	return early, late
}

type testState struct {
	Of       string   `json:"of"`
	Requests []string `json:"requests"`
	Filler   string   `json:"filler,omitempty"`
}

// Hex as varied as a stored state's text, so it gzips alike.
func fillerOf(n int, seed uint64) string {
	r := rand.New(rand.NewPCG(seed, seed))
	drawn := make([]byte, n/2)
	for i := range drawn {
		drawn[i] = byte(r.Uint32())
	}
	return hex.EncodeToString(drawn)
}

func foldedFrom(t testing.TB, id, date string, from ledger.SessionFrom) testState {
	t.Helper()
	return testState{Of: stateAt(id, date), Requests: append(baseOf(t, from.Base).Requests, requestsOf(from.Lines)...)}
}

func baseOf(t testing.TB, base *ledger.SessionBase) testState {
	t.Helper()
	var state testState
	if base != nil {
		if err := json.Unmarshal(base.State, &state); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func stateAt(id, date string) string {
	return id + "@" + date
}

// The follower's lookup, failing the test if the writer's finds them otherwise.
func (w *lookupWorld) sessionsAsOf(days int, ids ...string) map[string]ledger.SessionFrom {
	w.t.Helper()
	date := dayOf(days)
	read := followerOf(w.state, &testClock{at: w.at}, caps).SessionsAsOf(ids, date, nil, nil)
	if written := w.writer.SessionsAsOf(ids, date, w.at, nil); !reflect.DeepEqual(read, written) {
		w.t.Errorf("as of %s, the follower finds %q as\n%+v\nand the router's writer as\n%+v; want them alike", date, ids, read, written)
	}
	return read
}

func (w *lookupWorld) asOf(days int, ids ...string) map[string]found {
	w.t.Helper()
	return foundOf(w.t, w.sessionsAsOf(days, ids...))
}

// base is the state it rests on, by stateAt, "" for none.
type found struct {
	base     string
	requests []string
	restsOn  map[string]int
}

func foundOf(t testing.TB, sessions map[string]ledger.SessionFrom) map[string]found {
	t.Helper()
	all := make(map[string]found, len(sessions))
	for id, s := range sessions {
		f := found{base: baseOf(t, s.Base).Of, requests: requestsOf(s.Lines), restsOn: s.RestsOn()}
		if s.Base != nil && f.base != stateAt(id, s.Base.Date) {
			t.Errorf("session %s rests on the state of %q, as of %s; want the state of its own as of that day", id, f.base, s.Base.Date)
		}
		all[id] = f
	}
	return all
}

func isFound(t *testing.T, days int, got, want map[string]found) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("as of %s, the sessions found are\n%+v\nwant\n%+v", dayOf(days), got, want)
	}
}

// one runs on the 2nd, 5th and 6th, two on the 2nd, 3rd and 5th, and three on the 6th. None run on
// the 4th.
func sharedDays(w *lookupWorld) {
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)), askedBy("2", "two", on(-3, 10, 0)))
	w.file(-2, askedBy("3", "two", on(-2, 9, 0)))
	w.file(0, askedBy("4", "one", on(0, 9, 0)), askedBy("5", "two", on(0, 10, 0)))
	w.file(1, askedBy("6", "one", on(1, 9, 0)), askedBy("7", "three", on(1, 10, 0)))
	w.summarise()
}

func TestASessionRestsOnTheNewestStateADayNamingItHolds(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "one", "two")

	got := w.asOf(2, "one", "two", "three", "four")

	isFound(t, 2, got, map[string]found{
		"one":   {base: stateAt("one", dayOf(0)), requests: []string{"6"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(0): 2, dayOf(1): 2}},
		"two":   {base: stateAt("two", dayOf(0)), requests: []string{}, restsOn: map[string]int{dayOf(-3): 2, dayOf(-2): 1, dayOf(0): 2}},
		"three": {requests: []string{"7"}, restsOn: map[string]int{dayOf(1): 2}},
	})
}

func TestASessionRestsOnAnOlderStateWhereTheNewestDoesntStand(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "one", "two")
	w.file(0, askedBy("8", "two", on(0, 11, 0)))
	w.summarise()

	got := w.asOf(2, "one", "two")

	isFound(t, 2, got, map[string]found{
		"one": {base: stateAt("one", dayOf(-3)), requests: []string{"4", "6"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(0): 3, dayOf(1): 2}},
		"two": {base: stateAt("two", dayOf(-2)), requests: []string{"5", "8"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(-2): 1, dayOf(0): 3}},
	})
}

func TestAStateRestingOnADaySummarisedAgainDoesntStand(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "one", "two")
	w.digest(1, "one")
	w.file(-3, askedBy("9", "one", on(-3, 11, 0)))
	w.summarise()

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{
		"one": {requests: []string{"1", "9", "4", "6"}, restsOn: map[string]int{dayOf(-3): 3, dayOf(0): 2, dayOf(1): 2}},
	})
}

func TestAStateRestingOnADayPrunedSinceStandsOnceFoldedAfresh(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "one", "two")
	w.digest(1, "one")
	removeFile(t, w.dir, "requests-"+dayOf(-3)+".jsonl")
	pruned := map[string]int{dayOf(-3): 0, dayOf(0): 2, dayOf(1): 2}

	isFound(t, 2, w.asOf(2, "one"), map[string]found{"one": {requests: []string{"4", "6"}, restsOn: pruned}})

	w.digest(1, "one")

	isFound(t, 2, w.asOf(2, "one"), map[string]found{"one": {base: stateAt("one", dayOf(1)), requests: []string{}, restsOn: pruned}})
}

func TestAStateRestingOnADayThatLostALineDoesntStand(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)), askedBy("2", "one", on(-3, 10, 0)))
	w.file(0, askedBy("3", "one", on(0, 9, 0)))
	w.summarise()
	w.digest(-3, "one")
	w.damage(-3, askedBy("1", "one", on(-3, 9, 0)))

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{"one": {requests: []string{"1", "3"}}})
}

func TestAStateNotRestingOnEachDayNamingItsSessionDoesntStand(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "one", "two")
	w.digest(1, "one")
	w.file(-2, askedBy("9", "one", on(-2, 11, 0)))
	w.summarise()

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{
		"one": {base: stateAt("one", dayOf(-3)), requests: []string{"9", "4", "6"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(-2): 2, dayOf(0): 2, dayOf(1): 2}},
	})
}

func TestALineArrivingBeforeItsDayIsReadWithIt(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(0, askedBy("2", "one", on(0, 9, 0)), askedBy("early", "one", on(-1, 22, 0)))
	w.summarise()
	w.digest(-3, "one")

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{
		"one": {base: stateAt("one", dayOf(-3)), requests: []string{"early", "2"}, restsOn: map[string]int{dayOf(-3): 1, dayOf(0): 2}},
	})
}

func TestALineAfterABaseArrivingBeforeItsDayEndedLeavesItsSessionOnNone(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(-2, askedBy("2", "one", on(-2, 9, 0)))
	w.file(-1, askedBy("3", "one", on(-1, 9, 0)), askedBy("early", "one", on(-2, 22, 0)))
	w.summarise()
	w.digest(-3, "one")
	w.digest(-2, "one")

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{
		"one": {requests: []string{"1", "2", "early", "3"}, restsOn: map[string]int{dayOf(-3): 1, dayOf(-2): 1, dayOf(-1): 2}},
	})
}

func TestASessionADayNamingCantBeToldOfRestsOnNone(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(0, askedBy("2", "one", on(0, 9, 0)))
	w.summarise()
	w.digest(-3, "one")
	w.file(0, askedBy("3", "one", on(0, 10, 0)))

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{"one": {requests: []string{"1", "2", "3"}}})
}

func TestASessionADayAfterItsBaseCantBeReadOfRestsOnNone(t *testing.T) {
	log := logstest.Capture(t)
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(0, askedBy("2", "one", on(0, 9, 0)))
	w.summarise()
	w.digest(-3, "one")
	unopenable(t, w.dir, "requests-"+dayOf(0)+".jsonl")

	got := w.asOf(2, "one")

	isFound(t, 2, got, map[string]found{"one": {requests: []string{"1"}}})
	if want := []string{"level=WARN", `msg="can't read the request ledger"`, "day=" + dayOf(0)}; !log.Has(want...) {
		t.Errorf("log reads\n%s\nwant the day that couldn't be read warned of: a line with %q", log, want)
	}
}

func TestALookupReadsEachDayOnceForEverySessionWantingIt(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)), askedBy("2", "two", on(-3, 10, 0)))
	w.file(-2, askedBy("3", "two", on(-2, 9, 0)), askedBy("4", "three", on(-2, 10, 0)))
	w.file(-1, askedBy("10", "three", on(-2, 22, 0)))
	w.file(0, askedBy("5", "one", on(0, 9, 0)), askedBy("6", "two", on(0, 10, 0)), askedBy("7", "three", on(0, 11, 0)))
	w.file(1, askedBy("8", "one", on(1, 9, 0)), askedBy("9", "three", on(1, 10, 0)))
	w.summarise()
	w.digest(-3, "one", "two")
	w.digest(-2, "two", "three")
	read := make(map[string]map[string]int)
	take := func(date string, l ledger.Line) {
		if read[date] == nil {
			read[date] = make(map[string]int)
		}
		read[date][l.Request]++
	}

	got := foundOf(t, followerOf(w.state, &testClock{at: w.at}, caps).SessionsAsOf([]string{"one", "two", "three"}, dayOf(2), nil, take))

	for date, requests := range read {
		for request, times := range requests {
			if times != 1 {
				t.Errorf("request %s, of %s, was read %d times, want once", request, date, times)
			}
		}
	}
	if dates, want := slices.Sorted(maps.Keys(read)), []string{dayOf(-2), dayOf(-1), dayOf(0), dayOf(1)}; !slices.Equal(dates, want) {
		t.Errorf("the days read are %q, want %q: those after each session's base, and three's before it, its base fallen", dates, want)
	}
	isFound(t, 2, got, map[string]found{
		"one":   {base: stateAt("one", dayOf(-3)), requests: []string{"5", "8"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(0): 3, dayOf(1): 2}},
		"two":   {base: stateAt("two", dayOf(-2)), requests: []string{"6"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(-2): 2, dayOf(0): 3}},
		"three": {requests: []string{"4", "10", "7", "9"}, restsOn: map[string]int{dayOf(-2): 2, dayOf(-1): 1, dayOf(0): 3, dayOf(1): 2}},
	})
}

func TestTheLinesKeptOfADayAreThoseItsFilesHoldAsItsSummaryCountsThem(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-4, askedBy("7", "one", on(-4, 9, 0)), askedBy("8", "one", on(-4, 10, 0)))
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)), askedBy("2", "two", on(-3, 10, 0)))
	w.file(-2, askedBy("3", "one", on(-2, 9, 0)))
	w.file(0, askedBy("4", "one", on(0, 9, 0)))
	w.summarise()
	removeFile(t, w.dir, "requests-"+dayOf(-2)+".jsonl")
	w.damage(-4, askedBy("7", "one", on(-4, 9, 0)))
	w.file(0, askedBy("5", "one", on(0, 10, 0)))
	w.file(1, askedBy("6", "one", on(1, 9, 0)))
	follower := followerOf(w.state, &testClock{at: w.at}, caps)
	tests := []struct {
		name  string
		days  int
		lines int
		known bool
	}{
		{name: "a day whose summary stands", days: -3, lines: 2, known: true},
		{name: "a day whose lines are pruned, its summary standing", days: -2, lines: 0, known: true},
		{name: "a day of no lines and no summary", days: -1, lines: 0, known: true},
		{name: "a day whose summary doesn't stand, its lines filed since", days: 0, lines: 0, known: false},
		{name: "a day that lost a line since its summary, as to damage", days: -4, lines: 0, known: false},
		{name: "a day of lines and no summary", days: 1, lines: 0, known: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			date := dayOf(tt.days)
			if lines, known := follower.Kept(date); lines != tt.lines || known != tt.known {
				t.Errorf("the follower's Kept(%s) = %d, %t; want %d, %t", date, lines, known, tt.lines, tt.known)
			}
			if lines, known := w.writer.Kept(date); lines != tt.lines || known != tt.known {
				t.Errorf("the router's writer's Kept(%s) = %d, %t; want %d, %t", date, lines, known, tt.lines, tt.known)
			}
		})
	}
}

var generatedSessions = []string{"one", "two", "three", "four"}

// filed gives the date of the file holding each request. One in shifts of a session's days has a
// line filed a day off.
type generatedLedger struct {
	w      *lookupWorld
	seed   uint64
	r      *rand.Rand
	days   map[int][]ledger.Line
	filed  map[string]string
	shifts int
}

func newGeneratedLedger(t *testing.T, seed uint64) *generatedLedger {
	t.Helper()
	return &generatedLedger{w: newLookupWorld(t), seed: seed, r: rand.New(rand.NewPCG(seed, seed)), days: make(map[int][]ledger.Line), filed: make(map[string]string),
		shifts: 6}
}

// A line filed a day off arrived just before its file's day began, or just after it ended.
func (g *generatedLedger) generate() {
	for days := -4; days <= 1; days++ {
		for _, id := range generatedSessions {
			if g.r.IntN(2) == 0 {
				continue
			}
			for i := range 1 + g.r.IntN(3) {
				g.add(days, id, on(days, 8+3*i, g.r.IntN(60)))
			}
			switch g.r.IntN(g.shifts) {
			case 0:
				g.add(days, id, on(days-1, 23, g.r.IntN(60)))
			case 1:
				g.add(days, id, on(days+1, 0, g.r.IntN(30)))
			}
		}
		if len(g.days[days]) > 0 {
			g.w.file(days, g.days[days]...)
		}
	}
	g.w.summarise()
}

func (g *generatedLedger) add(days int, id string, at time.Time) ledger.Line {
	line := askedBy(fmt.Sprintf("r%d", len(g.filed)+1), id, at)
	g.days[days] = append(g.days[days], line)
	g.filed[line.Request] = dayOf(days)
	return line
}

// Some are passed over, as a digest missing mid-chain.
func (g *generatedLedger) digestEach() {
	for days := -4; days <= 1; days++ {
		var named []string
		for _, line := range g.days[days] {
			named = append(named, line.Session)
		}
		if named = slices.Compact(slices.Sorted(slices.Values(named))); len(named) > 0 && g.r.IntN(3) > 0 {
			g.w.digest(days, named...)
		}
	}
}

// Any of: a line filed late, of a session that may not have run that day; a day pruned; a day's
// last line lost to damage.
func (g *generatedLedger) upset() {
	if days := -4 + g.r.IntN(4); g.r.IntN(3) > 0 {
		g.w.file(days, g.add(days, generatedSessions[g.r.IntN(len(generatedSessions))], on(days, 21, g.r.IntN(60))))
	}
	if days := -4 + g.r.IntN(6); g.r.IntN(4) == 0 && len(g.days[days]) > 0 {
		removeFile(g.w.t, g.w.dir, "requests-"+dayOf(days)+".jsonl")
		delete(g.days, days)
	}
	g.w.summarise()
	if days := -4 + g.r.IntN(6); g.r.IntN(3) == 0 && len(g.days[days]) > 1 {
		g.days[days] = g.days[days][:len(g.days[days])-1]
		g.w.damage(days, g.days[days]...)
	}
}

func TestALookupGivesWhatARawReadGivesOverAGeneratedLedger(t *testing.T) {
	for seed := range uint64(40) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			g := newGeneratedLedger(t, seed)
			g.generate()
			g.digestEach()
			g.upset()

			sessions := g.w.sessionsAsOf(2, generatedSessions...)

			for _, id := range generatedSessions {
				raw := requestsOf(followerOf(g.w.state, &testClock{at: g.w.at}, caps).SessionsOf(nil, []string{id}, eachWhole, nil)[id].Lines)
				from, base := sessions[id], ""
				if from.Base != nil {
					base = from.Base.Date
				}
				var before, after []string
				for _, request := range raw {
					if g.filed[request] <= base {
						before = append(before, request)
					} else {
						after = append(after, request)
					}
				}
				if folded, lines := baseOf(t, from.Base).Requests, requestsOf(from.Lines); !slices.Equal(folded, before) || !slices.Equal(lines, after) {
					t.Errorf("seed %d: session %s rests on its state as of %q, folded from %q, its lines %q; want it folded from %q, its lines %q, as a raw read of %q has them",
						seed, id, base, folded, lines, before, after, raw)
				}
				if _, ended, _ := dayfile.Day(base); from.Base != nil && slices.ContainsFunc(from.Lines, func(l ledger.Line) bool { return l.At.Before(ended) }) {
					t.Errorf("seed %d: session %s rests on its state as of %s, its lines %q among them one that arrived before that day ended; want none",
						seed, id, base, requestsOf(from.Lines))
				}
			}
		})
	}
}
