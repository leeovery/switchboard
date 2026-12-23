package views

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
)

// Neither set is all use.
type YearAsk struct {
	Version, Account string
}

type YearPage struct {
	Weeks         []GridWeek
	Cuts, KeyCuts []int
	Months        []MonthLabel
	Numbers       YearNumbers
	// nil where there is none.
	ByMonth []MonthRow
	Before  *MonthsBefore
	// Empty when filtered to a version.
	Families []string
	// The zero Version for all use or an account's.
	Version            ledger.Version
	Versions, Accounts []string
}

type GridWeek struct {
	First string
	Days  []GridDay
}

type GridDay struct {
	YearDay
	LeftOut bool
}

type MonthLabel struct {
	Month   string
	Week    int
	Current bool
}

type YearNumbers struct {
	Requests int
	Sessions int
	Limits   map[string]int
	Worth
	Against
	BusiestDay string
	LongestRun int
	Share      *float64
	FirstUsed  string
}

type MonthRow struct {
	Month
	Share *float64
	From  string
	SoFar bool
}

type MonthsBefore struct {
	From, To string
	Then     string
}

// A leap year whose 1 January is its weeks' last day reaches into 54 weeks. The design places the
// numbers after that many, though the 12 months' grid holds 53.
const MostYearWeeks = 54

const (
	twelveMonthsWeeks = 53
	// A month's name sits over the first week holding labelDays of its days, labelWeeks apart at
	// least, as a name runs into the next week's column.
	labelDays       = 4
	labelWeeks      = 2
	yearKeyRounding = 50
)

// 0 is the last 12 months, else a calendar year.
func YearFrom(year int, now time.Time, weekStarts time.Weekday) time.Time {
	first, _ := dayfile.Civil(yearSpanOf(year, dayfile.CivilOf(now), weekStarts).earliest())
	return localMidnight(first)
}

// For the last 12 months it also reaches back as far as any length's page does, so a period knows
// the run its first day began in.
func DaysFrom(year int, now time.Time, weekStarts time.Weekday) time.Time {
	from := YearFrom(year, now, weekStarts)
	if year != 0 {
		return from
	}
	for _, l := range lengths {
		from = score.Earlier(from, l.Now().AccountsFrom(now, weekStarts))
	}
	return from
}

func localMidnight(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
}

func (p Past) year(ask YearAsk) YearPage {
	v := p.versions()
	span := yearSpanOf(0, dayfile.CivilOf(p.in.Now), p.in.WeekStarts)
	filter := yearFilter{YearAsk: ask, v: v}
	drawn := yearDays(filter.days(between(p.days, span.earliest(), span.gridLast())))
	y := yearView{
		ask: ask, span: span, v: v, plans: shownPlans(ask.Account, p.in.Accounts, p.in.Prices),
		all: between(p.days, span.first, span.last), began: p.in.Began,
	}
	y.shown = between(drawn, y.counted(), span.last)
	cuts := quarterCuts(y.shown.active())
	page := YearPage{
		Weeks: span.weeksOf(drawn.requests(), cuts), Cuts: cuts, KeyCuts: keyCuts(cuts, yearKeyRounding), Months: span.labels(),
		Versions: y.all.versions(v), Accounts: cycledAccounts(p.in.Accounts),
	}
	if ask.Version == "" {
		page.Numbers, page.ByMonth = y.numbers(), y.months()
		page.Families = y.families(page.ByMonth)
		return page
	}
	first := y.shown.firstUsed()
	page.Version = y.version()
	page.Numbers, page.ByMonth, page.Before = y.versionNumbers(first), y.versionMonths(first), y.before(first, page.Version.Family)
	return page
}

type yearSpan struct {
	first, last, end string
	grid             time.Time
	weeks            int
	from, to         string
	today            string
}

func yearSpanOf(year int, today time.Time, weekStarts time.Weekday) yearSpan {
	s := yearSpan{today: today.Format(time.DateOnly)}
	if year == 0 {
		s.first, s.last, s.end = yearAfter(today).Format(time.DateOnly), s.today, s.today
		s.grid, s.weeks = weeksTo(today, weekStarts, twelveMonthsWeeks), twelveMonthsWeeks
		s.from, s.to = s.gridFirst(), s.gridLast()
		return s
	}
	jan1, dec31 := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC), time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC)
	s.first, s.end = jan1.Format(time.DateOnly), dec31.Format(time.DateOnly)
	s.last = min(s.end, s.today)
	s.grid = weekOf(jan1, weekStarts)
	s.weeks = s.weekHolding(dec31) + 1
	s.from, s.to = s.first, s.end
	return s
}

func yearAfter(today time.Time) time.Time {
	back := today.AddDate(-1, 0, 0)
	if back.Day() != today.Day() {
		// A year before 29 February normalises to 1 March, already the day after the 28th.
		return back
	}
	return back.AddDate(0, 0, 1)
}

func (s yearSpan) day(w, i int) string {
	return s.grid.AddDate(0, 0, 7*w+i).Format(time.DateOnly)
}

func (s yearSpan) weekHolding(day time.Time) int {
	return int(day.Sub(s.grid) / (7 * 24 * time.Hour))
}

func (s yearSpan) gridFirst() string { return s.day(0, 0) }
func (s yearSpan) gridLast() string  { return s.day(s.weeks-1, 6) }

// The 12 months begin before the grid where they hold a 29 February.
func (s yearSpan) earliest() string {
	return min(s.first, s.gridFirst())
}

func (s yearSpan) drawn(day string) bool {
	return day >= s.from && day <= s.to
}

func (s yearSpan) leftOut(day string) bool {
	return !s.drawn(day) || day > s.today
}

func (s yearSpan) weeksOf(requests map[string]int, cuts []int) []GridWeek {
	weeks := make([]GridWeek, s.weeks)
	for w := range weeks {
		days := make([]GridDay, 7)
		for i := range days {
			day := YearDay{Day: s.day(w, i)}
			if s.leftOut(day.Day) {
				days[i] = GridDay{YearDay: day, LeftOut: true}
				continue
			}
			day.Requests = requests[day.Day]
			day.Level = shade(day.Requests, cuts)
			days[i] = GridDay{YearDay: day}
		}
		weeks[w] = GridWeek{First: days[0].Day, Days: days}
	}
	return weeks
}

// Today's month may have too few days for a week yet, so it sits over the week of its 1st. A name
// one week before the next is dropped: only the month the grid begins part-way through can be.
func (s yearSpan) labels() []MonthLabel {
	var labels []MonthLabel
	labelled := make(map[string]bool)
	for w := range s.weeks {
		held := make(map[string]int)
		for i := range 7 {
			day := s.day(w, i)
			month, _ := monthOf(day)
			if !s.drawn(day) || labelled[month] {
				continue
			}
			if held[month]++; held[month] == labelDays {
				labelled[month] = true
				labels = append(labels, MonthLabel{Month: month, Week: w, Current: s.running(month)})
			}
		}
	}
	if current, ok := s.currentLabel(); ok && !labelled[current.Month] {
		labels = append(labels, current)
	}
	if len(labels) > 1 && labels[1].Week-labels[0].Week < labelWeeks {
		return labels[1:]
	}
	return labels
}

func (s yearSpan) currentLabel() (MonthLabel, bool) {
	month, _ := monthOf(s.today)
	first, _ := dayfile.MonthStart(month)
	if !s.drawn(first.Format(time.DateOnly)) {
		return MonthLabel{}, false
	}
	return MonthLabel{Month: month, Week: s.weekHolding(first), Current: true}, true
}

func (s yearSpan) running(month string) bool {
	return strings.HasPrefix(s.today, month+"-")
}

// "" where the month is counted from its 1st.
func (s yearSpan) partWay(month, began string) string {
	from := max(began, s.first)
	if !strings.HasPrefix(from, month+"-") || strings.HasSuffix(from, "-01") {
		return ""
	}
	return from
}

// A cut under the rounding is kept, as a bound of 0 would say nothing.
func keyCuts(cuts []int, rounding int) []int {
	rounded := make([]int, len(cuts))
	for i, cut := range cuts {
		rounded[i] = cut
		if cut >= rounding {
			rounded[i] = roundedTo(cut, rounding)
		}
	}
	return rounded
}

func roundedTo[V int | float64](cut, rounding V) V {
	return V(math.Round(float64(cut)/float64(rounding))) * rounding
}

type yearFilter struct {
	YearAsk
	v versions
}

func (f yearFilter) days(days []Day) []Day {
	if f.Account == "" && f.Version == "" {
		return days
	}
	narrowed := make([]Day, len(days))
	for i, d := range days {
		priced := ledger.Priced{Summary: d.Summary}
		for _, a := range d.Accounts {
			if kept, ok := f.account(a); ok {
				priced.Accounts = append(priced.Accounts, kept)
			}
		}
		narrowed[i] = f.v.day(priced, nil)
	}
	return narrowed
}

// A version's share of a day has no limits, which are the account's. Sessions a model's day counts
// but doesn't name (summaries before version 4) can't be counted distinct.
func (f yearFilter) account(a ledger.PricedAccount) (ledger.PricedAccount, bool) {
	if f.Version == "" {
		return a, a.Account == f.Account
	}
	kept := ledger.PricedAccount{Account: a.Account}
	for _, m := range a.Models {
		if m.Model == "" || !used(m.ModelDay) || f.v.table.VersionName(m.Model) != f.Version {
			continue
		}
		kept.Models = append(kept.Models, m)
		kept.Sessions += m.Unnamed()
		kept.SessionIDs = append(kept.SessionIDs, m.SessionIDs...)
	}
	slices.Sort(kept.SessionIDs)
	kept.SessionIDs = slices.Compact(kept.SessionIDs)
	kept.Sessions += len(kept.SessionIDs)
	return kept, len(kept.Models) > 0
}

func shownPlans(account string, accounts config.Accounts, table ledger.Table) plans {
	if account == "" {
		return plans{accounts: accounts, table: table}
	}
	i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.ID == account })
	if i < 0 {
		return plans{table: table}
	}
	return plans{accounts: accounts[i : i+1], table: table}
}

func cycledAccounts(accounts config.Accounts) []string {
	if len(accounts) < 2 {
		return nil
	}
	return accounts.IDs()
}

type yearDays []Day

func between(days []Day, first, last string) yearDays {
	var within yearDays
	for _, d := range days {
		if d.Day >= first && d.Day <= last {
			within = append(within, d)
		}
	}
	return within
}

func (days yearDays) models() []ledger.PricedModel {
	var models []ledger.PricedModel
	for _, d := range days {
		for _, a := range d.Accounts {
			models = append(models, a.Models...)
		}
	}
	return models
}

func (days yearDays) requests() map[string]int {
	requests := make(map[string]int, len(days))
	for _, d := range days {
		requests[d.Day] = d.requests()
	}
	return requests
}

func (days yearDays) active() []int {
	var active []int
	for _, d := range days {
		if n := d.requests(); n > 0 {
			active = append(active, n)
		}
	}
	return active
}

func (days yearDays) worth() Worth {
	var w Worth
	for _, m := range days.models() {
		w.addModel(m)
	}
	return w
}

func (days yearDays) firstUsed() string {
	if i := slices.IndexFunc(days, func(d Day) bool { return d.requests() > 0 }); i >= 0 {
		return days[i].Day
	}
	return ""
}

func (days yearDays) versions(v versions) []string {
	ranks := make(map[string]int)
	for _, m := range days.models() {
		if m.Model != "" && used(m.ModelDay) {
			_, rank := v.of(m.Model)
			ranks[v.table.VersionName(m.Model)] = rank
		}
	}
	return slices.SortedFunc(maps.Keys(ranks), func(a, b string) int { return cmp.Or(cmp.Compare(ranks[a], ranks[b]), cmp.Compare(a, b)) })
}

// shown is narrowed to what's asked, from the first day counted, as a pool's read holds days before
// it began. began is zero where not known.
type yearView struct {
	ask   YearAsk
	span  yearSpan
	v     versions
	plans plans
	all   yearDays
	shown yearDays
	began time.Time
}

func (y yearView) totals() AccountTotals {
	return accountTotalsOf(nil, y.shown, nil, nil, y.v).Accounts[0]
}

func (y yearView) numbers() YearNumbers {
	t := y.totals()
	return YearNumbers{
		Requests: t.Requests, Sessions: t.Sessions, Limits: t.Limits, Worth: t.Worth, Against: y.against(),
		BusiestDay: t.BusiestDay, LongestRun: t.LongestRun,
	}
}

func (y yearView) versionNumbers(first string) YearNumbers {
	t := y.totals()
	return YearNumbers{
		Requests: t.Requests, Sessions: t.Sessions, Worth: t.Worth, Share: shareOf(t.Worth, y.all.worth().amount()),
		BusiestDay: t.BusiestDay, LongestRun: t.LongestRun, FirstUsed: first,
	}
}

// Priced as 12 months where the ledger began by the first day, else a day each from when it began.
func (y yearView) against() Against {
	return y.plans.against(accountWorths(y.shown), pricedOver(y.span.first, y.span.end, y.counted(), aYear))
}

func (y yearView) counted() string {
	return begunOn(y.span.first, y.began)
}

func (y yearView) months() []MonthRow {
	months := monthsOf(y.shown, y.plans, y.v, y.counted(), y.span.today)
	rows := make([]MonthRow, len(months))
	for i, m := range months {
		rows[i] = MonthRow{Month: m, From: y.span.partWay(m.Month, beganOn(y.began)), SoFar: y.span.running(m.Month)}
	}
	return rows
}

func (y yearView) versionMonths(first string) []MonthRow {
	whole := make(map[string]ledger.Picodollars)
	for _, s := range spansOf(y.all, monthKey) {
		whole[s.key] = yearDays(s.days).worth().amount()
	}
	var rows []MonthRow
	for _, m := range monthsOf(y.shown, plans{}, y.v, y.counted(), y.span.today) {
		if m.Requests > 0 {
			rows = append(rows, MonthRow{Month: m, Share: shareOf(m.Worth, whole[m.Month]), From: y.span.partWay(m.Month, first), SoFar: y.span.running(m.Month)})
		}
	}
	return rows
}

// nil where the version was used from the first month held.
func (y yearView) before(first, family string) *MonthsBefore {
	from, _ := monthOf(y.counted())
	to, _ := monthOf(y.span.last)
	if first != "" {
		usedIn, _ := monthOf(first)
		used, _ := dayfile.MonthStart(usedIn)
		to = dayfile.MonthOf(used.AddDate(0, -1, 0))
	}
	if to < from {
		return nil
	}
	return &MonthsBefore{From: from, To: to, Then: y.then(first, family)}
}

func (y yearView) then(first, family string) string {
	requests, ranks := make(map[string]int), make(map[string]int)
	for _, d := range y.all {
		if first != "" && d.Day >= first {
			break
		}
		for _, m := range (yearDays{d}).models() {
			name := y.v.table.VersionName(m.Model)
			if m.Model == "" || name == y.ask.Version || y.v.familyOf(m.Model) != family || !used(m.ModelDay) {
				continue
			}
			requests[name] += m.Requests()
			_, ranks[name] = y.v.of(m.Model)
		}
	}
	if len(requests) == 0 {
		return ""
	}
	return slices.MinFunc(slices.Collect(maps.Keys(requests)), func(a, b string) int {
		return cmp.Or(cmp.Compare(requests[b], requests[a]), cmp.Compare(ranks[a], ranks[b]), cmp.Compare(a, b))
	})
}

func (y yearView) version() ledger.Version {
	if i := slices.IndexFunc(y.v.table.Versions, func(v ledger.Version) bool { return v.Name == y.ask.Version }); i >= 0 {
		return y.v.table.Versions[i]
	}
	shown := ledger.Version{Name: y.ask.Version}
	if models := y.shown.models(); len(models) > 0 {
		shown.Family = y.v.familyOf(models[0].Model)
	}
	return shown
}

func (y yearView) families(rows []MonthRow) []string {
	sums := familySums{}
	for _, row := range rows {
		for _, f := range row.ByFamily {
			if f.amount() > 0 {
				sums.add(f.Family, f.Worth)
			}
		}
	}
	listed := y.v.byFamily(sums)
	names := make([]string, len(listed))
	for i, f := range listed {
		names[i] = f.Family
	}
	return names
}
