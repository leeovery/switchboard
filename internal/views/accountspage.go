package views

import (
	"maps"
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
)

// AccountsPage is Accounts' Compare and Detail. It's built once for each
// period and stood at each look by At, never a frame at a time.
type AccountsPage struct {
	// Recorded is unset if no account has anything recorded in the period, as
	// on a fresh install, and then none of its figures show.
	Period   Period
	Recorded bool
	// Weeks are the first days' dates of the weeks Detail may show, oldest
	// first. ToCome counts this week's days still to come. Reaches is the
	// fewest weeks Detail reaches over. WholeTo is zero at now.
	Weeks      []string
	ToCome     int
	ThisWeek   bool
	Reaches    int
	WholeTo    time.Time
	Reach      []Bucket
	Rows       []AccountsRow
	All        AccountsRow
	Versions   []ledger.Version
	PricesAsOf string
	// NoLongerHere counts the accounts with no row whose work All still totals:
	// those removed, or moved to another pool.
	NoLongerHere int

	// in and days are for At to work the weeks out afresh.
	in   HistoryInput
	days []Day
}

type AccountsRow struct {
	// "" in every account's row, as is PlanName.
	Label string
	// Plan is priced for the whole period even if the account was added
	// part-way. If the ledger itself began part-way, it's priced from there.
	Totals AccountTotals
	Plan   PlanCost
	// "" if the plan isn't known.
	PlanName string
	// WeekLeft is nil, and RanOut "", if no week ended within resetWeeks, and
	// in every account's row. RanOut is a date, "" too if the week didn't hit
	// its limit. RanOutOn is the one to display.
	WeekLeft *float64
	RanOut   string
	RanOutOn string
	Days     []DayUsed
	Peaks    []WeekPeak
	Reached  []WeekPeak
	Reaching AccountVerdict
	WorthBy  WorthCharts

	told []told
	all  bool
}

// Facts is the verdict on the whole weeks among the last n, its words unsaid.
func (r AccountsRow) Facts(n int) AccountVerdict {
	var t told
	for _, week := range r.told[max(len(r.told)-n, 0):] {
		t = t.plus(week)
	}
	v := t.facts()
	v.All = r.all
	return v
}

// Used is in points of the week, and Limits counts 5-hour limits hit.
type DayUsed struct {
	Used   float64
	Limits int
}

// ShadedDays shades the days on their own scale, so pass only those drawn.
func ShadedDays(days []DayUsed) []StripDay {
	used, limits := make([]float64, len(days)), make([]int, len(days))
	for i, day := range days {
		used[i], limits[i] = day.Used, day.Limits
	}
	return onItsOwnScale(used, limits)
}

const resetWeeks = 6

// The held weeks suit any length ending on the span's last day, not only its
// own.
func (s periodSpan) heldWeeks(starts time.Weekday) int {
	return LengthTwelveMonths.Now().reachWeeks(s.through(), starts)
}

func (s periodSpan) heldFrom(starts time.Weekday) time.Time {
	return weeksTo(s.lastWeek(starts), starts, s.heldWeeks(starts))
}

// AccountsFrom is where the ledger days an Accounts page reads must begin.
// The page reads on to today even for a period gone, as later resets file its
// weeks' peaks.
func (p Period) AccountsFrom(now time.Time, starts time.Weekday) time.Time {
	s := p.spanAt(dayfile.CivilOf(now), starts)
	first := score.Earlier(s.first, s.heldFrom(starts))
	start, _, _ := dayfile.Day(first.AddDate(0, 0, -lookBack).Format(time.DateOnly))
	return start
}

func (p Past) Accounts(period Period) AccountsPage {
	in := p.in
	span := period.spanAt(dayfile.CivilOf(in.Now), in.WeekStarts)
	first := span.first
	before, days := lookingBack(p.days, first)
	days, _ = splitAt(days, span.last.AddDate(0, 0, 1).Format(time.DateOnly))
	totals := accountTotalsOf(before, days, in.Accounts, nil, p.versions())
	known := plans{accounts: in.Accounts, table: in.Prices}
	costs := plansOf(days, known, pricedOver(first.Format(time.DateOnly), span.last.Format(time.DateOnly), p.counted(first).Format(time.DateOnly), period.length.share()))
	_, weeks := splitAt(p.days, span.heldFrom(in.WeekStarts).AddDate(0, 0, -lookBack).Format(time.DateOnly))
	page := AccountsPage{Period: period, Rows: make([]AccountsRow, len(in.Accounts)), PricesAsOf: in.Prices.AsOf, NoLongerHere: in.noLongerHere(days), in: in, days: weeks}
	worths := worthsByDay(days, in.Accounts)
	for x, a := range in.Accounts {
		plan, _ := known.of(a.ID)
		page.Rows[x] = AccountsRow{Label: a.Label, Totals: totals.Accounts[x], Plan: costs[x], PlanName: plan.Name,
			WorthBy: worthCharts(period, in.Now, in.WeekStarts, in.Began, worths[x], nil)}
	}
	all := len(in.Accounts)
	page.All = AccountsRow{Totals: totals.Accounts[all], Plan: costs[all], WorthBy: worthCharts(period, in.Now, in.WeekStarts, in.Began, worths[all], nil), all: true}
	page.Versions = p.versions().named(page.All.Totals.ByModel)
	page.Recorded = page.All.Totals.recorded()
	page.stand(in, weeks)
	return page
}

func (page *AccountsPage) stand(in HistoryInput, days []Day) {
	s := page.Period.spanAt(dayfile.CivilOf(in.Now), in.WeekStarts)
	page.Reaches = page.Period.detailWeeks(s.today, in.WeekStarts)
	page.ThisWeek, page.WholeTo = s.weeksBack == 0, s.wholeTo(in.WeekStarts)
	page.byDay(in, days, s)
	page.weeked(in, days, s)
}

func (t AccountTotals) recorded() bool {
	minutes := func(m *int) bool { return m != nil && *m > 0 }
	return t.Requests > 0 || len(t.Limits) > 0 || minutes(t.MinutesAtCap) || minutes(t.MinutesAtLimit)
}

func (page *AccountsPage) byDay(in HistoryInput, days []Day, s periodSpan) {
	w := weekDaysOf(days, in.Now, in.WeekStarts, s.heldWeeks(in.WeekStarts), s.lastWeek(in.WeekStarts))
	page.ToCome = w.toCome()
	every := make([]DayUsed, len(w.days))
	for x, a := range in.Accounts {
		rises, limits := w.risesOf(a.ID, in.WeekWindow)
		days := make([]DayUsed, len(rises))
		for d := range rises {
			days[d] = DayUsed{Used: rises[d], Limits: limits[d]}
			every[d].Used += rises[d]
			every[d].Limits += limits[d]
		}
		page.Rows[x].Days = days
	}
	page.All.Days = every
}

func onItsOwnScale(values []float64, limits []int) []StripDay {
	days := levelled(values, quarterCuts(appendActive(nil, values)))
	for d, n := range limits {
		days[d].Limit = n > 0
	}
	return days
}

func (page *AccountsPage) weeked(in HistoryInput, days []Day, s periodSpan) {
	past := Past{in: in, days: days}
	held, reach, last := s.heldWeeks(in.WeekStarts), page.Period.reachWeeks(s.today, in.WeekStarts), s.lastWeek(in.WeekStarts)
	weeks := past.weeksOver(held, last)
	reaching := weeks
	if reach != held {
		reaching = past.weeksOver(reach, last)
	}
	page.reached(in, reaching, s)
	page.Weeks = weeks.Weeks
	_, ended := splitAt(days, weeksTo(last, in.WeekStarts, resetWeeks).AddDate(0, 0, -lookBack).Format(time.DateOnly))
	own := weeklyOf(in.WeekWindow, in.WeekStarts, in.Now)
	for x, a := range in.Accounts {
		row := &page.Rows[x]
		row.Peaks, row.told = weeks.Accounts[x].Peaks, weeks.Accounts[x].told
		row.WeekLeft, row.RanOut, row.RanOutOn = nil, "", ""
		if run, ok := s.leftAt(own, accountDays(ended, a.ID)); ok {
			row.WeekLeft, row.RanOut, row.RanOutOn = &run.left, run.ranOut, s.dayNamed(run.ranOut)
		}
	}
	page.All.Peaks, page.All.told = weeks.All.Peaks, weeks.All.told
}

// A period gone takes the reset that ended its last week, though that may
// come after its last day.
func (s periodSpan) leftAt(w weekly, days []ledger.AccountDay) (endedRun, bool) {
	if s.weeksBack == 0 {
		return lastEnded(days, w.key)
	}
	last := s.lastWeek(w.starts).Format(time.DateOnly)
	var ended ownWeek
	found := false
	for _, o := range w.ownWeeksOf(days)[w.key] {
		if w.placedUnder(o) <= last {
			ended, found = o, true
		}
	}
	if !found {
		return endedRun{}, false
	}
	return ranOver(days, w.key, ended.start, ended.end, ended.peak), true
}

// A span gone names the date: an own week can run out after the period's last
// day, which a weekday would name as one in it.
func (s periodSpan) dayNamed(date string) string {
	day, ok := dayfile.Civil(date)
	switch {
	case !ok:
		return ""
	case s.gone:
		return prose.DayMonthAt(s.today, day)
	}
	return prose.Weekday(day.Weekday())
}

func (p AccountsPage) LimitedWindows() []string {
	var keys []string
	for _, row := range append(slices.Clone(p.Rows), p.All) {
		keys = append(keys, slices.Collect(maps.Keys(row.Totals.Limits))...)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func (v versions) named(shares []ModelShare) []ledger.Version {
	named := make([]ledger.Version, len(shares))
	for i, s := range shares {
		version, ok := v.table.Version(s.Model)
		if !ok {
			version = ledger.Version{IDs: []string{s.Model}, Name: ledger.ShortModelID(s.Model), Family: v.familyOf(s.Model)}
		}
		named[i] = version
	}
	return named
}

// VersionNameCells is the width of the widest name a page gives a priced
// model. An unpriced one, named by its id, may be wider.
func VersionNameCells(table ledger.Table) int {
	widest := 0
	for _, v := range table.Versions {
		widest = max(widest, ansi.StringWidth(prose.Clean(v.Name)))
	}
	for _, m := range table.Models {
		for _, id := range m.IDs {
			widest = max(widest, ansi.StringWidth(table.VersionName(id)))
		}
	}
	return widest
}
