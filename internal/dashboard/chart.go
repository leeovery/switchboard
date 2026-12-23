package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

var levels = [...]string{"", "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

func filledCell(look Look, eighths int, fill ink) (string, ink) {
	if eighths == 8 && look.blends() {
		return " ", ink{on: fill.hue()}
	}
	return levels[eighths], fill
}

const nowLine = "│"

type chart struct {
	start    time.Time
	length   time.Duration
	spanned  bool
	readings []score.Reading
	now      time.Time
}

// ChartSpan is the span Graphs charts w over, false where it isn't known. No
// reading from before it is charted, so a trail's keeper needn't keep any.
func ChartSpan(w status.WindowNow) (start time.Time, length time.Duration, ok bool) {
	return w.Start, w.Length, w.Length > 0
}

func chartOf(a status.AccountNow, key string, trail Trail, now time.Time) chart {
	ch := chart{now: now}
	w, _ := a.Window(key)
	if ch.start, ch.length, ch.spanned = ChartSpan(w); ch.spanned {
		ch.readings = slices.DeleteFunc(slices.Clone(trail.Readings), func(r score.Reading) bool { return r.At.Before(ch.start) })
	}
	return ch
}

func (ch chart) usedAt(t time.Time) (float64, bool) {
	read, _ := slices.BinarySearchFunc(ch.readings, t, func(r score.Reading, t time.Time) int {
		if r.At.After(t) {
			return 1
		}
		return -1
	})
	if read == 0 {
		return 0, false
	}
	return ch.readings[read-1].Utilization, true
}

// Now's pace moves with the clock. The window's even pace stays as of when the
// document was read.
func (ch chart) nowColumn(width int) int {
	return min(halfEven(ch.pace()*float64(width)), width-1)
}

func (ch chart) pace() float64 {
	return min(max(ch.share(ch.now), 0), 1)
}

func (ch chart) share(t time.Time) float64 {
	return float64(t.Sub(ch.start)) / float64(ch.length)
}

func (ch chart) at(share float64) time.Time {
	return ch.start.Add(time.Duration(share * float64(ch.length)))
}

func (ch chart) readAt(col, width int) time.Time {
	return score.Earlier(ch.start.Add(time.Duration((float64(col)+0.5)/float64(width)*float64(ch.length))), ch.now)
}

type plot struct {
	x, floor, width, h, now int
}

func fillUp(c *canvas, look Look, x, floor, eighths int, tone func(r int) ink) {
	for r := 0; 8*r < eighths; r++ {
		glyph, k := filledCell(look, min(eighths-8*r, 8), tone(r))
		c.text(x, floor-r, glyph, k)
	}
}

const dayCells = 5
