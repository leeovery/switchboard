package dashboard

import (
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/status"
)

// Smooth while anything moves frame by frame. Shimmer while a cord's shimmer steps on, a step at a
// time, as its answer streams back.
type Motion struct {
	Smooth, Shimmer bool
}

func (f Frame) Motion(doc status.Document, now time.Time) Motion {
	f = f.At(doc, now)
	if !f.MaySettle() {
		return Motion{}
	}
	return f.moving(f.page(doc, now))
}

// Read off the drawn cells, so what the page leaves out never moves.
func (f Frame) moving(c *canvas) Motion {
	var moving Motion
	if !f.MaySettle() {
		return moving
	}
	for _, row := range c.cells {
		for _, here := range row {
			if here.mark != (unique.Handle[mark]{}) {
				moving = moving.or(f.motionOf(here.mark.Value()))
			}
		}
	}
	return moving
}

func (m Motion) or(n Motion) Motion {
	return Motion{Smooth: m.Smooth || n.Smooth, Shimmer: m.Shimmer || n.Shimmer}
}

func (f Frame) motionOf(m mark) Motion {
	if m.cord != (Plug{}) {
		return f.travelling(m)
	}
	return Motion{Smooth: f.settles(m)}
}

func (f Frame) travelling(m mark) Motion {
	if m.loose {
		return Motion{Smooth: f.Traffic.hangs(m.cord)}
	}
	call := f.Traffic.Calls[m.cord]
	return Motion{Smooth: call.Pulsing, Shimmer: call.Doing == Streaming}
}

// False means nothing can move, so the page needn't be drawn to ask.
func (f Frame) MaySettle() bool {
	return len(f.Brightened)+len(f.Eased)+len(f.Fresh)+len(f.Changed)+len(f.StateChanged)+len(f.TurnedOut) > 0 || f.travels()
}

func (f Frame) travels() bool {
	return f.Shown() == Sessions && f.Traffic.moves()
}

// Filled is how much of each bar the view draws is filled, without easing, for a watch to ease from
// and to. The pool's bars are keyed by window alone.
func (f Frame) Filled(doc status.Document, now time.Time) map[Ref]float64 {
	switch f.Shown() {
	case Overview:
		return overviewFilled(f.Moment(doc, now))
	case Accounts:
		return f.accountsFilled(doc, now)
	case Sessions:
		return f.sessionsFilled(doc, now)
	}
	return nil
}

func overviewFilled(m status.Moment) map[Ref]float64 {
	filled := windowsFilled(m, func(w status.WindowNow) bool { return !drawsEmpty(w) })
	for _, p := range m.Pool().Windows {
		if p.Used != nil {
			filled[Ref{Window: p.Key}] = *p.Used
		}
	}
	return filled
}

func windowsFilled(m status.Moment, drawn func(status.WindowNow) bool) map[Ref]float64 {
	filled := make(map[Ref]float64)
	for _, a := range m.Accounts {
		for _, w := range a.Windows {
			if drawn(w) {
				filled[Ref{Account: a.ID, Window: w.Key}] = w.Used
			}
		}
	}
	return filled
}

func (f Frame) settles(m mark) bool {
	if m.cued {
		return true
	}
	if m.bar != (Ref{}) {
		_, easing := f.Eased[m.bar]
		return easing
	}
	return f.Brightened[m.number] > 0
}
