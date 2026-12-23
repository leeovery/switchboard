package dashboard

import (
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
)

// COMING UP's countdowns end at its 72nd cell, as the Overview's do.
const runwayComingWidth = 72

var comingColumn = flex.Part{Least: runwayComingWidth, Natural: runwayComingWidth, Grows: true}

const comingApart = 4

var comingOut = outForm{inks: subtleOut}

func (f Frame) runwayComing(c *canvas, laid runwayLaid) {
	fit, columns := laid.fit, laid.coming
	if !fit.draws(fit.coming) {
		return
	}
	c.line(columns[0].At, fit.coming, line{{SectionComing.heading(), headingInk}})
	if fit.lines == 0 {
		return
	}
	m := laid.m
	things := f.runwayHappenings(m)
	top := fit.coming + 1
	places := fit.lines * len(columns)
	shown, more := comingPlaced(len(things), places)
	for i, column := range columns {
		from := min(i*fit.lines, shown)
		comingLines(c, things[from:min(from+fit.lines, shown)], m.Now, bounds{x: column.At, y: top, width: column.Size, rows: fit.lines})
	}
	last := columns[(places-1)/fit.lines]
	c.line(last.At, top+(places-1)%fit.lines, outOfView(0, more, last.Size, comingOut))
}

func (f Frame) runwayHappenings(m status.Moment) []happening {
	teller := comingTeller{moment: m, names: namesOf(m), window: f.windowNamer(m), namesStarted: true}
	return teller.happenings(f.Runway.Coming)
}

func comingPlaced(things, places int) (shown, more int) {
	if things <= places {
		return things, 0
	}
	shown = max(places-1, 0)
	return shown, things - shown
}

func (f Frame) comingColumns() []flex.Span {
	second := comingColumn
	second.Gap, second.Odd = comingApart, true
	if two, fits := flex.Lay(f.Width, comingColumn, second); fits {
		return two
	}
	return []flex.Span{{Size: f.Width}}
}

func comingRows(lines, columns int) int {
	return (lines + columns - 1) / columns
}
