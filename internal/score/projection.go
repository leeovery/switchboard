package score

import (
	"math"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

// Early in a window a little use extrapolates wildly.
const minElapsed = 0.05

type Kind int

const (
	Unknown Kind = iota
	OnPace
	RunsOut
	Exhausted
)

type Projection struct {
	Kind Kind
	// AtReset is an OnPace window's use at its reset, 1 at the most.
	AtReset float64
	// At is when a RunsOut window runs out or an Exhausted one is back: zero if unknown.
	At time.Time
}

func Elapsed(w quota.Window, now time.Time) (float64, bool) {
	start, length, ok := w.Span()
	if !ok {
		return 0, false
	}
	return fraction(now.Sub(start), length), true
}

// Project heads w on at the average pace of its use so far.
func Project(w quota.Window, now time.Time) Projection {
	if p, ok := settled(w, now); ok {
		return p
	}
	rate, ok := averageRate(w, now)
	if !ok {
		return Projection{}
	}
	return heading(w, rate, now)
}

// ProjectAt is Project at the given rate, a share an hour, however little of w has passed.
func ProjectAt(w quota.Window, rate float64, now time.Time) Projection {
	if p, ok := settled(w, now); ok || w.ResetsAt.IsZero() {
		return p
	}
	return heading(w, rate, now)
}

// Reaches returns when w's use, heading as p has it, reaches floor, if that's before the reset.
func Reaches(w quota.Window, p Projection, floor float64, now time.Time) (time.Time, bool) {
	used := w.Utilization
	var at time.Time
	switch {
	case used >= floor-Tolerance:
		return time.Time{}, false
	case p.Kind == RunsOut:
		at = now.Add(scaled(p.At.Sub(now), (floor-used)/(1-used)))
	case p.Kind == OnPace && p.AtReset > floor:
		at = now.Add(scaled(w.ResetsAt.Sub(now), (floor-used)/(p.AtReset-used)))
	default:
		return time.Time{}, false
	}
	// Checked on the time, not the share: AtReset can land a few ulps over a floor that's reached
	// just as the window resets.
	if !at.Before(w.ResetsAt) {
		return time.Time{}, false
	}
	return at, true
}

func scaled(d time.Duration, by float64) time.Duration {
	return time.Duration(math.Round(float64(d) * by))
}

func settled(w quota.Window, now time.Time) (Projection, bool) {
	switch {
	case w.ResetBy(now):
		return Projection{}, true
	case Spent(w):
		return Projection{Kind: Exhausted, At: w.ResetsAt}, true
	}
	return Projection{}, false
}

func heading(w quota.Window, rate float64, now time.Time) Projection {
	if out := now.Add(inHours((1 - w.Utilization) / rate)); rate > 0 && out.Before(w.ResetsAt) {
		return Projection{Kind: RunsOut, At: out}
	}
	return Projection{Kind: OnPace, AtReset: min(w.Utilization+rate*w.ResetsAt.Sub(now).Hours(), 1)}
}

func fraction(d, length time.Duration) float64 {
	return min(max(float64(d)/float64(length), 0), 1)
}

// Spent reports a window used up, or refused by the provider.
func Spent(w quota.Window) bool {
	return w.Utilization >= 1 || w.Status == quota.StatusRejected
}

// HeldByReserve is false for a spent window, and with no reserve.
func HeldByReserve(w quota.Window, reserve float64) bool {
	return reserve > 0 && w.Utilization >= ReserveFrom(reserve) && !Spent(w)
}

func ReserveFrom(reserve float64) float64 {
	return 1 - reserve - Tolerance
}

// Holds are ordered, each holding the account back further than the one before.
type Hold int

const (
	NotHeld Hold = iota
	HeldAtCap
	HeldAtLimit
)

func HoldOf(w quota.Window, reserve float64) Hold {
	switch {
	case Spent(w):
		return HeldAtLimit
	case HeldByReserve(w, reserve):
		return HeldAtCap
	}
	return NotHeld
}

// A smaller fall is noise, such as a 429 reading a point below the use read just before.
const handReset = 0.10

// Tolerance, as 0.3 less 0.2 reads a hair under 0.1.
func ResetByHand(held, kept quota.Window) bool {
	return kept.ResetsAt.Equal(held.ResetsAt) && held.Utilization-kept.Utilization >= handReset-Tolerance
}

// ResetBetween is the one rule for a reset between two readings, shared by a day's summary and
// Runway.
func ResetBetween(was, w quota.Window, at time.Time) (time.Time, bool) {
	switch {
	case ResetByHand(was, w):
		return at, true
	case was.ResetsAt.IsZero() || w.ResetsAt.Equal(was.ResetsAt):
		return time.Time{}, false
	case was.ResetBy(at):
		return was.ResetsAt, true
	case w.ResetsAt.After(was.ResetsAt):
		return at, true
	}
	return time.Time{}, false
}
