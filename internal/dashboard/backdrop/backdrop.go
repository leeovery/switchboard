// Package backdrop asks the terminal its background, sets it to the theme's
// canvas where the theme paints one, and puts it back.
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

// Ask asks by OSC 11, and after theme.AnswerWithin delivers Unanswered. The
// screen stays blank till one or the other, so it never flashes the wrong theme.
func Ask(after func(time.Duration, tea.Msg) tea.Cmd) tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, after(theme.AnswerWithin, Unanswered{}))
}

type Backdrop struct {
	settled bool
	// heard: the terminal may answer after Unanswered.
	heard bool
	// A terminal that didn't say is taken for dark.
	dark bool
	// original is nil where the terminal didn't say, or said a canvas of the screen's
	// own.
	original color.Color
	set      bool
}

func (b Backdrop) Settled() bool {
	return b.settled
}

// A background that's a canvas the screen paints may be left from an exit it
// couldn't catch, so it's never set back: OSC 111 resets instead. Only the first
// answer counts.
func (b Backdrop) Answered(background color.Color, pair theme.Pair) (Backdrop, bool) {
	if b.heard {
		return b, false
	}
	painted := paintedBy(background, pair)
	b.heard, b.original = true, background
	if painted {
		b.original = nil
	}
	logger.Debug("terminal background", "answered", background != nil, "painted", painted, "late", b.settled)
	return b.settle(theme.Dark(background))
}

func (b Backdrop) NoAnswer() (Backdrop, bool) {
	if b.settled {
		return b, false
	}
	return b.settle(theme.Dark(nil))
}

func (b Backdrop) settle(dark bool) (Backdrop, bool) {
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
	b.set = b.set || t.Paints()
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
	return b.original
}

func (b Backdrop) PutBack(w io.Writer) {
	switch {
	case !b.set:
		return
	case b.original == nil:
		_, _ = io.WriteString(w, ansi.ResetBackgroundColor)
	default:
		_, _ = io.WriteString(w, ansi.SetBackgroundColor(rgbHex(b.original)))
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
