package watch

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/theme"
)

var (
	lightBackground = color.RGBA{R: 0xFA, G: 0xFA, B: 0xFA, A: 0xff}
	darkBackground  = color.RGBA{R: 0x1A, G: 0x1B, B: 0x26, A: 0xff}
)

func TestTheScreenWaitsForTheTerminalToSayWhatItsBackgroundIs(t *testing.T) {
	h, _ := themedHarness(t, theme.Choice{})
	h.start()

	if got := h.model.View(); got.Content != "" || got.BackgroundColor != nil {
		t.Errorf("before the terminal says its background, the screen is %q on %v, want it blank, the background left as it is", got.Content, got.BackgroundColor)
	}
	tm, ok := h.pending(backdrop.Unanswered{})
	if !ok || tm.delay != theme.AnswerWithin {
		t.Fatalf("no wait armed for the terminal to say its background in %v", theme.AnswerWithin)
	}
	h.deliver(tea.BackgroundColorMsg{Color: darkBackground})
	if got := h.view(); !strings.Contains(got, "USAGE") {
		t.Errorf("once the terminal says its background, the screen is\n%s\nwant the dashboard", got)
	}
}

func TestTheThemeIsChosenByTheTerminalsBackground(t *testing.T) {
	tests := []struct {
		name   string
		choice theme.Choice
		// nil for a terminal that says nothing in time.
		answer color.Color
		want   string
	}{
		{name: "the starters on a dark terminal", answer: darkBackground, want: "tokyo-night"},
		{name: "the starters on a light terminal", answer: lightBackground, want: "tokyo-night-day"},
		{name: "the starters where the terminal doesn't say: dark", want: "tokyo-night"},
		{name: "a pair on a light terminal", choice: theme.Choice{Light: "exchange", Dark: "amber"}, answer: lightBackground, want: "exchange"},
		{name: "one theme, whatever the background", choice: theme.One("amber"), answer: lightBackground, want: "amber"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := themedHarness(t, tt.choice)
			h.start()
			h.answer(tt.answer)

			if got := h.drawnIn(); got != tt.want {
				t.Errorf("drawn in %s, want %s", got, tt.want)
			}
		})
	}
}

func TestALateAnswerIsTakenAsTheBackgroundFound(t *testing.T) {
	tests := []struct {
		name   string
		answer color.Color
		want   string
	}{
		{name: "the other half: the screen drawn in it", answer: lightBackground, want: "tokyo-night-day"},
		{name: "the same half", answer: darkBackground, want: "tokyo-night"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := themedHarness(t, theme.Choice{})
			h.start()
			h.answer(nil)
			h.deliver(tea.BackgroundColorMsg{Color: tt.answer})

			if got := h.drawnIn(); got != tt.want {
				t.Errorf("an answer after the dashboard was drawn has it drawn in %s, want %s", got, tt.want)
			}
			if got := hexOf(h.model.View().BackgroundColor); got != hexOf(h.model.showing.Colour(theme.Canvas)) {
				t.Errorf("the terminal's background is set to %s, want the canvas of the theme it's drawn in", got)
			}
			var out strings.Builder
			h.model.backdrop.PutBack(&out)
			if want := ansi.ResetModeLightDark + ansi.SetBackgroundColor(strings.ToLower(hexOf(tt.answer))); out.String() != want {
				t.Errorf("putting the background back writes %q, want %q, the one the terminal said, asked before the canvas was set", out.String(), want)
			}
		})
	}
}

func TestOnlyTheAnswerToTheOneQuestionIsTaken(t *testing.T) {
	h, _ := settledThemedHarness(t, theme.Choice{})
	h.deliver(tea.BackgroundColorMsg{Color: lightBackground})

	if got := h.drawnIn(); got != "tokyo-night" {
		t.Errorf("a second report of the background has the screen drawn in %s, want tokyo-night still", got)
	}
	var out strings.Builder
	h.model.backdrop.PutBack(&out)
	if want := ansi.ResetModeLightDark + ansi.SetBackgroundColor(strings.ToLower(hexOf(darkBackground))); out.String() != want {
		t.Errorf("putting the background back writes %q, want the first answer's, %q", out.String(), want)
	}
}

func TestTheWaitRunningOutAfterALightAnswerKeepsItLight(t *testing.T) {
	h, _ := themedHarness(t, theme.Choice{})
	h.start()
	h.deliver(tea.BackgroundColorMsg{Color: lightBackground})
	tm, ok := h.pending(backdrop.Unanswered{})
	if !ok {
		t.Fatal("no wait armed for the terminal's background")
	}
	h.fire(tm)

	if got := h.drawnIn(); got != "tokyo-night-day" {
		t.Errorf("the wait running out after a light answer has the screen drawn in %s, want tokyo-night-day still", got)
	}
}

func TestACanvasOfTheDashboardsOwnIsNeverSetBack(t *testing.T) {
	night, _ := theme.Builtin("tokyo-night")
	day, _ := theme.Builtin("tokyo-night-day")
	lake := lakeTheme(t)
	tests := []struct {
		name   string
		choice theme.Choice
		answer color.Color
		want   string
	}{
		{name: "the dark starter's", answer: night.Colour(theme.Canvas), want: "tokyo-night"},
		{name: "the light starter's", answer: day.Colour(theme.Canvas), want: "tokyo-night-day"},
		{name: "a built-in's not chosen", choice: theme.One("amber"), answer: day.Colour(theme.Canvas), want: "amber"},
		{name: "the theme in force's", choice: theme.One("lake"), answer: lake.Colour(theme.Canvas), want: "lake"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, themes := themedHarness(t, tt.choice)
			themes.listing.Entries = append(themes.listing.Entries, theme.Entry{Name: "lake", Slug: "lake", Theme: lake})
			h.model.pair = themes.listing.Pair(tt.choice)
			h.start()
			h.answer(tt.answer)

			if got := h.drawnIn(); got != tt.want {
				t.Errorf("drawn in %s, want %s, the half of the pair as dark as the colour said", got, tt.want)
			}
			var out strings.Builder
			h.model.backdrop.PutBack(&out)
			if want := ansi.ResetModeLightDark + ansi.ResetBackgroundColor; out.String() != want {
				t.Errorf("putting the background back writes %q, want it reset, %q, never set back to the canvas, maybe an exit's the dashboard couldn't catch", out.String(), want)
			}
		})
	}
}

func TestALightProfileLikeTokyoNightDaysCanvasIsDrawnLight(t *testing.T) {
	day, _ := theme.Builtin("tokyo-night-day")
	h, _ := themedHarness(t, theme.Choice{})
	h.start()
	h.answer(day.Colour(theme.Canvas))

	if got := h.drawnIn(); got != "tokyo-night-day" {
		t.Errorf("a light terminal whose background is tokyo-night-day's canvas is drawn in %s, want the light half, tokyo-night-day", got)
	}
}

func TestATerminalThemeShownMidwayPutsBackTheBackgroundFound(t *testing.T) {
	tests := []struct {
		name   string
		answer color.Color
		want   string
	}{
		{name: "the terminal said its background: that, set again", answer: darkBackground, want: hexOf(darkBackground)},
		{name: "the terminal didn't say: reset", want: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := themedHarness(t, theme.Choice{Dark: "nord"})
			h.start()
			h.answer(tt.answer)
			h.typed("t")
			h.highlight("terminal")

			if got := hexOf(h.model.View().BackgroundColor); got != tt.want {
				t.Errorf("shown the terminal's theme, the terminal's background is set to %s, want %s", got, tt.want)
			}
		})
	}
}

func TestTheCanvasIsPaintedOnEveryCellAndSetAsTheBackground(t *testing.T) {
	for _, size := range []Size{{Width: 150, Height: 50}, {Width: 120, Height: 4}} {
		h, _ := themedHarness(t, theme.One("nord"))
		h.source.doc = document(three()...)
		h.update(tea.WindowSizeMsg{Width: size.Width, Height: size.Height})
		h.start()
		h.answer(darkBackground)

		view := h.model.View()
		if got := hexOf(view.BackgroundColor); got != "#2E3440" {
			t.Errorf("at %d×%d, the terminal's background is set to %s, want nord's canvas, #2E3440", size.Width, size.Height, got)
		}
		lines := strings.Split(view.Content, "\n")
		if len(lines) != size.Height {
			t.Errorf("at %d×%d, the screen is %d lines, want the terminal's %d", size.Width, size.Height, len(lines), size.Height)
		}
		for i, line := range lines {
			if got := ansi.StringWidth(line); got != size.Width {
				t.Errorf("at %d×%d, line %d is %d cells wide, want the terminal's %d", size.Width, size.Height, i, got, size.Width)
			}
			if !strings.Contains(line, "48;2;46;52;64") {
				t.Errorf("at %d×%d, line %d isn't on the canvas: %q", size.Width, size.Height, i, line)
			}
		}
	}
}

func TestTheTerminalThemeLeavesTheBackgroundAlone(t *testing.T) {
	h, _ := themedHarness(t, theme.One(theme.Terminal))
	h.start()
	h.answer(darkBackground)

	if view := h.model.View(); view.BackgroundColor != nil || strings.Contains(view.Content, "48;") {
		t.Errorf("in the terminal's theme, the background is set to %v, the screen %q, want neither painted", view.BackgroundColor, view.Content)
	}
	var out strings.Builder
	h.model.backdrop.PutBack(&out)
	if out.String() != ansi.ResetModeLightDark {
		t.Errorf("in the terminal's theme, putting the background back writes %q, want the reports ended, %q, the background never set", out.String(), ansi.ResetModeLightDark)
	}
}

func TestNoColour(t *testing.T) {
	h := newHarness(t, calm())
	h.start()

	if _, asked := h.pending(backdrop.Unanswered{}); asked {
		t.Error("without colour, the terminal is asked its background, want nothing asked")
	}
	view := h.model.View()
	if view.BackgroundColor != nil {
		t.Errorf("without colour, the terminal's background is set to %v, want it left as it is", view.BackgroundColor)
	}
	if strings.Contains(view.Content, "38;") || strings.Contains(view.Content, "48;") {
		t.Errorf("without colour, the screen is in colour:\n%q", view.Content)
	}
	if !strings.Contains(view.Content, "\x1b[1m") {
		t.Error("without colour, nothing is bold, want state told by bold where colour told it")
	}
	h.typed("t")
	if h.model.open != nothingOpen {
		t.Error("without colour, t opened the themes, want it to do nothing")
	}
}

func themedHarness(t *testing.T, choice theme.Choice) (*harness, *fakeThemes) {
	t.Helper()
	return themedHarnessOf(t, choice, func(*Config) {})
}

func themedHarnessOf(t *testing.T, choice theme.Choice, with func(*Config)) (*harness, *fakeThemes) {
	t.Helper()
	themes := &fakeThemes{listing: listing(), prefs: theme.Prefs{Choice: choice}}
	h := &harness{t: t, clock: &fakeClock{now: start}, source: &fakeSource{doc: calm()}, notifier: &fakeNotifier{}}
	cfg := Config{
		Source: h.source, Notifier: h.notifier, Notifications: notifications, Now: h.clock.Now, After: h.arm, Await: h.await, Interval: interval, Policy: policy,
		Size: Size{Width: 150, Height: 50}, Choice: choice, Pair: themes.listing.Pair(choice), Themes: themes, Prefs: themes,
		Ledger: h.emptyLedger(), Readings: readings.Empty{}, Events: events.Empty{},
	}
	with(&cfg)
	h.model = New(t.Context(), cfg)
	return h, themes
}

func settledThemedHarness(t *testing.T, choice theme.Choice) (*harness, *fakeThemes) {
	t.Helper()
	h, themes := themedHarness(t, choice)
	h.start()
	h.answer(darkBackground)
	return h, themes
}

// nil has it say nothing in time.
func (h *harness) answer(background color.Color) {
	h.t.Helper()
	if background != nil {
		h.deliver(tea.BackgroundColorMsg{Color: background})
		return
	}
	tm, ok := h.pending(backdrop.Unanswered{})
	if !ok {
		h.t.Fatal("no wait armed for the terminal's background")
	}
	h.fire(tm)
}

// highlight moves to a theme from above or below, whichever it is.
func (h *harness) highlight(slug string) {
	h.t.Helper()
	card := h.model.themes.card
	key := "down"
	if slices.IndexFunc(card.rows, func(e theme.Entry) bool { return e.Slug == slug }) < card.cursor {
		key = "up"
	}
	for range card.rows {
		if h.drawnIn() == slug {
			return
		}
		h.typed(key)
	}
	h.t.Fatalf("%s never reached %s, the screen in %s", key, slug, h.drawnIn())
}

func (h *harness) themesUp() bool {
	return h.model.open == themesOpen
}

func (h *harness) drawnIn() string {
	return h.model.showing.Slug
}

// Delivers what each key sends back.
func (h *harness) typed(keys ...string) {
	h.t.Helper()
	for _, key := range keys {
		h.deliver(h.press(key)...)
	}
}

// Nord, but for its canvas, #102030.
func lakeTheme(t *testing.T) theme.Theme {
	t.Helper()
	nord, _ := theme.Builtin("nord")
	var file strings.Builder
	for tok := theme.TextPrimary; tok <= theme.TextOnAttention; tok++ {
		colour := hexOf(nord.Colour(tok))
		if tok == theme.Canvas {
			colour = "#102030"
		}
		fmt.Fprintf(&file, "%s = %s\n", tok, colour)
	}
	lake, err := theme.Parse("lake", []byte(file.String()))
	if err != nil {
		t.Fatal(err)
	}
	return lake
}

func listing() theme.Listing {
	var l theme.Listing
	for _, b := range theme.Builtins() {
		l.Entries = append(l.Entries, theme.Entry{Name: b.Slug, Slug: b.Slug, Theme: b})
	}
	broken := theme.Entry{Name: "broken", Slug: "broken", Problem: &theme.Problem{Reason: "bad colour", Detail: "canvas = slate"}}
	l.Entries = append(l.Entries, broken)
	return l
}

// Another dashboard may change prefs. err fails an update, and unread a read.
type fakeThemes struct {
	unread  error
	listing theme.Listing
	lists   int
	prefs   theme.Prefs
	kept    []theme.Choice
	err     error
}

func (f *fakeThemes) List() theme.Listing {
	f.lists++
	return f.listing
}

func (f *fakeThemes) Chosen() (theme.Choice, error) {
	if f.unread != nil {
		return theme.Choice{}, f.unread
	}
	return f.prefs.Choice, nil
}

func (f *fakeThemes) Update(change func(*theme.Prefs)) error {
	if f.err != nil {
		return f.err
	}
	was := f.prefs.Choice
	change(&f.prefs)
	if f.prefs.Choice != was {
		f.kept = append(f.kept, f.prefs.Choice)
	}
	return nil
}

func quits(msgs []tea.Msg) bool {
	return slices.Contains(msgs, tea.Msg(tea.QuitMsg{}))
}

func hexOf(c color.Color) string {
	if c == nil {
		return "none"
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
}
