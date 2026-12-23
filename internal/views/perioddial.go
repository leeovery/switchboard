package views

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
)

type Dial struct {
	span periodSpan
	// now in the local zone, the one the period's days are reckoned in.
	local                            time.Time
	length                           Length
	name, short, title, within, when string
	earliest                         bool
}

func DialOf(period Period, now time.Time, starts time.Weekday, began time.Time) Dial {
	s := period.spanAt(dayfile.CivilOf(now), starts)
	l := period.length
	d := Dial{
		span: s, local: now.Local(), length: l, name: l.Name(), short: l.Name(), title: l.Title(), within: l.Within(),
		when: lengthsAre[l].now, earliest: s.earliest(began),
	}
	if s.gone {
		d.when = l.goneWhen(s)
		d.name, d.within = l.goneSaid(s, d.when)
		d.short, d.title = l.goneShort(s, d.name), strings.ToUpper(d.name)
	}
	return d
}

func (l Length) goneWhen(s periodSpan) string {
	switch l {
	case LengthToday:
		if s.yesterday() {
			return "yesterday"
		}
		return prose.DayAt(s.today, s.last)
	case LengthThisWeek:
		if s.weeksBack == 1 {
			return "last week"
		}
		return prose.DaysAt(s.today, s.first, s.last)
	}
	return "to " + prose.DayMonthAt(s.today, s.last)
}

func (l Length) goneSaid(s periodSpan, when string) (name, within string) {
	switch {
	case l == LengthToday && s.yesterday(), l == LengthThisWeek && s.weeksBack == 1:
		return when, when
	case l == LengthToday:
		return when, "on " + when
	case l == LengthThisWeek:
		name = "week of " + prose.DayMonthAt(s.today, s.first)
	default:
		name = l.Name() + " " + when
	}
	return name, "in the " + name
}

func (s periodSpan) yesterday() bool {
	return s.last.AddDate(0, 0, 1).Equal(s.today)
}

func (l Length) goneShort(s periodSpan, name string) string {
	switch l {
	case LengthToday:
		if !s.yesterday() && s.last.Year() != s.today.Year() {
			return prose.DayMonthYear(s.last)
		}
		return name
	case LengthThisWeek:
		return "the week"
	}
	return l.Name()
}

func (d Dial) Range() string {
	return lengthsAre[d.length].ranged
}

func (d Dial) When() string {
	return d.when
}

func (d Dial) Name() string {
	return d.name
}

// A period gone is never short-named as now: "the week", not "this week".
func (d Dial) Short() string {
	return d.short
}

func (d Dial) Title() string {
	return d.title
}

func (d Dial) Within() string {
	return d.within
}

func (d Dial) Gone() bool {
	return d.span.gone
}

func (d Dial) AtNow() bool {
	return !d.span.gone
}

func (d Dial) Earliest() bool {
	return d.earliest
}

func (d Dial) Shortest() bool {
	_, shorter := d.length.Stepped(-1)
	return !shorter
}

func (d Dial) Longest() bool {
	_, longer := d.length.Stepped(1)
	return !longer
}

func (d Dial) Widest() (ranged, when string) {
	if d.span.gone {
		return widestGone()
	}
	return widestNow()
}

func widestNow() (ranged, when string) {
	for _, l := range lengths {
		ranged, when = wider(ranged, when, lengthsAre[l].ranged, lengthsAre[l].now)
	}
	return ranged, when
}

// Weeks start on Monday: a week over a year's end begins on a two-figure day
// whichever day weeks start, so the widths don't depend on it.
var widestGone = sync.OnceValues(func() (ranged, when string) {
	from, today := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, time.June, 1, 0, 0, 0, 0, time.UTC)
	for _, l := range lengths {
		for day := from; day.Year() < 2026; day = day.AddDate(0, 0, 1) {
			s := l.endingOn(day, today, time.Monday).spanAt(today, time.Monday)
			ranged, when = wider(ranged, when, lengthsAre[l].ranged, l.goneWhen(s))
		}
	}
	return ranged, when
})

func wider(ranged, when, otherRanged, otherWhen string) (string, string) {
	if cells(otherRanged)+cells(otherWhen) > cells(ranged)+cells(when) {
		return otherRanged, otherWhen
	}
	return ranged, when
}

// A rune a cell, true of every word the readout says.
func cells(words string) int {
	return utf8.RuneCountInString(words)
}

// A period gone never says a time as now does.
func (d Dial) TimeSaid(t time.Time) string {
	switch {
	case !d.span.gone:
		return prose.Lately(d.local, t)
	case d.span.first.Equal(d.span.last):
		return prose.TimeOfDay(d.local, t)
	case d.span.last.Sub(dayfile.CivilOf(t)) < 7*24*time.Hour:
		return prose.Clock(d.local, t)
	}
	return prose.DayMonthTimeAt(d.local, t)
}
