package router

import "time"

// If the wall clock gains less than this on the monotonic clock between two
// looks, it was only being set.
const minSleep = 5 * time.Second

// The wall clock runs on while the Mac sleeps, and the monotonic clock stops.
type wakes struct {
	// It must give a monotonic reading too, as time.Now does.
	now  func() time.Time
	woke func()
	last time.Time
}

func (w *wakes) look() {
	now := w.now()
	if !w.last.IsZero() {
		if slept := now.Round(0).Sub(w.last.Round(0)) - now.Sub(w.last); slept >= minSleep {
			logger.Info("woke from sleep", "slept", slept.Round(time.Second))
			w.woke()
		}
	}
	w.last = now
}
