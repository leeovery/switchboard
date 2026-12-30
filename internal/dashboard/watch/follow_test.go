package watch

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/theme"
)

var dayAndNord = theme.Choice{Light: "tokyo-night-day", Dark: "nord"}

func reportingHarness(t *testing.T, choice theme.Choice) *harness {
	t.Helper()
	h, _ := settledThemedHarness(t, choice)
	h.deliver(backdrop.SaysDark{})
	return h
}

// turned has the terminal report a turn and answer what the report has it asked.
func (h *harness) turned(report tea.Msg, background color.Color) {
	h.t.Helper()
	if asked := writes(h.update(report)); !strings.Contains(asked, ansi.RequestBackgroundColor) {
		h.t.Fatalf("a report of %T writes %q, want the background asked", report, asked)
	}
	h.deliver(tea.BackgroundColorMsg{Color: background})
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

func (h *harness) drawnOn(want string) {
	h.t.Helper()
	built, _ := theme.Builtin(want)
	canvas := hexOf(built.Colour(theme.Canvas))
	if got := hexOf(h.model.View().BackgroundColor); h.drawnIn() != want || got != canvas {
		h.t.Errorf("the screen is drawn in %s on %s, want %s on its canvas, %s", h.drawnIn(), got, want, canvas)
	}
}

func TestATurnOfTheTerminalRedrawsTheScreenInTheOtherHalf(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.drawnOn("tokyo-night-day")
	h.turned(backdrop.SaysDark{}, darkBackground)
	h.drawnOn("nord")
}

func TestATurnRedrawsACalmScreenAtOnce(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.leftUntil(start.Add(calmAfter))
	if !h.model.calm(h.clock.now) {
		t.Fatal("the dashboard isn't calm 10 minutes after the last input")
	}
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.drawnOn("tokyo-night-day")
}

func TestATurnLeavesOneThemeChosenAsItIs(t *testing.T) {
	h := reportingHarness(t, theme.One("nord"))
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.drawnOn("nord")
}

func TestATurnWithThePickerOpenKeepsTheThemeItShowsTillItCloses(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.typed("t", "down")
	shown := h.drawnIn()
	if shown == "nord" || shown == "tokyo-night-day" {
		t.Fatalf("the picker shows %s, want a theme of neither half", shown)
	}
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.drawnOn(shown)

	h.deliver(h.update(tea.KeyPressMsg{Code: tea.KeyEscape})...)
	h.drawnOn("tokyo-night-day")
}

func TestAQuestionThePickerMovedUnderIsAskedAgain(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.typed("t")
	question := h.update(backdrop.SaysLight{})
	h.typed("down")

	want := ansi.SetBackgroundColor(strings.ToLower(hexOf(h.model.View().BackgroundColor)))
	var again string
	for _, msg := range question {
		again += writes(h.update(msg))
	}
	if !strings.HasSuffix(again, want) {
		t.Errorf("a question written after the picker moved has %q written, want the canvas now shown set again, %q", again, want)
	}
}

func TestAResizeHasTheTerminalAskedItsModeOnceItStands(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.deliver(tea.WindowSizeMsg{Width: 150, Height: 50})
	if _, ok := h.pending(backdrop.SizeStood{}); ok {
		t.Fatal("the size the dashboard opened at has its mode asked, want it asked at the start alone")
	}
	h.deliver(tea.WindowSizeMsg{Width: 120, Height: 40})
	tm, ok := h.pending(backdrop.SizeStood{})
	if !ok {
		t.Fatal("a resize arms no question")
	}
	if got := writes(h.update(tm.msg)); got != ansi.SetModeLightDark+ansi.RequestLightDarkReport {
		t.Errorf("once the size stands, %q is written, want its turns reported and its mode asked", got)
	}
}

func TestARestartThatFailsAsksTheTerminalAgain(t *testing.T) {
	rig := newUpgradeRig(t)
	rig.holding = true
	h := reportingHarness(t, dayAndNord)
	h.upgradedBy(rig)
	rig.routerOn(h, newVersion)
	rig.health = router.Health{PID: 4242, Version: newVersion}
	rig.upgrade(t)
	h.reread()
	if len(rig.held) != 1 {
		t.Fatalf("%d restarts decided on, want one", len(rig.held))
	}

	asked := writes(h.update(rig.held[0]()))
	for _, want := range []string{ansi.RequestBackgroundColor, ansi.SetModeLightDark, ansi.RequestLightDarkReport} {
		if !strings.Contains(asked, want) {
			t.Errorf("once the restart failed, %q is written, want %q in it: the restart ended the reports", asked, want)
		}
	}
	h.deliver(tea.BackgroundColorMsg{Color: lightBackground})
	h.drawnOn("tokyo-night-day")
}
