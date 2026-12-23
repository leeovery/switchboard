package capture

import (
	"iter"
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
)

type history []readings.Reading

func (h history) Between(from, to time.Time) iter.Seq[readings.Reading] {
	return func(yield func(readings.Reading) bool) {
		i, _ := slices.BinarySearchFunc(h, from, func(r readings.Reading, t time.Time) int { return r.At.Compare(t) })
		for _, r := range h[i:] {
			if !r.At.Before(to) || !yield(r) {
				return
			}
		}
	}
}

func (h history) of(ids []string) history {
	return slices.DeleteFunc(slices.Clone(h), func(r readings.Reading) bool { return !slices.Contains(ids, r.Account) })
}

func (h history) before(t time.Time) history {
	i, _ := slices.BinarySearchFunc(h, t, func(r readings.Reading, t time.Time) int { return r.At.Compare(t) })
	return h[:i]
}

func (h history) byAccount() map[string]history {
	held := make(map[string]history)
	for _, r := range h {
		held[r.Account] = append(held[r.Account], r)
	}
	return held
}

func (h history) windows(label func(key string) string) []quota.Window {
	last := make(map[string]quota.Window)
	for _, r := range h {
		w := r.Window()
		w.Label = label(r.Key)
		last[r.Key] = w
	}
	windows := make([]quota.Window, 0, len(last))
	for _, w := range last {
		windows = append(windows, w)
	}
	quota.Sort(windows)
	return windows
}

type readingsOf struct {
	read history
}

type window struct {
	account, key string
	resets       time.Time
}

func (r *readingsOf) at(w window, t time.Time, use float64) {
	r.from(w, t, use, readings.FromAnswer)
}

func (r *readingsOf) from(w window, t time.Time, use float64, source readings.Source) {
	status := quota.StatusAllowed
	if use >= 1 {
		status = quota.StatusRejected
	}
	r.read = append(r.read, readings.Reading{
		At: t.UTC(), Account: w.account, Key: w.key, Utilization: use, ResetsAt: w.resets.UTC(), Status: status, Source: source,
	})
}

// rise takes in w's use rising evenly, a reading at each step, as the router
// reads it off a busy account's answers.
func (r *readingsOf) rise(w window, from, to time.Time, start, end, step float64) {
	steps := int(math.Ceil((end-start)/step - 1e-9))
	for i := 1; i <= steps; i++ {
		use := hundredths(min(start+float64(i)*step, end))
		r.at(w, from.Add(time.Duration(float64(to.Sub(from))*float64(i)/float64(steps))), use)
	}
}

func (r *readingsOf) history() history {
	slices.SortStableFunc(r.read, func(a, b readings.Reading) int { return a.At.Compare(b.At) })
	return r.read
}

// Claude gives use in whole hundredths of a window.
func hundredths(use float64) float64 {
	return math.Round(use*100) / 100
}
