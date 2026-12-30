package watch

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"io"
	"strings"
	"testing"
	"time"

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

func TestATurnWithTheThemesOpenKeepsTheOneShownTillTheyClose(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.typed("t", "down")
	shown := h.drawnIn()
	if shown == "nord" || shown == "tokyo-night-day" {
		t.Fatalf("the page shows %s, want a theme of neither half", shown)
	}
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.drawnOn(shown)

	h.deliver(h.update(tea.KeyPressMsg{Code: tea.KeyEscape})...)
	h.drawnOn("tokyo-night-day")
}

func TestAQuestionTheHighlightMovedUnderIsAskedAgain(t *testing.T) {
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
		t.Errorf("a question written after the highlight moved has %q written, want the canvas now shown set again, %q", again, want)
	}
}

func TestAResizeHasTheTerminalAskedItsModeAgain(t *testing.T) {
	h := reportingHarness(t, dayAndNord)
	h.deliver(tea.WindowSizeMsg{Width: 150, Height: 50})
	if _, ok := h.pending(backdrop.ModeDue{}); ok {
		t.Fatal("the size the dashboard opened at has its mode asked, want it asked at the start alone")
	}
	h.deliver(tea.WindowSizeMsg{Width: 120, Height: 40})
	tm, ok := h.pending(backdrop.ModeDue{})
	if !ok {
		t.Fatal("a resize arms no question")
	}
	if got := writes(h.update(tm.msg)); got != ansi.SetModeLightDark+ansi.RequestLightDarkReport {
		t.Errorf("once that is due, %q is written, want its turns reported and its mode asked", got)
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

// askedTwice closes asked as its output first asks the terminal its mode, and again as it
// next does.
type askedTwice struct {
	lockedBuffer
	asks         int
	asked, again chan struct{}
}

func (o *askedTwice) Write(p []byte) (int, error) {
	n, err := o.lockedBuffer.Write(p)
	for range bytes.Count(p, []byte(ansi.RequestLightDarkReport)) {
		switch o.asks++; o.asks {
		case 1:
			close(o.asked)
		case 2:
			close(o.again)
		}
	}
	return n, err
}

func TestARestartThatFailsLeavesTheBackgroundSetOnATerminalThatNeverReports(t *testing.T) {
	nord, _ := theme.Builtin("nord")
	terminal, _ := theme.Builtin(theme.Terminal)
	tests := []struct {
		name string
		// The dark half is drawn till the terminal answers, late, that it's light.
		pair theme.Pair
		want string
	}{
		{name: "a theme that paints: its canvas", pair: theme.Pair{Light: nord, Dark: nord}, want: "#2e3440"},
		{name: "one that doesn't, after one that does: the background found", pair: theme.Pair{Light: terminal, Dark: nord}, want: "#fafafa"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TEA_TRACE", "")
			t.Setenv("TEA_DEBUG", "")
			rig := newUpgradeRig(t)
			rig.upgrade(t)
			rig.health = router.Health{PID: 4242, Version: newVersion}
			rig.hold = make(chan struct{})
			cfg := themedConfig()
			cfg.Pair, cfg.Upgrade = tt.pair, rig.config()
			cfg.After = func(_ time.Duration, msg tea.Msg) tea.Cmd {
				if _, ok := msg.(backdrop.Unanswered); ok {
					return func() tea.Msg { return msg }
				}
				return nil
			}
			out := &askedTwice{asked: make(chan struct{}), again: make(chan struct{})}
			var atExec string
			rig.atExec = func() { atExec = out.String() }
			late := make(chan struct{})
			filter := func(_ tea.Model, msg tea.Msg) tea.Msg {
				switch msg.(type) {
				case backdrop.Unanswered:
					close(late)
				case tea.BackgroundColorMsg:
					close(rig.hold)
				}
				return msg
			}
			in, typing := io.Pipe()
			t.Cleanup(func() { _ = typing.Close() })
			go func() {
				<-late
				<-out.asked
				_, _ = io.WriteString(typing, "\x1b]11;rgb:fafa/fafa/fafa\x07")
				<-out.again
				// The reader from before the restart still waits on the pipe, and may take one.
				for range 2 {
					_, _ = io.WriteString(typing, "q")
				}
			}()
			// Only a screen that never asks again takes this long.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()

			if err := run(ctx, cfg, out, func() {}, tea.WithInput(in), tea.WithoutSignals(), tea.WithFilter(filter)); err != nil {
				t.Fatalf("run() error = %v", err)
			}
			after := strings.TrimPrefix(out.String(), atExec)
			carriedOn, _, _ := strings.Cut(after, ansi.ResetBackgroundColor)
			if want := ansi.SetBackgroundColor(tt.want); atExec == "" || !strings.Contains(carriedOn, want) || !strings.Contains(carriedOn, ansi.RequestLightDarkReport) {
				t.Errorf("once the restart failed, %q is written before the background is next reset, want it set, %q, and the mode asked", carriedOn, want)
			}
		})
	}
}
