package score

import (
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

const (
	// Recent is how far back a window's recent rate of use is measured.
	Recent = 30 * time.Minute
	// Over less than steady, a burst or a lull would pass for the pace.
	steady = 10 * time.Minute
)

type Reading struct {
	At          time.Time
	Utilization float64
	// Last is when the use was last read at this level: zero means At.
	Last time.Time
}

func (r Reading) lastRead() time.Time {
	return Later(r.At, r.Last)
}

type Pace struct {
	// Rate is the share of the window used an hour.
	Rate float64
	// Recent means Rate is the recent rate, not the average since the window started. Since is
	// zero unless it is.
	Recent bool
	Since  time.Time
}

// PaceOf is the recent rate if there is one, else the average since the window started.
func PaceOf(w quota.Window, readings []Reading, now time.Time) (Pace, bool) {
	if rate, since, ok := RecentRate(w, readings, now); ok {
		return Pace{Rate: rate, Recent: true, Since: since}, true
	}
	if w.ResetBy(now) {
		return Pace{}, false
	}
	rate, ok := averageRate(w, now)
	return Pace{Rate: rate}, ok
}

// Lately keeps the baseline, the last reading first taken Recent or more before now, and those
// after it. readings are in the order first taken.
func Lately(readings []Reading, now time.Time) []Reading {
	since := slices.IndexFunc(readings, func(r Reading) bool { return r.At.After(now.Add(-Recent)) })
	if since < 0 {
		since = len(readings)
	}
	return readings[max(since-1, 0):]
}

// Noted returns a window's trail of levels with kept taken in. A dip too small to be a reset by
// hand leaves it as it was, as rising back from one isn't use.
func Noted(trail []Reading, held, kept quota.Window, at time.Time) []Reading {
	if startsAfresh(held, kept) {
		trail = nil
	}
	trail = Lately(trail, at)
	switch n := len(trail); {
	case n == 0 || kept.Utilization > trail[n-1].Utilization:
		trail = append(trail, Reading{At: at, Utilization: kept.Utilization, Last: at})
	case kept.Utilization == trail[n-1].Utilization:
		trail[n-1].Last = at
	}
	return trail
}

// Risen returns how far kept rises above the trail's highest level, or above held if there's no
// trail, as after a restart. held's Key is empty for a window not read before. A window started
// afresh, which afresh reports, rises by nothing.
func Risen(trail []Reading, held, kept quota.Window) (rise float64, afresh bool) {
	if startsAfresh(held, kept) {
		return 0, true
	}
	from := held.Utilization
	switch n := len(trail); {
	case n > 0:
		from = trail[n-1].Utilization
	case held.Key == "":
		return 0, false
	}
	return max(kept.Utilization-from, 0), false
}

func startsAfresh(held, kept quota.Window) bool {
	return !kept.ResetsAt.Equal(held.ResetsAt) || ResetByHand(held, kept)
}

// RecentRate is the rise from the baseline, over the half hour if the baseline was read again
// within it, else since its last read, as a rise across a gap in readings came at no telling when.
// With no baseline it counts from the first level, which must be steady old.
func RecentRate(w quota.Window, readings []Reading, now time.Time) (rate float64, since time.Time, ok bool) {
	lately := Lately(readings, now)
	if len(lately) == 0 || w.ResetBy(now) {
		return 0, time.Time{}, false
	}
	from, last := lately[0], lately[len(lately)-1]
	since = from.At
	if cutoff := now.Add(-Recent); !from.At.After(cutoff) {
		since = Earlier(from.lastRead(), cutoff)
	}
	over := now.Sub(since)
	if over < steady {
		return 0, time.Time{}, false
	}
	return max(last.Utilization-from.Utilization, 0) / over.Hours(), since, true
}

func Later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func Earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func averageRate(w quota.Window, now time.Time) (float64, bool) {
	start, length, ok := w.Span()
	if !ok {
		return 0, false
	}
	passed := now.Sub(start)
	if fraction(passed, length) < minElapsed {
		return 0, false
	}
	return w.Utilization / passed.Hours(), true
}

type Pressure struct {
	// Rate is a share of the window an hour.
	Rate float64
	// RunsOut is zero if the window never runs out, or already has.
	RunsOut time.Time
	Under   bool
}

// PressureOf is all zero, Rate too, if the window is missing or full, its reset is unknown or
// past, or the rate is zero.
func (p Policy) PressureOf(c Candidate, now time.Time) Pressure {
	w, ok := find(c.Windows, p.Pressure)
	room := 1 - c.Reserve - w.Utilization
	if !ok || c.Rate <= 0 || room <= Tolerance || Spent(w) || w.ResetsAt.IsZero() || w.ResetBy(now) {
		return Pressure{}
	}
	at := now.Add(inHours(room / c.Rate))
	return Pressure{Rate: c.Rate, RunsOut: at, Under: at.Before(w.ResetsAt)}
}

func inHours(h float64) time.Duration {
	if d := h * float64(time.Hour); d < float64(endless) {
		return time.Duration(math.Round(d))
	}
	return endless
}
