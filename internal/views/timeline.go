package views

import (
	"math/bits"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/quota"
)

type RunwayWindow string

const RunwayWeek RunwayWindow = ""

// The live week starts a day before now, taken back to ten minutes.
const (
	weekBefore = quota.Day
	weekSpan   = 7 * quota.Day
	tenMinutes = 10 * time.Minute
)

// Now is zero on a past week.
type Timeline struct {
	Start, End time.Time
	Columns    int
	Now        time.Time
	// Zero on a live timeline.
	first, last time.Time
}

func LiveTimeline(now time.Time, columns int) Timeline {
	start := onItsTenMinutes(now.Add(-weekBefore))
	return Timeline{Start: start, End: start.Add(weekSpan), Columns: columns, Now: now}
}

// The day is kept, not the number of steps back, so a stepped week stays itself past midnight. A
// zero day is the live view.
func Stepped(day, now time.Time, starts time.Weekday, columns int) Timeline {
	if day.IsZero() {
		return LiveTimeline(now, columns)
	}
	start := WeekStart(dayStartOf(day, now.Location()), starts)
	first := civilOf(start)
	tl := Timeline{Start: start, End: dayfile.DayStart(start, 7), Columns: columns, first: first, last: first.AddDate(0, 0, 6)}
	if tl.holds(now) {
		tl.Now = now
	}
	return tl
}

// Truncated from the day's start, so a zone a quarter or half hour off UTC gets its own ten
// minutes.
func onItsTenMinutes(t time.Time) time.Time {
	dayStart := dayfile.DayStart(t, 0)
	return dayStart.Add(t.Sub(dayStart).Truncate(tenMinutes))
}

func dayStartOf(day time.Time, loc *time.Location) time.Time {
	y, m, d := day.Date()
	return dayfile.DayStart(time.Date(y, m, d, 12, 0, 0, 0, loc), 0)
}

func (tl Timeline) holds(t time.Time) bool {
	return !t.Before(tl.Start) && t.Before(tl.End)
}

func (tl Timeline) Named() (first, last time.Time, ok bool) {
	return tl.first, tl.last, !tl.first.IsZero()
}

func (tl Timeline) Step() time.Duration {
	return tl.span() / time.Duration(tl.across())
}

// Columns cut the span to the nanosecond, never rounded to minutes.
func (tl Timeline) Bounds(i int) (from, to time.Time) {
	return tl.edge(i), tl.edge(i + 1)
}

func (tl Timeline) edge(i int) time.Time {
	n := tl.across()
	return tl.Start.Add(time.Duration(mulDiv(int64(tl.span()), int64(min(max(i, 0), n)), int64(n))))
}

// -1 before the first column, Columns from End on.
func (tl Timeline) Column(t time.Time) int {
	switch {
	case t.Before(tl.Start):
		return -1
	case !t.Before(tl.End):
		return tl.Columns
	}
	i := int(mulDiv(int64(t.Sub(tl.Start)), int64(tl.across()), int64(tl.span())))
	if !t.Before(tl.edge(i + 1)) {
		i++
	}
	return i
}

func (tl Timeline) NowColumn() int {
	if tl.Now.IsZero() {
		return -1
	}
	return tl.Column(tl.Now)
}

// A live view says nothing that's over; a past week says all it held.
func (tl Timeline) over(last int) bool {
	_, _, named := tl.Named()
	return !named && last < tl.NowColumn()
}

// A column's moment is its middle, except now's column, which is now, as every later column is
// ahead of it.
func (tl Timeline) Moment(i int) time.Time {
	if i == tl.NowColumn() {
		return tl.Now
	}
	from, to := tl.Bounds(i)
	return from.Add(to.Sub(from) / 2)
}

func (tl Timeline) Midnights() []time.Time {
	var midnights []time.Time
	for at := dayfile.DayStart(tl.Start, 0); at.Before(tl.End); at = dayfile.DayStart(at, 1) {
		if !at.Before(tl.Start) {
			midnights = append(midnights, at)
		}
	}
	return midnights
}

// Each hour is where the clocks first read it. None the clocks skipped, and no day's start, which
// Midnights has.
func (tl Timeline) Hours(every int) []time.Time {
	every = max(every, 1)
	var hours []time.Time
	for day := dayfile.DayStart(tl.Start, 0); day.Before(tl.End); day = dayfile.DayStart(day, 1) {
		for hour := every; hour < 24; hour += every {
			at := dayfile.TimeOfDay(day, hour, 0)
			if at.Hour() == hour && at.Minute() == 0 && tl.holds(at) && !at.Equal(dayfile.DayStart(at, 0)) {
				hours = append(hours, at)
			}
		}
	}
	return hours
}

func (tl Timeline) span() time.Duration {
	return tl.End.Sub(tl.Start)
}

func (tl Timeline) across() int {
	return max(tl.Columns, 1)
}

// a, b must be 0 or more and c above 0. The product is 128-bit, so it can't overflow.
func mulDiv(a, b, c int64) int64 {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	q, _ := bits.Div64(hi, lo, uint64(c))
	return int64(q)
}
