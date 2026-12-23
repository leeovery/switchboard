package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func TestATracesCellsFillEighthsOfItsRowsToItsScale(t *testing.T) {
	// Two rows are 16 eighths: a request a minute fills two, at a scale of 8.
	cells := []float64{0, 0.25, 1, 0.75, 4, 6, 8, 20}
	c := newCanvas(len(cells), 2)
	Frame{Look: Screen(builtin(t, "nord")), TraceScale: 8}.drawCells(c, cells, bounds{width: len(cells), rows: 2}, false)
	fill, lane := traceInks(false)
	full := cell{glyph: " ", ink: ink{on: fill.hue()}}
	tests := []struct {
		name     string
		col      int
		top, bot cell
	}{
		{name: "empty: its lane, ▁ on the bottom row", col: 0, top: blank, bot: cell{glyph: traceLane, ink: lane}},
		{name: "half an eighth, rounding to the even none: empty", col: 1, top: blank, bot: cell{glyph: traceLane, ink: lane}},
		{name: "two eighths", col: 2, top: blank, bot: cell{glyph: levels[2], ink: fill}},
		{name: "an eighth and a half, rounding to the even two", col: 3, top: blank, bot: cell{glyph: levels[2], ink: fill}},
		{name: "a row's eight: full, its colour behind it", col: 4, top: blank, bot: full},
		{name: "twelve: a full cell, four eighths on top", col: 5, top: cell{glyph: levels[4], ink: fill}, bot: full},
		{name: "the scale: both rows full", col: 6, top: full, bot: full},
		{name: "past the scale: no fuller", col: 7, top: full, bot: full},
	}
	for _, tt := range tests {
		if got := *c.at(tt.col, 0); got != tt.top {
			t.Errorf("%s: top row %+v, want %+v", tt.name, got, tt.top)
		}
		if got := *c.at(tt.col, 1); got != tt.bot {
			t.Errorf("%s: bottom row %+v, want %+v", tt.name, got, tt.bot)
		}
	}
}

func TestATraceIsDrawnInTheFramesColours(t *testing.T) {
	nord := Screen(builtin(t, "nord"))
	tests := []struct {
		name        string
		faded       bool
		fill, empty shade
	}{
		{name: "in the pool", fill: shade{r: 112, g: 139, b: 167, set: true}, empty: shade{r: 76, g: 86, b: 106, set: true}},
		{name: "out of the pool", faded: true, fill: shade{r: 69, g: 82, b: 100, set: true}, empty: shade{r: 56, g: 64, b: 79, set: true}},
	}
	for _, tt := range tests {
		c := newCanvas(3, 1)
		Frame{Look: nord, TraceScale: 8}.drawCells(c, []float64{8, 4, 0}, bounds{width: 3, rows: 1}, tt.faded)
		cells := screenOf(t, c.rows(nord))[0]
		if got := cells[0].bg; !got.near(tt.fill) {
			t.Errorf("%s: a full cell is on %s, want %s", tt.name, got, tt.fill)
		}
		if got := cells[1].fg; !got.near(tt.fill) || cells[1].glyph != '▄' {
			t.Errorf("%s: half a cell is %s, want ▄ in %s", tt.name, cells[1], tt.fill)
		}
		if got := cells[2].fg; !got.near(tt.empty) || cells[2].glyph != '▁' {
			t.Errorf("%s: an empty cell is %s, want ▁ in %s", tt.name, cells[2], tt.empty)
		}
	}
}

func TestWithoutBlendingATracesFullCellIsABlock(t *testing.T) {
	c := newCanvas(1, 1)
	Frame{Look: NoColour(), TraceScale: 8}.drawCells(c, []float64{8}, bounds{width: 1, rows: 1}, false)
	if got := c.at(0, 0).glyph; got != levels[8] {
		t.Errorf("a full cell is %q, want %q", got, levels[8])
	}
}

func TestATracesRateIsBoldUnlessNoneOrOutOfThePool(t *testing.T) {
	tests := []struct {
		n     int
		faded bool
		want  span
	}{
		{n: 15, want: span{"15/min", strongInk}},
		{n: 0, want: span{"0/min", dimInk}},
		{n: 15, faded: true, want: span{"15/min", faintInk}},
	}
	for _, tt := range tests {
		if got := rateOf(tt.n, tt.faded); got != tt.want {
			t.Errorf("rateOf(%d, %t) = %v, want %v", tt.n, tt.faded, got, tt.want)
		}
	}
}

// In a trace 60 cells wide a cell is 30 seconds, and a burst fills the two cells
// whose four samples, the last at the cell's end, all fall in the minute after it.
func tracedWorld() (status.Document, []status.Session, views.Traces) {
	doc, listed := autoRouting()
	var sent []views.Told
	burst := func(session, account string, n int, at time.Time) {
		for i := range n {
			id := fmt.Sprintf("%s-%s-%s-%d", session, account, at.Format("150405"), i)
			sent = append(sent, views.Told{Request: id, Session: session, Account: account, Sent: at})
		}
	}
	burst("personal-0", "personal", 4, tracedClock(14, 30, 1))
	burst("personal-0", "personal", 2, tracedClock(14, 41, 31))
	burst("side-0", "side", 16, tracedClock(14, 41, 31))
	for _, account := range []string{"personal", "side"} {
		burst("side-1", account, 12, tracedClock(14, 20, 1))
		burst("gone", account, 15, tracedClock(14, 15, 1))
	}
	return doc, listed, views.Traces{}.Told(sent, routedAt)
}

func tracedClock(hour, minute, second int) time.Time {
	return time.Date(2026, 10, 1, hour, minute, second, 0, time.UTC)
}

// The cell of the 30 seconds from t is 59 − (14:42:00 − t) ÷ 30s.
func tracedCells(filled map[int]int) []int {
	cells := make([]int, 60)
	for i, eighths := range filled {
		cells[i] = eighths
	}
	return cells
}

func tracedOf(c *canvas, x, width int, rows ...int) []int {
	filled := make([]int, width)
	for i := range filled {
		for _, y := range rows {
			here, eighths := c.at(x+i, y), 0
			switch {
			case here.ink.on != (hue{}):
				eighths = 8
			case here.ink.token == theme.AccentKey:
				eighths = max(slices.Index(levels[:], here.glyph), 0)
			}
			filled[i] += eighths
			if eighths < 8 {
				break
			}
		}
	}
	return filled
}

func routingOf(laid []planned) planned {
	for _, p := range laid {
		if p.Section == SectionRouting {
			return p
		}
	}
	return planned{}
}

func TestAFramesTracesDrawItsRequestsAMinuteToItsScale(t *testing.T) {
	doc, listed, traces := tracedWorld()
	tests := []struct {
		name  string
		scale float64
		// Each trace is two rows of eighths.
		traces map[string][]int
	}{
		{
			name: "live, scaled to side's busiest, 16 a minute: an eighth a request a minute",
			traces: map[string][]int{
				"work":     tracedCells(nil),
				"personal": tracedCells(map[int]int{5: 15, 6: 15, 15: 12, 16: 12, 35: 4, 36: 4, 58: 2, 59: 2}),
				"side":     tracedCells(map[int]int{5: 15, 6: 15, 15: 12, 16: 12, 58: 16, 59: 16}),
			},
		},
		{
			name: "pinned at 32: an eighth two requests a minute", scale: 32,
			traces: map[string][]int{
				"work":     tracedCells(nil),
				"personal": tracedCells(map[int]int{5: 8, 6: 8, 15: 6, 16: 6, 35: 2, 36: 2, 58: 1, 59: 1}),
				"side":     tracedCells(map[int]int{5: 8, 6: 8, 15: 6, 16: 6, 58: 8, 59: 8}),
			},
		},
	}
	rates := map[string]span{"work": {"0/min", dimInk}, "personal": {"2/min", strongInk}, "side": {"16/min", strongInk}}
	for _, tt := range tests {
		f := frameOf(171, 40)
		f.Look, f.Sections, f.Sessions, f.Traces, f.TraceScale = Screen(builtin(t, "nord")), SectionsNamed([]string{"routing"}), listed, traces, tt.scale
		c := newCanvas(f.Width, f.Height)
		f.view(c, doc, routedAt)
		body := routingOf(f.laidOut(doc, routedAt, f.top())).body
		columns := f.routingColumns(f.Moment(doc, routedAt))
		for i, a := range doc.Accounts {
			rows := columns.accountRows(i, len(doc.Accounts), body)
			if len(rows) != 2 {
				t.Fatalf("%s: %s's trace is %d rows, want 2", tt.name, a.ID, len(rows))
			}
			if got := tracedOf(c, columns.trace, columns.traceCells, rows[1], rows[0]); !slices.Equal(got, tt.traces[a.ID]) {
				t.Errorf("%s: %s's trace fills\n%v\nwant\n%v", tt.name, a.ID, got, tt.traces[a.ID])
			}
			rate, end := rates[a.ID], c.at(f.Width-1, rows[1])
			if got := rowOf(c, rows[1]); !strings.HasSuffix(got, " "+rate.text) || end.ink != rate.ink {
				t.Errorf("%s: %s's last row ends %q, its last cell %+v; want %q in %+v", tt.name, a.ID, got[len(got)-8:], *end, rate.text, rate.ink)
			}
		}
	}
}

func TestATraceUnderASlideOverKeepsNowsEndAndItsRate(t *testing.T) {
	doc, listed, traces := tracedWorld()
	tests := []struct {
		name  string
		width int
		shown Sections
		by    By
		scale float64
	}{
		{name: "ROUTING, two rows an account", width: 160, shown: SectionsNamed([]string{"routing"}), scale: 16},
		{name: "ROUTING two rows an account", width: 80, shown: SectionsNamed([]string{"routing"}), scale: 16},
		{name: "beside USAGE's blocks", width: 160, shown: SectionsNamed([]string{"usage", "routing"}), by: ByAccount, scale: 18},
		{name: "SESSIONS", width: 160, shown: SectionsNamed([]string{"sessions"}), scale: 16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := frameOf(tt.width, 60)
			f.Sections, f.By, f.Sessions, f.Traces = tt.shown, tt.by, listed, traces
			covered := f
			covered.Covered = PickerWidth(tt.width)
			whole, under := f.overviewDrawn(doc, routedAt), covered.overviewDrawn(doc, routedAt)
			if len(*under.traces) == 0 || len(*under.traces) != len(*whole.traces) {
				t.Fatalf("it draws %d traces under the slide-over, want as many as without it, %d", len(*under.traces), len(*whole.traces))
			}
			edge := tt.width - covered.Covered
			for i, w := range *whole.traces {
				u := (*under.traces)[i]
				if u.at.x != w.at.x || u.at.width != w.at.width-covered.Covered || !slices.Equal(u.cells, w.cells[covered.Covered:]) {
					t.Errorf("trace %d is %d cells from column %d, %v; want its newest %d of %v, from column %d", i, u.at.width, u.at.x, u.cells, w.at.width-covered.Covered, w.cells, w.at.x)
				}
				rate := rowOf(under, u.at.y+u.at.rows-1)
				if !strings.HasSuffix(rate, "/min") || ansi.StringWidth(rate) != edge {
					t.Errorf("trace %d's last row reads %q, want its rate ending at the slide-over's edge, column %d", i, rate, edge)
				}
			}
			if got := covered.traceScale(*under.traces); got != tt.scale {
				t.Errorf("scaled to %v, want %v, the busiest of the columns that show", got, tt.scale)
			}
		})
	}
}

func TestARateNeverMovesOntoTheWordsBeforeItsTrace(t *testing.T) {
	doc, listed, traces := tracedWorld()
	for _, tc := range []struct {
		name   string
		height int
		shown  Sections
	}{
		{name: "ROUTING and SESSIONS", height: 37, shown: SectionsNamed([]string{"usage", "routing", "sessions"})},
		{name: "ROUTING alone", height: 60, shown: SectionsNamed([]string{"routing"})},
	} {
		for width := 100; width <= 130; width++ {
			t.Run(fmt.Sprintf("%s at %d columns", tc.name, width), func(t *testing.T) {
				f := frameOf(width, tc.height)
				f.Sections, f.Sessions, f.Traces = tc.shown, listed, traces
				covered := f
				covered.Covered = PickerWidth(width)
				whole, under := f.overviewDrawn(doc, routedAt), covered.overviewDrawn(doc, routedAt)
				starts := map[int]int{}
				for _, tr := range *under.traces {
					for y := tr.at.y; y < tr.at.y+tr.at.rows; y++ {
						starts[y] = tr.at.x
					}
				}
				for y := range whole.height() {
					before := width
					if x, ok := starts[y]; ok {
						before = x
					}
					// A trace's top row can be blank in the newest cells, which the slide-over leaves.
					cut := func(c *canvas) string { return strings.TrimRight(ansi.Truncate(rowOf(c, y), before, ""), " ") }
					if got, want := cut(under), cut(whole); got != want {
						t.Errorf("row %d reads %q before column %d under the slide-over, want %q", y, got, before, want)
					}
				}
			})
		}
	}
}

func pageScale(f Frame, doc status.Document) float64 {
	return f.traceScale(*f.overviewDrawn(doc, routedAt).traces)
}

// 14:32:15 is 15 seconds into a 40-second slice, so a trace 45 cells wide tops out
// at ¾ of n, and one 60 wide at n.
func burst(session, account string, n int) views.Traces {
	sent := make([]views.Told, n)
	for i := range sent {
		sent[i] = views.Told{Request: fmt.Sprintf("%s-%d", session, i), Session: session, Account: account, Sent: tracedClock(14, 32, 15)}
	}
	return views.Traces{}.Told(sent, routedAt)
}

func TestEveryTraceOnScreenSharesTheBusiestColumnAsItsScale(t *testing.T) {
	doc, listed, traces := tracedWorld()
	quiet := views.Traces{}.Told([]views.Told{{Request: "a", Session: "personal-0", Account: "personal", Sent: tracedClock(14, 30, 1)}}, routedAt)
	routingAndSessions := SectionsNamed([]string{"routing", "sessions"})
	tests := []struct {
		name          string
		width, height int
		shown         Sections
		by            By
		quiet         bool
		want          float64
	}{
		{name: "ROUTING's accounts', side's newest", width: 160, height: 60, shown: SectionsNamed([]string{"routing"}), want: 16},
		{name: "and the running sessions', side-1's, on two accounts at once, never gone's", width: 160, height: 60, shown: routingAndSessions, want: 24},
		{name: "the sessions' alone, ROUTING hidden", width: 160, height: 60, shown: SectionsNamed([]string{"sessions"}), want: 24},
		{name: "two rows a session, where SESSIONS draws no trace: ROUTING's alone", width: 80, height: 60, shown: routingAndSessions, want: 16},
		{name: "beside USAGE's blocks, the pool's, its accounts' summed", width: 160, height: 60, by: ByAccount, want: 30},
		{name: "SESSIONS folded, its rows run short: ROUTING's alone", width: 160, height: 16, shown: routingAndSessions, want: 16},
		{name: "ROUTING folded too: none, the least", width: 160, height: 11, shown: routingAndSessions, want: leastScale},
		{name: "with no trace shown, the least", width: 160, height: 60, shown: SectionsNamed([]string{"usage"}), want: leastScale},
		{name: "a quiet page, never less than 8", width: 160, height: 60, shown: SectionsNamed([]string{"routing"}), quiet: true, want: leastScale},
	}
	for _, tt := range tests {
		f := frameOf(tt.width, tt.height)
		f.Sections, f.By, f.Sessions, f.Traces = tt.shown, tt.by, listed, traces
		if tt.quiet {
			f.Traces = quiet
		}
		if got := pageScale(f, doc); got != tt.want {
			t.Errorf("%s: scaled to %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestBesideUSAGEsBlocksTheScaleIsTheBusiestColumnAtTheWidthTheTracesAreDrawn(t *testing.T) {
	doc, listed := autoRouting()
	f := frameOf(160, 60)
	f.By, f.Sessions, f.Traces = ByAccount, listed, burst("side-0", "side", 16)
	if x := f.overviewBlock(doc, routedAt).besideAt(); f.Width-traceTail-x != 45 {
		t.Fatalf("the traces beside USAGE's blocks are %d cells, want 45", f.Width-traceTail-x)
	}
	view := f.overviewDrawn(doc, routedAt)
	if got := f.traceScale(*view.traces); got != 12 {
		t.Errorf("scaled to %v, want 12, side's busiest column 45 cells wide, not 16, as 60 cells wide", got)
	}
	fullest := 0
	for _, tr := range *view.traces {
		fullest = max(fullest, slices.Max(tracedOf(view, tr.at.x, len(tr.cells), tr.at.y)))
	}
	if fullest != 8 {
		t.Errorf("the fullest column beside the blocks fills %d eighths of its row, want 8", fullest)
	}
}

func TestABusyAccountScrolledOutOfUSAGEDoesNotSetTheScale(t *testing.T) {
	doc, listed := autoRouting()
	doc.Pin = status.Pin{Accounts: []string{"personal", "side"}}
	doc = doc.WorkedOut(claudeLike)
	// Work sends 40 at once, a busiest column of 30 at 45 cells wide. At 20 rows USAGE
	// scrolls far enough to take work's block out of view.
	f := frameOf(160, 20)
	f.By, f.Sessions, f.Traces = ByAccount, listed, burst("work-0", "work", 40)
	most := f.Scrolling(doc, routedAt).Most
	if most == 0 {
		t.Fatal("USAGE scrolls nowhere, want it to scroll past work's block")
	}
	tests := []struct {
		name   string
		scroll int
		want   float64
	}{
		{name: "work in view", want: 30},
		{name: "work scrolled out of view", scroll: most, want: leastScale},
	}
	for _, tt := range tests {
		f.Scroll = tt.scroll
		if got := pageScale(f, doc); got != tt.want {
			t.Errorf("%s: scaled to %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestASessionPastSESSIONSMoreRowDoesNotSetTheScale(t *testing.T) {
	doc, listed, traces := tracedWorld()
	f := Frame{Width: 160, Height: 40, View: Overview, Sessions: listed, Traces: traces}
	// Two rows show side-0, 16 at its busiest, and count side-1, 24, among the rest.
	c := holdingTraces(newCanvas(f.Width, 2))
	f.sessionsSection(doc, routedAt).draw(c, bounds{width: f.Width, rows: 2})
	if got := f.traceScale(*c.traces); got != 16 {
		t.Errorf("scaled to %v, want 16: the session shown", got)
	}
}

func TestAPinnedScaleStandsAndADirectDrawIsPaintedAtTheLeast(t *testing.T) {
	doc, listed, traces := tracedWorld()
	for _, pinned := range []float64{4, 32} {
		f := frameOf(160, 60)
		f.Sections, f.Sessions, f.Traces, f.TraceScale = SectionsNamed([]string{"routing", "sessions"}), listed, traces, pinned
		if got := pageScale(f, doc); got != pinned {
			t.Errorf("pinned at %v, scaled to %v", pinned, got)
		}
	}
	// 16 a minute fills two rows at the least scale, 8, and is clipped there.
	c := newCanvas(2, 2)
	Frame{}.drawCells(c, []float64{16, 4}, bounds{width: 2, rows: 2}, false)
	if got := tracedOf(c, 0, 2, 1, 0); !slices.Equal(got, []int{16, 8}) {
		t.Errorf("drawn straight onto a canvas, a trace fills %v eighths, want [16 8]", got)
	}
}

func (rc routingColumns) accountRows(i, a int, body bounds) []int {
	if rc.oneRow && !routingSized(a, body) {
		return []int{body.y + i}
	}
	return []int{body.y + 3*i, body.y + 3*i + 1}
}
