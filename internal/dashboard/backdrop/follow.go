package backdrop

import (
	"image/color"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/theme"
)

// Bubble Tea passes a terminal's report of its mode on as ultraviolet decodes it.
type (
	SaysDark  = uv.DarkColorSchemeEvent
	SaysLight = uv.LightColorSchemeEvent
)

type mode uint8

const (
	modeUnsaid mode = iota
	modeDark
	modeLight
)

func modeIn(report tea.Msg) mode {
	switch report.(type) {
	case SaysDark:
		return modeDark
	case SaysLight:
		return modeLight
	}
	return modeUnsaid
}

func modeOf(background color.Color) mode {
	if theme.Dark(background) {
		return modeDark
	}
	return modeLight
}

// A terminal answers askMode with a report, and then reports each turn.
const askMode = ansi.SetModeLightDark + ansi.RequestLightDarkReport

// tmux before 3.7 reports each background set in a pane, so a question that sets the
// canvas again draws a report of its own, and each of those another.
const ownReportWithin = time.Second

// question is written whole, so nothing is drawn while the canvas is off.
type question struct {
	bytes string
	// canvas is "" if none is set again.
	canvas string
}

func (q question) String() string {
	return q.bytes
}

// asked is the last question since the screen's first. A zero at is none.
type asked struct {
	at     time.Time
	said   mode
	canvas string
}

// Reported asks for the background again, as a report says only that something changed:
// Ghostty reports the Mac's turn though its own theme stays dark.
func (b Backdrop) Reported(report tea.Msg, now time.Time) (Backdrop, tea.Cmd) {
	if !b.colour {
		return b, nil
	}
	said, last, answer := modeIn(report), b.said, b.modeAsked
	b.said, b.modeAsked = said, false
	// One that answers a resize is from a terminal that has picked the screen up.
	first := last == modeUnsaid && !answer
	noNews := answer && said == last
	ownDoing := said == b.asked.said && now.Sub(b.asked.at) < ownReportWithin
	if first || noNews || ownDoing {
		return b, nil
	}
	return b.askAgain(now)
}

func (b Backdrop) askAgain(now time.Time) (Backdrop, tea.Cmd) {
	b.asked = asked{at: now, said: b.said, canvas: b.canvas}
	return b, tea.Raw(b.pastCanvas())
}

func (b Backdrop) pastCanvas() question {
	switch {
	case !b.set:
		return question{bytes: ansi.RequestBackgroundColor}
	case b.canvas == "":
		return question{bytes: ansi.ResetBackgroundColor + ansi.RequestBackgroundColor}
	default:
		return question{bytes: ansi.ResetBackgroundColor + ansi.RequestBackgroundColor + ansi.SetBackgroundColor(b.canvas), canvas: b.canvas}
	}
}

// Written asks again if the canvas changed before the question was written, as the write
// then set the old one over the new.
func (b Backdrop) Written(msg tea.RawMsg, now time.Time) (Backdrop, tea.Cmd) {
	if q, ok := msg.Msg.(question); !ok || q.canvas == b.canvas {
		return b, nil
	}
	return b.askAgain(now)
}

// An answer that's the canvas, and not in the mode reported, is from a terminal that
// ignored the reset.
func (b Backdrop) answeredAgain(background color.Color) (Backdrop, bool) {
	if background == nil || rgbHex(background) == b.asked.canvas && modeOf(background) != b.asked.said {
		return b, false
	}
	return b.settle(background)
}

const sizeAskedWithin = time.Second

type SizeStood struct{}

// Resized has the mode asked again within sizeAskedWithin, by SizeStood: another terminal,
// never asked to report, may have picked the screen up. The first size is the start's.
func (b Backdrop) Resized(after func(time.Duration, tea.Msg) tea.Cmd) (Backdrop, tea.Cmd) {
	if !b.colour || !b.sized || b.resizing {
		b.sized = true
		return b, nil
	}
	b.resizing = true
	return b, after(sizeAskedWithin, SizeStood{})
}

func (b Backdrop) SizeStood() (Backdrop, tea.Cmd) {
	b.resizing, b.modeAsked = false, true
	return b, tea.Raw(askMode)
}

// TakenBack asks all that Ask did, as PutBack ended the reports, for a screen that
// carries on after it.
func (b Backdrop) TakenBack(now time.Time) (Backdrop, tea.Cmd) {
	if !b.colour {
		return b, nil
	}
	b, _ = b.askAgain(now)
	b.modeAsked = true
	q := b.pastCanvas()
	q.bytes += askMode
	return b, tea.Raw(q)
}

func (b Backdrop) reports() bool {
	return b.said != modeUnsaid
}
