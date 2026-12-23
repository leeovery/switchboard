package dashboard

import (
	"image/color"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/theme"
)

// Level 0 is a day with nothing on it, 1 to 4 the quarters of the active days.
const shadeLevels = 5

// For a look with no shades of its own: the terminal theme and NO_COLOR.
var shadeGlyphs = [shadeLevels]string{"·", "░", "▒", "▓", "█"}

var familyHues = map[string]theme.Token{
	"opus":   theme.VizFamily1,
	"sonnet": theme.VizFamily2,
	"fable":  theme.VizFamily3,
	"haiku":  theme.VizFamily4,
}

func dayInk(level int) ink {
	return ink{token: theme.VizDay0 + theme.Token(shadeLevel(level))}
}

func stepInk(h hue, level int) ink {
	level = shadeLevel(level)
	if level == 0 {
		return dayInk(0)
	}
	k := h.ink()
	k.step = level
	return k
}

func familyHue(family string) hue {
	if tok, ok := familyHues[family]; ok {
		return hue{token: tok}
	}
	return hue{token: theme.TextMuted}
}

func versionHue(v ledger.Version) hue {
	if v.Shade > 0 {
		return hue{token: theme.VizVersion1 + theme.Token(v.Shade-1)}
	}
	h := familyHue(v.Family)
	if _, hued := familyHues[v.Family]; hued && v.Older {
		h.fade = theme.OlderFade
	}
	return h
}

// dim stands in for the fade in a look that can't fade a colour.
func (h hue) ink() ink {
	return ink{token: h.token, ramp: h.ramp, at: h.at, fade: h.fade, step: h.step, dim: h.fade > 0}
}

func (l Look) stepped(c color.Color, step int) color.Color {
	if step == 0 || c == nil {
		return c
	}
	return l.theme.Steps(c)[step-1]
}

func shadeGlyph(level int) string {
	return shadeGlyphs[shadeLevel(level)]
}

func shadeLevel(level int) int {
	return min(max(level, 0), shadeLevels-1)
}
