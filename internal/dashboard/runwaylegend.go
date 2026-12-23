package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

const legendApart = 4

var cellsMean = map[views.Cell]string{
	views.CellRoom:      " room",
	views.CellRunsOut:   " room, but it runs out at its pace",
	views.CellCapped:    " at its cap",
	views.CellLimited:   " at its limit",
	views.CellRefused:   " token refused",
	views.CellTokenless: " " + prose.Tokenless(false),
}

const poolLimitMeans = " the pool at its limit"

func (f Frame) runwayLegend(c *canvas, laid runwayLaid) {
	if !laid.fit.draws(laid.fit.legend) {
		return
	}
	for i, l := range f.runwayLegendLines() {
		c.line(0, laid.fit.legend+i, l)
	}
}

func (f Frame) runwayLegendRows() int {
	return len(f.runwayLegendLines())
}

func (f Frame) runwayLegendLines() []line {
	if f.Runway.Lanes == nil {
		return nil
	}
	keys, column := f.legendKeys(), f.columnSaid()
	apart, said := spaces(legendApart), span{columnApart, dimInk}
	if one := joined(apart, append(keys, joined(said, column...))...); one.width() <= f.Width {
		return []line{one}
	}
	return append(wrapped(apart, f.Width, keys), wrapped(said, f.Width, column)...)
}

func wrapped(apart span, width int, parts []line) []line {
	var lines []line
	for _, p := range parts {
		n := len(lines)
		if n > 0 {
			if on := joined(apart, lines[n-1], p); on.width() <= width {
				lines[n-1] = on
				continue
			}
		}
		lines = append(lines, p)
	}
	return lines
}

func (f Frame) legendKeys() []line {
	drawn := f.Runway.Lanes.Drawn
	var keys []line
	for _, cell := range drawn.Cells {
		keys = append(keys, line{f.Look.laneMark(cell), {cellsMean[cell], mutedInk}})
	}
	if f.Runway.Lanes.Pool.Limited() {
		after := slices.IndexFunc(drawn.Cells, func(c views.Cell) bool { return c > views.CellLimited })
		if after < 0 {
			after = len(keys)
		}
		keys = slices.Insert(keys, after, line{f.Look.poolLimitMark(), {poolLimitMeans, mutedInk}})
	}
	if drawn.Resets {
		keys = append(keys, line{{resetCell, dimInk}, {" its " + runwayWeek + " resets", mutedInk}})
	}
	if drawn.New {
		keys = append(keys, line{f.Look.laneNewMark(), {" " + newMeans, mutedInk}})
	}
	return keys
}

const columnApart = " · "

func (f Frame) columnSaid() []line {
	tl := f.Runway.Timeline
	said := []line{{{"a column " + prose.ColumnLength(tl.Step()), dimInk}}}
	if !tl.Now.IsZero() && f.Look.blends() {
		said = append(said, line{{"the past dimmed", dimInk}})
	}
	if _, _, named := tl.Named(); named {
		said = append(said, line{{"under each name, the " + runwayWeek + "'s highest", dimInk}})
	}
	return said
}
