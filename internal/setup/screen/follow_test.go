package screen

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

func unansweredHarness(t *testing.T, pair theme.Pair) *harness {
	t.Helper()
	h := newHarness(t, dashboard.SetupSkill)
	cfg := h.config(dashboard.SetupSkill)
	cfg.Pair = &pair
	h.model = New(t.Context(), cfg)
	t.Cleanup(h.model.jobs.wait)
	h.start()
	return h
}

func colouredHarness(t *testing.T, pair theme.Pair) *harness {
	t.Helper()
	h := unansweredHarness(t, pair)
	h.deliver(tea.BackgroundColorMsg{Color: color.RGBA{R: 0x1A, G: 0x1B, B: 0x26, A: 0xff}}, backdrop.SaysDark{})
	return h
}

func writes(msgs []tea.Msg) string {
	var wrote strings.Builder
	for _, msg := range msgs {
		if raw, ok := msg.(tea.RawMsg); ok {
			fmt.Fprint(&wrote, raw.Msg)
		}
	}
	return wrote.String()
}

func dayAndNord(t *testing.T) theme.Pair {
	t.Helper()
	day, ok := theme.Builtin("tokyo-night-day")
	if !ok {
		t.Fatal("no built-in theme tokyo-night-day")
	}
	return theme.Pair{Light: day, Dark: nord(t).Dark}
}

func TestATurnOfTheTerminalRedrawsTheScreenInTheOtherHalf(t *testing.T) {
	pair := dayAndNord(t)
	h := colouredHarness(t, pair)
	if asked := writes(h.update(backdrop.SaysLight{})); !strings.Contains(asked, ansi.RequestBackgroundColor) {
		t.Fatalf("a report writes %q, want the background asked", asked)
	}
	h.deliver(tea.BackgroundColorMsg{Color: color.RGBA{R: 0xFA, G: 0xFA, B: 0xFA, A: 0xff}})

	if got, want := h.model.View().BackgroundColor, pair.Light.Colour(theme.Canvas); got != want || h.model.showing.Slug != pair.Light.Slug {
		t.Errorf("once the terminal turned light, the screen is drawn in %s on %v, want %s on %v", h.model.showing.Slug, got, pair.Light.Slug, want)
	}
}

func TestACanvasLeftBehindIsAskedPastWhereTheTerminalSaysTheOtherMode(t *testing.T) {
	pair := dayAndNord(t)
	h := unansweredHarness(t, pair)
	h.deliver(backdrop.SaysLight{})
	left := tea.BackgroundColorMsg{Color: pair.Dark.Colour(theme.Canvas)}
	if got, want := writes(h.update(left)), ansi.ResetBackgroundColor+ansi.RequestBackgroundColor; got != want {
		t.Fatalf("a dark canvas found in a terminal that says it's light has %q written, want it asked past, %q", got, want)
	}
	h.deliver(tea.BackgroundColorMsg{Color: color.White})

	if got := h.model.showing.Slug; got != pair.Light.Slug {
		t.Errorf("once the terminal's own background is known, the screen is drawn in %s, want %s", got, pair.Light.Slug)
	}
}

func TestAQuestionTheScreenTurnedUnderIsAskedAgain(t *testing.T) {
	pair := dayAndNord(t)
	h := colouredHarness(t, pair)
	question := h.update(backdrop.SaysLight{})
	h.deliver(tea.BackgroundColorMsg{Color: color.White})

	var again string
	for _, msg := range question {
		again += writes(h.update(msg))
	}
	if want := ansi.SetBackgroundColor("#e1e2e7"); !strings.HasSuffix(again, want) {
		t.Errorf("a question written after the screen turned has %q written, want the canvas now shown set again, %q", again, want)
	}
}

func TestAResizeHasTheTerminalAskedItsModeAgain(t *testing.T) {
	h := colouredHarness(t, dayAndNord(t))
	due := timer{delay: time.Second, msg: backdrop.ModeDue{}}
	h.update(tea.WindowSizeMsg{Width: 160, Height: 37})
	if slices.Contains(h.timers, due) {
		t.Fatal("the size the screen opened at has its mode asked, want it asked at the start alone")
	}
	h.update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !slices.Contains(h.timers, due) {
		t.Fatalf("a resize arms %+v, want the mode asked a second on", h.timers)
	}
	if got := writes(h.update(due.msg)); got != ansi.SetModeLightDark+ansi.RequestLightDarkReport {
		t.Errorf("once that is due, %q is written, want its turns reported and its mode asked", got)
	}
}
