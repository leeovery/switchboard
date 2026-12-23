package dashboard

import (
	"math"

	"github.com/leeovery/switchboard/internal/theme"
)

// A faded bar keeps 35% of its colour. The Overview fades an account out of the
// pool as far.
const staleFade = 0.65

const rampSteps = 8

type usageBar struct {
	// used runs 0 to 1, as do capAt and pace; a capAt of 1 or more is off the bar.
	used, capAt float64
	pace        *float64
	// eased is set only while the bar eases to used after a read.
	eased *float64
	empty bool
	stale bool
	out   bool
}

func (b usageBar) draw(c *canvas, look Look, x, y, cells int) {
	filled := 0
	if !b.empty {
		filled = halfEven(min(max(b.fills(), 0), 1) * float64(cells) * 8)
	}
	for i := range cells {
		glyph, k := barCell(look, min(max(filled-8*i, 0), 8), rampStep(i, cells))
		c.text(x+i, y, glyph, b.faded(k))
	}
	if b.empty || cells <= 0 {
		return
	}
	if at, ok := b.capCell(cells); ok {
		k := ink{token: theme.VizReserve}
		if look.blends() {
			_, under := barCell(look, min(max(filled-8*at, 0), 8), rampStep(at, cells))
			k.on = under.on
		}
		c.text(x+at, y, capMark, b.faded(k))
	}
	if b.pace != nil {
		c.text(x+min(halfEven(*b.pace*float64(cells)), cells-1), y, paceMark, b.faded(ink{token: theme.VizPace, bold: true}))
	}
}

func (b usageBar) capCell(cells int) (int, bool) {
	if b.empty || cells <= 0 {
		return 0, false
	}
	at := halfEven(b.capAt * float64(cells))
	return at, at < cells
}

func barCell(look Look, eighths int, t float64) (string, ink) {
	ramp := hue{ramp: true, at: t}
	track := hue{token: theme.VizTrack}
	switch {
	case look.blends() && eighths == 8:
		return " ", ink{on: ramp}
	case look.blends() && eighths > 0:
		return blocks[eighths], ink{ramp: true, at: t, on: track}
	case look.blends():
		return " ", ink{on: track}
	case eighths > 0:
		return blocks[eighths], ink{ramp: true, at: t}
	case look.coloured:
		return trackCell, trackInk
	default:
		return " ", ink{}
	}
}

func (b usageBar) fills() float64 {
	if b.eased != nil {
		return *b.eased
	}
	return b.used
}

func (b usageBar) faded(k ink) ink {
	fade := b.fade()
	if fade == 0 {
		return k
	}
	k.fade, k.bold, k.dim = fade, false, true
	if k.on != (hue{}) {
		k.on.fade = fade
	}
	return k
}

func (b usageBar) fade() float64 {
	switch {
	case b.stale && b.out:
		return 1 - (1-staleFade)*(1-staleFade)
	case b.stale || b.out:
		return staleFade
	}
	return 0
}

// Halves go to even, as the frames are drawn: here and wherever halfEven rounds.
func rampStep(i, cells int) float64 {
	return float64(halfEven(along(i, cells)*rampSteps)) / rampSteps
}

func halfEven(x float64) int {
	return int(math.RoundToEven(x))
}
