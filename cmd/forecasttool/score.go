package main

import (
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

const missBy = 12 * time.Hour

// Each bucket runs to the next, and the last to the whole week.
var usedFrom = [...]float64{0, 0.4, 0.7}

type week struct {
	account string
	resets  time.Time
}

// UTC, so that one instant is one map key.
func weekOf(id string, resets time.Time) week {
	return week{account: id, resets: resets.UTC()}
}

// ends is its run-out if it was forecast to run out, else its reset.
type forecast struct {
	week
	at   time.Time
	used float64
	ends time.Time
}

// runs are each week's, in order: one from its start, and one from each reset
// by hand.
type outcomes struct {
	runs map[week][]weekRun
	end  time.Time
}

// from is zero for the week's start, reached zero if it didn't reach its floor
// before the next run.
type weekRun struct {
	from, reached time.Time
}

// read is in the order read and never empty.
func outcomesOf(configured config.Accounts, key string, read []readings.Reading) outcomes {
	reserves := make(map[string]float64, len(configured))
	for _, a := range configured {
		reserves[a.ID] = a.Reserve
	}
	o := outcomes{runs: make(map[week][]weekRun), end: read[len(read)-1].At}
	last := make(map[string]quota.Window, len(configured))
	for _, r := range read {
		reserve, configured := reserves[r.Account]
		if !configured || r.Key != key {
			continue
		}
		w, k := r.Window(), weekOf(r.Account, r.ResetsAt)
		if held, ok := last[r.Account]; ok && score.ResetByHand(held, w) {
			o.runs[k] = append(o.runsOf(k), weekRun{from: r.At})
		}
		last[r.Account] = w
		if reachedFloor(w, reserve, r.At) {
			o.reach(k, r.At)
		}
	}
	return o
}

func (o outcomes) runsOf(k week) []weekRun {
	if runs, ok := o.runs[k]; ok {
		return runs
	}
	return []weekRun{{}}
}

func (o outcomes) reach(k week, at time.Time) {
	runs := o.runsOf(k)
	if last := &runs[len(runs)-1]; last.reached.IsZero() {
		last.reached = at
	}
	o.runs[k] = runs
}

// No global pin spends a reserve in a playback.
func reachedFloor(w quota.Window, reserve float64, at time.Time) bool {
	return !w.ResetsAt.IsZero() && at.Before(w.ResetsAt) && (score.Spent(w) || score.HeldByReserve(w, reserve))
}

// known is whether the history tells when the run ended.
type outcome struct {
	began, ended time.Time
	known        bool
}

func (o outcomes) of(f forecast) outcome {
	runs := o.runsOf(f.week)
	i := len(runs) - 1
	for runs[i].from.After(f.at) {
		i--
	}
	r := runs[i]
	switch {
	case !r.reached.IsZero():
		return outcome{began: r.from, ended: r.reached, known: true}
	case i+1 < len(runs):
		return outcome{began: r.from}
	}
	return outcome{began: r.from, ended: f.resets, known: !f.resets.After(o.end)}
}

type tally struct {
	forecasts, early, late, pairs int
	off, moved                    time.Duration
}

// off is positive for a forecast later than what came.
func (t *tally) add(off time.Duration) {
	t.forecasts++
	t.off += off.Abs()
	switch {
	case off < -missBy:
		t.early++
	case off > missBy:
		t.late++
	}
}

func (t *tally) pair(moved time.Duration) {
	t.pairs++
	t.moved += moved.Abs()
}

type scores struct {
	byUse [len(usedFrom)]tally
	all   tally
}

type scored struct {
	forecast
	began time.Time
}

// forecasts must be in the order made: each pairs with its run's forecast an
// hour before, if that was scored.
func scoresOf(forecasts []forecast, o outcomes) scores {
	var s scores
	before := make(map[string]scored)
	for _, f := range forecasts {
		out := o.of(f)
		if !out.known || !f.at.Before(out.ended) {
			continue
		}
		bucket := &s.byUse[bucketOf(f.used)]
		off := f.ends.Sub(out.ended)
		bucket.add(off)
		s.all.add(off)
		if last, ok := before[f.account]; ok && last.week == f.week && last.began.Equal(out.began) && last.at.Add(time.Hour).Equal(f.at) {
			moved := f.ends.Sub(last.ends)
			bucket.pair(moved)
			s.all.pair(moved)
		}
		before[f.account] = scored{forecast: f, began: out.began}
	}
	return s
}

func bucketOf(used float64) int {
	bucket := 0
	for i, from := range usedFrom {
		if used >= from {
			bucket = i
		}
	}
	return bucket
}
