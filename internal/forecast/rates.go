package forecast

import (
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/score"
)

const (
	fastTau = time.Hour
	dayRoom = 24 * time.Hour
	// Over less, as on a new install, there's no rate.
	dayLeast = 2 * time.Hour
)

// Fast is a window's rises smoothed as a load average is, so a point's tick
// reads as a point an hour as it comes, not 2% an hour for half an hour.
type Fast struct {
	rate float64
	at   time.Time
}

// Rose counts a rise before the last one as at the last.
func (f Fast) Rose(by float64, at time.Time) Fast {
	if !countable(by) {
		return f
	}
	at = score.Later(at, f.at)
	return Fast{rate: f.Rate(at) + by/fastTau.Hours(), at: at}
}

// Rate is a share of the window an hour.
func (f Fast) Rate(at time.Time) float64 {
	return f.rate * decay(at.Sub(f.at), fastTau)
}

func countable(v float64) bool {
	return v > 0 && !math.IsInf(v, 1)
}

func decay(d, tau time.Duration) float64 {
	return math.Exp(-max(d, 0).Hours() / tau.Hours())
}

// Day is the pool's rises over the last 24 hours it had room, divided by those
// hours. Hours without room don't count, as they weren't quiet, but rises in
// them do, as use can be read late.
type Day struct {
	// Oldest first.
	rooms []room
	rises []rise
	open  bool
	last  time.Time
}

// to is zero while the room is still open.
type room struct{ from, to time.Time }

type rise struct {
	at time.Time
	by float64
}

// Rose takes by in Pro weeks. A rise before the latest time given counts as
// then.
func (d Day) Rose(by float64, at time.Time) Day {
	if !countable(by) {
		return d
	}
	d.last = score.Later(at, d.last)
	rises := slices.Clone(d.rises)
	if n := len(rises); n > 0 && d.closedSince(rises[n-1].at) {
		// Rises while the pool has no room all fall on one side of where its
		// span starts, which moves only through time with room: kept as one,
		// they stay one however long it has none.
		rises[n-1] = rise{at: d.last, by: rises[n-1].by + by}
	} else {
		rises = append(rises, rise{at: d.last, by: by})
	}
	d.rises = rises
	return d.pruned()
}

// A time before the latest given counts as that time.
func (d Day) Open(open bool, at time.Time) Day {
	d.last = score.Later(at, d.last)
	if open != d.open {
		d.rooms = d.turned(open)
		d.open = open
	}
	return d.pruned()
}

func (d Day) turned(open bool) []room {
	rooms := slices.Clone(d.rooms)
	if open {
		return append(rooms, room{from: d.last})
	}
	n := len(rooms) - 1
	if rooms[n].from.Equal(d.last) {
		return rooms[:n]
	}
	rooms[n].to = d.last
	return rooms
}

// Rate is in Pro weeks an hour, over the time with room it was measured on. ok
// is false under 2 hours of room.
func (d Day) Rate(at time.Time) (rate float64, over time.Duration, ok bool) {
	at = score.Later(at, d.last)
	from, over := d.span(at)
	if over < dayLeast {
		return 0, 0, false
	}
	var risen float64
	for _, r := range d.rises {
		if r.at.After(from) {
			risen += r.by
		}
	}
	return risen / over.Hours(), over, true
}

// A rise counts if it comes after the span's start: one read then is of use
// before it.
func (d Day) span(at time.Time) (from time.Time, over time.Duration) {
	need := dayRoom
	for _, r := range slices.Backward(d.rooms) {
		to := r.to
		if to.IsZero() {
			to = at
		}
		held := to.Sub(r.from)
		if held >= need {
			return to.Add(-need), dayRoom
		}
		need -= held
	}
	if len(d.rooms) == 0 {
		return at, 0
	}
	return d.rooms[0].from, dayRoom - need
}

func (d Day) closedSince(at time.Time) bool {
	n := len(d.rooms)
	return !d.open && (n == 0 || at.After(d.rooms[n-1].to))
}

// The span's start only moves on, so what's before it never counts again.
func (d Day) pruned() Day {
	from, _ := d.span(d.last)
	keep := slices.IndexFunc(d.rooms, func(r room) bool { return r.to.IsZero() || r.to.After(from) })
	if keep < 0 {
		keep = len(d.rooms)
	}
	since := slices.IndexFunc(d.rises, func(r rise) bool { return r.at.After(from) })
	if since < 0 {
		since = len(d.rises)
	}
	d.rooms, d.rises = d.rooms[keep:], d.rises[since:]
	return d
}
