package dashboard

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func runwayLatelyOf(m status.Moment) []views.Sentence {
	return views.RunwayLately(m, views.EventsSince(time.Time{}, m, time.Time{}, nil))
}

// Beside takes COMING UP's 72 cells and LATELY's 46 in the Overview's columns,
// which 159 columns first hold.
func TestLatelyGoesBesideComingUpFrom159ColumnsElseUnderItElseNowhere(t *testing.T) {
	if got := runwayLatelyLeast(); got != 46 {
		t.Fatalf("LATELY's least is %d cells, want 46: a time of 12, two blanks, a name of 8, ` open again` and two blanks before `23h 59m ago`", got)
	}
	tests := []struct {
		width int
		want  latelyPlace
	}{
		{width: 216, want: latelySideBySide},
		{width: 173, want: latelySideBySide},
		{width: 159, want: latelySideBySide},
		{width: 158, want: latelyStacked},
		{width: 108, want: latelyStacked},
		{width: 73, want: latelyStacked},
		{width: 46, want: latelyStacked},
		{width: 45, want: comingAlone},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			if got := (Frame{Width: tt.width}).latelyPlaceOf(); got != tt.want {
				t.Errorf("at %d columns, LATELY's place is %d, want %d", tt.width, got, tt.want)
			}
		})
	}
}

func TestLatelysColumnIsTheOverviewsBesideComingUpElseTheFramesWidth(t *testing.T) {
	m := latelyMoment(slices.Clone(runwayEvents)...)
	tests := []struct {
		width  int
		place  latelyPlace
		lately flex.Span
		coming []flex.Span
	}{
		{width: 173, place: latelySideBySide, lately: flex.Span{Size: 85}, coming: []flex.Span{{At: 95, Size: 78}}},
		{width: 159, place: latelySideBySide, lately: flex.Span{Size: 78}, coming: []flex.Span{{At: 87, Size: 72}}},
		{width: 158, place: latelyStacked, lately: flex.Span{Size: 158}, coming: []flex.Span{{Size: 77}, {At: 81, Size: 77}}},
		{width: 150, place: latelyStacked, lately: flex.Span{Size: 150}, coming: []flex.Span{{Size: 73}, {At: 77, Size: 73}}},
		{width: 116, place: latelyStacked, lately: flex.Span{Size: 116}, coming: []flex.Span{{Size: 116}}},
		{width: 108, place: latelyStacked, lately: flex.Span{Size: 108}, coming: []flex.Span{{Size: 108}}},
		{width: 73, place: latelyStacked, lately: flex.Span{Size: 73}, coming: []flex.Span{{Size: 73}}},
		{width: 52, place: latelyStacked, lately: flex.Span{Size: 52}, coming: []flex.Span{{Size: 52}}},
		{width: 160, place: comingAlone, coming: []flex.Span{{Size: 78}, {At: 82, Size: 78}}},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := latelyFrame(tt.width, 53, 4, 0)
			f.Runway.Lately = runwayLatelyOf(m)
			coming, lately := f.runwayColumns(runwayFit{place: tt.place, latelyLines: 10})
			if lately != tt.lately || !slices.Equal(coming, tt.coming) {
				t.Errorf("at %d columns, LATELY laid %d, its column is %+v and COMING UP's %+v, want %+v and %+v", tt.width, tt.place, lately, coming, tt.lately, tt.coming)
			}
		})
	}
}

func latelyFrame(width, height, coming, lately int) Frame {
	shown := RunwayShown{Lanes: lanesOf(3), Coming: thingsComing(coming), Lately: make([]views.Sentence, lately)}
	shown.Timeline = shown.TimelineAt(routedAt, time.Monday, width)
	return Frame{Width: width, Height: height, View: Runway, Policy: claudeLike, Runway: shown}
}

func TestLatelyRunsFromItsHeadingToTheBlankRowOverTheLegend(t *testing.T) {
	tests := []struct {
		width int
		place latelyPlace
		row   int
	}{
		{width: 159, place: latelySideBySide, row: 22},
		{width: 158, place: latelyStacked, row: 26},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := latelyFrame(tt.width, 53, 4, 30)
			fit := f.runwayFitted(f.top())
			if fit.place != tt.place || fit.lately != tt.row {
				t.Fatalf("LATELY is laid %d on row %d, want %d on row %d", fit.place, fit.lately, tt.place, tt.row)
			}
			if over := fit.legend - 2; fit.lately+fit.latelyLines != over {
				t.Errorf("LATELY's lines end on row %d, want the row before the blank one over the legend, %d", fit.lately+fit.latelyLines, over)
			}
			if tt.place == latelySideBySide && fit.lately != fit.coming {
				t.Errorf("side by side, LATELY's heading is on row %d, COMING UP's on %d; want them on one", fit.lately, fit.coming)
			}
			if tt.place == latelyStacked && fit.lately != fit.coming+1+fit.lines+1 {
				t.Errorf("stacked, LATELY's heading is on row %d, want a blank row after COMING UP's last, %d", fit.lately, fit.coming+fit.lines+1)
			}
		})
	}
}

func TestStackedLatelyShowsWhereItsHeadingAndTwoLinesFitElseGoesFirst(t *testing.T) {
	const least = 34
	fits := latelyFrame(108, least, 4, 9)
	fit := fits.runwayFitted(fits.top())
	if fit.place != latelyStacked || !fit.draws(fit.lately) || fit.latelyLines != latelyLeastLines || fit.step != runwayRoomy {
		t.Fatalf("at 108 by %d, LATELY is laid %d, drawn %t with %d lines, at step %d; want stacked, its heading and two lines, at the roomiest", least, fit.place, fit.draws(fit.lately), fit.latelyLines, fit.step)
	}
	short := latelyFrame(108, least-1, 4, 9)
	fit = short.runwayFitted(short.top())
	if fit.place != comingAlone || fit.draws(fit.lately) || fit.step != runwayRoomy || fit.lines != 4 {
		t.Errorf("at 108 by %d, LATELY is laid %d, drawn %t, at step %d, COMING UP's %d lines; want COMING UP alone at the roomiest, every line", least-1, fit.place, fit.draws(fit.lately), fit.step, fit.lines)
	}
}

func TestLatelyNeverCostsTheLanesOrComingUpAStep(t *testing.T) {
	for _, width := range []int{150, 158, 160} {
		f := latelyFrame(width, 37, 12, 9)
		f.Runway.Lanes = lanesOf(4)
		fit := f.runwayFitted(f.top())
		if fit.step != runwayRoomy || fit.place != comingAlone || fit.draws(fit.lately) || fit.lines != 6 {
			t.Errorf("at %d by 37, Runway fits at step %d, LATELY laid %d, drawn %t, COMING UP %d rows; want the roomiest, no LATELY, COMING UP's 12 lines in two columns of 6", width, fit.step, fit.place, fit.draws(fit.lately), fit.lines)
		}
	}
	for _, width := range []int{150, 158} {
		f := latelyFrame(width, 45, 12, 9)
		f.Runway.Lanes = lanesOf(4)
		if fit := f.runwayFitted(f.top()); fit.step != runwayRoomy || fit.place != latelyStacked || fit.lines != 6 {
			t.Errorf("at %d by 45, Runway fits at step %d, LATELY laid %d, COMING UP %d rows; want the roomiest, LATELY under COMING UP's 12 lines in two columns of 6", width, fit.step, fit.place, fit.lines)
		}
	}
	f := latelyFrame(160, 45, 12, 9)
	f.Runway.Lanes = lanesOf(4)
	if fit := f.runwayFitted(f.top()); fit.step != runwayRoomy || fit.place != latelySideBySide || fit.lines != 12 {
		t.Errorf("at 160 by 45, Runway fits at step %d, LATELY laid %d, COMING UP %d rows; want the roomiest, LATELY beside COMING UP's 12 lines in one column", fit.step, fit.place, fit.lines)
	}
}

func latelyMoment(events ...status.Event) status.Moment {
	return latelyMomentOf(func(*status.Document) {}, events...)
}

func latelyMomentOf(change func(*status.Document), events ...status.Event) status.Moment {
	doc := framesDoc()
	change(&doc)
	doc = doc.WorkedOut(claudeLike)
	for _, a := range doc.Accounts {
		for i, w := range a.Windows {
			a.Windows[i].Label = claude.WindowLabel(w.Key)
		}
	}
	for i := range events {
		events[i].ID = len(events) - i
	}
	doc.Events = events
	return doc.At(routedAt, claudeLike)
}

var runwayEvents = []status.Event{
	{Kind: status.EventCap, At: routedClock(1, 14, 31), Account: "work", Windows: []string{"5h"}, Count: 3, To: "side", Reserve: 0.05},
	{Kind: status.EventPressure, At: routedClock(1, 13, 4), Account: "personal", Windows: []string{"5h"}, Until: routedClock(1, 13, 50)},
	{Kind: status.EventStarted, At: routedClock(1, 12, 47), Account: "personal", Session: "41e0"},
	{Kind: status.EventRoom, At: time.Date(2026, 9, 30, 23, 58, 0, 0, time.UTC), Account: "personal", Windows: []string{"5h"}},
}

func TestLatelysLinesAreItsAccountEventsWholeOrShortTheirAgoAtTheEnd(t *testing.T) {
	m := latelyMoment(slices.Clone(runwayEvents)...)
	tests := []struct {
		cells int
		want  []string
	}{
		{
			cells: 85, want: []string{
				"14:31      work reached its cap: 3 sessions moved to side                     11m ago",
				"13:04      personal came under pressure: its 5-hour runs out ~13:50        1h 38m ago",
				"Wed 23:58  personal open again: its 5-hour window reset                   14h 44m ago",
			},
		},
		{
			cells: 72, want: []string{
				"14:31      work reached its cap: 3 sessions moved to side        11m ago",
				"13:04      personal under pressure: out ~13:50                1h 38m ago",
				"Wed 23:58  personal open again: its 5-hour window reset      14h 44m ago",
			},
		},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.cells), func(t *testing.T) {
			var got []string
			for _, l := range runwayLatelyLines(m, runwayLatelyOf(m), tt.cells) {
				got = append(got, l.plain())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("LATELY reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestLatelysLineFromAWeekBackSaysItsDate(t *testing.T) {
	weekBack := status.Event{Kind: status.EventLimit, At: time.Date(2026, 9, 24, 15, 0, 0, 0, time.UTC), Account: "side", Windows: []string{"5h"}}
	m := latelyMoment(slices.Concat(runwayEvents[:1], runwayEvents[3:], []status.Event{weekBack})...)
	want := []string{
		"14:31         work reached its cap: 3 sessions moved to side        11m ago",
		"Wed 23:58     personal open again: its 5-hour window reset      14h 44m ago",
		"24 Sep 15:00  side reached its 5-hour limit                      6d 23h ago",
	}
	var got []string
	for _, l := range runwayLatelyLines(m, runwayLatelyOf(m), 75) {
		got = append(got, l.plain())
	}
	if !slices.Equal(got, want) {
		t.Errorf("LATELY reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLatelysLinesAreInkedAsTheDesignSays(t *testing.T) {
	m := latelyMoment(slices.Clone(runwayEvents[:1])...)
	c := newCanvas(72, 1)
	c.line(0, 0, runwayLatelyLines(m, runwayLatelyOf(m), 72)[0])
	for _, tt := range []struct {
		name string
		x    int
		want ink
	}{
		{name: "its time", x: 0, want: secondaryInk},
		{name: "its account", x: 7, want: titleInk},
		{name: "what befell it", x: 12, want: mutedInk},
		{name: "its object", x: 29, want: strongInk},
		{name: "how long ago", x: 71, want: dimInk},
	} {
		if got := c.at(tt.x, 0).ink; got != tt.want {
			t.Errorf("%s, in column %d, %q, is in %+v, want %+v", tt.name, tt.x, c.at(tt.x, 0).glyph, got, tt.want)
		}
	}
}

func TestRunwayDrawsLatelyInItsColumnOrWhyItHasNone(t *testing.T) {
	m := latelyMoment(slices.Clone(runwayEvents)...)
	for _, tt := range []struct {
		name     string
		sentence []views.Sentence
		want     []string
	}{
		{name: "its lines", sentence: runwayLatelyOf(m), want: []string{"LATELY", "14:31      work reached its cap: 3 sessions moved to side                     11m ago"}},
		{name: "none", want: []string{"LATELY", "nothing lately"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := latelyFrame(173, 53, 4, 0)
			f.Runway.Lately = tt.sentence
			fit := f.runwayFitted(f.top())
			c := newCanvas(f.Width, f.Height)
			f.runwayLately(c, f.runwayLaidOut(m, 0, fit))
			for i, want := range tt.want {
				if got := strings.TrimRight(textAt(c, 0, fit.lately+i, 85), " "); got != want {
					t.Errorf("LATELY's row %d reads %q, want %q", i, got, want)
				}
			}
			if got := c.at(0, fit.lately).ink; got != headingInk {
				t.Errorf("LATELY's heading is in %+v, want text.muted", got)
			}
		})
	}
}
