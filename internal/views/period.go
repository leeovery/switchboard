package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/quota"
)

// Length is the dial's period length, by its last day. Its values are what the
// preferences keep, so they can't change.
type Length string

const (
	LengthThisWeek     Length = ""
	LengthToday        Length = "today"
	LengthThirtyDays   Length = "30-days"
	LengthTwelveWeeks  Length = "12-weeks"
	LengthTwelveMonths Length = "12-months"
)

var lengths = []Length{LengthToday, LengthThisWeek, LengthThirtyDays, LengthTwelveWeeks, LengthTwelveMonths}

type lengthIs struct {
	name, title, unit, within string
	ranged, now               string
	share                     monthPart
	rows                      TokensPeriod
}

var lengthsAre = map[Length]lengthIs{
	LengthToday: {
		name: "today", title: "TODAY", unit: "day", within: "today", ranged: "day", now: "today",
		share: days(1), rows: TokensByDay,
	},
	LengthThisWeek: {
		name: "this week", title: "THIS WEEK", unit: "week", within: "this week", ranged: "week", now: "this week",
		share: aWeek, rows: TokensByDay,
	},
	LengthThirtyDays: {
		name: "30 days", title: "LAST 30 DAYS", unit: "month", within: "in the last 30 days", ranged: "30 days", now: "now",
		share: aMonth, rows: TokensByDay,
	},
	LengthTwelveWeeks: {
		name: "12 weeks", title: "LAST 12 WEEKS", unit: "12 weeks", within: "in the last 12 weeks", ranged: "12 weeks", now: "now",
		share: twelveWeeks, rows: TokensByWeek,
	},
	LengthTwelveMonths: {
		name: "12 months", title: "LAST 12 MONTHS", unit: "12 months", within: "in the last 12 months", ranged: "12 months", now: "now",
		share: aYear, rows: TokensByMonth,
	},
}

func Lengths() []Length {
	return slices.Clone(lengths)
}

func RangeNames() []string {
	names := make([]string, len(lengths))
	for i, l := range lengths {
		names[i] = lengthsAre[l].ranged
	}
	return names
}

func (l Length) Known() bool {
	_, ok := lengthsAre[l]
	return ok
}

func (l Length) Name() string {
	return lengthsAre[l].name
}

func (l Length) Title() string {
	return lengthsAre[l].title
}

func (l Length) Within() string {
	return lengthsAre[l].within
}

func (l Length) Unit() string {
	return lengthsAre[l].unit
}

func (l Length) Rows() TokensPeriod {
	return lengthsAre[l].rows
}

func (l Length) Stepped(by int) (Length, bool) {
	i := slices.Index(lengths, l) + by
	if i < 0 || i >= len(lengths) {
		return l, false
	}
	return lengths[i], true
}

func (l Length) first(day time.Time, starts time.Weekday) time.Time {
	switch l {
	case LengthToday:
		return day
	case LengthThirtyDays:
		return day.AddDate(0, 0, -29)
	case LengthTwelveWeeks:
		return weeksTo(day, starts, 12)
	case LengthTwelveMonths:
		return yearAfter(day)
	}
	return weekOf(day, starts)
}

func (l Length) last(day time.Time, starts time.Weekday) time.Time {
	switch l {
	case LengthToday, LengthThirtyDays, LengthTwelveMonths:
		return day
	}
	return weekOf(day, starts).AddDate(0, 0, 6)
}

// No 12 months begin on the 1 March after a 29 February (yearAfter), so those
// after them end on the 28th and begin on the 29th.
func (l Length) after(day time.Time) time.Time {
	switch l {
	case LengthToday:
		return day.AddDate(0, 0, 1)
	case LengthThirtyDays:
		return day.AddDate(0, 0, 30)
	case LengthTwelveWeeks:
		return day.AddDate(0, 0, 7*12)
	case LengthTwelveMonths:
		return day.AddDate(0, 0, 1).AddDate(1, 0, -1)
	}
	return day.AddDate(0, 0, 7)
}

func (l Length) endingOn(day, today time.Time, starts time.Weekday) Period {
	if last := l.last(day, starts); last.Before(today) {
		return Period{length: l, last: last.Format(time.DateOnly)}
	}
	return l.Now()
}

func (l Length) share() monthPart {
	return lengthsAre[l].share
}

// Comparable, so what a page was built of can be told alike.
type Period struct {
	length Length
	// "" while the period reaches today.
	last string
}

func (l Length) Now() Period {
	return Period{length: l}
}

func (p Period) Length() Length {
	return p.length
}

// It reports false once the period holds the day work began, or lies before it.
// A zero began isn't known and never stops it.
func (p Period) Back(now time.Time, starts time.Weekday, began time.Time) (Period, bool) {
	today := dayfile.CivilOf(now)
	p = p.at(today, starts)
	s := p.spanAt(today, starts)
	if s.earliest(began) {
		return p, false
	}
	return p.length.endingOn(s.first.AddDate(0, 0, -1), today, starts), true
}

func (p Period) On(now time.Time, starts time.Weekday) (Period, bool) {
	today := dayfile.CivilOf(now)
	p = p.at(today, starts)
	s := p.spanAt(today, starts)
	if !s.gone {
		return p, false
	}
	return p.length.endingOn(p.length.after(s.last), today, starts), true
}

func (p Period) Shorter(now time.Time, starts time.Weekday) (Period, bool) {
	return p.lengthened(-1, dayfile.CivilOf(now), starts)
}

func (p Period) Longer(now time.Time, starts time.Weekday) (Period, bool) {
	return p.lengthened(1, dayfile.CivilOf(now), starts)
}

func (p Period) lengthened(by int, today time.Time, starts time.Weekday) (Period, bool) {
	p = p.at(today, starts)
	length, ok := p.length.Stepped(by)
	if !ok {
		return p, false
	}
	return length.endingOn(p.spanAt(today, starts).last, today, starts), true
}

// A period gone can reach today again if the clock goes back.
func (p Period) at(today time.Time, starts time.Weekday) Period {
	if last, gone := p.ends(); gone {
		return p.length.endingOn(last, today, starts)
	}
	return p
}

func (p Period) ends() (time.Time, bool) {
	if p.last == "" {
		return time.Time{}, false
	}
	day, _ := dayfile.Civil(p.last)
	return day, true
}

// A week length's last is its week's end, even while it's still running.
type periodSpan struct {
	first, last, today time.Time
	gone               bool
	weeksBack          int
}

func (p Period) spanAt(today time.Time, starts time.Weekday) periodSpan {
	end, gone := p.at(today, starts).ends()
	if !gone {
		end = today
	}
	s := periodSpan{first: p.length.first(end, starts), last: p.length.last(end, starts), today: today, gone: gone}
	s.weeksBack = int(weekOf(today, starts).Sub(s.lastWeek(starts)) / (7 * 24 * time.Hour))
	return s
}

func (s periodSpan) after() periodSpan {
	return periodSpan{first: s.last.AddDate(0, 0, 1), last: s.today, today: s.today}
}

func (s periodSpan) earliest(began time.Time) bool {
	return !began.IsZero() && s.first.Format(time.DateOnly) <= beganOn(began)
}

func (p Period) From(now time.Time, starts time.Weekday) time.Time {
	start, _, _ := dayfile.Day(p.spanAt(dayfile.CivilOf(now), starts).first.Format(time.DateOnly))
	return start
}

func (p Period) Until(now time.Time, starts time.Weekday) (time.Time, bool) {
	s := p.spanAt(dayfile.CivilOf(now), starts)
	if !s.gone {
		return time.Time{}, false
	}
	_, end, _ := dayfile.Day(s.last.Format(time.DateOnly))
	return end, true
}

func (p Period) Day(now time.Time, starts time.Weekday) (date string, gone, ok bool) {
	if p.length != LengthToday {
		return "", false, false
	}
	s := p.spanAt(dayfile.CivilOf(now), starts)
	return s.last.Format(time.DateOnly), s.gone, true
}

func (p Period) shape(today time.Time, starts time.Weekday) periodShape {
	s := p.spanAt(today, starts)
	first, last := s.first.Format(time.DateOnly), s.last.Format(time.DateOnly)
	return periodShape{
		of:    func(date string) (string, bool) { return first, first <= date && date <= last },
		dates: func(string) (string, string) { return first, last },
		share: p.length.share(),
	}
}

// A limit is hit once a window at most. A window whose key gives no length is
// taken as an hour.
func LimitsHitMost(key string) int {
	length, ok := quota.Length(key)
	if !ok {
		length = time.Hour
	}
	span := longestSpan()
	return int((span+length-1)/length) + 1
}

// 2028 puts a 29 February in the last 12 months, the most days they hold.
func longestSpan() time.Duration {
	day := time.Date(2028, time.March, 1, 0, 0, 0, 0, time.UTC)
	var longest time.Duration
	for _, l := range lengths {
		longest = max(longest, l.last(day, time.Monday).AddDate(0, 0, 1).Sub(l.first(day, time.Monday)))
	}
	return longest
}
