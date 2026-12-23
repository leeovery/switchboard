package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
)

// HoursPage is WHEN YOU WORK: requests by weekday and hour over the 28 days
// ending yesterday. A day whose hours aren't known leaves its weekday's divisor
// rather than counting as none. With no day known, every field is zero.
type HoursPage struct {
	Days []HoursDay
	// Cuts and KeyCuts are empty where days are known but no hour is active.
	Cuts    []float64
	KeyCuts []string
	// Weeks counts a part week whole. An unknown day between two counted doesn't
	// narrow it.
	Weeks       int
	Description string
}

type HoursDay struct {
	Weekday time.Weekday
	Name    string
	Known   int
	Hours   [hoursADay]HoursTile
}

type HoursTile struct {
	Requests float64
	Level    int
}

const (
	hoursWeeks = 4
	hoursADay  = 24
	weekdays   = 7
)

func (p Past) Hours() HoursPage {
	today := dayfile.CivilOf(p.in.Now)
	first := p.counted(today.AddDate(0, 0, -hoursWeeks*weekdays)).Format(time.DateOnly)
	last := today.AddDate(0, 0, -1).Format(time.DateOnly)
	var tally hoursTally
	for _, d := range between(p.days, first, last) {
		tally.add(d)
	}
	return tally.page(p.in.WeekStarts)
}

type hoursTally struct {
	sums        [weekdays][hoursADay]int
	known       [weekdays]int
	first, last time.Time
}

func (t *hoursTally) add(d Day) {
	hours, ok := dayHours(d)
	day, dated := dayfile.Civil(d.Day)
	if !ok || !dated {
		return
	}
	weekday := day.Weekday()
	t.known[weekday]++
	for hour, n := range hours {
		t.sums[weekday][hour] += n
	}
	if t.first.IsZero() {
		t.first = day
	}
	t.last = day
}

func (t *hoursTally) page(weekStarts time.Weekday) HoursPage {
	if t.last.IsZero() {
		return HoursPage{}
	}
	page := HoursPage{Days: make([]HoursDay, weekdays), Weeks: t.weeks()}
	var active []float64
	for i := range page.Days {
		row := t.row((weekStarts + time.Weekday(i)) % weekdays)
		for _, tile := range row.Hours {
			if tile.Requests > 0 {
				active = append(active, tile.Requests)
			}
		}
		page.Days[i] = row
	}
	page.Cuts = quarterCuts(active)
	for i := range page.Days {
		for h := range page.Days[i].Hours {
			tile := &page.Days[i].Hours[h]
			tile.Level = shade(tile.Requests, page.Cuts)
		}
	}
	page.KeyCuts, page.Description = hoursKeyCuts(page.Cuts), prose.WeeksTo(page.Weeks, t.last)
	return page
}

func (t *hoursTally) row(weekday time.Weekday) HoursDay {
	row := HoursDay{Weekday: weekday, Name: prose.Weekday(weekday), Known: t.known[weekday]}
	if row.Known == 0 {
		return row
	}
	for hour, n := range t.sums[weekday] {
		row.Hours[hour].Requests = float64(n) / float64(row.Known)
	}
	return row
}

func (t *hoursTally) weeks() int {
	days := int(t.last.Sub(t.first).Hours()/24) + 1
	return (days + weekdays - 1) / weekdays
}

func dayHours(d Day) ([hoursADay]int, bool) {
	var hours [hoursADay]int
	for _, a := range d.Accounts {
		for _, m := range a.Models {
			counted, ok := modelHours(m.ModelDay)
			if !ok {
				return [hoursADay]int{}, false
			}
			for hour, n := range counted {
				hours[hour] += n
			}
		}
	}
	return hours, true
}

// Hours are unknown where the summary never counted them, unless none went
// upstream, or where they don't sum to Upstream, as after a hand edit. The copy
// matters: the array may be the held summary's own.
func modelHours(m ledger.ModelDay) ([hoursADay]int, bool) {
	if m.Hours == nil {
		return [hoursADay]int{}, m.Upstream == 0
	}
	hours, sum := *m.Hours, 0
	for _, n := range hours {
		if n < 0 {
			return [hoursADay]int{}, false
		}
		sum += n
	}
	return hours, sum == m.Upstream
}

// In hundredths of a request, so a half rounds up as written, not as a float's
// tenth falls.
var hoursKeySteps = []struct {
	hundredths float64
	places     int
}{{1000, 0}, {100, 0}, {10, 1}, {1, 2}}

// An hour's average is over four days at most, so two cuts that differ do by a
// twelfth at least, which a hundredth keeps apart.
func hoursKeyCuts(cuts []float64) []string {
	scaled, steps := make([]float64, len(cuts)), make([]int, len(cuts))
	for i, cut := range cuts {
		scaled[i] = cut * 100
		steps[i] = coarsestStep(scaled[i])
	}
	for refined(scaled, steps) {
	}
	words := make([]string, len(cuts))
	for i, cut := range roundedAt(scaled, steps) {
		words[i] = prose.GroupedTo(cut/100, hoursKeySteps[steps[i]].places)
	}
	return words
}

func coarsestStep(cut float64) int {
	for i, s := range hoursKeySteps {
		if cut >= s.hundredths {
			return i
		}
	}
	return len(hoursKeySteps) - 1
}

func roundedAt(cuts []float64, steps []int) []float64 {
	rounded := make([]float64, len(cuts))
	for i, cut := range cuts {
		rounded[i] = roundedTo(cut, hoursKeySteps[steps[i]].hundredths)
	}
	return rounded
}

func refined(cuts []float64, steps []int) bool {
	rounded := roundedAt(cuts, steps)
	clashing := make([]bool, len(cuts))
	for i := range cuts {
		for j := i + 1; j < len(cuts); j++ {
			if cuts[i] != cuts[j] && rounded[i] >= rounded[j] {
				clashing[i], clashing[j] = true, true
			}
		}
	}
	moved := false
	for i, clash := range clashing {
		if clash && steps[i] < len(hoursKeySteps)-1 {
			steps[i]++
			moved = true
		}
	}
	return moved
}
