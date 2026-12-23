package views

import (
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/score"
)

const (
	reachLeast  = 8
	detailLeast = 6
)

func (p Period) reachWeeks(today time.Time, starts time.Weekday) int {
	return max(p.begunWeeks(today, starts), reachLeast)
}

func (p Period) begunWeeks(today time.Time, starts time.Weekday) int {
	s := p.spanAt(today, starts)
	begun := weekOf(s.first, starts)
	if begun.Before(s.first) {
		begun = begun.AddDate(0, 0, 7)
	}
	return int(s.lastWeek(starts).Sub(begun)/(7*24*time.Hour)) + 1
}

func (s periodSpan) through() time.Time {
	if s.last.After(s.today) {
		return s.today
	}
	return s.last
}

func (s periodSpan) lastWeek(starts time.Weekday) time.Time {
	return weekOf(s.last, starts)
}

func (s periodSpan) wholeTo(starts time.Weekday) time.Time {
	if !s.gone {
		return time.Time{}
	}
	return score.Earlier(s.lastWeek(starts).AddDate(0, 0, 6), weekOf(s.today, starts).AddDate(0, 0, -1))
}

func (p Period) detailWeeks(today time.Time, starts time.Weekday) int {
	return max(p.begunWeeks(today, starts), detailLeast)
}

// WeeksLeast is the fewest weeks Detail reaches over at the length on any day.
// It's known before a page is read, so the layout holds still as one arrives.
func (l Length) WeeksLeast() int {
	least := math.MaxInt
	for d := range 7 {
		day := time.Date(2027, time.March, 1+d, 0, 0, 0, 0, time.UTC)
		least = min(least, l.Now().detailWeeks(day, time.Monday))
	}
	return least
}

func (page *AccountsPage) reached(in HistoryInput, weeks WeeksPage, s periodSpan) {
	first, _ := dayfile.Civil(weeks.Weeks[0])
	page.Reach = weekBuckets(first, s.through(), in.WeekStarts)
	columns := func(peaks []WeekPeak) []WeekPeak { return peaks }
	if page.Period.length == LengthTwelveMonths {
		weekly := page.Reach
		page.Reach = monthBuckets(s.first, s.through())
		columns = func(peaks []WeekPeak) []WeekPeak { return fullestIn(page.Reach, weekly, peaks) }
	}
	for x := range page.Rows {
		page.Rows[x].Reached, page.Rows[x].Reaching = columns(weeks.Accounts[x].Peaks), weeks.Accounts[x].AccountVerdict
	}
	page.All.Reached, page.All.Reaching = columns(weeks.All.Peaks), weeks.All.AccountVerdict
}

// A month is at its cap, and not open, if any week of it but the fullest was,
// so a short week is marked though this week so far is fuller.
func fullestIn(months, weeks []Bucket, peaks []WeekPeak) []WeekPeak {
	fullest, capped := make([]WeekPeak, len(months)), make([]int, len(months))
	m := 0
	for i, w := range weeks {
		for m+1 < len(months) && !w.Start.Before(months[m+1].Start) {
			m++
		}
		if p := peaks[i]; p.Share != nil && (fullest[m].Share == nil || *p.Share > *fullest[m].Share) {
			fullest[m] = p
		}
		if peaks[i].AtCap {
			capped[m]++
		}
	}
	for m := range fullest {
		if capped[m] > 1 || capped[m] == 1 && !fullest[m].AtCap {
			fullest[m].Open, fullest[m].AtCap = false, true
		}
	}
	return fullest
}

func worthsByDay(days []Day, accounts config.Accounts) []dayWorths {
	worths := make([]dayWorths, len(accounts)+1)
	place := make(map[string]int, len(accounts))
	for x, a := range accounts {
		worths[x], place[a.ID] = dayWorths{}, x
	}
	all := len(accounts)
	worths[all] = dayWorths{}
	for _, d := range days {
		for _, a := range d.Accounts {
			var w Worth
			for _, m := range a.Models {
				w.addModel(m)
			}
			worths[all].add(d.Day, w)
			if x, ok := place[a.Account]; ok {
				worths[x].add(d.Day, w)
			}
		}
	}
	return worths
}

// Hourly is the page with WORTH charted by the hour if its period is the
// fold's day, and unchanged otherwise.
func (p AccountsPage) Hourly(f DayFold) AccountsPage {
	on := f.hoursOn()
	if !p.Period.hourly(on, p.in.Now, p.in.WeekStarts) {
		return p
	}
	byAccount, all := f.held.worthByHour(pricing{prices: p.in.Prices, date: dayfile.DateOf(p.in.Now)})
	p.Rows = slices.Clone(p.Rows)
	for x, a := range p.in.Accounts {
		p.Rows[x].WorthBy = worthCharts(p.Period, p.in.Now, p.in.WeekStarts, p.in.Began, nil, &hourWorths{date: on, worth: byAccount[a.ID]})
	}
	p.All.WorthBy = worthCharts(p.Period, p.in.Now, p.in.WeekStarts, p.in.Began, nil, &hourWorths{date: on, worth: all})
	return p
}

func (d daySessions) worthByHour(price pricing) (byAccount map[string][24]Worth, all [24]Worth) {
	byAccount = make(map[string][24]Worth)
	take := func(hours accountHours) {
		for account, on := range hours {
			sums := byAccount[account]
			for h := range on {
				w := price.worth(on[h])
				sums[h].add(w)
				all[h].add(w)
			}
			byAccount[account] = sums
		}
	}
	for _, s := range d.held {
		take(s.hours)
	}
	take(d.loose)
	return byAccount, all
}
