package watch

import (
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
)

const brightFor = time.Second

type numbers struct {
	from  origin
	since map[dashboard.Number]time.Time
}

func (n numbers) looked(was, is map[dashboard.Number]string, read origin, now time.Time) numbers {
	if !read.follows(n.from) {
		return numbers{from: read}
	}
	n.from = read
	return n.changed(was, is, now)
}

// Both are drawn at one moment, so nothing the clock moves counts as a change. Nor
// does a number in only one of them.
func (n numbers) changed(was, is map[dashboard.Number]string, now time.Time) numbers {
	n.since = lasting(n.since, now, brightFor)
	for key, drawn := range is {
		if before, ok := was[key]; ok && before != drawn {
			n.since[key] = now
		}
	}
	return n
}

// 1 is just changed, 0 faded back. It's nil if none brightens.
func (n numbers) brightened(now time.Time) map[dashboard.Number]float64 {
	bright := fading(n.since, now, brightFor)
	for key, faded := range bright {
		bright[key] = 1 - faded
	}
	return bright
}

func (m Model) numbersDrawn(now time.Time) map[dashboard.Number]string {
	return m.frame(now).Numbers(m.doc, now)
}

// toldBefore is nil if the stream told nothing a number is drawn from.
func (m Model) compared(page dashboard.Frame, now time.Time) Model {
	if m.toldBefore == nil {
		return m
	}
	before := m
	before.traffic, before.traces = m.toldBefore.traffic, m.toldBefore.traces
	m.numbers = m.numbers.changed(before.numbersDrawn(now), m.laidOut(page, now).Numbers(m.doc, now), now)
	m.toldBefore = nil
	return m
}
