package dashboard

import (
	"github.com/leeovery/switchboard/internal/theme"
)

const outMark = "✕"

const capFade = 0.4

var (
	outInk    = ink{token: theme.StateDestructive, bold: true}
	capDotInk = ink{token: theme.VizReserve, fade: capFade}
)

type dots struct {
	h     int
	cells map[[2]int]brailleCell
}

type brailleCell struct {
	bits rune
	ink  ink
}

// Unicode braille's bit for each dot, by column then row, added to U+2800.
var dotBits = [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}

func newDots(h int) dots {
	return dots{h: h, cells: make(map[[2]int]brailleCell)}
}

func (d dots) dot(px, py int, k ink) {
	if px < 0 || py < 0 || py >= 4*d.h {
		return
	}
	at := [2]int{px / 2, py / 4}
	cell := d.cells[at]
	cell.ink = k
	cell.bits |= dotBits[px%2][py%4]
	d.cells[at] = cell
}

func (d dots) draw(c *canvas, p plot) {
	top := p.floor - p.h + 1
	for at, cell := range d.cells {
		if here := c.at(p.x+at[0], top+at[1]); here != nil && *here == blank {
			c.text(p.x+at[0], top+at[1], string(0x2800+cell.bits), cell.ink)
		}
	}
}
