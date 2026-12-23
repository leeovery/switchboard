package watch

import (
	"maps"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// Enough for every day before today to have its rows standing.
const rowsGuardDays = 4

// Guards that the Log reads back through a day's rows, never its lines, if the rows
// stand.
func TestTheLogsDayBackReadsNoDayRawWhoseRowsStand(t *testing.T) {
	t.Parallel()
	start := soakAt(21, 0)
	g := readingHeads("DayRows")
	s := newSoak(t, soakSetup{start: start, days: rowsGuardDays, pace: guardPace, guard: g})
	s.show("log")
	oldest := dayfile.DateOf(dayfile.DayStart(start, 1-rowsGuardDays))
	for range 3 * rowsGuardDays {
		if s.h.model.log.from.Date == oldest {
			break
		}
		s.pagedBack()
	}
	if from := s.h.model.log.from.Date; from != oldest {
		t.Fatalf("paged back, the Log spans from %s, want the first day the world ran, %s", from, oldest)
	}
	read := slices.Sorted(maps.Keys(g.stood))
	for back := rowsGuardDays - 1; back > 0; back-- {
		if past := dayfile.DateOf(dayfile.DayStart(start, -back)); !g.stood[past] {
			t.Errorf("the Log read back the rows of %v, want every past day's among them, %s's", read, past)
		}
	}
	if len(g.raw) > 0 {
		t.Errorf("the Log read back the lines of %v, want none, every past day's rows standing", g.raw)
	}
	sameLogAsOneRead(t, s.h.model, s.follower, s.h.model.now())
}
