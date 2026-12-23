package dashboard

import (
	"math"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const roomFade = 0.45

type burnCard struct {
	window chart
	ink    ink
	ahead  func(time.Time) (float64, bool)
	// out is zero where the window doesn't run out before its reset.
	out  time.Time
	held bool
	// The caller fills heldSince from Runway's lanes. Zero draws no ✕.
	heldSince    time.Time
	reserve      float64
	reserveHolds bool
	// empty is set where the moment gives the window no span: not read, not started,
	// lapsed under a limit, or with no usable token.
	empty bool
	// The stale and out-of-pool fades compound.
	fade float64
}

func burnCardOf(a status.AccountNow, key string, trail Trail, now time.Time) burnCard {
	w, _ := a.Window(key)
	cd := burnCard{
		window: chartOf(a, key, trail, now),
		ink:    windowInk(a, w),
		ahead: func(t time.Time) (float64, bool) {
			return a.RoomAhead(key, t)
		},
		held:         w.Kind == status.WindowLimited || w.Kind == status.WindowCapped,
		reserve:      a.Reserve,
		reserveHolds: a.ReserveHolds,
		fade:         accountFade(a, w.Kind == status.WindowStale),
	}
	if w.RunsOut {
		cd.out = w.Out.At
	}
	if !cd.window.spanned {
		cd.spanFromNow(key)
	}
	return cd
}

func (cd *burnCard) spanFromNow(key string) {
	cd.window.length, cd.window.spanned = quota.Length(key)
	cd.window.start, cd.window.readings, cd.empty = cd.window.now, nil, true
}

func windowInk(a status.AccountNow, w status.WindowNow) ink {
	switch {
	case w.Kind == status.WindowLimited || a.TokenRefused:
		return errorInk
	case w.Kind == status.WindowRunsOut || w.Kind == status.WindowCapped:
		return warningInk
	}
	return lastingInk
}

func (cd burnCard) faded(k ink) ink {
	if cd.fade > 0 {
		k.fade, k.dim = 1-(1-k.fade)*(1-cd.fade), true
	}
	return k
}

// The order matters: each draws only on cells left empty, but ✕, which draws over
// what it falls on.
func (cd burnCard) draw(c *canvas, look Look, at bounds) {
	h := at.rows - 1
	if h < 1 || at.width < 1 || !cd.window.spanned {
		return
	}
	p := plot{x: at.x, floor: at.y + h - 1, width: at.width, h: h, now: cd.window.nowColumn(at.width)}
	if !cd.empty {
		cd.fill(c, look, p, cd.roomInk(roomFade))
		cd.heading(p).draw(c, p)
		cd.reserveDots(p).draw(c, p)
	}
	nowDown(c, p)
	if !cd.empty {
		cd.cross(c, p)
	}
	cd.axis(c, at.x, at.y+h, at.width)
}

func (cd burnCard) spark(c *canvas, look Look, x, y, width int) {
	if width < 1 || !cd.window.spanned || cd.empty {
		return
	}
	p := plot{x: x, floor: y, width: width, h: 1, now: cd.window.nowColumn(width)}
	room := cd.roomInk(0)
	cd.fill(c, look, p, room)
	cd.aheadFill(c, look, p, aheadInk(room))
	cd.cross(c, p)
}

func (cd burnCard) roomInk(fade float64) ink {
	return cd.faded(ink{token: cd.ink.token, fade: fade})
}

func (cd burnCard) fill(c *canvas, look Look, p plot, k ink) {
	for col := range p.now {
		used, ok := cd.window.usedAt(cd.window.readAt(col, p.width))
		if eighths := roomEighths(1-used, p.h); ok && eighths > 0 {
			fillUp(c, look, p.x+col, p.floor, eighths, func(int) ink { return k })
		}
	}
}

func (cd burnCard) aheadFill(c *canvas, look Look, p plot, k ink) {
	for col := p.now; col < p.width; col++ {
		room, ok := cd.roomAhead((float64(col) + 0.5) / float64(p.width))
		if eighths := roomEighths(room, p.h); ok && eighths > 0 {
			fillUp(c, look, p.x+col, p.floor, eighths, func(int) ink { return k })
		}
	}
}

func (cd burnCard) roomAhead(share float64) (float64, bool) {
	return cd.ahead(score.Later(cd.window.at(share), cd.window.now))
}

func roomEighths(room float64, h int) int {
	if room <= 0 {
		return 0
	}
	return max(halfEven(settled(min(room, 1)*float64(8*h))), 1)
}

// settled rounds off a share's float error, as 1 − (1 − 0.05) is
// 0.050000000000000044, so it never tips a rounding at its edge.
func settled(x float64) float64 {
	if near := math.Round(2*x) / 2; math.Abs(x-near) <= score.Tolerance {
		return near
	}
	return x
}

func (cd burnCard) heading(p plot) dots {
	d := newDots(p.h)
	k := cd.faded(cd.ink)
	for px := 2 * p.now; px < 2*p.width; px++ {
		if room, ok := cd.roomAhead((float64(px) + 0.5) / float64(2*p.width)); ok {
			d.dot(px, d.footRow(room), k)
		}
	}
	return d
}

func (cd burnCard) reserveDots(p plot) dots {
	d := newDots(p.h)
	if !cd.reserveHolds {
		return d
	}
	k, row := cd.faded(capDotInk), d.footRow(cd.reserve)
	for col := 0; col < p.width; col += 2 {
		d.dot(2*col+1, row, k)
	}
	return d
}

func (d dots) footRow(room float64) int {
	rows := 4 * d.h
	return rows - 1 - max(int(math.Ceil(settled(min(room, 1)*float64(rows))))-1, 0)
}

func nowDown(c *canvas, p plot) {
	for r := range p.h {
		if here := c.at(p.x+p.now, p.floor-r); here != nil && *here == blank {
			c.text(p.x+p.now, p.floor-r, nowLine, faintInk)
		}
	}
}

// A held window's out is zero, so its floor is read at now.
func (cd burnCard) cross(c *canvas, p plot) {
	at, after := cd.out, p.now
	if cd.held {
		at, after = cd.heldSince, 0
	}
	if at.IsZero() {
		return
	}
	floor, known := cd.ahead(score.Later(cd.out, cd.window.now))
	if !known {
		return
	}
	col := max(min(cd.timeline(p.width).Column(at), p.width-1), after, 0)
	row := newDots(p.h).footRow(floor) / 4
	c.text(p.x+col, p.floor-p.h+1+row, outMark, cd.faded(outInk))
}

func (cd burnCard) timeline(width int) views.Timeline {
	start := cd.window.start.In(cd.window.now.Location())
	return views.Timeline{Start: start, End: start.Add(cd.window.length), Columns: width}
}
