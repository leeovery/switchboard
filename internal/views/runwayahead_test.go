package views_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/status/statustest"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

// A moment whose readings are later than its document is left out, as the two tell it differently.
// A run-out's projected hold has room once past, and a hold no event tells is left out, as nothing
// keeps it once it lifts.
func TestALaneDrawsAheadWhatItDrawsOnceThoseColumnsArePast(t *testing.T) {
	for _, c := range laterCases() {
		t.Run(c.name, func(t *testing.T) {
			ahead, past, gone := views.Lanes{}.Look(c.now), views.Lanes{}.Look(c.later), views.Lanes{}.Look(c.gone)
			tl, m := c.now.Timeline, c.now.Moment
			for i, lane := range ahead.Accounts {
				a := m.Accounts[i]
				var differ []int
				for col := tl.NowColumn() + 1; col < c.later.Timeline.NowColumn(); col++ {
					if at := tl.Moment(col); !projected(a, at) && !untold(m, a.ID, at) && past.Accounts[i].Cells[col] != asPast(lane.Cells[col]) {
						differ = append(differ, col)
					}
				}
				if len(differ) > 0 {
					col := differ[0]
					t.Errorf("%s's column %d, at %s, is drawn %s ahead and %s once past, and %d more columns differ",
						a.ID, col, tl.Moment(col).Format("Mon 15:04"), cellWords[lane.Cells[col]], cellWords[past.Accounts[i].Cells[col]], len(differ)-1)
				}
				now := tl.NowColumn()
				if s, ok := holding(lane.Stretches, now); ok && !s.Projected && !untold(m, a.ID, tl.Moment(now)) {
					for look, lanes := range map[string]views.Lanes{"once past": past, "once its timeline's gone by": gone} {
						if later, ok := holding(lanes.Accounts[i].Stretches, now); ok && later.Cell == s.Cell && !later.Start.Equal(s.Start) {
							t.Errorf("%s's stretch holding now, %s, begins %v drawn now and %v %s", a.ID, cellWords[s.Cell], s.Start, later.Start, look)
						}
					}
				}
			}
		})
	}
}

func holding(stretches []views.LaneStretch, col int) (views.LaneStretch, bool) {
	i := slices.IndexFunc(stretches, func(s views.LaneStretch) bool { return s.First <= col && col <= s.Last })
	if i < 0 {
		return views.LaneStretch{}, false
	}
	return stretches[i], true
}

type laterCase struct {
	name             string
	now, later, gone views.LanesFrom
}

func laterCases() []laterCase {
	var cases []laterCase
	for _, hm := range statustest.HardMoments(claude.Policy()) {
		cases = append(cases, laterOf(hm.Name, hm.Doc, hm.Now, docReadings(hm.Doc))...)
	}
	for _, rm := range viewstest.RunwayMoments() {
		if !readSince(rm.Readings, rm.Doc) {
			read := slices.Concat(rm.Readings, docReadings(rm.Doc))
			slices.SortStableFunc(read, func(a, b readings.Reading) int { return a.At.Compare(b.At) })
			cases = append(cases, laterOf(rm.Name, rm.Doc, rm.Now, read)...)
		}
	}
	return cases
}

func readSince(read []readings.Reading, doc status.Document) bool {
	return slices.ContainsFunc(read, func(r readings.Reading) bool {
		a, _ := doc.Account(r.Account)
		return r.At.After(a.FetchedAt)
	})
}

func laterOf(name string, doc status.Document, now time.Time, read []readings.Reading) []laterCase {
	y, mo, d := now.Date()
	day := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	var cases []laterCase
	for _, j := range judgings {
		at := func(t time.Time) views.LanesFrom {
			return views.LanesFrom{Moment: doc.At(t, claude.Policy()), Readings: read, Timeline: views.Stepped(day, t, time.Monday, 136), Key: j.key}
		}
		first := at(now)
		later, _ := first.Timeline.Bounds(first.Timeline.Columns - 1)
		cases = append(cases, laterCase{name: fmt.Sprintf("%s, judging %s", name, j.name), now: first, later: at(later), gone: at(later.Add(24 * time.Hour))})
	}
	return cases
}

func projected(a status.AccountNow, t time.Time) bool {
	return slices.ContainsFunc(a.Windows, func(w status.WindowNow) bool {
		return w.Shared && w.RunsOutAhead && !w.Out.At.IsZero() && !t.Before(w.Out.At) && (w.Next.IsZero() || t.Before(w.Next))
	})
}

func untold(m status.Moment, id string, t time.Time) bool {
	return slices.ContainsFunc(m.Told(id), func(s status.Span) bool { return s.From.IsZero() && t.Before(s.Until) })
}

func asPast(c views.Cell) views.Cell {
	if c == views.CellRunsOut {
		return views.CellRoom
	}
	return c
}
