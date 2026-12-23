package score

import (
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

// Current returns w as it runs at now: past its reset, empty, its next reset a whole number of
// lengths on. A window of unknown length stands as read.
func Current(w quota.Window, now time.Time) quota.Window {
	length, ok := quota.Length(w.Key)
	if !ok || !w.ResetBy(now) {
		return w
	}
	lengths := int64(now.Sub(w.ResetsAt)/length) + 1
	return quota.Window{Key: w.Key, Label: w.Label, ResetsAt: w.ResetsAt.Add(time.Duration(lengths) * length)}
}

// EvenPace is Elapsed of w as it runs now, so counted from its latest reset.
func EvenPace(w quota.Window, now time.Time) (float64, bool) {
	return Elapsed(Current(w, now), now)
}

// Room is what's left of w, as it runs now, before its use reaches floor. It's never negative,
// though use can pass the limit.
func Room(w quota.Window, floor float64, now time.Time) float64 {
	if w = Current(w, now); Spent(w) {
		return 0
	}
	return max(floor-w.Utilization, 0)
}

// AllowanceOf is Room per hour left, or per day for a multi-day window. If the reset is nearer
// than that, it's the room itself, with Per unset.
func AllowanceOf(w quota.Window, floor float64, now time.Time) (quota.Allowance, bool) {
	w = Current(w, now)
	_, ok := quota.Length(w.Key)
	room := Room(w, floor, now)
	if !ok || w.ResetsAt.IsZero() || room <= Tolerance {
		return quota.Allowance{}, false
	}
	per, name := time.Hour, quota.PerHour
	if quota.MultiDay(w.Key) {
		per, name = quota.Day, quota.PerDay
	}
	until := w.ResetsAt.Sub(now)
	if until < per {
		return quota.Allowance{Share: room}, true
	}
	return quota.Allowance{Share: room / (float64(until) / float64(per)), Per: name}, true
}
