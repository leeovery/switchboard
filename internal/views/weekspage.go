package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
)

type WeeksPage struct {
	Weeks    []string
	Accounts []WeeksRow
	All      WeeksRow

	past Past
}

type WeeksRow struct {
	AccountVerdict
	Peaks []WeekPeak

	// Empty for a week not whole.
	told []told
}

// Share is nil where unknown. Open marks this week's, so far. AtCap also marks weeks that aren't
// whole, and a whole one where one account reached its cap but another's peak is unknown, so All's
// marks can differ from the weeks Capacity counts short.
type WeekPeak struct {
	Share *float64
	Open  bool
	AtCap bool
}

const PeakSoFar = "…"

func Peak(share float64, open bool) string {
	if open {
		return prose.Percent(share) + PeakSoFar
	}
	return prose.Percent(share)
}

// Weeks after last are placed as well, then dropped, so each week before this one is whole, at the
// peak the reset after it filed.
func (p Past) weeksOver(n int, last time.Time) WeeksPage {
	in := p.in
	this, first := weekOf(dayfile.CivilOf(in.Now), in.WeekStarts), weeksTo(last, in.WeekStarts, n)
	before, days := lookingBack(p.days, first)
	lastDate := last.Format(time.DateOnly)
	placed := slices.DeleteFunc(weeklyOf(in.WeekWindow, in.WeekStarts, in.Now).placedWeeks(before, days, in.Accounts),
		func(w placedWeek) bool { return w.week > lastDate })
	isWhole := wholeWeek(days, this)
	r := replayOf(placed, isWhole, in.Accounts, plans{accounts: in.Accounts, table: in.Prices}, in.WeekWindow)
	verdicts := capacityOf(placed, isWhole, in.Accounts, r, in.WeekWindow).Accounts
	page := WeeksPage{Weeks: weekDates(first, n), past: p}
	byWeek, placedBy := make(map[string]Week, len(placed)), make(map[string]placedWeek, len(placed))
	for i, w := range weeksOf(placed, in.Accounts) {
		byWeek[w.Week], placedBy[w.Week] = w, placed[i]
	}
	tells := page.toldOf(placedBy, isWhole, r)
	for x := range in.Accounts {
		page.Accounts = append(page.Accounts, WeeksRow{AccountVerdict: verdicts[x], Peaks: page.peaksOf(byWeek, placedBy, x), told: tells[x]})
	}
	all := len(in.Accounts)
	page.All = WeeksRow{AccountVerdict: verdicts[all], Peaks: page.peaksOf(byWeek, placedBy, all), told: tells[all]}
	return page
}

// A week not whole, or not placed, tells nothing.
func (page WeeksPage) toldOf(placed map[string]placedWeek, isWhole func(week string) bool, r replay) [][]told {
	accounts := page.past.in.Accounts
	tells := make([][]told, len(accounts)+1)
	for x := range tells {
		tells[x] = make([]told, len(page.Weeks))
	}
	for i, date := range page.Weeks {
		w, ok := placed[date]
		if !ok || !isWhole(date) {
			continue
		}
		for x, a := range accounts {
			tells[x][i] = w.recordOf(x, a, page.past.in.WeekWindow).told()
		}
		if week, judged := w.judged(accounts, page.past.in.WeekWindow); judged {
			tells[len(accounts)][i] = r.toldOf(week)
		}
	}
	return tells
}

// x past the accounts is every account's.
func (page WeeksPage) peaksOf(byWeek map[string]Week, placed map[string]placedWeek, x int) []WeekPeak {
	peaks := make([]WeekPeak, len(page.Weeks))
	for i, date := range page.Weeks {
		w, ok := byWeek[date]
		if !ok || x >= len(w.Accounts) {
			continue
		}
		a := w.Accounts[x]
		if share, known := a.Peaks[page.past.in.WeekWindow]; known {
			peaks[i].Share, peaks[i].AtCap = &share, page.atCap(placed[date], x)
		}
		peaks[i].Open = slices.Contains(a.Open, page.past.in.WeekWindow)
	}
	return peaks
}

func (page WeeksPage) atCap(w placedWeek, x int) bool {
	accounts := page.past.in.Accounts
	reached := func(j int) bool {
		peak, ok := w.peaks[j][page.past.in.WeekWindow]
		return ok && peak.known && peak.atCap(accounts[j])
	}
	if x < len(accounts) {
		return reached(x)
	}
	for j := range accounts {
		if reached(j) {
			return true
		}
	}
	return false
}
