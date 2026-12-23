package router

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

// For each account's window, in GET /history's answer.
const maxPoints = 1000

func leastStep(length time.Duration) time.Duration {
	step := length / maxPoints
	if length%maxPoints != 0 {
		step++
	}
	return step
}

// asked is the step as the client wrote it.
type historyAsk struct {
	window string
	step   time.Duration
	asked  string
}

func (r *Router) windowHistory(asked historyAsk, rd poolRead) History {
	now := r.cfg.Now()
	held := r.state.windowsHeld(asked.window, rd, now)
	var placed []string
	from := now
	for _, a := range held {
		if start, ok := a.start(now); ok {
			placed = append(placed, a.id)
			from = score.Earlier(from, start)
		}
	}
	written := r.history.windowReadings(asked.window, placed, from, now)
	answer := History{Window: asked.window, Step: asked.asked, Accounts: make([]AccountHistory, len(held))}
	for i, a := range held {
		answer.Accounts[i] = a.history(written[a.id], asked.step, now)
	}
	return answer
}

// window is zero if the account has none.
type heldWindow struct {
	id       string
	window   quota.Window
	readings []readings.Reading
}

// The readings in memory include those still queued for the history. In the
// order configured.
func (s *state) windowsHeld(key string, rd poolRead, now time.Time) []heldWindow {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := []heldWindow{}
	for _, a := range s.accounts {
		if !rd.holds(a.ID) {
			continue
		}
		u := s.usage[a.ID]
		w, _ := u.status(a, s.policy, now).Window(key)
		held = append(held, heldWindow{id: a.ID, window: w, readings: u.readingsOf(key)})
	}
	return held
}

// Its last is as of when any reading of the account came in.
func (u *usage) readingsOf(key string) []readings.Reading {
	var held []readings.Reading
	for _, level := range u.trails[key] {
		held = append(held, readings.Reading{At: level.At, Utilization: level.Utilization})
	}
	if w, ok := u.windows[key]; ok {
		held = append(held, readings.Reading{At: u.updated, Utilization: w.Utilization, ResetsAt: w.ResetsAt})
	}
	return held
}

// It reports false if the window isn't known to be running.
func (a heldWindow) start(now time.Time) (time.Time, bool) {
	start, _, ok := a.window.Span()
	return start, ok && a.window.ResetsAt.After(now)
}

func (a heldWindow) history(written []readings.Reading, step time.Duration, now time.Time) AccountHistory {
	answer := AccountHistory{ID: a.id}
	start, ok := a.start(now)
	if !ok {
		return answer
	}
	answer.Start = start.UTC()
	answer.Points = pointsOf(sinceStart(slices.Concat(written, a.readings), start), start, step, now)
	return answer
}

// A window reset by hand starts again before its reset, so go by both the time
// read and the reset.
func sinceStart(read []readings.Reading, start time.Time) []readings.Reading {
	read = slices.DeleteFunc(read, func(r readings.Reading) bool {
		return r.At.Before(start) || r.Window().ResetBy(start)
	})
	slices.SortStableFunc(read, func(a, b readings.Reading) int { return a.At.Compare(b.At) })
	return read
}

// Each point is the last reading at or before it, with none before the first
// reading. taken must be in order.
func pointsOf(taken []readings.Reading, start time.Time, step time.Duration, now time.Time) []HistoryPoint {
	var points []HistoryPoint
	read := 0
	for at := start; !at.After(now); at = at.Add(step) {
		for read < len(taken) && !taken[read].At.After(at) {
			read++
		}
		if read > 0 {
			points = append(points, HistoryPoint{At: at.UTC(), Utilization: taken[read-1].Utilization})
		}
	}
	return points
}
