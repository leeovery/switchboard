package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
)

// WeeksPage is the weeks Accounts' views draw: a run of weeks, by their
// first days; and each account's peaks in them and its verdict over them, and
// every account's.
type WeeksPage struct {
	// Weeks are the weeks' first days' dates, oldest first.
	Weeks []string
	// Accounts are each configured account's row, in the config's order,
	// and All every account's, each week the mean of their peaks.
	Accounts []WeeksRow
	All      WeeksRow

	// past is what the page was built of.
	past Past
}

// WeeksRow is an account's row of Weeks, or every account's: its verdict, as
// Capacity gives it, and its peak in each of the weeks, as Weeks lists them.
// Of an account, its verdict's AccountName names it.
type WeeksRow struct {
	AccountVerdict
	Peaks []WeekPeak

	// told is what each of the page's weeks tells of it, as its peaks are
	// placed, as Weeks' facts sum them: none of a week not whole.
	told []told
}

// WeekPeak is how full an account's week got: Share, its peak, from 0 to 1,
// nil where it isn't known; Open, set for this week's, its highest so far;
// and AtCap, set where its peak reached its cap then, as capOf has it, or of
// every account's, where any one's did. Every account's marks agree with the weeks
// Capacity counts short but in two kinds of week. This week's so far and
// weeks not whole are marked too, though Weeks counts a limit in whole weeks
// that have ended alone. A whole week where one account reached its cap while
// another's peak isn't known is marked, though Capacity can't judge it.
type WeekPeak struct {
	Share *float64
	Open  bool
	AtCap bool
}

// PeakSoFar marks a peak so far, of a week still running: after it, or
// under its column, where Compare's WEEKS charts it.
const PeakSoFar = "…"

// Peak says a week's peak, share, as a whole percentage, as "60%"; and of a
// week still running, open, as its peak so far, as "34%…".
func Peak(share float64, open bool) string {
	if open {
		return prose.Percent(share) + PeakSoFar
	}
	return prose.Percent(share)
}

// weeksOver is Weeks' page over the n weeks to the one beginning on last, as
// dayfile.Civil gives a day, this one or one before it, as the weeks to this
// one tell them: the accounts' own weeks placed under the n and those after
// them as Weeks places them, the resets of the days lookBack before them
// telling the week still running as they begin, then those after dropped,
// so each of the n before this week is whole, at its peak as the reset after
// it filed it; and the verdicts over those of the n that are whole.
// Compare's WEEKS reaches over as many as its period has, to its last week.
func (p Past) weeksOver(n int, last time.Time) WeeksPage {
	in := p.in
	this, first := weekOf(dayfile.CivilOf(in.Now), in.WeekStarts), weeksTo(last, in.WeekStarts, n)
	before, days := splitAt(p.days, first.Format(time.DateOnly))
	_, before = splitAt(before, first.AddDate(0, 0, -lookBack).Format(time.DateOnly))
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

// toldOf is what each of the page's weeks tells of each account, in the
// config's order, then of every account together, of the weeks placed that
// isWhole reports are whole, as the replay r judges them: of an account, its
// record in it, as recordOf has it; of every account, what toldOf tells of
// a week the replay judges. A week not whole, or not placed, tells nothing.
// The weeks placed are by their first days' dates.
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

// peaksOf are the peaks of the account with index x among the weeks' own,
// or of every account's, where x is past theirs, in each of the page's
// weeks, each at its cap as the week placed under it has it: unknown in a
// week the days don't span. The weeks and those placed are by their first
// days' dates.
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

// atCap reports whether the account with index x hit its limit in the week
// placed, its peak at its cap then, as peak's atCap has it, or where x is
// past theirs, whether any account did.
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
