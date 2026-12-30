package backdrop_test

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/theme"
)

const (
	asksBackground = "\x1b]11;?\x07"
	asksMode       = "\x1b[?2031h\x1b[?996n"
	endReports     = "\x1b[?2031l"
	reset          = "\x1b]111\x07"
)

var opened = time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)

// following is a screen drawn on a terminal, on a clock the test moves.
type following struct {
	t    *testing.T
	b    backdrop.Backdrop
	pair theme.Pair
	now  time.Time
	// armed is every wait asked for.
	armed []time.Duration
}

func followed(t *testing.T, background color.Color) *following {
	t.Helper()
	f := &following{t: t, b: backdrop.New(), pair: defaultPair(t), now: opened}
	f.b, _ = settle(f.b, background, f.pair)
	f.b, _ = f.b.DrawInForce(f.pair)
	return f
}

// reporting is one that has answered what mode it's in, as the screen opened.
func reporting(t *testing.T, background color.Color) *following {
	t.Helper()
	f := followed(t, background)
	report := tea.Msg(backdrop.SaysDark{})
	if !theme.Dark(background) {
		report = backdrop.SaysLight{}
	}
	if got := f.reported(report); got != "" {
		t.Fatalf("the answer to the first question of its mode has %q written, want nothing: it tells of no turn", got)
	}
	f.now = f.now.Add(time.Hour)
	return f
}

func (f *following) reported(report tea.Msg) string {
	return written(f.report(report))
}

func (f *following) report(report tea.Msg) tea.Cmd {
	var asks tea.Cmd
	f.b, asks = f.b.Reported(report, f.now)
	return asks
}

// handedOn has Bubble Tea hand a write back once it's made.
func (f *following) handedOn(asks tea.Cmd) string {
	f.t.Helper()
	raw, ok := asks().(tea.RawMsg)
	if !ok {
		f.t.Fatalf("asking sends %#v, want a write", raw)
	}
	var again tea.Cmd
	f.b, again = f.b.Written(raw, f.now)
	return written(again)
}

func (f *following) answered(background color.Color) (afresh bool) {
	afresh, _ = f.answeredAsking(background)
	return afresh
}

func (f *following) answeredAsking(background color.Color) (afresh bool, asks string) {
	var again tea.Cmd
	f.b, afresh, again = f.b.Answered(background, f.pair, f.now)
	if afresh {
		f.b, _ = f.b.DrawInForce(f.pair)
	}
	return afresh, written(again)
}

func (f *following) resized() {
	f.b, _ = f.b.Resized(func(d time.Duration, msg tea.Msg) tea.Cmd {
		if msg != (backdrop.ModeDue{}) {
			f.t.Errorf("a resize arms %#v, want ModeDue", msg)
		}
		f.armed = append(f.armed, d)
		return nil
	})
}

func (f *following) modeDue() string {
	var asks tea.Cmd
	f.b, asks = f.b.AskMode()
	return written(asks)
}

func written(cmd tea.Cmd) string {
	if cmd == nil {
		return ""
	}
	if raw, ok := cmd().(tea.RawMsg); ok {
		return fmt.Sprint(raw.Msg)
	}
	return ""
}

func past(t theme.Theme) string {
	return reset + asksBackground + ansi.SetBackgroundColor(hex(t.Colour(theme.Canvas)))
}

func TestAReportHasTheBackgroundAskedPastTheCanvasAndTheAnswerTurnsTheScreen(t *testing.T) {
	pair := defaultPair(t)
	tests := []struct {
		name     string
		was, now color.Color
		report   tea.Msg
		from, to theme.Theme
	}{
		{name: "to light", was: darkBackground, now: lightBackground, report: backdrop.SaysLight{}, from: pair.Dark, to: pair.Light},
		{name: "to dark", was: lightBackground, now: darkBackground, report: backdrop.SaysDark{}, from: pair.Light, to: pair.Dark},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := reporting(t, tt.was)

			if got, want := f.reported(tt.report), past(tt.from); got != want {
				t.Errorf("a report writes %q, want its background asked past the canvas, %q", got, want)
			}
			if got := inForce(f.b, pair); got != tt.from.Slug {
				t.Errorf("before the answer, %s is in force, want %s still", got, tt.from.Slug)
			}
			if !f.answered(tt.now) || inForce(f.b, pair) != tt.to.Slug {
				t.Errorf("once answered, %s is in force, want the screen drawn afresh in %s", inForce(f.b, pair), tt.to.Slug)
			}
		})
	}
}

func TestAReportThatChangesNothingLeavesTheScreen(t *testing.T) {
	tests := []struct {
		name string
		was  color.Color
		// answer is nil if it couldn't be read.
		answer color.Color
	}{
		{name: "a terminal dark whatever the system is", was: darkBackground, answer: darkBackground},
		{name: "a light one whose answer can't be read", was: lightBackground},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := reporting(t, tt.was)
			was := inForce(f.b, f.pair)
			f.reported(backdrop.SaysLight{})

			if f.answered(tt.answer) || inForce(f.b, f.pair) != was {
				t.Errorf("the screen is to be drawn afresh in %s, want it left in %s", inForce(f.b, f.pair), was)
			}
		})
	}
}

func TestAnAnswerThatsTheCanvasIsTheTerminalsOnlyInTheModeItReported(t *testing.T) {
	pair := defaultPair(t)
	tests := []struct {
		name   string
		report tea.Msg
		want   theme.Theme
	}{
		{name: "the other mode: the terminal ignored the reset", report: backdrop.SaysDark{}, want: pair.Dark},
		{name: "the mode reported: its own is the same colour", report: backdrop.SaysLight{}, want: pair.Light},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := reporting(t, darkBackground)
			f.b = f.b.DrawIn(pair.Light)
			f.reported(tt.report)
			f.answered(pair.Light.Colour(theme.Canvas))

			if got := inForce(f.b, pair); got != tt.want.Slug {
				t.Errorf("a report of %T answered with the light canvas shown puts %s in force, want %s", tt.report, got, tt.want.Slug)
			}
		})
	}
}

func TestAnAnswerThatsACanvasNotShownIsTheTerminals(t *testing.T) {
	f := reporting(t, darkBackground)
	f.reported(backdrop.SaysLight{})

	if !f.answered(f.pair.Light.Colour(theme.Canvas)) || inForce(f.b, f.pair) != f.pair.Light.Slug {
		t.Errorf("a terminal turned to the light half's own background is drawn in %s, want %s", inForce(f.b, f.pair), f.pair.Light.Slug)
	}
}

func TestAThemeThatPaintsNoCanvasIsAskedPastNothing(t *testing.T) {
	terminal, _ := theme.Builtin(theme.Terminal)
	pair := theme.Pair{Light: terminal, Dark: terminal}
	tests := []struct {
		name  string
		drawn []theme.Theme
		want  string
	}{
		{name: "nothing ever painted: the background as it is", want: asksBackground},
		{name: "after one that painted: its canvas off", drawn: []theme.Theme{defaultPair(t).Dark, terminal}, want: reset + asksBackground},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &following{t: t, b: backdrop.New(), pair: pair, now: opened}
			f.answered(darkBackground)
			f.reported(backdrop.SaysDark{})
			for _, drawn := range tt.drawn {
				f.b = f.b.DrawIn(drawn)
			}

			asks := f.report(backdrop.SaysLight{})
			if got := written(asks); got != tt.want {
				t.Errorf("a report writes %q, want %q, no canvas set after it", got, tt.want)
			}
			if again := f.handedOn(asks); again != "" {
				t.Errorf("once that's written, %q is, want nothing", again)
			}
		})
	}
}

func TestAQuestionTheCanvasChangedUnderIsAskedAgain(t *testing.T) {
	pair := defaultPair(t)
	terminal, _ := theme.Builtin(theme.Terminal)
	tests := []struct {
		name     string
		from, to theme.Theme
		want     string
	}{
		{name: "to another canvas", from: pair.Dark, to: pair.Light, want: past(pair.Light)},
		{name: "to none", from: pair.Dark, to: terminal, want: reset + asksBackground},
		{name: "from none", from: terminal, to: pair.Light, want: past(pair.Light)},
		{name: "to the same one", from: pair.Dark, to: pair.Dark},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := reporting(t, darkBackground)
			f.b = f.b.DrawIn(tt.from)
			asks := f.report(backdrop.SaysLight{})
			f.b = f.b.DrawIn(tt.to)

			if got := f.handedOn(asks); got != tt.want {
				t.Errorf("a question written after the screen moved from %s to %s has %q written, want %q", tt.from.Slug, tt.to.Slug, got, tt.want)
			}
		})
	}
}

func TestAWriteThatsNoQuestionIsPassedOver(t *testing.T) {
	f := reporting(t, darkBackground)
	if got := f.handedOn(tea.Raw(asksMode)); got != "" {
		t.Errorf("a write that sets no canvas has %q written after it, want nothing", got)
	}
}

func TestAQuestionsOwnReportIsPassedOver(t *testing.T) {
	tests := []struct {
		name   string
		second tea.Msg
		after  time.Duration
		asks   bool
	}{
		{name: "the same within a second", second: backdrop.SaysLight{}, after: time.Second - time.Millisecond},
		{name: "the same a second on", second: backdrop.SaysLight{}, after: time.Second, asks: true},
		{name: "the other within a second", second: backdrop.SaysDark{}, after: time.Millisecond, asks: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := reporting(t, darkBackground)
			f.reported(backdrop.SaysLight{})
			f.now = f.now.Add(tt.after)

			if got := f.reported(tt.second); (got != "") != tt.asks {
				t.Errorf("a second report %v after a question writes %q, want it to ask: %v", tt.after, got, tt.asks)
			}
		})
	}
}

func TestAResizeHasTheTerminalAskedToReportOnceASecond(t *testing.T) {
	f := reporting(t, darkBackground)
	f.resized()
	if len(f.armed) > 0 {
		t.Fatalf("the size the screen opened at arms %v, want nothing: it was asked at the start", f.armed)
	}
	for range 5 {
		f.resized()
	}
	if want := []time.Duration{time.Second}; !slices.Equal(f.armed, want) {
		t.Fatalf("a drag arms %v, want one question, a second on, %v", f.armed, want)
	}
	if got := f.modeDue(); got != asksMode {
		t.Errorf("a second on, %q is written, want %q", got, asksMode)
	}
	if f.resized(); len(f.armed) != 2 {
		t.Errorf("a change after the question arms %d in all, want 2: one after the last change, always", len(f.armed))
	}
}

func TestTheAnswerToAResizeIsNewsOnlyIfItSaysTheOtherMode(t *testing.T) {
	tests := []struct {
		name   string
		answer tea.Msg
		asks   bool
	}{
		{name: "the mode last said", answer: backdrop.SaysDark{}},
		{name: "the other, as from another terminal", answer: backdrop.SaysLight{}, asks: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := reporting(t, darkBackground)
			f.modeDue()

			if got := f.reported(tt.answer); (got != "") != tt.asks {
				t.Errorf("the answer writes %q, want the background asked: %v", got, tt.asks)
			}
			f.now = f.now.Add(time.Hour)
			if got := f.reported(tt.answer); got == "" {
				t.Error("the report after the answer writes nothing, want the background asked, as of any report")
			}
		})
	}
}

func TestTheAnswerToTheStartsQuestionIsNoNewsWhateverItSays(t *testing.T) {
	f := followed(t, darkBackground)
	if got := f.reported(backdrop.SaysLight{}); got != "" {
		t.Errorf("a dark terminal under a light system writes %q as the screen starts, want nothing: its background was asked with it", got)
	}
}

func TestAFirstReportThatAnswersAResizeIsNews(t *testing.T) {
	f := followed(t, darkBackground)
	f.modeDue()

	if got, want := f.reported(backdrop.SaysLight{}), past(f.pair.Dark); got != want {
		t.Errorf("a terminal's first report, as it's asked after a resize, writes %q, want its background asked, %q: it picked the screen up from another", got, want)
	}
}

func TestAResizeRecoversATurnWhoseAnswerWasLost(t *testing.T) {
	f := reporting(t, darkBackground)
	f.reported(backdrop.SaysLight{})
	f.now = f.now.Add(time.Minute)
	f.modeDue()

	if got, want := f.reported(backdrop.SaysLight{}), past(f.pair.Dark); got != want {
		t.Errorf("still drawn dark, a terminal that says it's light as it's asked writes %q, want its background asked, %q", got, want)
	}
	if !f.answered(lightBackground) || inForce(f.b, f.pair) != f.pair.Light.Slug {
		t.Errorf("once answered, %s is in force, want %s", inForce(f.b, f.pair), f.pair.Light.Slug)
	}
}

func TestATerminalThatHasNeverReportedIsAskedOnlyItsModeOnceTakenBack(t *testing.T) {
	terminal, _ := theme.Builtin(theme.Terminal)
	tests := []struct {
		name  string
		drawn []theme.Theme
	}{
		{name: "a theme that paints in force"},
		{name: "one that doesn't, after one that does", drawn: []theme.Theme{terminal}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := followed(t, darkBackground)
			for _, drawn := range tt.drawn {
				f.b = f.b.DrawIn(drawn)
			}

			_, asks := f.b.TakenBack(f.now)
			if got := written(asks); got != asksMode {
				t.Errorf("TakenBack() writes %q, want only its mode asked, %q: a reset would lose a background set over the profile's", got, asksMode)
			}
		})
	}
}

func TestATerminalThatReportsGetsItsOwnBackgroundBackAndNeverTheOneFound(t *testing.T) {
	terminal, _ := theme.Builtin(theme.Terminal)
	tests := []struct {
		name string
		f    *following
		want string
		// back is the background set as the screen moves on to a theme that paints none.
		back color.Color
	}{
		{name: "one that reports", f: reporting(t, darkBackground), want: endReports + reset},
		{name: "one that never has", f: followed(t, darkBackground), want: endReports + ansi.SetBackgroundColor(hex(darkBackground)), back: darkBackground},
		{name: "one that never has, nor said its background", f: followed(t, nil), want: endReports + reset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := putBack(tt.f.b); got != tt.want {
				t.Errorf("PutBack() writes %q, want %q", got, tt.want)
			}
			if got := tt.f.b.DrawIn(terminal).Background(dashboard.Screen(terminal)); hexOrNone(got) != hexOrNone(tt.back) {
				t.Errorf("shown a theme that paints none, the background is set to %s, want %s", hexOrNone(got), hexOrNone(tt.back))
			}
		})
	}
}

func TestTheReportsEndThoughTheTerminalHasYetToAnswer(t *testing.T) {
	if got := putBack(backdrop.New()); got != endReports {
		t.Errorf("PutBack() before any answer writes %q, want the reports ended, %q", got, endReports)
	}
}

func TestAScreenThatCarriesOnAfterGivingTheTerminalBackAsksAllAgain(t *testing.T) {
	f := reporting(t, darkBackground)
	var asks tea.Cmd
	f.b, asks = f.b.TakenBack(f.now)

	if got, want := written(asks), past(f.pair.Dark)+asksMode; got != want {
		t.Errorf("TakenBack() writes %q, want its background asked past the canvas, its turns reported and its mode asked, %q", got, want)
	}
	if got := f.handedOn(asks); got != "" {
		t.Errorf("once that's written, %q is, want nothing", got)
	}
	if got := f.reported(backdrop.SaysDark{}); got != "" {
		t.Errorf("the answer of its mode writes %q, want nothing: it's no turn", got)
	}
	if !f.answered(lightBackground) || inForce(f.b, f.pair) != f.pair.Light.Slug {
		t.Errorf("a terminal that turned light meanwhile is drawn in %s, want %s", inForce(f.b, f.pair), f.pair.Light.Slug)
	}
}

func TestWithoutColourNothingIsAskedOrWritten(t *testing.T) {
	f := &following{t: t, now: opened}
	for _, report := range []tea.Msg{backdrop.SaysDark{}, backdrop.SaysLight{}} {
		if got := f.reported(report); got != "" {
			t.Errorf("a report of %T writes %q, want nothing", report, got)
		}
	}
	f.resized()
	f.resized()
	if len(f.armed) > 0 {
		t.Errorf("a resize arms %v, want nothing", f.armed)
	}
	if _, asks := f.b.TakenBack(f.now); asks != nil {
		t.Errorf("TakenBack() writes %q, want nothing", written(asks))
	}
	if got := putBack(f.b); got != "" {
		t.Errorf("PutBack() writes %q, want nothing", got)
	}
}

func TestACanvasLeftBehindIsAskedPastWhereTheTerminalSaysTheOtherMode(t *testing.T) {
	pair := defaultPair(t)
	nord, _ := theme.Builtin("nord")
	terminal, _ := theme.Builtin(theme.Terminal)
	left := nord.Colour(theme.Canvas)
	tests := []struct {
		name string
		pair theme.Pair
		// own is the terminal's once what's left is reset.
		own  color.Color
		want string
	}{
		{name: "one light under it", pair: pair, own: lightBackground, want: pair.Light.Slug},
		{name: "one whose own it is, drawn in another", pair: pair, own: left, want: pair.Dark.Slug},
		{name: "one whose own it is, drawn in it", pair: theme.Pair{Light: pair.Light, Dark: nord}, own: left, want: "nord"},
		{name: "drawn in one that paints nothing", pair: theme.Pair{Light: pair.Light, Dark: terminal}, own: lightBackground, want: pair.Light.Slug},
	}
	for _, tt := range tests {
		for _, reportFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, its report first: %v", tt.name, reportFirst), func(t *testing.T) {
				f := &following{t: t, b: backdrop.New(), pair: tt.pair, now: opened}
				var asks string
				if reportFirst {
					if got := f.reported(backdrop.SaysLight{}); got != "" {
						t.Fatalf("a report before any background writes %q, want nothing", got)
					}
					_, asks = f.answeredAsking(left)
					if f.b.Settled() {
						t.Error("what's left settles the screen, want it blank till the terminal's own is known")
					}
				} else {
					f.answered(left)
					asks = f.reported(backdrop.SaysLight{})
				}
				if !strings.HasPrefix(asks, reset+asksBackground) {
					t.Fatalf("%q is written, want the background asked past what's left, %q", asks, reset+asksBackground)
				}
				f.answered(tt.own)
				if got := inForce(f.b, tt.pair); !f.b.Settled() || got != tt.want {
					t.Errorf("once answered, settled: %v, %s is in force, want %s", f.b.Settled(), got, tt.want)
				}
			})
		}
	}
}

func TestACanvasFoundIsTakenAtItsWordWhereTheTerminalSaysTheSameMode(t *testing.T) {
	nord, _ := theme.Builtin("nord")
	for _, reportFirst := range []bool{false, true} {
		f := &following{t: t, b: backdrop.New(), pair: defaultPair(t), now: opened}
		var asks, reported string
		if reportFirst {
			reported = f.reported(backdrop.SaysDark{})
		}
		_, asks = f.answeredAsking(nord.Colour(theme.Canvas))
		if !reportFirst {
			reported = f.reported(backdrop.SaysDark{})
		}
		if asks+reported != "" || !f.b.Settled() || !f.b.Dark() {
			t.Errorf("its report first: %v, %q is written, settled: %v, dark: %v; want nothing, settled dark", reportFirst, asks+reported, f.b.Settled(), f.b.Dark())
		}
	}
}
