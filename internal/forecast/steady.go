package forecast

import (
	"slices"
	"time"
)

// A share of the rate itself.
const steadyWithin = 0.005

// Steady is the highest steady pace, in Pro weeks an hour, at which the pool
// plays its 7 days without running out. until is when room next comes back after
// it would run out any faster, zero if none does within the play. ok is false
// with no room at Now, and until is then when some next comes. The pool's Day
// isn't read, and each Fast says only what is held where. It costs some dozen
// plays.
func Steady(p Pool) (rate float64, until time.Time, ok bool) {
	start := newPlay(p)
	if !start.roomAt(p.Now) {
		return 0, start.roomAfter(p.Now), false
	}
	lasts, tooFast := 0.0, start.twiceOver()
	short := playSteady(p, tooFast)
	for short.ranOut.IsZero() {
		lasts, tooFast = tooFast, 2*tooFast
		short = playSteady(p, tooFast)
	}
	for tooFast-lasts > steadyWithin*lasts {
		mid := (lasts + tooFast) / 2
		if tried := playSteady(p, mid); tried.ranOut.IsZero() {
			lasts = mid
		} else {
			tooFast, short = mid, tried
		}
	}
	return lasts, short.roomAfter(short.ranOut), true
}

func playSteady(p Pool, rate float64) *play {
	run := newPlay(p)
	run.fast, run.Day = rate, rate
	run.runOut()
	return run
}

// No week resets twice within the play, so a pool has no more than two of each to
// spend in it. A run-out in the step its room comes back in is let off, so a pool
// can still last a little faster.
func (p *play) twiceOver() float64 {
	var weeks float64
	for _, a := range p.Accounts {
		weeks += 2 * a.Size
	}
	return weeks / playSpan.Hours()
}

func (p *play) roomAfter(t time.Time) time.Time {
	var moments []time.Time
	for i, a := range p.Accounts {
		for _, at := range []time.Time{a.TakesFrom, p.weeks[i].ResetsAt} {
			if at.After(t) && !at.After(p.Now.Add(playSpan)) {
				moments = append(moments, at)
			}
		}
	}
	slices.SortFunc(moments, time.Time.Compare)
	if i := slices.IndexFunc(moments, p.roomAt); i >= 0 {
		return moments[i]
	}
	return time.Time{}
}
