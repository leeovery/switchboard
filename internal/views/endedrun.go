package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// ranOut is "" if the run never reached its limit.
type endedRun struct {
	left   float64
	ranOut string
}

func lastEnded(days []ledger.AccountDay, key string) (endedRun, bool) {
	var resets []ledger.Reset
	for _, d := range days {
		for _, r := range d.Resets {
			if r.Window == key {
				resets = append(resets, r)
			}
		}
	}
	if len(resets) == 0 {
		return endedRun{}, false
	}
	slices.SortStableFunc(resets, func(a, b ledger.Reset) int { return a.At.Compare(b.At) })
	end := resets[len(resets)-1]
	var last time.Time
	if i := slices.IndexFunc(resets, func(r ledger.Reset) bool { return r.At.Equal(end.At) }); i > 0 {
		last = resets[i-1].At
	}
	return ranOver(days, key, runBegan(key, last, end.At), end.At, millionthsOf(end.Before)), true
}

func ranOver(days []ledger.AccountDay, key string, start, end time.Time, peak millionths) endedRun {
	run := endedRun{left: peak.left().share()}
	if at, ok := lastLimit(days, key, start, end); ok {
		run.ranOut = dayfile.DateOf(at)
	}
	return run
}

func runBegan(key string, last, end time.Time) time.Time {
	length, ok := quota.Length(key)
	if !ok {
		return last
	}
	return began(last, end, length)
}

// If the reset at last is more than a length before end, one came between that
// the days don't give.
func began(last, end time.Time, length time.Duration) time.Time {
	if start := end.Add(-length); last.Before(start) {
		return start
	}
	return last
}

func lastLimit(days []ledger.AccountDay, key string, from, to time.Time) (time.Time, bool) {
	var at time.Time
	found := false
	for _, d := range days {
		for _, l := range d.Limits {
			if l.Window == key && !l.At.Before(from) && l.At.Before(to) {
				at, found = score.Later(at, l.At), true
			}
		}
	}
	return at, found
}
