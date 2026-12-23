package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
)

type BucketUnit int

const (
	ByHour BucketUnit = iota
	ByTwoHours
	ByDay
	ByWeek
	ByMonth
)

// Start is as dayfile.Civil gives a day, or for an hour, as hourBuckets gives it.
type Bucket struct {
	Start time.Time
	Label string
	Axis  string
}

// Peak is -1 where nothing is worth anything. ToCome counts the last buckets still to come. A gone
// period has none that is now's.
type WorthBy struct {
	Unit    BucketUnit
	Buckets []WorthBucket
	Peak    int
	ToCome  int
	Gone    bool
}

type WorthBucket struct {
	Bucket
	Worth
}

func (by WorthBy) PeakNamed() string {
	if by.Peak < 0 {
		return ""
	}
	b := by.Buckets[by.Peak]
	switch by.Unit {
	case ByHour:
		return prose.TimeOfDay(b.Start, b.Start)
	case ByTwoHours:
		from := time.Duration(by.Peak*hoursSpanned) * time.Hour
		return prose.ClockSpan(from, from+hoursSpanned*time.Hour)
	case ByWeek:
		return "week of " + b.Label
	case ByMonth:
		if by.named(b.Label) > 1 {
			return prose.Month(b.Start, true)
		}
	}
	return b.Label
}

func (by WorthBy) named(label string) int {
	n := 0
	for _, b := range by.Buckets {
		if b.Label == label {
			n++
		}
	}
	return n
}

func (by WorthBy) Now() int {
	if by.Gone {
		return -1
	}
	return len(by.Buckets) - 1 - by.ToCome
}

// The finest first.
type WorthCharts []WorthBy

func (c WorthCharts) Fitting(fits func(buckets int) bool) WorthBy {
	for _, by := range c {
		if fits(len(by.Buckets)) {
			return by
		}
	}
	return c.Coarsest()
}

func (c WorthCharts) Coarsest() WorthBy {
	if len(c) == 0 {
		return WorthBy{Peak: -1}
	}
	return c[len(c)-1]
}

type dayWorths map[string]Worth

func (d dayWorths) add(date string, w Worth) {
	day := d[date]
	day.add(w)
	d[date] = day
}

// The most a coarsest chart has: 12 weeks or 12 months begun part-way through the first.
const BucketsMost = 13

const hoursSpanned = 2

type hourWorths struct {
	date  string
	worth [24]Worth
}

// Days before the work began aren't charted, so they don't read as days of nothing. A day is
// charted by hours only if the hours are its own and the work had begun by it.
func worthCharts(period Period, now time.Time, starts time.Weekday, began time.Time, days dayWorths, hours *hourWorths) WorthCharts {
	today := dayfile.CivilOf(now)
	span := period.spanAt(today, starts)
	first, last := begunFrom(span.first, began), span.last
	charts := WorthCharts{days.by(ByDay, dayBuckets(first, last), first, last, today)}
	switch period.length {
	case LengthToday:
		if hours != nil && !first.After(last) && period.hourly(hours.date, now, starts) {
			hourly := byHour(*hours, now)
			charts = WorthCharts{hourly, byTwoHours(hourly)}
		}
	case LengthThirtyDays, LengthTwelveWeeks:
		charts = append(charts, days.by(ByWeek, weekBuckets(first, last, starts), first, last, today))
	case LengthTwelveMonths:
		charts = WorthCharts{days.by(ByWeek, weekBuckets(first, last, starts), first, last, today), days.by(ByMonth, monthBuckets(first, last), first, last, today)}
	}
	for i := range charts {
		charts[i].Gone = span.gone
	}
	return charts
}

func (p Period) hourly(date string, now time.Time, starts time.Weekday) bool {
	day, _, ok := p.Day(now, starts)
	return ok && day == date
}

func byHour(hours hourWorths, now time.Time) WorthBy {
	on, _, _ := dayfile.Day(hours.date)
	heads := hourBuckets(on)
	by := WorthBy{Unit: ByHour, Buckets: make([]WorthBucket, len(heads))}
	for h, b := range heads {
		by.Buckets[h] = WorthBucket{Bucket: b, Worth: hours.worth[h]}
		if b.Start.After(now) {
			by.ToCome++
		}
	}
	return peaked(by)
}

func byTwoHours(hourly WorthBy) WorthBy {
	by := WorthBy{Unit: ByTwoHours, Buckets: make([]WorthBucket, len(hourly.Buckets)/hoursSpanned), ToCome: hourly.ToCome / hoursSpanned}
	for h, b := range hourly.Buckets {
		span := &by.Buckets[h/hoursSpanned]
		if h%hoursSpanned == 0 {
			span.Bucket = b.Bucket
		}
		span.add(b.Worth)
	}
	return peaked(by)
}

func (d dayWorths) by(unit BucketUnit, heads []Bucket, first, last, today time.Time) WorthBy {
	by := WorthBy{Unit: unit, Buckets: make([]WorthBucket, len(heads))}
	for i, b := range heads {
		end := last.AddDate(0, 0, 1)
		if i+1 < len(heads) {
			end = heads[i+1].Start
		}
		by.Buckets[i].Bucket = b
		for day := score.Later(b.Start, first); day.Before(end) && !day.After(last); day = day.AddDate(0, 0, 1) {
			by.Buckets[i].add(d[day.Format(time.DateOnly)])
		}
		if b.Start.After(today) {
			by.ToCome++
		}
	}
	return peaked(by)
}

func peaked(by WorthBy) WorthBy {
	by.Peak = -1
	for i, b := range by.Buckets {
		if b.amount() > 0 && (by.Peak < 0 || b.amount() > by.Buckets[by.Peak].amount()) {
			by.Peak = i
		}
	}
	return by
}

// An hour a clock change repeats is one bucket, and one it skips starts with the next.
func hourBuckets(t time.Time) []Bucket {
	heads := make([]Bucket, 24)
	for h := range heads {
		named := prose.HourNamed(h)
		heads[h] = Bucket{Start: dayfile.TimeOfDay(t.Local(), h, 0), Label: named, Axis: named}
	}
	return heads
}

func dayBuckets(first, last time.Time) []Bucket {
	named := prose.DayMonth
	if last.Sub(first) < 7*24*time.Hour {
		named = func(d time.Time) string { return prose.Weekday(d.Weekday()) }
	}
	var heads []Bucket
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		heads = append(heads, Bucket{Start: d, Label: named(d), Axis: named(d)})
	}
	return heads
}

func weekBuckets(first, last time.Time, starts time.Weekday) []Bucket {
	var heads []Bucket
	month := ""
	for week := weekOf(first, starts); !week.After(last); week = week.AddDate(0, 0, 7) {
		b := Bucket{Start: week, Label: prose.DayMonth(week)}
		if named := prose.Month(score.Later(week, first), false); named != month {
			b.Axis, month = named, named
		}
		heads = append(heads, b)
	}
	return heads
}

func monthBuckets(first, last time.Time) []Bucket {
	var heads []Bucket
	for month := first.AddDate(0, 0, 1-first.Day()); !month.After(last); month = month.AddDate(0, 1, 0) {
		named := prose.Month(month, false)
		heads = append(heads, Bucket{Start: month, Label: named, Axis: named})
	}
	return heads
}
