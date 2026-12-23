package dashboard

import (
	"strings"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	hoursGridX       = 4
	hoursADay        = len(views.HoursDay{}.Hours)
	hoursWeekdays    = 7
	hourNaturalCells = 2
	hoursLabelEvery  = 3
	hoursKeyApart    = 3
	hoursKeyGap      = 1
)

const (
	hourTile     = "▆"
	hoursKeyUnit = "requests an hour"
)

type hoursGrid struct {
	page views.HoursPage
	look Look
}

func hoursPart() flex.Part {
	return flex.Part{Least: hoursWidth(1), Natural: hoursWidth(hourNaturalCells), Grows: true}
}

func hoursLaid(room int) int {
	spans, _ := flex.Lay(room, hoursPart())
	return spans[0].Size
}

func hoursWidth(hourCells int) int {
	return hoursGridX + hoursADay*hourCells
}

func hourCells(width int) int {
	if width < hoursWidth(hourNaturalCells) {
		return 1
	}
	return (width - hoursGridX) / hoursADay
}

func hoursWhole(width int) int {
	return hoursWidth(hourCells(width))
}

func tileCells(cells int) int {
	return cells - min(cells-1, 1)
}

// The same whatever the page holds, so the page holds still as the reads come in.
func (g hoursGrid) rows(width int) int {
	return 1 + hoursWeekdays + hoursKeyGap + len(g.reckonedKey(width))
}

func (g hoursGrid) draw(c *canvas, x, y, width int) {
	in := c.within(bounds{x: x, y: y, width: width, rows: g.rows(width)})
	if len(g.page.Days) == 0 {
		in.line(x, y, line{{nothingRecorded, dimInk}}.fit(width))
		return
	}
	cells := hourCells(width)
	at := func(hour int) int { return x + hoursGridX + hour*cells }
	for hour := 0; hour < hoursADay; hour += hoursLabelEvery {
		in.text(at(hour), y, prose.HourNamed(hour), faintInk)
	}
	for i, d := range g.page.Days {
		row := y + 1 + i
		in.text(x, row, d.Name, dimInk)
		for hour, tile := range d.Hours {
			in.line(at(hour), row, line{g.tile(tile.Level, tileCells(cells))})
		}
	}
	for i, l := range g.key(width) {
		in.line(x+hoursGridX, y+1+len(g.page.Days)+hoursKeyGap+i, l)
	}
}

func (g hoursGrid) tile(level, cells int) span {
	glyph := hourTile
	if !g.look.blends() {
		glyph = shadeGlyph(level)
	}
	return span{strings.Repeat(glyph, cells), dayInk(level)}
}

// The page's cuts can be wider than reckonedCut, so whole items go from the key's end to keep it to
// the rows reserved.
func (g hoursGrid) key(width int) []line {
	if len(g.page.KeyCuts) == 0 {
		return nil
	}
	items, reserved := g.keyItems(g.page.KeyCuts), len(g.reckonedKey(width))
	key := keyFlowed(items, width)
	for len(key) > reserved {
		items = items[:len(items)-1]
		key = keyFlowed(items, width)
	}
	return key
}

func (g hoursGrid) reckonedKey(width int) []line {
	reckoned := keyWide.number(reckonedCut)
	return keyFlowed(g.keyItems([]string{reckoned, reckoned, reckoned}), width)
}

func (g hoursGrid) keyItems(cuts []string) []line {
	var items []line
	for level, bound := range keyWide.boundsOf(cuts) {
		items = append(items, line{g.tile(level, 1), {" " + bound, dimInk}})
	}
	return append(items, line{{hoursKeyUnit, faintInk}})
}

func keyFlowed(items []line, width int) []line {
	return wrapped(spaces(hoursKeyApart), width-hoursGridX, items)
}

func (f Frame) whenDrawn(c *canvas, placed graphsPlaced) {
	g := hoursGrid{look: f.Look}
	if f.Graphs.Hours != nil {
		g.page = *f.Graphs.Hours
	}
	body := placed.body(hoursLaid(placed.across.Size))
	g.draw(c.within(body), body.x, body.y, body.width)
}
