package status

import (
	"time"

	"github.com/leeovery/switchboard/internal/score"
)

// RoomAhead is the share of the window left at t, if its use goes on as it's
// heading. A held window keeps the room its use leaves, or none if a limit
// holds it, until the hold lifts, then goes as its Unheld kind does. It starts
// from Now, where score starts from ReadAt, so it runs below score's line until
// both end together. It's false if nothing ahead is known, and by choice for a
// stale window no limit holds, though it has a projection.
func (a AccountNow) RoomAhead(key string, t time.Time) (float64, bool) {
	w, _ := a.Window(key)
	c, ok := a.courseOf(w)
	if !ok || t.Before(a.now) {
		return 0, false
	}
	return c.at(t), true
}

func (a AccountNow) courseOf(w WindowNow) (course, bool) {
	switch {
	case w.Kind == WindowLimited:
		return a.heldFrom(w, 0), true
	case w.WithAccount:
		return a.heldFrom(w, 1-w.Used), true
	}
	return a.courseFrom(w.Kind, point{a.now, 1 - w.Used}, w)
}

func (a AccountNow) courseFrom(kind WindowKind, from point, w WindowNow) (course, bool) {
	switch {
	case kind == WindowRunsOut:
		return course{from, {w.Out.At, 1 - a.Floor}, {w.Next, 1 - a.Floor}}, true
	case kind == WindowOpen && w.Out.Kind == score.OnPace:
		return course{from, {w.Next, 1 - w.Out.AtReset}}, true
	case kind == WindowCapped:
		return course{{from.at, 1 - a.Cap}, {w.Next, 1 - a.Cap}}, true
	}
	return nil, false
}

func (a AccountNow) heldFrom(w WindowNow, room float64) course {
	held := course{{a.now, room}, {w.At, room}}
	if w.At.IsZero() {
		return held
	}
	lifted := point{w.At, 1 - w.Used}
	if unheld, ok := a.courseFrom(w.Unheld, lifted, w); ok {
		return append(held, unheld...)
	}
	return append(held, lifted, point{w.Next, lifted.room})
}

// Straight from each point to the next. Past the last, the reset, it has all
// its room, unless the last has a zero time, when it keeps that point's room
// for ever.
type course []point

type point struct {
	at   time.Time
	room float64
}

func (c course) at(t time.Time) float64 {
	for i := 1; i < len(c); i++ {
		if from, to := c[i-1], c[i]; to.at.IsZero() || !t.After(to.at) {
			return from.toward(to, t)
		}
	}
	return 1
}

func (p point) toward(q point, t time.Time) float64 {
	switch span := q.at.Sub(p.at); {
	case q.at.IsZero():
		return p.room
	case span <= 0:
		return q.room
	default:
		return p.room + (q.room-p.room)*float64(t.Sub(p.at))/float64(span)
	}
}
