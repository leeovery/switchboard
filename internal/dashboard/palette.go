package dashboard

import (
	"image/color"
	"math"
	"unique"

	"charm.land/lipgloss/v2"

	"github.com/leeovery/switchboard/internal/theme"
)

// Look is how a frame is drawn: in a theme's colours, or in none, as NO_COLOR asks. The zero Look
// draws text alone, without escapes.
type Look struct {
	theme theme.Theme
	// What blends are worked out against: the canvas the look paints, or the terminal's own
	// background.
	ground                   color.Color
	styled, coloured, paints bool
}

func Screen(t theme.Theme) Look {
	return Look{theme: t, ground: t.Colour(theme.Canvas), styled: true, coloured: true, paints: t.Paints()}
}

// A nil background, where the terminal gave none, blends against the theme's canvas.
func Print(t theme.Theme, background color.Color) Look {
	if background == nil {
		background = t.Colour(theme.Canvas)
	}
	return Look{theme: t, ground: background, styled: true, coloured: true}
}

func NoColour() Look {
	return Look{styled: true}
}

func (l Look) Canvas() color.Color {
	if !l.paints {
		return nil
	}
	return l.theme.Colour(theme.Canvas)
}

// Blend fades c into the ground, from 0, all c, to 1, all ground. It reports false without colour,
// or in the terminal's own colours, which can't be known.
func (l Look) Blend(c color.Color, amount float64) (color.Color, bool) {
	if !l.blends() || c == nil {
		return nil, false
	}
	return theme.Mix(c, l.ground, amount), true
}

func (l Look) blends() bool {
	return l.coloured && l.theme.Paints()
}

func (l Look) ramp(t float64) color.Color {
	stops := l.theme.Ramp()
	last := len(stops) - 1
	pos := min(max(t, 0), 1) * float64(last)
	if !l.blends() {
		return stops[int(math.Round(pos))]
	}
	i := min(int(pos), last-1)
	return theme.Mix(stops[i], stops[i+1], pos-float64(i))
}

type ink struct {
	token theme.Token
	// From 0, all the colour, to 1, all the colour beneath.
	fade float64
	// From 0, all the colour, to 1, all text.primary.
	glow float64
	ramp bool
	at   float64
	// 1 to 4, or 0 for the colour itself.
	step int
	// The zero hue is the canvas.
	on   hue
	bold bool
	// Faint where the look can't fade it.
	dim    bool
	behind bool
	// Left as it's drawn by a fade, as the heading's clock is behind a card.
	kept bool
	// Held by its handle, a word, as every cell of every frame has an ink.
	mark unique.Handle[mark]
}

const behindFade = 0.8

// turn is in degrees round the wheel. The zero hue is no colour.
type hue struct {
	token theme.Token
	turn  float64
	ramp  bool
	at    float64
	fade  float64
	step  int
}

func (k ink) hue() hue {
	return hue{token: k.token, ramp: k.ramp, at: k.at, fade: k.fade, step: k.step}
}

var (
	dimInk       = ink{token: theme.TextSubtle}
	nameInk      = ink{token: theme.AccentMode, bold: true}
	accentInk    = ink{token: theme.AccentMode}
	borderInk    = ink{token: theme.Border}
	titleInk     = ink{token: theme.TextPrimary, bold: true}
	primaryInk   = ink{token: theme.TextTertiary}
	trackInk     = ink{token: theme.VizTrack}
	paceInk      = ink{token: theme.VizPace}
	reserveInk   = ink{token: theme.VizReserve}
	warningInk   = ink{token: theme.AccentAttention}
	alertInk     = ink{token: theme.AccentAttention, bold: true}
	errorInk     = ink{token: theme.StateDestructive}
	exhaustedInk = ink{token: theme.StateDestructive, bold: true}
	labelInk     = ink{token: theme.TextSubtle, bold: true}
	mutedInk     = ink{token: theme.TextMuted}
	secondaryInk = ink{token: theme.TextSecondary}
	strongInk    = ink{token: theme.TextSecondary, bold: true}
	faintInk     = ink{token: theme.TextFaint}
	positiveInk  = ink{token: theme.StatePositive}
	keyInk       = ink{token: theme.AccentKey, bold: true}
	noteInk      = ink{token: theme.TextSecondary}

	boldPositiveInk = ink{token: theme.StatePositive, bold: true}

	headingInk = ink{token: theme.TextMuted}
)

func (l Look) render(text string, k ink) string {
	fg, bg := l.colour(k), l.surface(k)
	faint, reversed := l.faint(k), l.reversed(k)
	if !l.styled || text == "" || (fg == nil && bg == nil && !k.bold && !faint && !reversed) {
		return text
	}
	style := lipgloss.NewStyle().Bold(k.bold).Faint(faint).Reverse(reversed)
	if fg != nil {
		style = style.Foreground(fg)
	}
	if bg != nil {
		style = style.Background(bg)
	}
	return style.Render(text)
}

func (l Look) faint(k ink) bool {
	return l.coloured && (!k.ramp && l.theme.Faint(k.token) || (k.dim || k.behind) && !l.blends())
}

func (l Look) reversed(k ink) bool {
	return !k.on.ramp && l.reverses(k.on.token) && k.on.fade < 0.5 && !k.behind
}

func (l Look) reverses(tok theme.Token) bool {
	if !l.coloured {
		return l.styled && (tok == theme.BgSelection || tok == theme.TextPrimary)
	}
	return l.theme.Reversed(tok)
}

func (l Look) colour(k ink) color.Color {
	if !l.coloured {
		return nil
	}
	h := k.hue()
	return l.veiled(l.stepped(l.faded(l.glowing(l.written(k), k.glow), h.fade), h.step), k)
}

// A bar on a selected row, drawn with ramp, keeps its own colours.
func (l Look) written(k ink) color.Color {
	if !k.ramp && k.on.token == theme.BgSelection {
		return l.theme.OnSelection(k.token)
	}
	return l.unfaded(k.hue())
}

func (l Look) veiled(c color.Color, k ink) color.Color {
	if !k.behind {
		return c
	}
	return l.faded(c, behindFade)
}

func (l Look) glowing(c color.Color, amount float64) color.Color {
	switch {
	case amount <= 0 || c == nil:
		return c
	case l.blends():
		return theme.Mix(c, l.theme.Colour(theme.TextPrimary), amount)
	case amount >= 0.5:
		return l.theme.Colour(theme.TextPrimary)
	default:
		return c
	}
}

func (l Look) unfaded(h hue) color.Color {
	if h.ramp {
		return l.ramp(h.at)
	}
	c := l.theme.Colour(h.token)
	if h.turn == 0 || c == nil {
		return c
	}
	return theme.Turned(c, h.turn)
}

func (l Look) faded(c color.Color, amount float64) color.Color {
	if blended, ok := l.Blend(c, amount); ok && amount > 0 {
		return blended
	}
	return c
}

func (l Look) surface(k ink) color.Color {
	if !l.coloured {
		return l.Canvas()
	}
	on := l.unfaded(k.on)
	if on == nil || (k.on.fade >= 0.5 || k.behind) && !l.blends() {
		return l.Canvas()
	}
	return l.veiled(l.stepped(l.faded(on, k.on.fade), k.on.step), k)
}
