// Package theme is the dashboard's colour: the tokens it draws in, the themes that colour them,
// the choice among themes, and the preferences file that keeps it.
package theme

import (
	"image/color"
	"math"
	"time"
)

// Token is a colour by what it means, never by its hue. The zero Token names no colour.
type Token int

// Every theme file gives the base tokens. A chart's token a file leaves out is worked out from
// them.
const (
	_ Token = iota
	TextPrimary
	TextSecondary
	TextTertiary
	TextMuted
	TextSubtle
	TextFaint
	TextOnSelection
	AccentPrimary
	AccentKey
	AccentMode
	AccentAttention
	StatePositive
	StateDestructive
	Canvas
	BgSelection
	BgAttention
	BgSubtle
	Border
	TextOnAttention
	VizRamp1
	VizRamp2
	VizRamp3
	VizRamp4
	VizTrack
	VizPace
	VizReserve
	// The families are in the version table's order: Opus, Sonnet, Fable, Haiku.
	VizFamily1
	VizFamily2
	VizFamily3
	VizFamily4
	VizVersion1
	VizVersion2
	VizVersion3
	VizVersion4
	VizVersion5
	VizVersion6
	// VizDay0 is a day with nothing on it, then the active days' quarters, the busiest last.
	VizDay0
	VizDay1
	VizDay2
	VizDay3
	VizDay4
	VizAccount1
	VizAccount2
	VizAccount3
	VizAccount4
	tokens
)

const (
	firstBase = TextPrimary
	lastBase  = TextOnAttention
)

var names = [tokens]string{
	TextPrimary:      "text.primary",
	TextSecondary:    "text.secondary",
	TextTertiary:     "text.tertiary",
	TextMuted:        "text.muted",
	TextSubtle:       "text.subtle",
	TextFaint:        "text.faint",
	TextOnSelection:  "text.on-selection",
	AccentPrimary:    "accent.primary",
	AccentKey:        "accent.key",
	AccentMode:       "accent.mode",
	AccentAttention:  "accent.attention",
	StatePositive:    "state.positive",
	StateDestructive: "state.destructive",
	Canvas:           "canvas",
	BgSelection:      "bg.selection",
	BgAttention:      "bg.attention",
	BgSubtle:         "bg.subtle",
	Border:           "border",
	TextOnAttention:  "text.on-attention",
	VizRamp1:         "viz.ramp.1",
	VizRamp2:         "viz.ramp.2",
	VizRamp3:         "viz.ramp.3",
	VizRamp4:         "viz.ramp.4",
	VizTrack:         "viz.track",
	VizPace:          "viz.pace",
	VizReserve:       "viz.reserve",
	VizFamily1:       "viz.family.1",
	VizFamily2:       "viz.family.2",
	VizFamily3:       "viz.family.3",
	VizFamily4:       "viz.family.4",
	VizVersion1:      "viz.version.1",
	VizVersion2:      "viz.version.2",
	VizVersion3:      "viz.version.3",
	VizVersion4:      "viz.version.4",
	VizVersion5:      "viz.version.5",
	VizVersion6:      "viz.version.6",
	VizDay0:          "viz.day.0",
	VizDay1:          "viz.day.1",
	VizDay2:          "viz.day.2",
	VizDay3:          "viz.day.3",
	VizDay4:          "viz.day.4",
	VizAccount1:      "viz.account.1",
	VizAccount2:      "viz.account.2",
	VizAccount3:      "viz.account.3",
	VizAccount4:      "viz.account.4",
}

func (t Token) String() string {
	if t <= 0 || t >= tokens {
		return ""
	}
	return names[t]
}

type Theme struct {
	Slug    string
	colours [tokens]color.Color
	// onSelection holds only the colours that don't read on bg.selection as they are.
	onSelection [tokens]color.Color
	// faint and reversed are only the terminal theme's.
	faint, reversed [tokens]bool
}

// Colour is nil for the zero Token and for what the terminal theme leaves as the terminal has it.
func (t Theme) Colour(tok Token) color.Color {
	if tok <= 0 || tok >= tokens {
		return nil
	}
	return t.colours[tok]
}

// OnSelection is Colour as words are written in it on bg.selection: the bar's colours and the red
// are lightened, or darkened, where they wouldn't read there.
func (t Theme) OnSelection(tok Token) color.Color {
	if c := t.Colour(tok); c == nil || t.onSelection[tok] == nil {
		return c
	}
	return t.onSelection[tok]
}

func (t Theme) Faint(tok Token) bool {
	return tok > 0 && tok < tokens && t.faint[tok]
}

func (t Theme) Reversed(tok Token) bool {
	return tok > 0 && tok < tokens && t.reversed[tok]
}

func (t Theme) Ramp() []color.Color {
	return []color.Color{t.colours[VizRamp1], t.colours[VizRamp2], t.colours[VizRamp3], t.colours[VizRamp4]}
}

// Paints is false for the terminal theme, which leaves the background alone, image or not.
func (t Theme) Paints() bool {
	return t.colours[Canvas] != nil
}

type Mode int

const (
	// AnyMode is the terminal theme's alone, as it paints no canvas.
	AnyMode Mode = iota
	DarkMode
	LightMode
)

func (t Theme) Mode() Mode {
	switch {
	case !t.Paints():
		return AnyMode
	case Dark(t.colours[Canvas]):
		return DarkMode
	default:
		return LightMode
	}
}

// Suits reports whether the theme reads on a terminal with a dark, or light, background.
func (t Theme) Suits(dark bool) bool {
	mode := t.Mode()
	return mode == AnyMode || (mode == DarkMode) == dark
}

func (t *Theme) derive() {
	c := &t.colours
	or := func(tok Token, from color.Color) {
		if c[tok] == nil {
			c[tok] = from
		}
	}
	or(VizRamp1, c[StatePositive])
	or(VizRamp2, c[AccentAttention])
	if c[VizRamp3] == nil {
		c[VizRamp3] = Mix(c[AccentAttention], c[StateDestructive], 0.5)
	}
	or(VizRamp4, c[StateDestructive])
	or(VizTrack, c[BgSubtle])
	or(VizPace, c[TextPrimary])
	or(VizReserve, c[AccentAttention])
	for i, from := range []Token{AccentKey, AccentMode, AccentPrimary, TextTertiary} {
		or(VizFamily1+Token(i), c[from])
	}
	for i, slot := range versionSlots {
		or(VizVersion1+Token(i), t.version(c[slot.family], slot.older))
	}
	or(VizDay0, c[BgSubtle])
	for i, step := range t.Steps(c[AccentKey]) {
		or(VizDay1+Token(i), step)
	}
	for i, from := range []Token{StatePositive, AccentPrimary, AccentKey, TextTertiary} {
		or(VizAccount1+Token(i), c[from])
	}
	if !t.Paints() {
		return
	}
	for _, tok := range []Token{StateDestructive, VizRamp1, VizRamp2, VizRamp3, VizRamp4} {
		if contrast(c[tok], c[BgSelection]) < leastContrast {
			t.onSelection[tok] = readable(c[tok], c[BgSelection])
		}
	}
}

// Matches the shades the ledger's version table assigns each family, a newest one first.
var versionSlots = [...]struct {
	family Token
	older  bool
}{
	{family: VizFamily1},
	{family: VizFamily1, older: true},
	{family: VizFamily2},
	{family: VizFamily2, older: true},
	{family: VizFamily3},
	{family: VizFamily4},
}

const OlderFade = 0.3

func (t Theme) version(family color.Color, older bool) color.Color {
	if !older || !t.Paints() {
		return family
	}
	return Mix(family, t.colours[Canvas], OlderFade)
}

// A theme that blends nothing gets hue at every step, a glyph's density telling them apart.
func (t Theme) Steps(hue color.Color) [4]color.Color {
	if !t.Paints() {
		return [4]color.Color{hue, hue, hue, hue}
	}
	return Shades(t.colours[VizDay0], hue, t.Mode() == LightMode)
}

func Shades(base, hue color.Color, light bool) [4]color.Color {
	var far color.Color = color.White
	if light {
		far = color.Black
	}
	return [4]color.Color{Mix(base, hue, 0.4), Mix(base, hue, 0.7), hue, Mix(hue, far, 0.55)}
}

func Mix(a, b color.Color, t float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	channel := func(from, to uint32) uint8 {
		// RGBA scales each 8-bit channel by 0x101 to 16 bits.
		return uint8(math.Round((float64(from) + (float64(to)-float64(from))*t) / 0x101))
	}
	return color.RGBA{R: channel(ar, br), G: channel(ag, bg), B: channel(ab, bb), A: 0xff}
}

// AnswerWithin is how long a terminal gets to say its background (OSC 11). One answers in a few
// milliseconds, a few more over SSH.
const AnswerWithin = 150 * time.Millisecond

// Dark takes a nil background, one the terminal didn't give, for dark.
func Dark(background color.Color) bool {
	if background == nil {
		return true
	}
	r, g, b, _ := background.RGBA()
	lightest, darkest := max(r, g, b), min(r, g, b)
	return float64(lightest)+float64(darkest) < 0xffff
}
