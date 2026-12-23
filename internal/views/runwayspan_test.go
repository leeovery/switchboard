package views_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status/statustest"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

// A tail from the timeline's own start would carry in each window's last run alone, and not the run
// of another window that began a hold the carried one took over.
func TestRunwaysLanesAreTheSameWhateverSpanTheTailReads(t *testing.T) {
	for _, c := range spanCases() {
		t.Run(c.name, func(t *testing.T) {
			tl, now := c.from.Timeline, c.from.Moment.Now
			end := dayfile.DayStart(now, 7)
			every := c.from
			every.Readings = tailRead(c.read, time.Time{}, end)
			want := runwayFigures(views.Lanes{}.Look(every), every)
			for _, start := range []time.Time{dayfile.DayStart(tl.Start, 0), dayfile.DayStart(tl.Start, -3)} {
				cut := c.from
				cut.Readings = tailRead(c.read, start, end)
				got := runwayFigures(views.Lanes{}.Look(cut), cut)
				for id, figures := range want {
					for name, figure := range figures {
						if g := got[id][name]; g != figure {
							t.Errorf("read from %s, %s's %s = %q, want %q, as every reading has it", start.Format("Mon 2 Jan 15:04"), laneNamed(id), name, g, figure)
						}
					}
				}
			}
		})
	}
}

type spanCase struct {
	name string
	from views.LanesFrom
	read []readings.Reading
}

func spanCases() []spanCase {
	var cases []spanCase
	for _, hm := range statustest.HardMoments(claude.Policy()) {
		for _, j := range judgings {
			from := views.LanesFrom{Moment: hm.Doc.At(hm.Now, claude.Policy()), Timeline: j.timeline(hm.Now, 136), Key: j.key}
			cases = append(cases, spanCase{name: fmt.Sprintf("%s, judging %s", hm.Name, j.name), from: from, read: docReadings(hm.Doc)})
		}
	}
	for _, rm := range viewstest.RunwayMoments() {
		cases = append(cases, spanCase{name: rm.Name, from: rm.From(), read: rm.Readings})
	}
	return cases
}

func tailRead(read []readings.Reading, start, end time.Time) []readings.Reading {
	from := dayfile.DayStart(start, -7)
	if start.IsZero() {
		from = start
	}
	return readings.CarriedRuns(slices.Values(read), from, start, end)
}
