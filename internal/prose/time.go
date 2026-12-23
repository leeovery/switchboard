package prose

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// A time is told in the zone of the now it's told at, a day by the date it has in its own.
const (
	timeLayout         = "15:04"
	hourLayout         = "15"
	secondsLayout      = time.TimeOnly
	clockLayout        = "Mon 15:04"
	pastLayout         = "2 Jan 15:04"
	pastInYearLayout   = "2 Jan 2006 15:04"
	readingLayout      = "Mon 2 Jan 15:04"
	dayLayout          = "Mon 2 Jan"
	dayInYearLayout    = "Mon 2 Jan 2006"
	dateLayout         = "2"
	dayMonthLayout     = "2 Jan"
	dayMonthYearLayout = "2 Jan 2006"
	monthLayout        = "Jan"
	monthYearLayout    = "Jan 2006"
)

// Clock is "Mon 18:10".
func Clock(now, t time.Time) string {
	return t.In(now.Location()).Format(clockLayout)
}

func TimeOfDayWidest() string {
	return time.Date(2001, time.March, 28, 23, 59, 0, 0, time.UTC).Format(timeLayout)
}

func TimeOfDay(now, t time.Time) string {
	return t.In(now.Location()).Format(timeLayout)
}

func HourNamed(hour int) string {
	return time.Date(0, time.January, 1, hour, 0, 0, 0, time.UTC).Format(hourLayout)
}

func ToTheSecond(now, t time.Time) string {
	return t.In(now.Location()).Format(secondsLayout)
}

// Reading is "Tue 6 Oct 22:14".
func Reading(now, t time.Time) string {
	return t.In(now.Location()).Format(readingLayout)
}

// Dated is "16:05" today, else "Fri 04:06".
func Dated(now, t time.Time) string {
	if SameDay(now, t, now) {
		return TimeOfDay(now, t)
	}
	return Clock(now, t)
}

// DatedAfar is Dated, but "28 Sep 15:08" from a week away, either side.
func DatedAfar(now, t time.Time) string {
	if WithinWeek(now, t) && WithinWeek(t.In(now.Location()), now) {
		return Dated(now, t)
	}
	return DayMonthTime(now, t)
}

// RunOut is Dated within a day, then the weekday alone, as a forecast days out misses by a day
// or more.
func RunOut(now, t time.Time) string {
	if t.Sub(now) <= 24*time.Hour {
		return Dated(now, t)
	}
	at := t.In(now.Location())
	if weekOn(now, t) {
		return Day(at)
	}
	return Weekday(at.Weekday())
}

// A week on, the weekday alone would read as today.
func weekOn(now, t time.Time) bool {
	return t.Sub(now) > 24*time.Hour && t.In(now.Location()).Weekday() == now.Weekday()
}

// Befell is Dated, but "5 Nov 15:00" on today's weekday a week or more back.
func Befell(now, t time.Time) string {
	if weekBack(now, t) {
		return DayMonthTime(now, t)
	}
	return Dated(now, t)
}

func weekBack(now, t time.Time) bool {
	return t.Before(now) && !SameDay(now, t, now) && t.In(now.Location()).Weekday() == now.Weekday()
}

func BefellWidth() int {
	twoFigures := time.Date(2000, time.January, 10, 23, 59, 0, 0, time.UTC)
	return max(DatedWidth(), utf8.RuneCountInString(DayMonthTime(twoFigures, twoFigures)))
}

func RunOutWidth() int {
	return max(DatedWidth(), utf8.RuneCountInString(DayWidest()))
}

func DatedWidth() int {
	var t time.Time
	return max(utf8.RuneCountInString(TimeOfDay(t, t)), utf8.RuneCountInString(Clock(t, t)))
}

// Brief is "15:54" today, else "Fri".
func Brief(now, t time.Time) string {
	if SameDay(now, t, now) {
		return TimeOfDay(now, t)
	}
	return Weekday(t.In(now.Location()).Weekday())
}

// BriefDated is Brief, but "12 Nov" on today's weekday a week or more on.
func BriefDated(now, t time.Time) string {
	if weekOn(now, t) {
		return DayMonth(t.In(now.Location()))
	}
	return Brief(now, t)
}

func SameDay(now, a, b time.Time) bool {
	return a.In(now.Location()).Format(time.DateOnly) == b.In(now.Location()).Format(time.DateOnly)
}

// Stint is "12:02 – 14:31", or "14:31 – now" for a zero to. dated adds days, as in
// "yesterday 16:40 – 18:05".
func Stint(now, from, to time.Time, dated bool) string {
	start, end := TimeOfDay(now, from), "now"
	if !to.IsZero() {
		end = TimeOfDay(now, to)
	}
	if dated {
		start = withDay(now, from)
		if !to.IsZero() {
			end = Later(now, from, to)
		}
	}
	return start + " – " + end
}

func StintWidest() string {
	now := time.Date(2001, time.March, 28, 12, 0, 0, 0, time.UTC)
	widest := ""
	for _, back := range []int{0, 1, 3, 60} {
		from := now.AddDate(0, 0, -back).Add(-time.Minute)
		ends := []time.Time{{}, from.Add(time.Minute)}
		if back > 0 {
			ends = append(ends, now.AddDate(0, 0, -1), now.Add(-time.Minute/2))
		}
		for _, to := range ends {
			for _, dated := range []bool{false, true} {
				if said := Stint(now, from, to, dated); utf8.RuneCountInString(said) > utf8.RuneCountInString(widest) {
					widest = said
				}
			}
		}
	}
	return widest
}

// Later is t beside start, which names its own day: "16:02", or "yesterday 23:10".
func Later(now, start, t time.Time) string {
	if SameDay(now, start, t) {
		return TimeOfDay(now, t)
	}
	return withDay(now, t)
}

func withDay(now, t time.Time) string {
	if SameDay(now, t, now) {
		return "today " + TimeOfDay(now, t)
	}
	return Past(now, t)
}

// Past is "12:47", "yesterday 15:08", "Tue 15:08" within the week, else "28 Sep 15:08".
func Past(now, t time.Time) string {
	t = t.In(now.Location())
	switch days := daysBetween(t, now); {
	case days == 0:
		return TimeOfDay(now, t)
	case days == 1:
		return yesterday + TimeOfDay(now, t)
	case WithinWeek(now, t):
		return Clock(now, t)
	}
	return DayMonthTime(now, t)
}

// PastAt is Past, with the year where Past gives a date of another year.
func PastAt(now, t time.Time) string {
	if !WithinWeek(now, t) {
		return DayMonthTimeAt(now, t)
	}
	return Past(now, t)
}

const yesterday = "yesterday "

// DayGone is "today", "yesterday", "Tue" or "Mon 21 Sep".
func DayGone(now, t time.Time) string {
	return dayBefore(now, t, "today", func(d time.Time) string { return DayAt(now, d) })
}

// Begun is "14:12", "yesterday 15:08", "Tue 09:12" or "Mon 21 Sep 09:12".
func Begun(now, t time.Time) string {
	return strings.TrimSpace(dayBefore(now, t, "", Day) + " " + TimeOfDay(now, t))
}

// Lately is "14:12", "yesterday", "Tue" or "3 Oct".
func Lately(now, t time.Time) string {
	return dayBefore(now, t, TimeOfDay(now, t), DayMonth)
}

func dayBefore(now, t time.Time, today string, before func(time.Time) string) string {
	t = t.In(now.Location())
	switch days := daysBetween(t, now); {
	case days <= 0:
		return today
	case days == 1:
		return strings.TrimSpace(yesterday)
	case WithinWeek(now, t):
		return Weekday(t.Weekday())
	}
	return before(t)
}

// PastWidest is for measuring: the width then holds as t's day recedes.
func PastWidest(now, t time.Time) string {
	return yesterday + TimeOfDay(now, t)
}

func LaterWidest(now, start, t time.Time) string {
	if SameDay(now, start, t) {
		return TimeOfDay(now, t)
	}
	return PastWidest(now, t)
}

// WithinWeek reports t, before now, on today or one of the six days before.
func WithinWeek(now, t time.Time) bool {
	return daysBetween(t, now) < 7
}

// NotReadSince is "not read since 14:20" and, short, "read 14:20".
func NotReadSince(now, t time.Time) (full, short string) {
	when, brief := Past(now, t), DayMonth(t.In(now.Location()))
	if WithinWeek(now, t) {
		when, brief = Dated(now, t), Brief(now, t)
	}
	return "not read since " + when, "read " + brief
}

func daysBetween(t, now time.Time) int {
	return dayfile.DaysBetween(t, now, now.Location())
}

// Day is "Wed 30 Sep".
func Day(d time.Time) string {
	return d.Format(dayLayout)
}

// WeeksTo is "the 4 weeks to Wed 30 Sep".
func WeeksTo(weeks int, last time.Time) string {
	return "the " + Counted(weeks, "week") + " to " + Day(last)
}

func DayWidest() string {
	return Day(time.Date(2000, time.January, 10, 0, 0, 0, 0, time.UTC))
}

// DayInYear is "Wed 7 Oct 2026".
func DayInYear(d time.Time) string {
	return d.Format(dayInYearLayout)
}

// DayMonth is "24 Aug".
func DayMonth(d time.Time) string {
	return d.Format(dayMonthLayout)
}

// DayMonthYear is "7 Oct 2026".
func DayMonthYear(d time.Time) string {
	return d.Format(dayMonthYearLayout)
}

// DayAt is Day, with the year if it isn't now's.
func DayAt(now, d time.Time) string {
	if d.Year() != now.Year() {
		return DayInYear(d)
	}
	return Day(d)
}

// DayMonthAt is DayMonth, with the year if it isn't now's.
func DayMonthAt(now, d time.Time) string {
	if d.Year() != now.Year() {
		return DayMonthYear(d)
	}
	return DayMonth(d)
}

// DaysAt is "14–20 Sep" or "28 Sep–4 Oct", with years where they differ from now's.
func DaysAt(now, first, last time.Time) string {
	from := DayMonth(first)
	switch {
	case first.Year() != last.Year():
		from = DayMonthYear(first)
	case first.Month() == last.Month():
		from = first.Format(dateLayout)
	}
	return from + "–" + DayMonthAt(now, last)
}

// DayMonthTime is "21 Aug 21:40".
func DayMonthTime(now, t time.Time) string {
	return t.In(now.Location()).Format(pastLayout)
}

// DayMonthTimeAt is DayMonthTime, with the year if it isn't now's.
func DayMonthTimeAt(now, t time.Time) string {
	if t = t.In(now.Location()); t.Year() != now.Year() {
		return t.Format(pastInYearLayout)
	}
	return t.Format(pastLayout)
}

func expiresVerb(up bool) string {
	if up {
		return "expired"
	}
	return "expires"
}

func Month(d time.Time, withYear bool) string {
	if withYear {
		return d.Format(monthYearLayout)
	}
	return d.Format(monthLayout)
}

func Weekday(d time.Weekday) string {
	return d.String()[:3]
}

func WeekdayPair(d time.Weekday) string {
	return d.String()[:2]
}

func WeekdayInitial(d time.Weekday) string {
	return d.String()[:1]
}
