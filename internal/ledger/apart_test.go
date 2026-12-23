package ledger_test

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
)

// one runs in Acme's alone; two in the first pool, then Acme's, then both, then back; three names
// none, as before pools, then the first pool, then Acme's.
func apartDays(t *testing.T) *lookupWorld {
	t.Helper()
	w := newLookupWorld(t)
	w.writer = w.opened(w.fold, ledger.FirstPool(func() string { return first }))
	w.file(-3, inPool(askedBy("1", "one", on(-3, 9, 0)), acme), inPool(askedBy("2", "two", on(-3, 10, 0)), first), askedBy("3", "three", on(-3, 11, 0)))
	w.file(-2, inPool(askedBy("4", "two", on(-2, 9, 0)), acme), inPool(askedBy("5", "three", on(-2, 10, 0)), first))
	w.file(0, inPool(askedBy("6", "one", on(0, 9, 0)), acme), inPool(askedBy("7", "two", on(0, 10, 0)), first),
		inPool(askedBy("8", "two", on(0, 11, 0)), acme), inPool(askedBy("9", "three", on(0, 12, 0)), acme))
	w.summarise()
	w.digestEnded()
	return w
}

// The date its part was folded on, "" for none, and the requests of the lines it was folded of.
type apartState struct {
	pools, requests []string
	on              string
	part            []string
}

func (w *lookupWorld) apartIn(days int) map[string][]apartState {
	w.t.Helper()
	apart := make(map[string][]apartState)
	for id, e := range w.digestOf(days).Sessions {
		for _, s := range e.Apart {
			var state testState
			var part testPart
			if err := json.Unmarshal(s.State, &state); err != nil {
				w.t.Fatal(err)
			}
			if s.Part == nil {
				w.t.Fatalf("the state of %s apart in %v of %s points at no part", id, s.Pools, dayOf(days))
			}
			data, err := ledger.ReadPart(w.dir, dayOf(days), *s.Part)
			if err == nil {
				err = json.Unmarshal(data, &part)
			}
			if err != nil {
				w.t.Fatalf("the part of %s apart in %v of %s: %v", id, s.Pools, dayOf(days), err)
			}
			apart[id] = append(apart[id], apartState{pools: s.Pools, requests: state.Requests, on: s.Part.On, part: part.Requests})
		}
	}
	return apart
}

func TestADigestsEntryOfASessionSplitBetweenPoolsHoldsItsStateInEach(t *testing.T) {
	w := apartDays(t)

	want := map[int]map[string][]apartState{
		-3: {},
		-2: {"two": {
			{pools: []string{first}, requests: []string{"2"}, on: dayOf(-3), part: []string{}},
			{pools: []string{acme}, requests: []string{"4"}, part: []string{"4"}},
		}},
		0: {
			"two": {
				{pools: []string{first}, requests: []string{"2", "7"}, on: dayOf(-2), part: []string{"7"}},
				{pools: []string{acme}, requests: []string{"4", "8"}, on: dayOf(-2), part: []string{"8"}},
			},
			"three": {
				{pools: []string{"", first}, requests: []string{"3", "5"}, on: dayOf(-2), part: []string{}},
				{pools: []string{acme}, requests: []string{"9"}, part: []string{"9"}},
			},
		},
	}
	for days, apart := range want {
		if got := w.apartIn(days); !reflect.DeepEqual(got, apart) {
			t.Errorf("the entries of %s hold the states apart\n%+v\nwant\n%+v", dayOf(days), got, apart)
		}
	}
	if got, want := w.requestsIn(0), map[string][]string{"one": {"1", "6"}, "two": {"2", "4", "7", "8"}, "three": {"3", "5", "9"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the entries of %s hold their own states of the requests %v, want every request of each, %v", dayOf(0), got, want)
	}
	inPools := make(map[string][]string)
	for _, h := range w.fold.days() {
		if h.in != nil && h.date == dayOf(0) {
			pool := first
			if h.in(acme) {
				pool = acme
			}
			inPools[pool] = slices.Sorted(maps.Keys(h.sessions))
		}
	}
	if want := map[string][]string{first: {"three", "two"}, acme: {"three", "two"}}; !reflect.DeepEqual(inPools, want) {
		t.Errorf("the builder was handed the sessions of %s in each pool as %v, want two and three in each, once", dayOf(0), inPools)
	}

	w.file(-2, inPool(askedBy("late", "two", on(-2, 12, 0)), acme))
	w.summarise()
	w.digestEnded()

	again := w.apartIn(0)["two"]
	if want := []apartState{
		{pools: []string{first}, requests: []string{"2", "7"}, on: dayOf(-2), part: []string{"7"}},
		{pools: []string{acme}, requests: []string{"4", "late", "8"}, on: dayOf(-2), part: []string{"8"}},
	}; !reflect.DeepEqual(again, want) {
		t.Errorf("built again of a late line in Acme's, two's entry of %s holds the states apart\n%+v\nwant\n%+v", dayOf(0), again, want)
	}
}

func inPoolOf(pool, first string) ledger.RoutedIn {
	return func(recorded string) bool { return ledger.RecordedIn(recorded, pool, first) }
}

// base is the date of the state it rests on, "" for none.
type restedIn struct {
	base         string
	pools        []string
	state        []string
	chain        []string
	parts, lines [][]string
}

func restedOf(t *testing.T, sessions map[string]ledger.SessionFrom) map[string]restedIn {
	t.Helper()
	rested := make(map[string]restedIn, len(sessions))
	for id, s := range sessions {
		r := restedIn{base: s.BaseDate(), lines: [][]string{requestsOf(s.Lines)}}
		if s.Base != nil {
			var state testState
			if err := json.Unmarshal(s.Base.State, &state); err != nil {
				t.Fatal(err)
			}
			r.pools, r.state = s.Base.Pools, state.Requests
		}
		for _, p := range s.Parts {
			var part testPart
			if err := json.Unmarshal(p.Part, &part); err != nil {
				t.Fatal(err)
			}
			r.chain, r.parts = append(r.chain, p.Date), append(r.parts, part.Requests)
		}
		rested[id] = r
	}
	return rested
}

func TestAReaderInAPoolRestsEachSessionOnItsStateThere(t *testing.T) {
	w := apartDays(t)
	at := func(days int) string { return dayOf(days) }
	tests := []struct {
		name string
		in   ledger.RoutedIn
		want map[string]restedIn
	}{
		{name: "Acme's", in: inPoolOf(acme, first), want: map[string]restedIn{
			"one":   {base: at(0), pools: []string{acme}, state: []string{"1", "6"}, chain: []string{at(-3), at(0)}, parts: [][]string{{"1"}, {"6"}}, lines: [][]string{{}}},
			"two":   {base: at(0), pools: []string{acme}, state: []string{"4", "8"}, chain: []string{at(-2), at(0)}, parts: [][]string{{"4"}, {"8"}}, lines: [][]string{{}}},
			"three": {base: at(0), pools: []string{acme}, state: []string{"9"}, chain: []string{at(0)}, parts: [][]string{{"9"}}, lines: [][]string{{}}},
		}},
		{name: "Default's", in: inPoolOf(first, first), want: map[string]restedIn{
			"two":   {base: at(0), pools: []string{first}, state: []string{"2", "7"}, chain: []string{at(-3), at(-2), at(0)}, parts: [][]string{{"2"}, {}, {"7"}}, lines: [][]string{{}}},
			"three": {base: at(0), pools: []string{"", first}, state: []string{"3", "5"}, chain: []string{at(-3), at(-2), at(0)}, parts: [][]string{{"3"}, {"5"}, {}}, lines: [][]string{{}}},
		}},
		{name: "none's, before the first pool is known", in: inPoolOf("", ""), want: map[string]restedIn{
			"three": {base: at(-3), pools: []string{""}, state: []string{"3"}, chain: []string{at(-3)}, parts: [][]string{{"3"}}, lines: [][]string{{"5", "9"}}},
		}},
		{name: "every pool's", want: map[string]restedIn{
			"one":   {base: at(0), pools: []string{acme}, state: []string{"1", "6"}, chain: []string{at(-3), at(0)}, parts: [][]string{{"1"}, {"6"}}, lines: [][]string{{}}},
			"two":   {base: at(0), pools: []string{first, acme}, state: []string{"2", "4", "7", "8"}, chain: []string{at(-3), at(-2), at(0)}, parts: [][]string{{"2"}, {"4"}, {"7", "8"}}, lines: [][]string{{}}},
			"three": {base: at(0), pools: []string{"", first, acme}, state: []string{"3", "5", "9"}, chain: []string{at(-3), at(-2), at(0)}, parts: [][]string{{"3"}, {"5"}, {"9"}}, lines: [][]string{{}}},
		}},
	}
	onPage := func(string) ledger.Rest { return ledger.RestOnPage }
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := restedOf(t, w.follower().SessionsOf(tt.in, []string{"one", "two", "three"}, onPage, nil))

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("the sessions read in the pool rest as\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

// pool is "" if it was handed of every pool's. base is the date of the state it rested on, "" for
// none.
type handedIn struct {
	pool, base string
	requests   []string
}

func sessionHanded(handed []handedDay, id string, days int) []handedIn {
	var of []handedIn
	for _, h := range handed {
		if s, ok := h.sessions[id]; ok && h.date == dayOf(days) {
			of = append(of, handedIn{pool: poolHanded(h.in), base: s.base, requests: s.requests})
		}
	}
	return of
}

func poolHanded(in ledger.RoutedIn) string {
	switch {
	case in == nil:
		return ""
	case in(acme):
		return acme
	default:
		return first
	}
}

// Its state in the other pool can be rested on, and its own is folded, so only the failure in one
// pool sends it back.
func TestASplitSessionWhoseStateInThePoolSortingFirstCantBeRestedOnIsReadWhole(t *testing.T) {
	w := apartDays(t)
	w.rewritten(-2, func(d *ledger.Digest, _ map[string]string) {
		two := d.Sessions["two"]
		two.Apart = nil
		d.Sessions["two"] = two
	})
	removeFile(t, w.dir, filepath.Base(digestPath(w.dir, 0)))
	w.fold.days()

	w.digestEnded()

	if got, want := sessionHanded(w.fold.days(), "two", 0), []handedIn{
		{base: dayOf(-2), requests: []string{"7", "8"}},
		{requests: []string{"2", "4", "7", "8"}},
		{pool: first, requests: []string{"2", "7"}},
		{pool: acme, requests: []string{"4", "8"}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("two was handed of %s as\n%+v\nwant\n%+v: on its own state, then read whole, then in each pool on none", dayOf(0), got, want)
	}
	if got, want := w.apartIn(0)["two"], []apartState{
		{pools: []string{first}, requests: []string{"2", "7"}, part: []string{"2", "7"}},
		{pools: []string{acme}, requests: []string{"4", "8"}, part: []string{"4", "8"}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("two's entry of %s holds the states apart\n%+v\nwant\n%+v", dayOf(0), got, want)
	}
}

// four's state holds the first pool's lines apart from those naming none, so has no state of the
// two together. three's lines are all the first pool's now, so its own state will do.
func TestASplitSessionOnceTheFirstPoolIsKnownIsFoldedApartAsItTellsItsLines(t *testing.T) {
	w := newLookupWorld(t)
	var noted string
	w.writer = w.opened(w.fold, ledger.FirstPool(func() string { return noted }))
	w.file(-3, askedBy("1", "three", on(-3, 9, 0)), askedBy("2", "four", on(-3, 10, 0)))
	w.file(-2, inPool(askedBy("3", "three", on(-2, 9, 0)), first), inPool(askedBy("4", "four", on(-2, 10, 0)), first), inPool(askedBy("5", "four", on(-2, 11, 0)), acme))
	w.summarise()
	w.digestEnded()
	if got, want := w.apartIn(-2)["four"], []apartState{
		{pools: []string{""}, requests: []string{"2"}, on: dayOf(-3), part: []string{}},
		{pools: []string{first}, requests: []string{"4"}, part: []string{"4"}},
		{pools: []string{acme}, requests: []string{"5"}, part: []string{"5"}},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("while no first pool is known, four's entry of %s holds the states apart\n%+v\nwant\n%+v", dayOf(-2), got, want)
	}
	noted = first
	w.file(0, inPool(askedBy("6", "three", on(0, 9, 0)), acme), inPool(askedBy("7", "four", on(0, 10, 0)), first))
	w.summarise()
	w.fold.days()

	w.digestEnded()

	handed := w.fold.days()
	if got, want := sessionHanded(handed, "four", 0), []handedIn{
		{base: dayOf(-2), requests: []string{"7"}},
		{requests: []string{"2", "4", "5", "7"}},
		{pool: first, requests: []string{"2", "4", "7"}},
		{pool: acme, requests: []string{"5"}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("four was handed of %s as\n%+v\nwant\n%+v: on its own state, then read whole, then in each pool on none", dayOf(0), got, want)
	}
	if got, want := sessionHanded(handed, "three", 0), []handedIn{
		{base: dayOf(-2), requests: []string{"6"}},
		{pool: first, base: dayOf(-2), requests: []string{}},
		{pool: acme, requests: []string{"6"}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("three was handed of %s as\n%+v\nwant\n%+v: on its own state, in the first pool on it too, and in Acme's on none", dayOf(0), got, want)
	}
	if got, want := w.apartIn(0), map[string][]apartState{
		"three": {
			{pools: []string{"", first}, requests: []string{"1", "3"}, on: dayOf(-2), part: []string{}},
			{pools: []string{acme}, requests: []string{"6"}, part: []string{"6"}},
		},
		"four": {
			{pools: []string{"", first}, requests: []string{"2", "4", "7"}, part: []string{"2", "4", "7"}},
			{pools: []string{acme}, requests: []string{"5"}, part: []string{"5"}},
		},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("the entries of %s hold the states apart\n%+v\nwant\n%+v", dayOf(0), got, want)
	}
}

func TestADaysBuildAsksTheFirstPoolOfASplitSessionNamingNoneAlone(t *testing.T) {
	w := newLookupWorld(t)
	var asked atomic.Int32
	w.writer = w.opened(w.fold, ledger.FirstPool(func() string { asked.Add(1); return first }))
	w.file(-3, inPool(askedBy("1", "two", on(-3, 9, 0)), first))
	w.file(-2, inPool(askedBy("2", "two", on(-2, 9, 0)), acme))
	w.summarise()

	w.digestEnded()

	if n := asked.Load(); n != 0 || len(w.apartIn(-2)["two"]) != 2 {
		t.Errorf("the build asked the first pool %d times, holding two's states apart as %+v; want it unasked, two held in each pool", n, w.apartIn(-2)["two"])
	}
	w.file(0, askedBy("3", "two", on(0, 9, 0)))
	w.summarise()
	asked.Store(0)

	w.digestEnded()

	if got, want := w.apartIn(0)["two"], []apartState{
		{pools: []string{"", first}, requests: []string{"1", "3"}, on: dayOf(-2), part: []string{"3"}},
		{pools: []string{acme}, requests: []string{"2"}, on: dayOf(-2), part: []string{}},
	}; asked.Load() != 1 || !reflect.DeepEqual(got, want) {
		t.Errorf("once two named none, the build asked the first pool %d times, two's entry of %s holding the states apart\n%+v\nwant it asked once, and\n%+v", asked.Load(), dayOf(0), got, want)
	}
}

func TestASplitSessionTheBuilderGivesNoneOfInAPoolHasNoEntry(t *testing.T) {
	w := apartDays(t)
	w.fold.refuseIn("two", acme)
	removeFile(t, w.dir, filepath.Base(digestPath(w.dir, 0)))
	w.fold.days()

	w.digestEnded()

	if got, want := sessionHanded(w.fold.days(), "two", 0), []handedIn{
		{base: dayOf(-2), requests: []string{"7", "8"}},
		{pool: first, base: dayOf(-2), requests: []string{"7"}},
		{pool: acme, base: dayOf(-2), requests: []string{"8"}},
		{requests: []string{"2", "4", "7", "8"}},
		{pool: first, requests: []string{"2", "7"}},
		{pool: acme, requests: []string{"4", "8"}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("two was handed of %s as\n%+v\nwant\n%+v: on its state, in each pool, then read whole, in each pool", dayOf(0), got, want)
	}
	if ids := slices.Sorted(maps.Keys(w.digestOf(0).Sessions)); !slices.Equal(ids, []string{"one", "three"}) {
		t.Errorf("the digest of %s holds entries of %v, want one and three alone", dayOf(0), ids)
	}
	fresh := &folding{}
	w.opened(fresh, ledger.FirstPool(func() string { return first })).DigestEnded(t.Context(), w.at)
	if dates := datesOf(fresh.days()); !slices.Contains(dates, dayOf(0)) {
		t.Errorf("a ledger opened afresh digested %q, want %s among them, its digest due", dates, dayOf(0))
	}
}

// one's late line has the day built again; two and three rest on its digest still. A parts file of
// another length would have every session folded afresh.
func TestASplitSessionOnItsDaysOwnDigestKeepsItsStatesApart(t *testing.T) {
	w := apartDays(t)
	was := w.apartIn(0)
	wasRefs := make(map[string][]ledger.PartRef)
	for _, id := range []string{"two", "three"} {
		for _, s := range w.digestOf(0).Sessions[id].Apart {
			wasRefs[id] = append(wasRefs[id], *s.Part)
		}
	}
	w.fold.days()
	w.file(-1, inPool(askedBy("late", "one", on(-1, 9, 0)), acme))
	w.summarise()

	w.digestEnded()

	handed := w.fold.days()
	if i := slices.IndexFunc(handed, func(h handedDay) bool { return h.date == dayOf(0) && h.in == nil }); i < 0 || !slices.Equal(slices.Sorted(maps.Keys(handed[i].sessions)), []string{"one"}) {
		t.Fatalf("%s was handed %+v, want one's session alone, two and three kept", dayOf(0), handed)
	}
	for _, id := range []string{"two", "three"} {
		if got := w.apartIn(0)[id]; !reflect.DeepEqual(got, was[id]) {
			t.Errorf("built again, %s's entry of %s holds the states apart\n%+v\nwant them kept as they were\n%+v", id, dayOf(0), got, was[id])
		}
		for i, s := range w.digestOf(0).Sessions[id].Apart {
			if ref := *s.Part; ref.On != wasRefs[id][i].On || ref.CRC != wasRefs[id][i].CRC {
				t.Errorf("built again, %s's part apart in %v of %s is at %+v, want it of the date and CRC it was written with, %+v", id, s.Pools, dayOf(0), ref, wasRefs[id][i])
			}
		}
	}
}
