package capture

import (
	"math"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/score"
)

// Day 0 is Monday 29 September 2025. eightWeeks is Monday 10 August 2026,
// thisWeek Monday 28 September, and today Thursday 1 October.
const (
	eightWeeks = 315
	thisWeek   = 364
	today      = 367
)

func civil(d int) time.Time {
	return time.Date(2025, time.September, 29+d, 0, 0, 0, 0, time.UTC)
}

func dayOf(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(civil(0)) / (24 * time.Hour))
}

func dayStart(now time.Time, d int) time.Time {
	return dayAt(now, d, 0, 0, 0)
}

func dayAt(now time.Time, d, hour, minute, second int) time.Time {
	return clockOn(civil(d), hour, minute, second, now.Location())
}

// clockOn stays on date's date, where time.Date puts a midnight the clocks skip
// on the day before. A skipped time comes no later than the first after the
// skip, so times keep their order.
func clockOn(date time.Time, hour, minute, second int, loc *time.Location) time.Time {
	y, m, d := date.Date()
	noon := time.Date(y, m, d, 12, 0, 0, 0, loc)
	at := dayfile.TimeOfDay(noon, hour, minute).Add(time.Duration(second) * time.Second)
	return score.Earlier(at, dayfile.TimeOfDay(noon, hour, minute+1))
}

// From Monday.
var weekdayWeights = [7]float64{1.0, 1.15, 1.1, 1.05, .8, .12, .06}

func empty(d int) bool {
	return d%7 == 6 && d%3 == 0 || d%7 == 5 && d%5 == 0
}

func busy(d int) float64 {
	if empty(d) {
		return 0
	}
	growth := .45 + .55*float64(d)/today
	return max(growth*weekdayWeights[d%7]*(1+.35*math.Sin(float64(d)*1.7)*math.Sin(float64(d)*.23)), 0)
}

func accountBusy(id string, d int) float64 {
	if empty(d) {
		return 0
	}
	phase := 0
	for _, r := range id {
		phase += int(r)
	}
	return max(weekdayWeights[d%7]*(1+.35*math.Sin(float64(d-eightWeeks)*1.7+float64(phase%11))), 0)
}

type weekClock struct {
	day          time.Weekday
	hour, minute int
}

// The Overview's frames reset spare on Thursdays at 18:00, but the frames of
// ten draw its week of 21 September as ended, so it resets Tuesdays at 14:00.
var weekResets = map[string]weekClock{
	"work": {time.Sunday, 21, 0}, "personal": {time.Sunday, 2, 0}, "side": {time.Monday, 10, 0},
	"client": {time.Sunday, 23, 0}, "spare": {time.Tuesday, 14, 0}, "lab": {time.Monday, 8, 0},
	"team": {time.Saturday, 22, 0}, "extra": {time.Wednesday, 7, 0}, "ops": {time.Monday, 14, 0},
	"studio": {time.Sunday, 6, 0},
}

// weekReset is the reset weeks after the next one, or before it where negative.
func weekReset(id string, now time.Time, weeks int) time.Time {
	c := weekResets[id]
	y, m, d := now.Date()
	on := func(days int) time.Time {
		return clockOn(time.Date(y, m, d+days, 0, 0, 0, 0, time.UTC), c.hour, c.minute, 0, now.Location())
	}
	ahead := (int(c.day) - int(now.Weekday()) + 7) % 7
	if !on(ahead).After(now) {
		ahead += 7
	}
	return on(ahead + 7*weeks)
}

// Percent full in each of the eight weeks from 10 August. The last is still
// running.
var peaks = map[string][8]float64{
	"work":     {72, 88, 100, 94, 100, 81, 100, 34},
	"personal": {64, 70, 58, 77, 69, 90, 85, 66},
	"side":     {22, 35, 41, 30, 52, 47, 60, 78},
	"client":   {40, 52, 48, 61, 55, 58, 63, 47},
	"spare":    {5, 8, 3, 10, 6, 4, 9, 5},
	"lab":      {60, 72, 70, 66, 81, 75, 79, 58},
	"team":     {80, 92, 100, 88, 100, 95, 100, 83},
	"extra":    {15, 22, 18, 30, 25, 19, 28, 12},
	"ops":      {30, 35, 28, 41, 33, 38, 36, 29},
	"studio":   {45, 50, 62, 48, 55, 58, 52, 41},
}

// 5-hour limits reached in each of the eight weeks.
var fiveHourLimits = map[string][8]int{
	"work":     {3, 4, 6, 5, 7, 4, 6, 2},
	"personal": {1, 2, 0, 2, 1, 3, 2, 0},
	"side":     {0, 0, 1, 0, 1, 0, 1, 1},
	"client":   {0, 0, 0, 1, 0, 0, 1, 0},
	"lab":      {1, 2, 1, 1, 3, 2, 2, 1},
	"team":     {2, 3, 5, 3, 6, 4, 5, 2},
	"studio":   {0, 1, 0, 0, 1, 0, 0, 0},
}

func limitDay(id string, d int) bool {
	week, weekday := max(d-eightWeeks, 0)/7, d%7
	return weekday < 5 && (weekday*3+week)%5 < fiveHourLimits[id][week]
}
