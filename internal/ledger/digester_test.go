package ledger_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/logs/logstest"
)

// The tests' Digester. refused is given nothing when it rests on a base; refusedIn, in one pool.
// during, taking and building are hooks, and may be nil.
type folding struct {
	mu        sync.Mutex
	during    func(ctx context.Context, day ledger.DigestDay) error
	taking    func(request string)
	building  func(requests []string) error
	refused   string
	refusedIn refusal
	handed    []handedDay
	built     []builtSide
}

const sideBody = 5

type builtSide struct {
	at       time.Time
	requests []string
}

type testSide struct {
	Requests []string `json:"requests"`
}

func sideOf(t testing.TB, requests ...string) json.RawMessage {
	t.Helper()
	side, err := json.Marshal(testSide{Requests: requests})
	if err != nil {
		t.Fatal(err)
	}
	return side
}

// Small, so a few lines make several chunks.
const rowsAChunk = 2

func chunksOf(requests ...string) []ledger.BuiltChunk {
	var chunks []ledger.BuiltChunk
	for rows := range slices.Chunk(requests, rowsAChunk) {
		chunks = append(chunks, ledger.BuiltChunk{
			Rows:  []byte(strings.Join(rows, "\n") + "\n"),
			Count: len(rows),
			Meta:  json.RawMessage(`{"first":"` + rows[0] + `","last":"` + rows[len(rows)-1] + `"}`),
		})
	}
	return chunks
}

func (f *folding) RowsVersion() int {
	return sideBody
}

func (f *folding) Day() ledger.DayBuilder {
	return &foldingSide{f: f}
}

type foldingSide struct {
	f        *folding
	requests []string
}

func (b *foldingSide) Take(l ledger.Line) {
	b.requests = append(b.requests, l.Request)
	b.f.mu.Lock()
	taking := b.f.taking
	b.f.mu.Unlock()
	if taking != nil {
		taking(l.Request)
	}
}

func (b *foldingSide) Built() (ledger.DayBuilt, error) {
	return b.f.side(b.requests)
}

func (f *folding) side(requests []string) (ledger.DayBuilt, error) {
	f.mu.Lock()
	building := f.building
	f.built = append(f.built, builtSide{at: time.Now(), requests: requests})
	f.mu.Unlock()
	if building != nil {
		if err := building(requests); err != nil {
			return ledger.DayBuilt{}, err
		}
	}
	side, err := json.Marshal(testSide{Requests: requests})
	return ledger.DayBuilt{Side: side, Chunks: chunksOf(requests...)}, err
}

func (f *folding) buildingSides(building func(requests []string) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.building = building
}

func (f *folding) takingSides(taking func(request string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taking = taking
}

func (f *folding) sides() []builtSide {
	f.mu.Lock()
	defer f.mu.Unlock()
	built := f.built
	f.built = nil
	return built
}

func requestsOfSides(built []builtSide) [][]string {
	requests := make([][]string, len(built))
	for i, b := range built {
		requests[i] = b.requests
	}
	return requests
}

// in is nil if its sessions were handed of every pool.
type handedDay struct {
	at       time.Time
	date     string
	sessions map[string]handedSession
	taken    takenDays
	in       ledger.RoutedIn
}

// base is the date of the state it rests on, "" for none.
type handedSession struct {
	base     string
	requests []string
}

var errFolding = errors.New("can't fold the day")

func (f *folding) Version() int {
	return digestBody
}

func (f *folding) Builder() ledger.DigestBuilder {
	return &foldingDay{f: f, taken: takenDays{}}
}

type foldingDay struct {
	f     *folding
	taken takenDays
}

func (b *foldingDay) Take(date string, l ledger.Line) {
	b.taken.take(date, l)
}

func (b *foldingDay) Digest(ctx context.Context, day ledger.DigestDay) (map[string]ledger.Folded, error) {
	return b.f.digest(ctx, day, b.taken)
}

func (f *folding) digest(ctx context.Context, day ledger.DigestDay, taken takenDays) (map[string]ledger.Folded, error) {
	f.mu.Lock()
	during, refused, refusedIn := f.during, f.refused, f.refusedIn
	handed := handedOf(day)
	handed.taken = taken
	f.handed = append(f.handed, handed)
	f.mu.Unlock()
	if during != nil {
		if err := during(ctx, day); err != nil {
			return nil, err
		}
	}
	folded := make(map[string]ledger.Folded, len(day.Sessions))
	for id, s := range day.Sessions {
		if id == refused && s.Base != nil || refusedIn.refuses(id, day) {
			continue
		}
		var base testState
		if s.Base != nil {
			if err := json.Unmarshal(s.Base.State, &base); err != nil {
				return nil, err
			}
		}
		state, err := json.Marshal(testState{Of: stateAt(id, day.Date), Requests: append(base.Requests, requestsOf(s.Lines)...)})
		if err != nil {
			return nil, err
		}
		part, err := json.Marshal(partFrom(id, day.Date, s))
		if err != nil {
			return nil, err
		}
		times, err := json.Marshal(timesFrom(id, day.Date, s))
		if err != nil {
			return nil, err
		}
		folded[id] = ledger.Folded{State: state, Part: part, Times: times}
	}
	return folded, nil
}

func timesFrom(id, date string, from ledger.SessionFrom) testPart {
	times := partFrom(id, date, from)
	times.Of = "times of " + times.Of
	return times
}

// Base is the date of the state it was handed resting on, "" for none.
type testPart struct {
	Of       string   `json:"of"`
	Base     string   `json:"base,omitempty"`
	Requests []string `json:"requests"`
}

func partFrom(id, date string, from ledger.SessionFrom) testPart {
	return testPart{Of: stateAt(id, date), Base: from.BaseDate(), Requests: requestsOf(from.Lines)}
}

func handedOf(day ledger.DigestDay) handedDay {
	handed := handedDay{at: time.Now(), date: day.Date, sessions: make(map[string]handedSession, len(day.Sessions)), in: day.In}
	for id, s := range day.Sessions {
		handed.sessions[id] = handedSession{base: s.BaseDate(), requests: requestsOf(s.Lines)}
	}
	return handed
}

func (f *folding) doing(during func(ctx context.Context, day ledger.DigestDay) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.during = during
}

func (f *folding) days() []handedDay {
	f.mu.Lock()
	defer f.mu.Unlock()
	handed := f.handed
	f.handed = nil
	return handed
}

func datesOf(handed []handedDay) []string {
	dates := make([]string, len(handed))
	for i, h := range handed {
		dates[i] = h.date
	}
	return dates
}

func (f *folding) refuse(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refused = id
}

// An empty id refuses none.
type refusal struct {
	id, pool string
}

func (r refusal) refuses(id string, day ledger.DigestDay) bool {
	return r.id != "" && id == r.id && day.In != nil && day.In(r.pool)
}

func (f *folding) refuseIn(id, pool string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusedIn = refusal{id: id, pool: pool}
}

func failingOn(date string) func(context.Context, ledger.DigestDay) error {
	return func(_ context.Context, day ledger.DigestDay) error {
		if day.Date == date {
			return errFolding
		}
		return nil
	}
}

func (w *lookupWorld) opened(fold ledger.Digester, opts ...ledger.Option) *ledger.Ledger {
	return ledger.Open(w.dir, 400*24*time.Hour, func() time.Time { return w.at }, historyIn(w.history), caps, logs.For("router"), append(opts, ledger.Digesting(fold))...)
}

func (w *lookupWorld) digestEnded() {
	w.writer.DigestEnded(w.t.Context(), w.at)
}

func (w *lookupWorld) digestOf(days int) ledger.Digest {
	w.t.Helper()
	digest, err := ledger.ReadDigest(w.dir, dayOf(days), digestBody)
	if err != nil {
		w.t.Fatalf("the digest of %s: %v", dayOf(days), err)
	}
	return digest
}

func (w *lookupWorld) requestsIn(days int) map[string][]string {
	w.t.Helper()
	requests := make(map[string][]string)
	for id, e := range w.digestOf(days).Sessions {
		var state testState
		if err := json.Unmarshal(e.State, &state); err != nil {
			w.t.Fatal(err)
		}
		requests[id] = state.Requests
	}
	return requests
}

func (w *lookupWorld) digested(days int) bool {
	w.t.Helper()
	_, err := os.Stat(filepath.Join(w.dir, "digest-"+dayOf(days)+".json.gz"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.t.Fatal(err)
	}
	return err == nil
}

// As a request in flight past the hour its day was given.
func (w *lookupWorld) lateLine() {
	w.file(-2, askedBy("late", "two", on(-2, 12, 0)))
	w.summarise()
}

func TestFinishedDaysAreDigestedOldestFirstEachOnTheDayBefore(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)

	w.digestEnded()

	handed := w.fold.days()
	if dates, want := datesOf(handed), []string{dayOf(-3), dayOf(-2), dayOf(0), dayOf(1)}; !slices.Equal(dates, want) {
		t.Fatalf("the days handed are %q, want %q, oldest first, but the day of none", dates, want)
	}
	wantHanded := []map[string]handedSession{
		{"one": {requests: []string{"1"}}, "two": {requests: []string{"2"}}},
		{"two": {base: dayOf(-3), requests: []string{"3"}}},
		{"one": {base: dayOf(-3), requests: []string{"4"}}, "two": {base: dayOf(-2), requests: []string{"5"}}},
		{"one": {base: dayOf(0), requests: []string{"6"}}, "three": {requests: []string{"7"}}},
	}
	for i, want := range wantHanded {
		if !reflect.DeepEqual(handed[i].sessions, want) {
			t.Errorf("%s was handed\n%+v\nwant\n%+v", handed[i].date, handed[i].sessions, want)
		}
	}
	if got, want := w.requestsIn(1), map[string][]string{"one": {"1", "4", "6"}, "three": {"7"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the digest of %s holds %v, want each session's every request up to it", dayOf(1), got)
	}
}

func TestADigestIsWrittenOfTheDayAsItsFilesHoldIt(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(0, askedBy("early", "one", on(-1, 23, 0)), askedBy("2", "one", on(0, 9, 0)), askedBy("late", "two", on(1, 0, 30)))
	w.summarise()

	w.digestEnded()

	start, end, _ := dayfile.Day(dayOf(0))
	want := ledger.Digest{
		Head: ledger.DigestHead{Body: digestBody, Day: dayOf(0), Start: start, End: end, SummaryLines: 3, Lines: 3, Early: 1, Late: 1},
		Sessions: map[string]ledger.DigestEntry{
			"one": {RestsOn: map[string]int{dayOf(-3): 1, dayOf(0): 3}, Pools: []string{""}, State: json.RawMessage(`{"of":"one@` + dayOf(0) + `","requests":["1","early","2"]}`)},
			"two": {RestsOn: map[string]int{dayOf(0): 3}, Pools: []string{""}, State: json.RawMessage(`{"of":"two@` + dayOf(0) + `","requests":["late"]}`)},
		},
	}
	if got := unparted(w.digestOf(0)); !reflect.DeepEqual(got, want) {
		t.Errorf("the digest of %s, its parts aside, is\n%+v\nwant\n%+v", dayOf(0), got, want)
	}
	wantParts := map[string]partIn{
		"one": {on: dayOf(-3), part: testPart{Of: stateAt("one", dayOf(0)), Base: dayOf(-3), Requests: []string{"early", "2"}}},
		"two": {part: testPart{Of: stateAt("two", dayOf(0)), Requests: []string{"late"}}},
	}
	if got := w.partsIn(0); !reflect.DeepEqual(got, wantParts) {
		t.Errorf("the parts of %s are\n%+v\nwant\n%+v", dayOf(0), got, wantParts)
	}
}

func TestADigestsEntryNamesThePoolsOfTheLinesItRestsOn(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, inPool(askedBy("1", "one", on(-3, 9, 0)), acme), inPool(askedBy("2", "two", on(-3, 10, 0)), first))
	w.file(-2, inPool(askedBy("3", "two", on(-2, 9, 0)), acme), askedBy("4", "three", on(-2, 10, 0)))
	w.file(0, inPool(askedBy("5", "one", on(0, 9, 0)), acme), inPool(askedBy("6", "two", on(0, 10, 0)), acme))
	w.summarise()

	w.digestEnded()

	pooled := func(days int) map[string][]string {
		got := make(map[string][]string)
		for id, e := range w.digestOf(days).Sessions {
			got[id] = e.Pools
		}
		return got
	}
	for _, tt := range []struct {
		days int
		want map[string][]string
	}{
		{days: -3, want: map[string][]string{"one": {acme}, "two": {first}}},
		{days: -2, want: map[string][]string{"two": {first, acme}, "three": {""}}},
		{days: 0, want: map[string][]string{"one": {acme}, "two": {first, acme}}},
	} {
		if got := pooled(tt.days); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("the entries of %s name the pools %v, want %v", dayOf(tt.days), got, tt.want)
		}
	}

	w.fold.days()
	w.file(-2, inPool(askedBy("late", "two", on(-2, 12, 0)), acme))
	w.summarise()
	w.digestEnded()
	handed := w.fold.days()
	if i := slices.IndexFunc(handed, func(h handedDay) bool { return h.date == dayOf(0) }); i < 0 || !slices.Equal(slices.Sorted(maps.Keys(handed[i].sessions)), []string{"two"}) {
		t.Errorf("%s was handed %+v, want two's session alone, one's kept", dayOf(0), handed)
	}
	if got, want := pooled(0), map[string][]string{"one": {acme}, "two": {first, acme}}; !reflect.DeepEqual(got, want) {
		t.Errorf("built again, the entries of %s name the pools %v, want %v, the one kept among them", dayOf(0), got, want)
	}
}

func unparted(digest ledger.Digest) ledger.Digest {
	digest.Head.PartsSize = 0
	for id, e := range digest.Sessions {
		e.Part = nil
		digest.Sessions[id] = e
	}
	return digest
}

type partIn struct {
	on   string
	part testPart
}

func (w *lookupWorld) partsIn(days int) map[string]partIn {
	w.t.Helper()
	parts := make(map[string]partIn)
	for id, e := range w.digestOf(days).Sessions {
		if e.Part == nil {
			continue
		}
		data, err := ledger.ReadPart(w.dir, dayOf(days), *e.Part)
		if err != nil {
			w.t.Fatalf("the part of %s of %s: %v", id, dayOf(days), err)
		}
		in := partIn{on: e.Part.On}
		if err := json.Unmarshal(data, &in.part); err != nil {
			w.t.Fatal(err)
		}
		parts[id] = in
	}
	return parts
}

func (w *lookupWorld) timesIn(days int) map[string]testPart {
	w.t.Helper()
	times := make(map[string]testPart)
	for id, e := range w.digestOf(days).Sessions {
		if e.Part == nil {
			continue
		}
		data, err := ledger.ReadTimes(w.dir, dayOf(days), *e.Part)
		if err != nil {
			w.t.Fatalf("the times of the part of %s of %s: %v", id, dayOf(days), err)
		}
		var t testPart
		if err := json.Unmarshal(data, &t); err != nil {
			w.t.Fatal(err)
		}
		times[id] = t
	}
	return times
}

func partsPath(dir string, days int) string {
	return filepath.Join(dir, "parts-"+dayOf(days)+".gz")
}

func TestALateLineHasItsDayAndThoseRestingOnItDigestedAgain(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digestEnded()
	w.fold.days()
	w.lateLine()

	w.digestEnded()

	if dates, want := datesOf(w.fold.days()), []string{dayOf(-2), dayOf(0)}; !slices.Equal(dates, want) {
		t.Errorf("the days digested again are %q, want %q: the day the line was filed under, and the day after it resting on it", dates, want)
	}
	if got, want := w.requestsIn(0)["two"], []string{"2", "3", "late", "5"}; !slices.Equal(got, want) {
		t.Errorf("two's state as of %s holds %q, want %q, the late line among them", dayOf(0), got, want)
	}
}

// Its part is copied byte for byte, by its CRC.
func TestASessionStandingOnItsDaysOwnDigestKeepsItsStateAndPart(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digestEnded()
	w.fold.days()
	was, wasPart, wasTimes := unparted(w.digestOf(0)).Sessions["one"], w.partsIn(0)["one"], w.timesIn(0)["one"]
	wasRef := w.digestOf(0).Sessions["one"].Part
	w.lateLine()

	w.digestEnded()

	handed := w.fold.days()
	if i := slices.IndexFunc(handed, func(h handedDay) bool { return h.date == dayOf(0) }); i < 0 || !slices.Equal(slices.Sorted(maps.Keys(handed[i].sessions)), []string{"two"}) {
		t.Errorf("%s was handed %+v, want two's session alone", dayOf(0), handed)
	}
	if got := unparted(w.digestOf(0)).Sessions["one"]; !reflect.DeepEqual(got, was) {
		t.Errorf("one's entry in the digest of %s is %+v, want it kept as it was, %+v", dayOf(0), got, was)
	}
	if got := w.partsIn(0)["one"]; !reflect.DeepEqual(got, wasPart) {
		t.Errorf("one's part of %s is %+v, want it kept as it was, %+v", dayOf(0), got, wasPart)
	}
	if got := w.timesIn(0)["one"]; !reflect.DeepEqual(got, wasTimes) {
		t.Errorf("the times of one's part of %s are %+v, want them kept as they were, %+v", dayOf(0), got, wasTimes)
	}
	if ref := w.digestOf(0).Sessions["one"].Part; ref.CRC != wasRef.CRC || ref.Times.CRC != wasRef.Times.CRC {
		t.Errorf("one's part of %s is at %+v, its times at %+v; want each of the CRC it was written with, %d and %d", dayOf(0), ref, ref.Times, wasRef.CRC, wasRef.Times.CRC)
	}
}

func TestASessionOnItsDaysOwnDigestWhoseTimesAreDamagedIsFoldedAfresh(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digestEnded()
	w.fold.days()
	times := w.digestOf(0).Sessions["one"].Part.Times
	damageAt(t, partsPath(w.dir, 0), times.Offset+times.Length/2)
	w.lateLine()

	w.digestEnded()

	handed := w.fold.days()
	i := slices.IndexFunc(handed, func(h handedDay) bool { _, one := h.sessions["one"]; return h.date == dayOf(0) && one })
	if i < 0 || handed[i].sessions["one"].base != "" {
		t.Fatalf("%s was handed %+v, want one read whole among it", dayOf(0), handed)
	}
	want := testPart{Of: "times of " + stateAt("one", dayOf(0)), Requests: []string{"1", "4"}}
	if got := w.timesIn(0)["one"]; !reflect.DeepEqual(got, want) {
		t.Errorf("the times of one's part of %s are %+v, want %+v, folded whole", dayOf(0), got, want)
	}
}

func TestADaysBuilderIsHandedItsSessionsChainsWithoutTheirTimes(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	var chains []ledger.SessionPart
	w.fold.doing(func(_ context.Context, day ledger.DigestDay) error {
		for _, s := range day.Sessions {
			chains = append(chains, s.Parts...)
		}
		return nil
	})

	w.digestEnded()

	untimed := !slices.ContainsFunc(chains, func(p ledger.SessionPart) bool { return p.Part == nil || p.Times != nil })
	if len(chains) == 0 || !untimed {
		t.Errorf("the builders were handed the parts %+v; want some, each without its times", chains)
	}
	times := func(id string, days int, base string, requests ...string) testPart {
		return testPart{Of: "times of " + stateAt(id, dayOf(days)), Base: base, Requests: requests}
	}
	want := map[int]map[string]testPart{
		-3: {"one": times("one", -3, "", "1"), "two": times("two", -3, "", "2")},
		-2: {"two": times("two", -2, dayOf(-3), "3")},
		0:  {"one": times("one", 0, dayOf(-3), "4"), "two": times("two", 0, dayOf(-2), "5")},
		1:  {"one": times("one", 1, dayOf(0), "6"), "three": times("three", 1, "", "7")},
	}
	for days, times := range want {
		if got := w.timesIn(days); !reflect.DeepEqual(got, times) {
			t.Errorf("the times of the parts of %s are\n%+v\nwant\n%+v", dayOf(days), got, times)
		}
	}
}

func TestADaysBuilderIsHandedEveryLineItsReadReads(t *testing.T) {
	w := newLookupWorld(t)
	w.file(0, askedBy("probe", "", on(0, 8, 0)))
	sharedDays(w)

	w.digestEnded()

	day0 := takenDays{dayOf(0): {"probe": 1, "4": 1, "5": 1}}
	want := []takenDays{{dayOf(-3): {"1": 1, "2": 1}}, {dayOf(-2): {"3": 1}}, day0, {dayOf(1): {"6": 1, "7": 1}}}
	if got := takenOf(w.fold.days()); !reflect.DeepEqual(got, want) {
		t.Errorf("each day's builder, oldest first, was handed\n%v\nwant\n%v", got, want)
	}
	w.fold.refuse("two")
	w.lateLine()

	w.digestEnded()

	handed := w.fold.days()
	if dates, want := datesOf(handed), []string{dayOf(-2), dayOf(-2), dayOf(0), dayOf(0)}; !slices.Equal(dates, want) {
		t.Fatalf("the days handed are %q, want %q: the late line's, then the day after it, each of two, and each again, of two read whole", dates, want)
	}
	through2 := takenDays{dayOf(-3): {"1": 1, "2": 1}, dayOf(-2): {"3": 1, "late": 1}}
	through0 := maps.Clone(through2)
	maps.Copy(through0, day0)
	want = []takenDays{{dayOf(-2): {"3": 1, "late": 1}}, through2, day0, through0}
	if got := takenOf(handed); !reflect.DeepEqual(got, want) {
		t.Errorf("the builders were handed\n%v\nwant\n%v: each day's own lines, then, afresh, every line of two's days through it", got, want)
	}
	if got, want := handed[3].sessions, map[string]handedSession{"two": {requests: []string{"2", "3", "late", "5"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%s was handed again %+v, want %+v, two read whole", dayOf(0), got, want)
	}
}

func takenOf(handed []handedDay) []takenDays {
	taken := make([]takenDays, len(handed))
	for i, h := range handed {
		taken[i] = h.taken
	}
	return taken
}

func TestADayThatNeverStandsIsDigestedOnce(t *testing.T) {
	w := newLookupWorld(t)
	w.file(0, askedBy("early", "one", on(-1, 23, 0)), askedBy("1", "one", on(0, 9, 0)))
	w.summarise()

	for range 3 {
		w.digestEnded()
	}
	fresh := &folding{}
	w.opened(fresh).DigestEnded(t.Context(), w.at)

	if dates, want := datesOf(w.fold.days()), []string{dayOf(0)}; !slices.Equal(dates, want) {
		t.Errorf("the days digested over three passes are %q, want %q, once", dates, want)
	}
	if handed := fresh.days(); len(handed) > 0 {
		t.Errorf("a ledger opened afresh digested %q again, want none", datesOf(handed))
	}
	if early := w.digestOf(0).Head.Early; early != 1 {
		t.Errorf("the digest of %s holds %d lines that arrived before it began, want 1", dayOf(0), early)
	}
}

func TestAPassFindingNothingChangedReadsNoDigest(t *testing.T) {
	log := logstest.Capture(t)
	w := newLookupWorld(t)
	sharedDays(w)
	w.digestEnded()
	w.fold.days()
	unopenable(t, w.dir, "digest-*")

	w.digestEnded()

	if handed := w.fold.days(); len(handed) > 0 {
		t.Errorf("a pass finding nothing changed digested %q again, want none", datesOf(handed))
	}
	if log.Has("level=WARN") {
		t.Errorf("log reads\n%s\nwant nothing warned of", log)
	}
	fresh := &folding{}
	w.opened(fresh).DigestEnded(t.Context(), w.at)
	if dates, want := datesOf(fresh.days()), []string{dayOf(-3), dayOf(-2), dayOf(0), dayOf(1)}; !slices.Equal(dates, want) {
		t.Errorf("a ledger opened afresh digested %q, want %q, every digest unreadable", dates, want)
	}
}

const (
	cantDigest = "can't digest a day of the request ledger"
	cantTell   = "can't digest the request ledger's days after one whose lines can't be told against its summary"
)

func warnedOf(log *logstest.Log, msg, date string) int {
	return len(slices.DeleteFunc(log.Lines(), func(line string) bool {
		return !strings.Contains(line, "level=WARN") || !strings.Contains(line, `msg="`+msg+`"`) || !strings.Contains(line, "day="+date)
	}))
}

func TestADayThatCantBeDigestedIsWarnedOfOnceUntilItChanges(t *testing.T) {
	log := logstest.Capture(t)
	w := newLookupWorld(t)
	sharedDays(w)
	w.fold.doing(failingOn(dayOf(0)))

	for range 3 {
		w.digestEnded()
	}

	tried := slices.DeleteFunc(datesOf(w.fold.days()), func(date string) bool { return date != dayOf(0) })
	if len(tried) != 3 || w.digested(0) {
		t.Errorf("over three passes %s was tried %d times, digested %t; want three times, none written", dayOf(0), len(tried), w.digested(0))
	}
	if warned := warnedOf(log, cantDigest, dayOf(0)); warned != 1 {
		t.Errorf("log reads\n%s\nwant %s warned of once, not %d times", log, dayOf(0), warned)
	}
	w.file(0, askedBy("8", "one", on(0, 12, 0)))
	w.summarise()
	w.digestEnded()
	if warned := warnedOf(log, cantDigest, dayOf(0)); warned != 2 {
		t.Errorf("log reads\n%s\nwant %s warned of again once it changed, twice in all, not %d times", log, dayOf(0), warned)
	}
	w.fold.doing(nil)
	w.digestEnded()
	if !w.digested(0) || warnedOf(log, cantDigest, dayOf(0)) != 2 {
		t.Errorf("once it can be, %s is digested %t, warned of %d times; want it digested, warned of no more", dayOf(0), w.digested(0), warnedOf(log, cantDigest, dayOf(0)))
	}
}

func TestADigestThatCantBeWrittenIsWrittenOnceItCanBe(t *testing.T) {
	log := logstest.Capture(t)
	w := newLookupWorld(t)
	sharedDays(w)
	// A digest can't be written over a directory at its path.
	blocked := filepath.Join(w.dir, "digest-"+dayOf(0)+".json.gz")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}

	w.digestEnded()
	w.digestEnded()

	if warned := warnedOf(log, cantDigest, dayOf(0)); warned != 1 {
		t.Errorf("log reads\n%s\nwant %s warned of once over two passes, not %d times", log, dayOf(0), warned)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	w.digestEnded()
	if got, want := w.requestsIn(0), map[string][]string{"one": {"1", "4"}, "two": {"2", "3", "5"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("once it can be written, the digest of %s holds %v, want %v", dayOf(0), got, want)
	}
}

func TestADayGainingALineAsItsDigestedHasNoneWritten(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	added := false
	w.fold.doing(func(_ context.Context, day ledger.DigestDay) error {
		if day.Date == dayOf(0) && !added {
			added = true
			w.file(0, askedBy("added", "two", on(0, 11, 0)))
		}
		return nil
	})

	w.digestEnded()

	if w.digested(0) {
		t.Errorf("a digest of %s was written, as a line was filed under it while it was digested; want none", dayOf(0))
	}
	w.summarise()
	w.digestEnded()
	if got, want := w.requestsIn(0)["two"], []string{"2", "3", "5", "added"}; !slices.Equal(got, want) {
		t.Errorf("two's state as of %s holds %q, want %q, the line added among them", dayOf(0), got, want)
	}
}

func TestADayLosingItsLinesAsItsDigestedHasNoneWritten(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.fold.doing(func(_ context.Context, day ledger.DigestDay) error {
		if day.Date == dayOf(0) {
			removeFile(t, w.dir, "requests-"+dayOf(0)+".jsonl")
		}
		return nil
	})

	w.digestEnded()
	w.digestEnded()

	if w.digested(0) {
		t.Errorf("a digest of %s was written, as its lines went while it was digested; want none", dayOf(0))
	}
	if tried := slices.DeleteFunc(datesOf(w.fold.days()), func(date string) bool { return date != dayOf(0) }); len(tried) != 1 {
		t.Errorf("%s was digested %d times over two passes, want once, its lines gone after", dayOf(0), len(tried))
	}
}

func TestTheDigestOfADayWithoutLinesIsDeleted(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(-2, askedBy("2", "two", on(-2, 9, 0)))
	w.file(0, askedBy("3", "one", on(0, 9, 0)))
	w.summarise()
	w.digestEnded()
	stray, _, _ := dayfile.Day(dayOf(-1))
	if err := ledger.WriteDigest(w.dir, ledger.Digest{Head: ledger.DigestHead{Body: digestBody, Day: dayOf(-1), Start: stray, End: stray.AddDate(0, 0, 1)}}); err != nil {
		t.Fatal(err)
	}
	for _, days := range []int{-1, 2} {
		if err := ledger.WriteParts(w.dir, dayOf(days), map[string]json.RawMessage{"one": json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	kept := map[string]os.FileInfo{}
	for _, days := range []int{-3, 0} {
		kept[digestPath(w.dir, days)], kept[partsPath(w.dir, days)] = fileInfo(t, digestPath(w.dir, days)), fileInfo(t, partsPath(w.dir, days))
	}
	removeFile(t, w.dir, "requests-"+dayOf(-2)+".jsonl")

	w.digestEnded()

	for _, days := range []int{-2, -1, 2} {
		for _, path := range []string{digestPath(w.dir, days), partsPath(w.dir, days)} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s, of a day without lines, is kept, looked at: %v; want it deleted", filepath.Base(path), err)
			}
		}
	}
	for path, was := range kept {
		if !dayfile.SameAs(was, fileInfo(t, path)) {
			t.Errorf("%s changed; want it kept as it was", filepath.Base(path))
		}
	}
}

func digestPath(dir string, days int) string {
	return filepath.Join(dir, "digest-"+dayOf(days)+".json.gz")
}

func fileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestALedgerWithoutADigesterWritesNoDigest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := runWorld(t)
		l := ledger.Open(w.dir, 400*24*time.Hour, func() time.Time { return w.at }, historyIn(w.history), caps, logs.For("router"))

		without := digestingWhileRunning(t, l)
		l.DigestEnded(t.Context(), w.at)

		if without != 0 {
			t.Errorf("the ledger ran %d goroutines digesting its days, want none", without)
		}
		if digests, err := filepath.Glob(filepath.Join(w.dir, "digest-*")); err != nil || len(digests) > 0 {
			t.Errorf("the ledger holds digests %q, %v; want none", digests, err)
		}
		if with := digestingWhileRunning(t, w.writer); with != 1 {
			t.Errorf("a ledger opened with a Digester ran %d goroutines digesting its days, want one", with)
		}
	})
}

func digestingWhileRunning(t *testing.T, l *ledger.Ledger) int {
	t.Helper()
	stop := running(t, l)
	defer stop()
	synctest.Wait()
	stacks := make([]byte, 1<<16)
	for {
		n := runtime.Stack(stacks, true)
		if n < len(stacks) {
			return strings.Count(string(stacks[:n]), "ledger.(*digesting).run(")
		}
		stacks = make([]byte, 2*len(stacks))
	}
}

func TestADayThatCantBeToldStopsDigestingAfterIt(t *testing.T) {
	log := logstest.Capture(t)
	w := newLookupWorld(t)
	sharedDays(w)
	w.digestEnded()
	w.fold.days()
	w.file(-2, askedBy("late", "two", on(-2, 12, 0)))
	for _, days := range []int{-3, 1} {
		removeFile(t, w.dir, "digest-"+dayOf(days)+".json.gz")
	}

	w.digestEnded()
	w.digestEnded()

	if dates, want := datesOf(w.fold.days()), []string{dayOf(-3)}; !slices.Equal(dates, want) || w.digested(1) {
		t.Errorf("with %s untold, %q were digested, %s's digest written %t; want %q alone, the day before it", dayOf(-2), dates, dayOf(1), w.digested(1), want)
	}
	if warned := warnedOf(log, cantTell, dayOf(-2)); warned != 1 {
		t.Errorf("log reads\n%s\nwant %s warned of once over two passes, not %d times", log, dayOf(-2), warned)
	}
	w.file(-2, askedBy("later", "two", on(-2, 13, 0)))
	w.digestEnded()
	if warned := warnedOf(log, cantTell, dayOf(-2)); warned != 2 {
		t.Errorf("log reads\n%s\nwant %s warned of again once it changed, twice in all, not %d times", log, dayOf(-2), warned)
	}
	w.summarise()
	w.digestEnded()
	if dates, want := datesOf(w.fold.days()), []string{dayOf(-2), dayOf(0), dayOf(1)}; !slices.Equal(dates, want) {
		t.Errorf("once %s is summarised again, %q were digested, want %q: it, the day resting on it, and the day whose digest is gone", dayOf(-2), dates, want)
	}
}

func TestTheDigestsOfALedgerHoldingNoDayAreDeleted(t *testing.T) {
	w := newLookupWorld(t)
	stray, _, _ := dayfile.Day(dayOf(-1))
	if err := ledger.WriteDigest(w.dir, ledger.Digest{Head: ledger.DigestHead{Body: digestBody, Day: dayOf(-1), Start: stray, End: stray.AddDate(0, 0, 1)}}); err != nil {
		t.Fatal(err)
	}

	w.digestEnded()

	if w.digested(-1) {
		t.Errorf("the digest of %s is kept, the ledger holding no day; want it deleted", dayOf(-1))
	}
}

func TestDigestingAsDaysChangeWritesWhatALedgerAfreshDoes(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, w *lookupWorld)
	}{
		{name: "a late line of a session under a day it never ran on", change: func(t *testing.T, w *lookupWorld) {
			w.file(-2, askedBy("late", "one", on(-2, 12, 0)))
			w.summarise()
		}},
		{name: "a late line under a day of none", change: func(t *testing.T, w *lookupWorld) {
			w.file(-1, askedBy("late", "two", on(-1, 12, 0)))
			w.summarise()
		}},
		{name: "a new session under an old day", change: func(t *testing.T, w *lookupWorld) {
			w.file(-3, askedBy("late", "four", on(-3, 12, 0)))
			w.summarise()
		}},
		{name: "the first day pruned", change: func(t *testing.T, w *lookupWorld) {
			removeFile(t, w.dir, "requests-"+dayOf(-3)+".jsonl")
			removeFile(t, w.dir, filepath.Base(summaryFile(w.dir, dayOf(-3))))
		}},
		{name: "a digest deleted by hand", change: func(t *testing.T, w *lookupWorld) {
			removeFile(t, w.dir, "digest-"+dayOf(0)+".json.gz")
		}},
		{name: "every day compressed and summarised again", change: func(t *testing.T, w *lookupWorld) {
			compressAll(t, w.dir)
			w.summarise()
		}},
		{name: "a day naming a session its digest holds no entry of", change: func(t *testing.T, w *lookupWorld) {
			digest := w.digestOf(0)
			delete(digest.Sessions, "one")
			if err := ledger.WriteDigest(w.dir, digest); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a parts file deleted by hand", change: func(t *testing.T, w *lookupWorld) {
			removeFile(t, w.dir, filepath.Base(partsPath(w.dir, 0)))
		}},
		{name: "a parts file written again by a build that stopped before its digest", change: func(t *testing.T, w *lookupWorld) {
			if err := ledger.WriteParts(w.dir, dayOf(0), map[string]json.RawMessage{"two": json.RawMessage(`{"requests":["5","late"]}`)}); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newLookupWorld(t)
			sharedDays(w)
			w.digestEnded()
			tt.change(t, w)

			w.digestEnded()
			w.digestEnded()

			digested, parts := digestsRead(t, w.dir), partsFilesIn(t, w.dir)
			removeDigests(t, w.dir)
			w.opened(&folding{}).DigestEnded(t.Context(), w.at)
			if afresh := digestsRead(t, w.dir); !reflect.DeepEqual(digested, afresh) {
				t.Errorf("digested pass by pass, the digests are\n%+v\nwant\n%+v\nas a ledger opened afresh writes them", digested, afresh)
			}
			if afresh := partsFilesIn(t, w.dir); !reflect.DeepEqual(parts, afresh) {
				t.Errorf("digested pass by pass, the parts files are\n%q\nwant\n%q\nas a ledger opened afresh writes them", parts, afresh)
			}
		})
	}
}

func digestsRead(t *testing.T, dir string) map[string]ledger.Digest {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "digest-*.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	digests := make(map[string]ledger.Digest, len(paths))
	for _, path := range paths {
		date := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "digest-"), ".json.gz")
		if digests[date], err = ledger.ReadDigest(dir, date, digestBody); err != nil {
			t.Fatalf("the digest of %s: %v", date, err)
		}
	}
	return digests
}

func partsFilesIn(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	return filesMatching(t, dir, "parts-*.gz")
}

func filesMatching(t *testing.T, dir, pattern string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][]byte, len(paths))
	for _, path := range paths {
		if files[filepath.Base(path)], err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func removeDigests(tb testing.TB, dir string) {
	tb.Helper()
	for _, pattern := range []string{"digest-*", "parts-*"} {
		held, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			tb.Fatal(err)
		}
		for _, path := range held {
			if err := os.Remove(path); err != nil {
				tb.Fatal(err)
			}
		}
	}
}

// As a prune does, so Run finds none to compress.
func compressAll(t *testing.T, dir string) {
	t.Helper()
	plain, err := filepath.Glob(filepath.Join(dir, "requests-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range plain {
		compressFile(t, dir, filepath.Base(path))
	}
}

func runWorld(t *testing.T) *lookupWorld {
	t.Helper()
	w := newLookupWorld(t)
	sharedDays(w)
	compressAll(t, w.dir)
	w.summarise()
	return w
}

// The build takes as long as the pause, so the next begins twice that after the last began.
func TestRunPausesAfterEachBuildAsLongAsItTook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const took = time.Minute
		w := runWorld(t)
		w.fold.doing(func(context.Context, ledger.DigestDay) error {
			time.Sleep(took)
			return nil
		})

		stop := running(t, w.writer)
		synctest.Sleep(time.Hour / 2)
		stop()

		handed := w.fold.days()
		if dates, want := datesOf(handed), []string{dayOf(-3), dayOf(-2), dayOf(0), dayOf(1)}; !slices.Equal(dates, want) {
			t.Fatalf("Run digested %q, want %q", dates, want)
		}
		for i := 1; i < len(handed); i++ {
			if gap := handed[i].at.Sub(handed[i-1].at); gap != 2*took {
				t.Errorf("%s was begun %v after %s, want %v: its build, and as long again", handed[i].date, gap, handed[i-1].date, 2*took)
			}
		}
	})
}

func TestRunStopsABuildAsItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := runWorld(t)
		w.fold.doing(func(ctx context.Context, _ ledger.DigestDay) error {
			<-ctx.Done()
			return ctx.Err()
		})
		began := time.Now()
		stop := running(t, w.writer)
		synctest.Sleep(time.Minute)

		stop()

		if ran := time.Since(began); ran != time.Minute || w.digested(-3) {
			t.Errorf("Run returned after %v, digesting %s %t; want it returned as its context ended, at a minute, none written", ran, dayOf(-3), w.digested(-3))
		}
	})
}

func TestRunWaitsForABuildAsItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := runWorld(t)
		w.fold.doing(func(context.Context, ledger.DigestDay) error {
			time.Sleep(time.Hour / 4)
			return nil
		})
		began := time.Now()
		stop := running(t, w.writer)
		synctest.Sleep(time.Minute)

		stop()

		if ran := time.Since(began); ran != time.Hour/4 || w.digested(-3) {
			t.Errorf("Run returned after %v, digesting %s %t; want it to wait for the build, %v, none written", ran, dayOf(-3), w.digested(-3), time.Hour/4)
		}
	})
}

// The day fails at each pass, so it's tried twice: at the first pass, and at the one all the kicks
// come to.
func TestKicksDuringAPassComeToOnePassAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := runWorld(t)
		release := make(chan struct{})
		fail := failingOn(dayOf(0))
		w.fold.doing(func(ctx context.Context, day ledger.DigestDay) error {
			if day.Date == dayOf(-3) {
				<-release
			}
			return fail(ctx, day)
		})
		stop := running(t, w.writer)
		defer stop()
		synctest.Wait()

		for range 3 {
			w.writer.SummariseEnded(w.at)
		}
		close(release)
		synctest.Wait()

		if tried := slices.DeleteFunc(datesOf(w.fold.days()), func(date string) bool { return date != dayOf(0) }); len(tried) != 2 {
			t.Errorf("%s, failing at each pass, was tried %d times, want twice: as Run started, and once for every kick after", dayOf(0), len(tried))
		}
	})
}
