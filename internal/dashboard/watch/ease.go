package watch

import (
	"maps"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	easeFor    = time.Second
	frameEvery = time.Second / 30
)

// from is by view, then by account and window; the pool's bar has its window's key
// alone. A bar with no start rises from nothing.
type easing struct {
	from  map[dashboard.View]map[dashboard.Ref]float64
	start time.Time
}

func (e easing) done(now time.Time) bool {
	return now.Sub(e.start) >= easeFor
}

func (e easing) eased(f dashboard.Frame, doc status.Document, now time.Time) map[dashboard.Ref]float64 {
	if e.done(now) {
		return nil
	}
	return e.towards(f.View, f.Filled(doc, now), now)
}

func (e easing) towards(view dashboard.View, filled map[dashboard.Ref]float64, now time.Time) map[dashboard.Ref]float64 {
	t := easeOutCubic(progress(now.Sub(e.start), easeFor))
	eased := make(map[dashboard.Ref]float64)
	for ref, to := range filled {
		if from := e.from[view][ref]; from != to {
			eased[ref] = lerp(from, to, t)
		}
	}
	return eased
}

func (e easing) standing(f dashboard.Frame, doc status.Document, now time.Time) map[dashboard.View]map[dashboard.Ref]float64 {
	stand := make(map[dashboard.View]map[dashboard.Ref]float64)
	for _, view := range dashboard.Views() {
		f.View = view
		filled := f.Filled(doc, now)
		if filled == nil {
			continue
		}
		if !e.done(now) {
			maps.Copy(filled, e.towards(view, filled, now))
		}
		stand[view] = filled
	}
	return stand
}

func easeOutCubic(t float64) float64 {
	left := 1 - t
	return 1 - left*left*left
}

func easeInCubic(t float64) float64 {
	return t * t * t
}

func progress(elapsed, length time.Duration) float64 {
	return min(max(float64(elapsed)/float64(length), 0), 1)
}

// Exactly a at 0 and b at 1, which a+(b-a)*t isn't in floating point.
func lerp(a, b, t float64) float64 {
	return a*(1-t) + b*t
}
