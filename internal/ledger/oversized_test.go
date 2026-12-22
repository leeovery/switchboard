package ledger_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
)

// oversizedMost is the most the oversized days' tests have a digest, or a day
// head, inflate to: more than any of a few sessions, and less than that of
// their crowded day.
const oversizedMost = 2048

// crowdedDays files the days sharedDays does, and forty sessions more on the
// summaries' day, so its digest and its head are each past oversizedMost.
func crowdedDays(w *lookupWorld) {
	w.t.Helper()
	crowd := make([]ledger.Line, 40)
	for i := range crowd {
		crowd[i] = askedBy(fmt.Sprintf("crowd-%d", i), fmt.Sprintf("crowd-%d", i), on(0, 11, i))
	}
	w.file(0, crowd...)
	sharedDays(w)
}

// openedToMost returns the world's ledger, opened afresh, as opened has it,
// its digests and day heads kept to oversizedMost.
func (w *lookupWorld) openedToMost(fold ledger.Digester) *ledger.Ledger {
	l := w.opened(fold)
	l.SetStoredMost(oversizedMost)
	return l
}

// digestAfresh has the world's ledger, opened afresh as after the router
// restarts, digest each finished day due, its files kept to oversizedMost,
// returning the dates of the days it digested, and how many heads it built.
func (w *lookupWorld) digestAfresh() (digested []string, heads int) {
	w.t.Helper()
	fold := &folding{}
	w.openedToMost(fold).DigestEnded(w.t.Context(), w.at)
	return datesOf(fold.days()), len(fold.sides())
}

// newCrowdedWorld returns a world of crowdedDays, digested by a ledger that
// keeps its files to oversizedMost.
func newCrowdedWorld(t *testing.T) *lookupWorld {
	t.Helper()
	w := newLookupWorld(t)
	crowdedDays(w)
	w.digestAfresh()
	return w
}

// isOversized fails t where the world's ledger holds anything of the crowded
// day but a digest of none of its sessions and a head of neither side nor
// rows, each saying so by a version no release before gave one.
func (w *lookupWorld) isOversized(t *testing.T) {
	t.Helper()
	digest := w.digestOf(0)
	if want := map[string]int{dayOf(-3): 2, dayOf(-2): 1, dayOf(0): 42}; !digest.Oversized || len(digest.Sessions) > 0 || !reflect.DeepEqual(digest.RestsOn, want) {
		t.Errorf("the digest of the crowded day is oversized %t, of %d sessions, resting on %v; want it oversized, of none, resting on %v",
			digest.Oversized, len(digest.Sessions), digest.RestsOn, want)
	}
	for _, path := range []string{partsPath(w.dir, 0), rowsPath(w.dir, 0)} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is held, looked at: %v; want none of an oversized day", path, err)
		}
	}
	for _, path := range []string{digestPath(w.dir, 0), logdayPath(w.dir, 0)} {
		var stored map[string]json.RawMessage
		if err := json.Unmarshal(gunzippedFile(t, path), &stored); err != nil {
			t.Fatal(err)
		}
		var version int
		if err := json.Unmarshal(stored["version"], &version); err != nil {
			t.Fatal(err)
		}
		if version >= 0 {
			t.Errorf("%s is of version %d; want one below 0, as an older release knows none of, so it reads the day's lines", path, version)
		}
		for _, held := range []string{"sessions", "side", "chunks"} {
			if _, ok := stored[held]; ok {
				t.Errorf("%s holds %s, want none", path, held)
			}
		}
	}
}

// A day whose digest and head would inflate past what's read of one is built
// once, and a small one of each written saying so: no ledger opened afresh
// builds either again.
func TestAnOversizedDayIsBuiltOnce(t *testing.T) {
	w := newLookupWorld(t)
	crowdedDays(w)

	digested, heads := w.digestAfresh()

	if want := []string{dayOf(-3), dayOf(-2), dayOf(0), dayOf(1)}; !slices.Equal(digested, want) || heads != 4 {
		t.Fatalf("the first pass digested %q, and built %d heads; want %q, and as many", digested, heads, want)
	}
	w.isOversized(t)
	for range 2 {
		if digested, heads := w.digestAfresh(); len(digested) > 0 || heads > 0 {
			t.Errorf("a ledger opened afresh digested %q, and built %d heads; want nothing built again", digested, heads)
		}
	}
}

// unfolding is the tests' Digester, giving nothing of the session with the
// id without, however it's handed, as one whose requests its state can't hold.
type unfolding struct {
	*folding
	without string
}

// Builder gives a builder of a day's digest, as folding's does.
func (f unfolding) Builder() ledger.DigestBuilder {
	return unfoldingDay{DigestBuilder: f.folding.Builder(), without: f.without}
}

type unfoldingDay struct {
	ledger.DigestBuilder
	without string
}

func (b unfoldingDay) Digest(ctx context.Context, day ledger.DigestDay) (map[string]ledger.Folded, error) {
	folded, err := b.DigestBuilder.Digest(ctx, day)
	delete(folded, b.without)
	return folded, err
}

// An oversized day a session of which can't be folded, the only one to run on
// an earlier day, is built once too, as it holds no entry of any.
func TestAnOversizedDayOfASessionThatCantBeFoldedIsBuiltOnce(t *testing.T) {
	w := newLookupWorld(t)
	crowdedDays(w)
	w.openedToMost(unfolding{folding: &folding{}, without: "two"}).DigestEnded(t.Context(), w.at)
	w.isOversized(t)

	if digested, _ := w.digestAfresh(); slices.Contains(digested, dayOf(0)) {
		t.Errorf("a ledger opened afresh digested %q, want the oversized day, %s, built no more", digested, dayOf(0))
	}
}

// An oversized day is built again once what it was built from changes, by the
// ledger that built it and by one opened afresh, and by neither for a change
// after it; and once it's no longer oversized, it's kept as any day is.
func TestAnOversizedDayIsBuiltAgainOnlyOnceWhatItWasBuiltFromChanges(t *testing.T) {
	tests := []struct {
		name          string
		change        func(w *lookupWorld)
		digest, heads bool
	}{
		{name: "a late line of its own", digest: true, heads: true, change: func(w *lookupWorld) {
			w.file(0, askedBy("late", "one", on(0, 12, 0)))
		}},
		{name: "a late line under an earlier day one of its sessions ran on", digest: true, change: func(w *lookupWorld) {
			w.file(-2, askedBy("late", "two", on(-2, 12, 0)))
		}},
		{name: "a session of its own under an earlier day it never ran on", digest: true, change: func(w *lookupWorld) {
			w.file(-1, askedBy("late", "crowd-7", on(-1, 12, 0)))
		}},
		{name: "a late line under the day after", change: func(w *lookupWorld) {
			w.file(1, askedBy("late", "one", on(1, 12, 0)))
		}},
	}
	for _, tt := range tests {
		for _, afresh := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, afresh %t", tt.name, afresh), func(t *testing.T) {
				w := newLookupWorld(t)
				crowdedDays(w)
				fold := &folding{}
				l := w.openedToMost(fold)
				l.DigestEnded(t.Context(), w.at)
				fold.days()
				fold.sides()
				if afresh {
					l = w.openedToMost(fold)
				}
				tt.change(w)
				w.summarise()

				l.DigestEnded(t.Context(), w.at)

				digested := slices.Contains(datesOf(fold.days()), dayOf(0))
				headed := slices.ContainsFunc(fold.sides(), func(s builtSide) bool { return slices.Contains(s.requests, "crowd-7") })
				if digested != tt.digest || headed != tt.heads {
					t.Errorf("the oversized day was digested again %t, its head built again %t; want %t, %t", digested, headed, tt.digest, tt.heads)
				}
				if !w.digestOf(0).Oversized {
					t.Error("the day's digest isn't an oversized day's, want it still one")
				}
			})
		}
	}
}

// A day of more sessions than are folded at once is folded a batch at a time,
// every session once; and one whose first batch is already too large to keep
// is folded no further.
func TestADaysSessionsAreFoldedInBatchesUntilTheyreTooLargeToKeep(t *testing.T) {
	const sessions = 2*ledger.FoldAtOnce + 1
	w := newLookupWorld(t)
	lines := make([]ledger.Line, sessions)
	for i := range lines {
		lines[i] = askedBy(fmt.Sprint(i), fmt.Sprintf("s-%d", i), on(0, 9, 0))
	}
	w.file(0, lines...)
	w.summarise()

	w.digestEnded()

	handed := make(map[string]int)
	for _, day := range w.fold.days() {
		for id := range day.sessions {
			handed[id]++
		}
		if len(day.sessions) > ledger.FoldAtOnce || len(day.taken[dayOf(0)]) != sessions {
			t.Errorf("a batch of %d sessions was handed on %d lines, want %d sessions at most, on every line of the day", len(day.sessions), len(day.taken[dayOf(0)]), ledger.FoldAtOnce)
		}
	}
	again := slices.ContainsFunc(slices.Collect(maps.Values(handed)), func(times int) bool { return times != 1 })
	if held := len(w.digestOf(0).Sessions); held != sessions || len(handed) != sessions || again {
		t.Errorf("the digest holds %d sessions, of %d handed, one more than once %t; want %d, each once", held, len(handed), again, sessions)
	}

	removeDigests(t, w.dir)
	fold := &folding{}
	w.openedToMost(fold).DigestEnded(t.Context(), w.at)
	if batches := fold.days(); len(batches) != 1 || !w.digestOf(0).Oversized {
		t.Errorf("the day too large to keep was folded in %d batches, its digest oversized %t; want one, oversized", len(batches), w.digestOf(0).Oversized)
	}
}

// The digest of an oversized day a release before wrote whole, which no
// reader reads, is replaced once, its parts file with it.
func TestAnOversizedDaysDigestInTheFormBeforeIsReplacedOnce(t *testing.T) {
	w := newLookupWorld(t)
	crowdedDays(w)
	w.digestEnded()
	removeFile(t, w.dir, "logday-"+dayOf(0)+".json.gz")

	digested, _ := w.digestAfresh()

	if want := []string{dayOf(0)}; !slices.Equal(digested, want) {
		t.Errorf("the days digested are %q, want %q, the one too large to read", digested, want)
	}
	w.isOversized(t)
	if digested, heads := w.digestAfresh(); len(digested) > 0 || heads > 0 {
		t.Errorf("a ledger opened afresh digested %q, and built %d heads; want nothing built again", digested, heads)
	}
}

// Sessions that run across an oversized day are found as of each day after it
// as the ledger's lines hold them: resting on their state before it, its own
// lines read, on the day after; and from then on, on the states of that
// day's digest, which stands as after any other day.
func TestASessionAcrossAnOversizedDayIsReadAsItsLinesHoldIt(t *testing.T) {
	w := newCrowdedWorld(t)
	f := w.follower()
	f.SetStoredMost(oversizedMost)
	ids := []string{"one", "two", "three", "crowd-7"}

	after := foundOf(t, f.SessionsAsOf(ids, dayOf(1), nil, nil))
	isFound(t, 1, after, map[string]found{
		"one":     {base: stateAt("one", dayOf(-3)), requests: []string{"4"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(0): 42}},
		"two":     {base: stateAt("two", dayOf(-2)), requests: []string{"5"}, restsOn: map[string]int{dayOf(-3): 2, dayOf(-2): 1, dayOf(0): 42}},
		"crowd-7": {requests: []string{"crowd-7"}, restsOn: map[string]int{dayOf(0): 42}},
	})
	if got, want := w.requestsIn(1), map[string][]string{"one": {"1", "4", "6"}, "three": {"7"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the digest of the day after holds %v, want %v, each session's every request", got, want)
	}
	if base := f.SessionsAsOf(ids, dayOf(2), nil, nil)["one"].BaseDate(); base != dayOf(1) {
		t.Errorf("as of %s, one rests on the state of %q, want %q, the day after the oversized one", dayOf(2), base, dayOf(1))
	}

	rested := f.SessionsAsOf(ids, dayOf(2), nil, nil)
	removeDigests(t, w.dir)
	raw := w.follower().SessionsAsOf(ids, dayOf(2), nil, nil)
	for _, id := range ids {
		got, want := foldedFrom(t, id, dayOf(1), rested[id]), foldedFrom(t, id, dayOf(1), raw[id])
		if len(want.Requests) == 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("%s across the oversized day is %+v with the digests, want %+v, as without them", id, got, want)
		}
	}
}

// An oversized day's head gives a reader neither a side of no sessions nor
// rows of none: the day's lines are read, and hold every request.
func TestAnOversizedDaysHeadIsReadAsNone(t *testing.T) {
	w := newCrowdedWorld(t)
	f := w.follower()
	f.SetStoredMost(oversizedMost)

	if side, ok := f.DaySide(dayOf(0), sideBody); ok {
		t.Errorf("DaySide(%s) = %s, read; want none, the day oversized", dayOf(0), side)
	}
	if rows, ok := f.DayRows(dayOf(0), sideBody); ok {
		t.Errorf("DayRows(%s) = %+v, read; want none, the day oversized", dayOf(0), rows)
	}
	if n := len(requestsOn(f, dayOf(0))); n != 42 {
		t.Errorf("the lines of %s give %d requests, want 42", dayOf(0), n)
	}
	if _, ok := f.DaySide(dayOf(1), sideBody); !ok {
		t.Errorf("DaySide(%s) isn't read, want the day after the oversized one to stand", dayOf(1))
	}
}
