package dashboard

import (
	"strings"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	weekColumnCells = 6
	weeksApart      = 2
	peakCells       = 5
)

const (
	columnCells = 5
	columnMix   = 0.75
	thisWeekMix = 0.45
)

const atItsCap = "at its cap"

func peakPart(p views.WeekPeak, open ink, n Number) part {
	if p.Share == nil {
		return figurePart(line{noFigure}, Number{})
	}
	text := views.Peak(*p.Share, p.Open)
	switch {
	case p.Open:
		return figurePart(line{{text, open}}, n)
	case p.AtCap:
		return figureIn(text, exhaustedInk)
	}
	return figureIn(text, usedInk(*p.Share, ink{token: theme.VizRamp1}))
}

// Filled to the whole percent the peak is written as, so the two agree.
func peakColumn(c *canvas, look Look, x, bottom, rows, cells int, p views.WeekPeak) {
	if p.Share == nil {
		return
	}
	if *p.Share <= 0 {
		c.text(x, bottom, strings.Repeat(levels[1], cells), faintInk)
		return
	}
	filled := halfEven(min(float64(prose.WholePercent(*p.Share))/100, 1) * float64(rows) * 8)
	for r := range rows {
		eighths := min(max(filled-8*r, 0), 8)
		if eighths == 0 {
			continue
		}
		glyph, k := weekCell(look, eighths, (float64(r)+0.5)/float64(rows), p.Open)
		c.text(x, bottom-r, strings.Repeat(glyph, cells), k)
	}
}

func weekCell(look Look, eighths int, t float64, thisWeek bool) (string, ink) {
	fade := 1 - columnMix
	if thisWeek {
		fade = 1 - thisWeekMix
	}
	k := ink{ramp: true, at: t, fade: fade, dim: thisWeek}
	if eighths == 8 && look.blends() {
		return " ", ink{on: k.hue()}
	}
	return levels[eighths], k
}
