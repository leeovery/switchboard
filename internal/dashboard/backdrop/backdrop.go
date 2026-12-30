// Package backdrop asks the terminal its background, sets it to the theme's
// canvas where the theme paints one, follows the terminal between light and dark,
// and puts it back.
package backdrop

import (
	"fmt"
	"image/color"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/theme"
)

var logger = logs.For("backdrop")

type Unanswered struct{}

// Ask asks for the background and the mode, and after theme.AnswerWithin delivers
// Unanswered. The screen stays blank till one or the other, so it never flashes the
// wrong theme. It's one write, as an answer that comes once the screen has gone is
// typed at the shell.
func Ask(after func(time.Duration, tea.Msg) tea.Cmd) tea.Cmd {
	return tea.Batch(tea.Raw(ansi.RequestBackgroundColor+modeQuestion), after(theme.AnswerWithin, Unanswered{}))
}

// A zero Backdrop is a screen's without colour, which asks and writes nothing.
type Backdrop struct {
	colour  bool
	settled bool
	// heard: the terminal may answer after Unanswered.
	heard bool
	// A terminal that didn't say is taken for dark.
	dark bool
	// original is nil where the terminal didn't say, or said a canvas of the screen's
	// own.
	original color.Color
	set      bool
	// canvas is the one drawn in now, "" for none.
	canvas string
	// said is modeUnsaid for a terminal that has never reported. modeAsked has its next
	// report an answer, no news by itself.
	said      mode
	modeAsked bool
	asked     asked
	sized     bool
	resizing  bool
}

func New() Backdrop {
	return Backdrop{colour: true}
}

func (b Backdrop) Settled() bool {
	return b.settled
}

func (b Backdrop) Dark() bool {
	return b.dark
}

// Said: the terminal has said the mode drawn for, so it's no guess.
func (b Backdrop) Said() bool {
	return b.heard || b.said == modeWhen(b.dark)
}

// A background that's a canvas the screen paints may be left from an exit it
// couldn't catch, so it's never set back: OSC 111 resets instead. Only the first
// answer counts, unless it's been asked again since.
func (b Backdrop) Answered(background color.Color, pair theme.Pair) (Backdrop, bool) {
	switch {
	case !b.asked.at.IsZero():
		return b.answeredAgain(background)
	case b.heard:
		return b, false
	}
	painted := paintedBy(background, pair)
	b.heard, b.original = true, background
	if painted {
		b.original = nil
	}
	logger.Debug("terminal background", "answered", background != nil, "painted", painted, "late", b.settled)
	return b.settle(background)
}

func (b Backdrop) NoAnswer() (Backdrop, bool) {
	if b.settled {
		return b, false
	}
	return b.settle(nil)
}

func (b Backdrop) settle(background color.Color) (Backdrop, bool) {
	dark := theme.Dark(background)
	if b.settled && b.dark == dark {
		return b, false
	}
	b.settled, b.dark = true, dark
	return b, true
}

func (b Backdrop) inForce(pair theme.Pair) theme.Theme {
	return pair.For(b.dark)
}

func (b Backdrop) DrawIn(t theme.Theme) Backdrop {
	b.set, b.canvas = b.set || t.Paints(), ""
	if t.Paints() {
		b.canvas = rgbHex(t.Colour(theme.Canvas))
	}
	return b
}

func (b Backdrop) DrawInForce(pair theme.Pair) (Backdrop, theme.Theme) {
	t := b.inForce(pair)
	return b.DrawIn(t), t
}

// Once the screen has set its own, it sets the original back and not nil: Bubble
// Tea writes nil as OSC 111, which restores the profile's own, not one set since.
func (b Backdrop) Background(look dashboard.Look) color.Color {
	if canvas := look.Canvas(); canvas != nil || !b.set {
		return canvas
	}
	return b.found()
}

// A terminal that reports gets its own back, by OSC 111: a colour set would stay over it
// at the next turn.
func (b Backdrop) found() color.Color {
	if b.reports() {
		return nil
	}
	return b.original
}

// PutBack ends the reports too, or the next would be typed at the shell.
func (b Backdrop) PutBack(w io.Writer) {
	if b.colour {
		_, _ = io.WriteString(w, ansi.ResetModeLightDark+b.restored())
	}
}

func (b Backdrop) restored() string {
	switch found := b.found(); {
	case !b.set:
		return ""
	case found == nil:
		return ansi.ResetBackgroundColor
	default:
		return ansi.SetBackgroundColor(rgbHex(found))
	}
}

func paintedBy(background color.Color, pair theme.Pair) bool {
	if background == nil {
		return false
	}
	for _, t := range append(theme.Builtins(), pair.Light, pair.Dark) {
		if canvas := t.Colour(theme.Canvas); canvas != nil && rgbHex(canvas) == rgbHex(background) {
			return true
		}
	}
	return false
}

func rgbHex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}
