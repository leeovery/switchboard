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
	"strconv"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
)

// More than a few sessions take, and less than the crowded day's.
const oversizedMost = 2048

func crowdedDays(w *lookupWorld) {
	w.t.Helper()
	crowd := make([]ledger.Line, 40)
	for i := range crowd {
		crowd[i] = askedBy(fmt.Sprintf("crowd-%d", i), fmt.Sprintf("crowd-%d", i), on(0, 11, i))
	}
	w.file(0, crowd...)
	sharedDays(w)
}

func (w *lookupWorld) openedToMost(fold ledger.Digester) *ledger.Ledger {
	l := w.opened(fold)
	l.SetStoredMost(oversizedMost)
	return l
}

func (w *lookupWorld) digestAfresh() (digested []string, heads int) {
	w.t.Helper()
	return w.digestAfreshTo(oversizedMost)
}

func (w *lookupWorld) digestAfreshTo(most int64) (digested []string, heads int) {
	w.t.Helper()
	fold := &folding{}
	l := w.opened(fold)
	l.SetStoredMost(most)
	l.DigestEnded(w.t.Context(), w.at)
	return datesOf(fold.days()), len(fold.sides())
}

func newCrowdedWorld(t *testing.T) *lookupWorld {
	t.Helper()
	w := newLookupWorld(t)
	crowdedDays(w)
	w.digestAfresh()
	return w
}

func (w *lookupWorld) isOversized(t *testing.T) {
	t.Helper()
	digest := w.digestOf(0)
	if want := map[string]int{dayOf(-3): 2, dayOf(-2): 1, dayOf(0): 42}; !digest.Oversized || len(digest.Sessions) > 0 || !reflect.DeepEqual(digest.RestsOn, want) {
		t.Errorf("the digest of the crowded day is oversized %t, of %d sessions, resting on %v; want it oversized, of none, resting on %v",
			digest.Oversized, len(digest.Sessions), digest.RestsOn, want)
	}
	isSmall(t, digestPath(w.dir, 0), partsPath(w.dir, 0))
	isSmall(t, logdayPath(w.dir, 0), rowsPath(w.dir, 0))
}

func isSmall(t *testing.T, path, beside string) {
	t.Helper()
	if _, err := os.Stat(beside); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is held, looked at: %v; want none of an oversized day", beside, err)
	}
	if version := versionAt(t, path); version >= 0 {
		t.Errorf("%s is of version %d; want one below 0, as an older release knows none of, so it reads the day's lines", path, version)
	}
	for _, held := range []string{"sessions", "side", "chunks"} {
		if _, ok := storedAt(t, path)[held]; ok {
			t.Errorf("%s holds %s, want none", path, held)
		}
	}
}

func storedAt(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(gunzippedFile(t, path), &stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

func versionAt(t *testing.T, path string) int {
	t.Helper()
	version, err := strconv.Atoi(string(storedAt(t, path)["version"]))
	if err != nil {
		t.Fatal(err)
	}
	return version
}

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

// A digest's states alone fit within its most here, so only the write can tell it's past it.
func TestADayIsOversizedFromTheByteItsReaderRefuses(t *testing.T) {
	whole := newLookupWorld(t)
	crowdedDays(whole)
	whole.digestEnded()
	digestSize, headSize := int64(len(gunzippedFile(t, digestPath(whole.dir, 0)))), int64(len(gunzippedFile(t, logdayPath(whole.dir, 0))))
	var states int64
	for _, e := range whole.digestOf(0).Sessions {
		states += int64(len(e.State))
	}
	if states >= headSize || headSize >= digestSize {
		t.Fatalf("the states are of %d bytes, the head %d and the digest %d; want each below the next", states, headSize, digestSize)
	}
	tests := []struct {
		name                      string
		most                      int64
		smallDigest, smallDayHead bool
	}{
		{name: "the digest's size", most: digestSize},
		{name: "a byte below the digest's size", most: digestSize - 1, smallDigest: true},
		{name: "the head's size", most: headSize, smallDigest: true},
		{name: "a byte below the head's size", most: headSize - 1, smallDigest: true, smallDayHead: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newLookupWorld(t)
			crowdedDays(w)

			w.digestAfreshTo(tt.most)

			if small := versionAt(t, digestPath(w.dir, 0)) < 0; small != tt.smallDigest {
				t.Errorf("read to %d bytes, a digest of %d is written small %t, want %t", tt.most, digestSize, small, tt.smallDigest)
			}
			if small := versionAt(t, logdayPath(w.dir, 0)) < 0; small != tt.smallDayHead {
				t.Errorf("read to %d bytes, a head of %d is written small %t, want %t", tt.most, headSize, small, tt.smallDayHead)
			}
			f := w.follower()
			f.SetStoredMost(tt.most)
			if base, want := f.SessionsAsOf([]string{"crowd-7"}, dayOf(1), nil, nil)["crowd-7"].BaseDate(), dayOf(0); (base == want) == tt.smallDigest {
				t.Errorf("crowd-7 rests on the state of %q, want on the digest's of %s %t", base, want, !tt.smallDigest)
			}
			if _, ok := f.DaySide(dayOf(0), sideBody); ok == tt.smallDayHead {
				t.Errorf("DaySide(%s) is read %t, want %t", dayOf(0), ok, !tt.smallDayHead)
			}
			if digested, heads := w.digestAfreshTo(tt.most); len(digested) > 0 || heads > 0 {
				t.Errorf("a ledger opened afresh digested %q, and built %d heads; want nothing built again", digested, heads)
			}
		})
	}
}

func TestADayTooLargeOnceASessionIsReadWholeIsOversized(t *testing.T) {
	w := newLookupWorld(t)
	w.file(-3, askedBy("1", "one", on(-3, 9, 0)))
	long := make([]ledger.Line, 400)
	for i := range long {
		long[i] = askedBy(fmt.Sprintf("long-%d", i), "one", on(0, 9, 0))
	}
	w.file(0, long...)
	w.summarise()
	fold := &folding{}
	fold.refuse("one")

	w.openedToMost(fold).DigestEnded(t.Context(), w.at)

	var bases []string
	for _, day := range fold.days() {
		if day.date == dayOf(0) {
			bases = append(bases, day.sessions["one"].base)
		}
	}
	if want := []string{dayOf(-3), ""}; !slices.Equal(bases, want) {
		t.Errorf("the session was handed resting on %q, want %q: its state, then none", bases, want)
	}
	if digest := w.digestOf(0); !digest.Oversized || digest.Head.Lines != len(long) {
		t.Errorf("the digest of %s is oversized %t, of %d lines; want it oversized, of %d", dayOf(0), digest.Oversized, digest.Head.Lines, len(long))
	}
}

// It gives nothing of the session without, however it's handed.
type unfolding struct {
	*folding
	without string
}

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

func TestAnOversizedDayOfASessionThatCantBeFoldedIsBuiltOnce(t *testing.T) {
	w := newLookupWorld(t)
	crowdedDays(w)
	w.openedToMost(unfolding{folding: &folding{}, without: "two"}).DigestEnded(t.Context(), w.at)
	w.isOversized(t)

	if digested, _ := w.digestAfresh(); slices.Contains(digested, dayOf(0)) {
		t.Errorf("a ledger opened afresh digested %q, want the oversized day, %s, built no more", digested, dayOf(0))
	}
}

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
		{name: "an earlier day one of its sessions ran on pruned", digest: true, change: func(w *lookupWorld) {
			removeFile(w.t, w.dir, "requests-"+dayOf(-2)+".jsonl")
		}},
		{name: "every day compressed", change: func(w *lookupWorld) {
			compressAll(t, w.dir)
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
				l.DigestEnded(t.Context(), w.at)
				if again, _ := w.digestAfresh(); slices.Contains(append(again, datesOf(fold.days())...), dayOf(0)) {
					t.Error("the oversized day was digested again with nothing changed since, want it left")
				}
			})
		}
	}
}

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

// As a release before oversized days wrote it, which no reader reads.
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
