package dashboard

import (
	"strconv"
	"time"

	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// Room for the trace's rate, right-aligned past its end.
const traceTail = 8

// So a quiet page isn't magnified.
const leastScale = 8

const traceFade = 0.2

const traceLane = "▁"

type tracing struct {
	on    *canvas
	cells []float64
	at    bounds
	faded bool
}

func holdingTraces(c *canvas) *canvas {
	c.traces = new([]tracing)
	return c
}

func (f Frame) paintTraces(c *canvas) {
	scale := f.traceScale(*c.traces)
	for _, t := range *c.traces {
		f.paintTrace(t, scale)
	}
}

// Columns clipped off the canvas don't set the scale.
func (f Frame) traceScale(traces []tracing) float64 {
	if f.TraceScale > 0 {
		return f.TraceScale
	}
	most := float64(leastScale)
	for _, t := range traces {
		for i, v := range t.cells {
			if t.shows(i) {
				most = max(most, v)
			}
		}
	}
	return most
}

func (t tracing) shows(i int) bool {
	for y := t.at.y; y < t.at.y+t.at.rows; y++ {
		if t.on.at(t.at.x+i, y) != nil {
			return true
		}
	}
	return false
}

func (f Frame) drawTrace(c *canvas, t views.Trace, now time.Time, at bounds, faded bool) {
	f.drawCells(c, t.Cells(at.width, now), at, faded)
}

// A canvas that holds its traces paints them once all are drawn, at the scale they
// share.
func (f Frame) drawCells(c *canvas, cells []float64, at bounds, faded bool) {
	shown, at := f.uncovered(cells[:min(len(cells), max(at.width, 0))], at)
	t := tracing{on: c, cells: shown, at: at, faded: faded}
	if c.traces == nil {
		f.paintTrace(t, f.traceScale(nil))
		return
	}
	*c.traces = append(*c.traces, t)
}

func (f Frame) uncovered(cells []float64, at bounds) ([]float64, bounds) {
	drop := min(f.covered(at), len(cells))
	at.width -= drop
	return cells[drop:], at
}

// A trace no wider than what's covered gives up nothing, so its rate, which ends
// that far short of the edge, never lands on the words before it.
func (f Frame) covered(at bounds) int {
	if covers := max(f.Covered, 0); at.width > covers {
		return covers
	}
	return 0
}

func (f Frame) rateEdge(trace bounds) int {
	return f.Width - f.covered(trace)
}

func (f Frame) paintTrace(t tracing, scale float64) {
	fill, lane := traceInks(t.faded)
	for i, v := range t.cells {
		f.paintColumn(t.on, t.at.x+i, t.at, traceEighths(v, scale, t.at.rows), fill, lane)
	}
}

func traceEighths(v, scale float64, rows int) int {
	return halfEven(min(v/scale, 1) * float64(rows*8))
}

func (f Frame) paintColumn(c *canvas, x int, in bounds, eighths int, fill, lane ink) {
	floor := in.y + in.rows - 1
	if eighths <= 0 {
		c.text(x, floor, traceLane, lane)
		return
	}
	for r := 0; r < in.rows && eighths > 8*r; r++ {
		glyph, k := filledCell(f.Look, min(eighths-8*r, 8), fill)
		c.text(x, floor-r, glyph, k)
	}
}

func traceInks(faded bool) (fill, lane ink) {
	fill, lane = ink{token: theme.AccentKey, fade: traceFade}, faintInk
	if faded {
		fill.fade, fill.dim = 1-(1-traceFade)*(1-staleFade), true
		lane.fade, lane.dim = staleFade, true
	}
	return fill, lane
}

func traceRate(t views.Trace, now time.Time, faded bool) span {
	return rateOf(t.Rate(now), faded)
}

func rateOf(n int, faded bool) span {
	text := strconv.Itoa(n) + "/min"
	switch {
	case faded:
		return span{text, faintInk}
	case n == 0:
		return span{text, dimInk}
	}
	return span{text, strongInk}
}
