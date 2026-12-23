// Package prime works out when each account is sent a prime, a request that
// starts its window, so that the accounts' windows reset at steps through the
// day. Every function is pure, and is handed the clock.
package prime

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

const (
	fullDay = 24 * time.Hour
	// The upstream's clock may be a little behind: a prime it takes in before the
	// reset starts nothing, and one before the slot starts the window ten minutes
	// early.
	afterReset = 5 * time.Second
	// The upstream takes a window's start back to a ten-minute mark.
	mark = 10 * time.Minute
)

// Schedule primes each account at its slot, and again whenever its window isn't
// running until the day ends, so windows lapse overnight.
type Schedule struct {
	day    config.Day
	window string
	length time.Duration
	slots  []Slot
}

// Slot is an account's daily prime.
type Slot struct {
	Account string
	// At is since midnight.
	At time.Duration
	// offset is At, or At less a day when the slot falls the evening before.
	offset time.Duration
}

// New puts the first windows' resets a step, length ÷ accounts, apart, the first
// half a step into the day, and each slot a length before its reset, taken back
// to a ten-minute mark. It reports false with nothing to schedule.
func New(day config.Day, accounts []string, policy score.Policy) (Schedule, bool) {
	length, ok := quota.Length(policy.Started)
	if !ok || day == (config.Day{}) || len(accounts) == 0 {
		return Schedule{}, false
	}
	s := Schedule{day: day, window: policy.Started, length: length}
	for i, id := range accounts {
		// Multiplied before dividing, so a reset due on a mark isn't a nanosecond short
		// and taken back to the mark before.
		reset := day.Start + length*time.Duration(2*i+1)/time.Duration(2*len(accounts))
		offset := onMark(reset - length)
		s.slots = append(s.slots, Slot{Account: id, At: timeOfDay(offset), offset: offset})
	}
	return s, true
}

// The double modulo takes a negative offset back too.
func onMark(offset time.Duration) time.Duration {
	return offset - (offset%mark+mark)%mark
}

func (s Schedule) Day() config.Day {
	return s.day
}

func (s Schedule) Window() string {
	return s.window
}

func (s Schedule) Slots() []Slot {
	return slices.Clone(s.slots)
}

// Next returns when, at or after now, the account is next due a prime, in now's
// time zone. It reports false for an account not in the schedule, and for a
// window read without a reset, which may be running.
func (s Schedule) Next(account string, windows []quota.Window, now time.Time) (time.Time, bool) {
	slot, ok := s.slotOf(account)
	if !ok {
		return time.Time{}, false
	}
	idle, ok := s.idleFrom(windows, now)
	if !ok {
		return time.Time{}, false
	}
	return s.earliest(slot, idle), true
}

// Clear reports whether a window started at at, as any request starts a lapsed
// one, would reset before the account's next prime, and so not shift its slot.
// An account without a slot is clear.
func (s Schedule) Clear(account string, at time.Time) bool {
	slot, ok := s.slotOf(account)
	return !ok || !s.earliest(slot, at).Before(at.Add(s.length))
}

func (s Schedule) slotOf(account string) (Slot, bool) {
	i := slices.IndexFunc(s.slots, func(slot Slot) bool { return slot.Account == account })
	if i < 0 {
		return Slot{}, false
	}
	return s.slots[i], true
}

func (s Schedule) idleFrom(windows []quota.Window, now time.Time) (time.Time, bool) {
	if len(windows) == 0 {
		return now, true
	}
	i := slices.IndexFunc(windows, func(w quota.Window) bool { return w.Key == s.window })
	if i < 0 || windows[i].ResetsAt.IsZero() {
		return time.Time{}, false
	}
	if from := windows[i].ResetsAt.Add(afterReset); from.After(now) {
		return from.In(now.Location()), true
	}
	return now, true
}

func (s Schedule) earliest(slot Slot, t time.Time) time.Time {
	y, m, d := t.Date()
	for date := d - 1; ; date++ {
		from, until := s.span(slot, y, m, date, t.Location())
		if t.Before(until) {
			if t.Before(from) {
				return from
			}
			return t
		}
	}
}

func (s Schedule) span(slot Slot, y int, m time.Month, d int, loc *time.Location) (from, until time.Time) {
	return wallClock(y, m, d, slot.offset, loc).Add(afterReset), wallClock(y, m, d, s.end(), loc)
}

func (s Schedule) end() time.Duration {
	if s.day.End > s.day.Start {
		return s.day.End
	}
	return s.day.End + fullDay
}

// Counted in the clock's minutes, not time elapsed, so a day the clocks change
// keeps its times of day.
func wallClock(y int, m time.Month, d int, offset time.Duration, loc *time.Location) time.Time {
	return time.Date(y, m, d, 0, int(offset/time.Minute), 0, 0, loc)
}

func timeOfDay(offset time.Duration) time.Duration {
	return (offset%fullDay + fullDay) % fullDay
}
