package ledger_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

func eachOnPage(string) ledger.Rest { return ledger.RestOnPage }

// The follower's lookup, failing the test if the writer's finds them otherwise.
func (w *lookupWorld) pageAsOf(days int, ids ...string) map[string]ledger.SessionFrom {
	w.t.Helper()
	date := dayOf(days)
	read := followerOf(w.state, &testClock{at: w.at}, caps).SessionsAsOf(ids, date, eachOnPage, nil)
	if written := w.writer.SessionsAsOf(ids, date, w.at, eachOnPage); !reflect.DeepEqual(read, written) {
		w.t.Errorf("as of %s, resting on their pages, the follower finds %q as\n%+v\nand the router's writer as\n%+v; want them alike", date, ids, read, written)
	}
	return read
}

// base is the date of the state it rests on, "" for none.
type onPage struct {
	base     string
	chain    []string
	requests []string
}

func pagesOf(t testing.TB, sessions map[string]ledger.SessionFrom) map[string]onPage {
	t.Helper()
	pages := make(map[string]onPage, len(sessions))
	for id, f := range foundOf(t, sessions) {
		from := sessions[id]
		page := onPage{chain: chained(t, id, from), requests: f.requests}
		if from.Base != nil {
			page.base = from.Base.Date
		}
		pages[id] = page
	}
	return pages
}

// It fails the test if the chain doesn't lead to the base's state.
func chained(t testing.TB, id string, from ledger.SessionFrom) []string {
	t.Helper()
	var dates, requests []string
	on := ""
	for _, p := range from.Parts {
		var part testPart
		if err := json.Unmarshal(p.Part, &part); err != nil {
			t.Fatal(err)
		}
		if part.Of != stateAt(id, p.Date) || part.Base != on {
			t.Errorf("session %s's part of %s is %+v; want its own of the day, folded on %q", id, p.Date, part, on)
		}
		dates, requests, on = append(dates, p.Date), append(requests, part.Requests...), p.Date
	}
	if from.Base == nil {
		if len(from.Parts) > 0 {
			t.Errorf("session %s rests on none, of a chain of parts of %q; want none", id, dates)
		}
		return dates
	}
	if base := baseOf(t, from.Base); on != from.Base.Date || !slices.Equal(requests, base.Requests) {
		t.Errorf("session %s's chain of parts ends on %q, of %q; want it ending on its base's day, %q, of its state's %q", id, on, requests, from.Base.Date, base.Requests)
	}
	return dates
}

func isPaged(t *testing.T, days int, got, want map[string]onPage) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("as of %s, the sessions found resting on their pages are\n%+v\nwant\n%+v", dayOf(days), got, want)
	}
}

func datesOn(days ...int) []string {
	dates := make([]string, len(days))
	for i, d := range days {
		dates[i] = dayOf(d)
	}
	return dates
}

func TestASessionsPageRestsOnTheNewestStateWhoseChainOfPartsReads(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "one", "two")
	w.digest(1, "one")

	got := pagesOf(t, w.pageAsOf(2, "one", "two", "three"))

	isPaged(t, 2, got, map[string]onPage{
		"one":   {base: dayOf(1), chain: datesOn(-3, 0, 1), requests: []string{}},
		"two":   {base: dayOf(0), chain: datesOn(-3, -2, 0), requests: []string{}},
		"three": {requests: []string{"7"}},
	})
	for id, s := range w.asOf(2, "one", "two", "three") {
		want := ""
		if got[id].base != "" {
			want = stateAt(id, got[id].base)
		}
		if s.base != want {
			t.Errorf("session %s rests on the state of %q, its page on %q; want them alike", id, s.base, want)
		}
	}
}

// Lines on the 2nd, 4th and 6th alone: the 6th's state stands whatever becomes of the 4th's, as the
// day before it holds no lines.
func oddDays(w *lookupWorld) {
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(-1, askedBy("2", "one", on(-1, 9, 0)))
	w.file(1, askedBy("3", "one", on(1, 9, 0)))
	w.summarise()
	for _, days := range []int{-3, -1, 1} {
		w.digest(days, "one")
	}
}

func (w *lookupWorld) partsWritten(days int) (map[string]json.RawMessage, map[string]string) {
	w.t.Helper()
	parts, on := make(map[string]json.RawMessage), make(map[string]string)
	for id, e := range w.digestOf(days).Sessions {
		part, err := ledger.ReadPart(w.dir, dayOf(days), *e.Part)
		if err != nil {
			w.t.Fatal(err)
		}
		parts[id], on[id] = part, e.Part.On
	}
	return parts, on
}

func (w *lookupWorld) rewritten(days int, change func(d *ledger.Digest, on map[string]string)) {
	w.t.Helper()
	digest := w.digestOf(days)
	parts, on := w.partsWritten(days)
	change(&digest, on)
	if _, err := ledger.WriteDigestWithParts(w.dir, digest, parts, on); err != nil {
		w.t.Fatal(err)
	}
}

func TestAPageRestsOnAnOlderStateWhereALinkOfItsChainDoesntHold(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, w *lookupWorld)
		want   onPage
	}{
		{name: "the digest of a day mid-chain gone", change: func(t *testing.T, w *lookupWorld) {
			removeFile(t, w.dir, filepath.Base(digestPath(w.dir, -1)))
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the digest of a day mid-chain of another version", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(-1, func(d *ledger.Digest, _ map[string]string) { d.Head.Body++ })
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the digest of a day mid-chain counting a line that arrived after it", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(-1, func(d *ledger.Digest, _ map[string]string) { d.Head.Late = 1 })
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the entry mid-chain resting on a day's lines as they no longer are", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(-1, func(d *ledger.Digest, _ map[string]string) { d.Sessions["one"].RestsOn[dayOf(-3)]++ })
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the digest of a day mid-chain holding no entry of the session", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(-1, func(d *ledger.Digest, _ map[string]string) { delete(d.Sessions, "one") })
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the parts file of a day mid-chain gone", change: func(t *testing.T, w *lookupWorld) {
			removeFile(t, w.dir, filepath.Base(partsPath(w.dir, -1)))
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the part of a day mid-chain damaged, its file as long", change: func(t *testing.T, w *lookupWorld) {
			ref := w.digestOf(-1).Sessions["one"].Part
			damageAt(t, partsPath(w.dir, -1), ref.Offset+ref.Length/2)
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
		{name: "the part of the first day damaged, its file as long", change: func(t *testing.T, w *lookupWorld) {
			ref := w.digestOf(-3).Sessions["one"].Part
			damageAt(t, partsPath(w.dir, -3), ref.Offset+ref.Length/2)
		}, want: onPage{requests: []string{"1", "2", "3"}}},
		{name: "the newest part folded on a day not naming the session", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(1, func(_ *ledger.Digest, on map[string]string) { on["one"] = dayOf(0) })
		}, want: onPage{base: dayOf(-1), chain: datesOn(-3, -1), requests: []string{"3"}}},
		{name: "the newest part folded on its own day", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(1, func(_ *ledger.Digest, on map[string]string) { on["one"] = dayOf(1) })
		}, want: onPage{base: dayOf(-1), chain: datesOn(-3, -1), requests: []string{"3"}}},
		{name: "a part mid-chain folded on a later day", change: func(t *testing.T, w *lookupWorld) {
			w.rewritten(-1, func(_ *ledger.Digest, on map[string]string) { on["one"] = dayOf(1) })
		}, want: onPage{base: dayOf(-3), chain: datesOn(-3), requests: []string{"2", "3"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newLookupWorld(t)
			oddDays(w)
			tt.change(t, w)

			got := pagesOf(t, w.pageAsOf(2, "one"))

			isPaged(t, 2, got, map[string]onPage{"one": tt.want})
			if s := w.asOf(2, "one")["one"]; s.base != stateAt("one", dayOf(1)) {
				t.Errorf("session one rests on the state of %q, want it on its state as of %s, which stands still", s.base, dayOf(1))
			}
		})
	}
}

func TestAPagesChainPassesByADayWhoseDigestLeftItsSessionOut(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digest(0, "two")
	w.digest(1, "one")

	got := pagesOf(t, w.pageAsOf(2, "one"))

	isPaged(t, 2, got, map[string]onPage{"one": {base: dayOf(1), chain: datesOn(-3, 1), requests: []string{}}})
}

func TestAPagesChainEndsAtAPartFoldedOnNone(t *testing.T) {
	w := newLookupWorld(t)
	sharedDays(w)
	w.digest(-3, "one", "two")
	w.digest(-2, "two")
	w.digestResting(0, wholeOf("one"), "one", "two")
	w.digest(1, "one")
	ref := w.digestOf(-3).Sessions["one"].Part
	damageAt(t, partsPath(w.dir, -3), ref.Offset+ref.Length/2)

	got := pagesOf(t, w.pageAsOf(2, "one", "two"))

	isPaged(t, 2, got, map[string]onPage{
		"one": {base: dayOf(1), chain: datesOn(0, 1), requests: []string{}},
		"two": {base: dayOf(0), chain: datesOn(-3, -2, 0), requests: []string{}},
	})
}

func TestAPageWhoseBaseFallsRestsOnNoParts(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	w.file(-2, askedBy("2", "one", on(-2, 9, 0)))
	w.file(-1, askedBy("3", "one", on(-1, 9, 0)), askedBy("early", "one", on(-2, 22, 0)))
	w.summarise()
	w.digest(-3, "one")
	w.digest(-2, "one")

	got := pagesOf(t, w.pageAsOf(2, "one"))

	isPaged(t, 2, got, map[string]onPage{"one": {requests: []string{"1", "2", "early", "3"}}})
}

func TestAPageFallsAsALineReadAfterItsOwnBaseArrivedEarly(t *testing.T) {
	w := newLookupWorld(t)
	oddDays(w)
	w.file(2, askedBy("4", "one", on(1, 23, 0)))
	w.summarise()
	ref := w.digestOf(1).Sessions["one"].Part
	damageAt(t, partsPath(w.dir, 1), ref.Offset+ref.Length/2)

	got := pagesOf(t, w.pageAsOf(3, "one"))

	isPaged(t, 3, got, map[string]onPage{"one": {base: dayOf(-1), chain: datesOn(-3, -1), requests: []string{"3", "4"}}})
	if s := w.asOf(3, "one")["one"]; s.base != "" || !slices.Equal(s.requests, []string{"1", "2", "3", "4"}) {
		t.Errorf("session one rests on the state of %q, its lines %q; want it on none, its lines every one, as its line 4 arrived before %s ended", s.base, s.requests, dayOf(1))
	}
}

// Each may happen: a digest gone, a parts file gone, or a part damaged with its file as long.
func (g *generatedLedger) upsetParts() {
	if days := g.parted(); len(days) > 0 && g.r.IntN(3) == 0 {
		removeFile(g.w.t, g.w.dir, filepath.Base(digestPath(g.w.dir, days[g.r.IntN(len(days))])))
	}
	if days := g.parted(); len(days) > 0 && g.r.IntN(3) == 0 {
		removeFile(g.w.t, g.w.dir, filepath.Base(partsPath(g.w.dir, days[g.r.IntN(len(days))])))
	}
	if days := g.parted(); len(days) > 0 && g.r.IntN(2) == 0 {
		d := days[g.r.IntN(len(days))]
		sessions := g.w.digestOf(d).Sessions
		ref := sessions[slices.Sorted(maps.Keys(sessions))[g.r.IntN(len(sessions))]].Part
		damageAt(g.w.t, partsPath(g.w.dir, d), ref.Offset+ref.Length/2)
	}
}

func (g *generatedLedger) parted() []int {
	var days []int
	for d := -4; d <= 1; d++ {
		if _, err := os.Stat(partsPath(g.w.dir, d)); err == nil && g.w.digested(d) {
			days = append(days, d)
		}
	}
	return days
}

// Worked out from the files, not by the lookup's own walk, so the two can be compared.
func (g *generatedLedger) pageBase(id, newest string, stands map[string]map[string]bool, lines []ledger.Line) (string, []string) {
	for d := 1; d >= -4; d-- {
		date := dayOf(d)
		if date > newest || !stands[date][id] {
			continue
		}
		chain, ok := g.chainOf(id, date, stands)
		if !ok {
			continue
		}
		if _, ended, _ := dayfile.Day(date); slices.ContainsFunc(lines, func(l ledger.Line) bool { return g.filed[l.Request] > date && l.At.Before(ended) }) {
			return "", nil
		}
		return date, chain
	}
	return "", nil
}

func (g *generatedLedger) chainOf(id, date string, stands map[string]map[string]bool) ([]string, bool) {
	var chain []string
	for date != "" {
		if !stands[date][id] {
			return nil, false
		}
		digest, err := ledger.ReadDigest(g.w.dir, date, digestBody)
		if err != nil || digest.Sessions[id].Part == nil {
			return nil, false
		}
		data, err := ledger.ReadPart(g.w.dir, date, *digest.Sessions[id].Part)
		if err != nil {
			return nil, false
		}
		var part testPart
		if err := json.Unmarshal(data, &part); err != nil {
			g.w.t.Fatal(err)
		}
		if part.Base >= date {
			return nil, false
		}
		chain, date = append(chain, date), part.Base
	}
	slices.Reverse(chain)
	return chain, true
}

func (g *generatedLedger) standing() map[string]map[string]bool {
	stands := make(map[string]map[string]bool)
	for d := -4; d <= 1; d++ {
		date := dayOf(d)
		stands[date] = make(map[string]bool)
		for id, from := range followerOf(g.w.state, &testClock{at: g.w.at}, caps).SessionsAsOf(generatedSessions, dayOf(d+1), nil, nil) {
			stands[date][id] = from.Base != nil && from.Base.Date == date
		}
	}
	return stands
}

// Lines are filed a day off more rarely than in the lookup's own property test, so more states
// stand to be passed over for their chains.
func TestALookupRestsAPageAsARawReadHasItOverAGeneratedLedger(t *testing.T) {
	for seed := range uint64(40) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			g := newGeneratedLedger(t, seed)
			g.shifts = 24
			g.generate()
			g.digestEach()
			if seed%2 == 1 {
				g.upset()
			}
			g.upsetParts()

			pages := g.w.pageAsOf(2, generatedSessions...)
			follower := followerOf(g.w.state, &testClock{at: g.w.at}, caps)
			states := follower.RestsAsOf(generatedSessions, dayOf(2), func(string) ledger.Rest { return ledger.RestOnState })
			stands := g.standing()

			for _, id := range generatedSessions {
				lines := follower.SessionsOf(nil, []string{id}, eachWhole, nil)[id].Lines
				raw := requestsOf(lines)
				from, base := pages[id], ""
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
					t.Errorf("seed %d: session %s's page rests on its state as of %q, folded from %q, its lines %q; want it folded from %q, its lines %q, as a raw read of %q has them",
						seed, id, base, folded, lines, before, after, raw)
				}
				chain := chained(t, id, from)
				if wantBase, wantChain := g.pageBase(id, states[id], stands, lines); base != wantBase || !slices.Equal(chain, wantChain) {
					t.Errorf("seed %d: session %s's page rests on its state as of %q, of the chain %q; want it on %q's, of the chain %q, its newest state standing %q's",
						seed, id, base, chain, wantBase, wantChain, states[id])
				}
			}
		})
	}
}
