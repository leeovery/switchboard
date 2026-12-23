package dashboard

import (
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/views"
)

const quarterCells = 12

func (f Frame) runwayAxis(c *canvas, laid runwayLaid) {
	if laid.fit.draws(laid.fit.axis) {
		timeAxis(c, f.Runway.Timeline, laid.x, laid.fit.axis)
	}
}

func timeAxis(c *canvas, tl views.Timeline, x, top int) {
	if tl.Columns <= 0 {
		return
	}
	if col := tl.NowColumn(); col >= 0 && col < tl.Columns {
		c.text(max(x+col-1, 0), top, "now", titleInk)
	}
	c.text(x, top+2, rule(tl.Columns), borderInk)
	weekdays(c, tl, x, top+1)
}

func weekdays(c *canvas, tl views.Timeline, x, y int) {
	if quota.Day >= quarterCells*tl.Step() {
		for _, at := range tl.Hours(6) {
			c.text(x+tl.Column(at), y+1, "╵", faintInk)
		}
	}
	last := -dayCells
	for _, at := range tl.Midnights() {
		col := tl.Column(at)
		c.text(x+col, y+1, "┬", borderInk)
		name := line{{prose.Weekday(at.Weekday()), mutedInk}}
		if col-last < dayCells || col+name.width() > tl.Columns {
			continue
		}
		if !tl.Now.IsZero() && prose.SameDay(at, at, tl.Now) {
			name[0].ink = strongInk
		}
		c.line(x+col, y, name)
		last = col
	}
}
