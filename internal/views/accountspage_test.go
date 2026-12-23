package views_test

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

var threeAccounts = config.Accounts{{ID: "work", Plan: "ultra"}, {ID: "personal", Primary: true, Plan: "ultra"}, {ID: "side", Plan: "ultra"}}

func accountsPageOf(days []ledger.Summary, configured config.Accounts) views.AccountsPage {
	in := input(days)
	in.Accounts = configured
	return views.NewPast(in, days).Accounts(views.LengthThisWeek.Now())
}

func shareRead(share *float64) string {
	if share == nil {
		return "—"
	}
	return prose.Percent(*share)
}

func peaksRead(peaks []views.WeekPeak) string {
	read := make([]string, len(peaks))
	for i, p := range peaks {
		switch {
		case p.Share == nil:
			read[i] = "—"
		case p.Open:
			read[i] = strconv.Itoa(prose.WholePercent(*p.Share)) + "…"
		default:
			read[i] = strconv.Itoa(prose.WholePercent(*p.Share))
		}
	}
	return strings.Join(read, " ")
}

func verdictRead(v views.AccountVerdict) string {
	if v.Weeks == 0 {
		return "0 weeks"
	}
	return v.Verdict + " " + factsRead(v)
}

func factsRead(v views.AccountVerdict) string {
	if v.Weeks == 0 {
		return "0 weeks"
	}
	return fmt.Sprintf("%d/%d %s", v.Limits, v.Weeks, shareRead(v.LeftAtReset))
}

const weeksJudged = 8

func lastOf[T any](all []T, n int) []T {
	return all[max(len(all)-n, 0):]
}

func TestDetailsWeeksAndFactsAreTheFrames(t *testing.T) {
	page := framesPage()
	tests := []struct {
		name         string
		row          views.AccountsRow
		peaks, facts string
	}{
		{name: "work", row: page.Rows[0], peaks: "100 94 100 81 100 34…", facts: "3/7 9%"},
		{name: "personal", row: page.Rows[1], peaks: "58 77 69 90 85 66…", facts: "0/7 27%"},
		{name: "side", row: page.Rows[2], peaks: "41 30 52 47 60 78…", facts: "0/7 59%"},
		{name: "all accounts", row: page.All, peaks: "66 67 74 73 82 59…", facts: "3/7 32%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := peaksRead(lastOf(tt.row.Peaks, 6)); got != tt.peaks {
				t.Errorf("%s's weeks are %s, want %s", tt.name, got, tt.peaks)
			}
			if got := factsRead(tt.row.Facts(weeksJudged)); got != tt.facts {
				t.Errorf("%s's facts are %s, want %s", tt.name, got, tt.facts)
			}
			if got := tt.row.Facts(weeksJudged); got.All != (tt.name == "all accounts") {
				t.Errorf("%s's facts are every account's: %v", tt.name, got.All)
			}
		})
	}
	if want := []string{"2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21", "2026-09-28", "2026-10-05"}; !slices.Equal(lastOf(page.Weeks, 6), want) {
		t.Errorf("the last six weeks are %v, want %v", lastOf(page.Weeks, 6), want)
	}
	if len(page.Weeks) != 52 || page.Weeks[0] != "2025-10-13" || len(page.Rows[0].Peaks) != 52 {
		t.Errorf("the page holds %d weeks from %s, %d peaks, want the 52 from 13 Oct 2025", len(page.Weeks), page.Weeks[0], len(page.Rows[0].Peaks))
	}
}

func framesPage() views.AccountsPage {
	days := peaking(map[string][]float64{
		"work":     {0.72, 0.88, 1, 0.94, 1, 0.81, 1},
		"personal": {0.64, 0.70, 0.58, 0.77, 0.69, 0.90, 0.85},
		"side":     {0.22, 0.35, 0.41, 0.30, 0.52, 0.47, 0.60},
	})
	days[len(days)-1] = day("2026-10-07",
		windowsDay{highest: map[string]float64{"7d": 0.66}}.of("personal"),
		windowsDay{highest: map[string]float64{"7d": 0.78}}.of("side"),
		windowsDay{highest: map[string]float64{"7d": 0.34}}.of("work"))
	return accountsPageOf(days, threeAccounts)
}

func TestFactsAreOnTheWholeWeeksAmongTheLastAsked(t *testing.T) {
	page := framesPage()
	tests := []struct {
		name  string
		row   views.AccountsRow
		weeks int
		want  string
	}{
		{"work's last four", page.Rows[0], 4, "2/3 6%"},
		{"personal's last four", page.Rows[1], 4, "0/3 19%"},
		{"every account's last four", page.All, 4, "2/3 24%"},
		{"work's this week alone", page.Rows[0], 1, "0 weeks"},
		{"work's every week", page.Rows[0], 100, "3/7 9%"},
	}
	for _, tt := range tests {
		if got := factsRead(tt.row.Facts(tt.weeks)); got != tt.want {
			t.Errorf("%s: the facts are %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestDetailReachesOverThePeriodsWeeksAtLeastSix(t *testing.T) {
	want := map[views.Length]int{views.LengthToday: 6, views.LengthThisWeek: 6, views.LengthThirtyDays: 6, views.LengthTwelveWeeks: 12, views.LengthTwelveMonths: 52}
	for _, period := range views.Lengths() {
		days := daysFrom("2026-10-07")
		in := input(days)
		page := views.NewPast(in, days).Accounts(period.Now())
		if page.Reaches != want[period] || period.WeeksLeast() != want[period] {
			t.Errorf("at %s, Detail reaches over %d weeks, at the fewest %d, want %d", period.Name(), page.Reaches, period.WeeksLeast(), want[period])
		}
	}
}

func TestEachRowCarriesItsAccountsLabel(t *testing.T) {
	labelled := config.Accounts{{ID: "acct-1", Label: "work"}, {ID: "acct-2", Label: "side"}, {ID: "acct-3"}}
	page := accountsPageOf(daysFrom("2026-10-07"), labelled)
	var got []string
	for _, row := range append(page.Rows, page.All) {
		got = append(got, row.Totals.Account+":"+row.Label)
	}
	if want := []string{"acct-1:work", "acct-2:side", "acct-3:", ":"}; !slices.Equal(got, want) {
		t.Errorf("the rows are of %q, want %q", got, want)
	}
}

func TestThePeriodsVersionsAreTheTablesInItsOrder(t *testing.T) {
	days := daysFrom("2026-10-05", day("2026-10-06",
		account("side", sent("claude-haiku-4-5", 1, inputUsage), sent("claude-opus-9", 1, inputUsage)),
		account("work", sent("claude-opus-5-5", 1, inputUsage)),
	))
	page := accountsPageOf(days, workAndSide)
	var got []string
	for _, v := range page.Versions {
		got = append(got, fmt.Sprintf("%s/%s/%d/%s", v.Name, v.Family, v.Shade, strings.Join(v.IDs, ",")))
	}
	want := []string{
		"Opus 5.5/opus/2/claude-opus-5-5",
		"Haiku 4.5/haiku/0/claude-haiku-4-5-20251001,claude-haiku-4-5",
		"opus-9/opus/0/claude-opus-9",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the period's versions are %q, want %q", got, want)
	}
}

func TestThePagesPricesAreAsOfThePriceTablesDate(t *testing.T) {
	for _, days := range [][]ledger.Summary{nil, daysFrom("2026-10-07")} {
		if got := accountsPageOf(days, threeAccounts).PricesAsOf; got != ledger.Pricing.AsOf {
			t.Errorf("of %d days, the page's prices are as of %q, want %q", len(days), got, ledger.Pricing.AsOf)
		}
	}
}

func TestByDayShadesEachAccountOnItsOwnScale(t *testing.T) {
	shaded := func(days []views.DayUsed) []views.StripDay { return views.ShadedDays(lastOf(days, 7*6))[:4] }
	rises := []float64{0.04, 0.08, 0.12, 0.16}
	var given []ledger.Summary
	for i, rise := range rises {
		date := on("2026-10-05").AddDate(0, 0, -7*5+i).Format(time.DateOnly)
		var limits []ledger.Limit
		if i == 1 {
			limits = []ledger.Limit{limit("5h", date, "15:00")}
		}
		given = append(given, day(date, rose("work", map[string]float64{"7d": rise}, limits...), rose("side", map[string]float64{"7d": rise / 10})))
	}
	page := accountsPageOf(daysFrom("2026-08-24", given...), workAndSide)

	levels := func(days []views.StripDay) []int {
		var got []int
		for _, d := range days {
			got = append(got, d.Level)
		}
		return got
	}
	if work, side := levels(shaded(page.Rows[0].Days)), levels(shaded(page.Rows[1].Days)); !slices.Equal(work, []int{1, 2, 3, 4}) || !slices.Equal(side, work) {
		t.Errorf("work's first days are at levels %v and side's %v, want each 1, 2, 3, 4 on its own scale", work, side)
	}
	if got := levels(shaded(page.All.Days)); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Errorf("every account's first days are at levels %v, want 1, 2, 3, 4", got)
	}
	marked := func(days []views.DayUsed) []bool {
		var got []bool
		for _, d := range shaded(days) {
			got = append(got, d.Limit)
		}
		return got
	}
	if want := []bool{false, true, false, false}; !slices.Equal(marked(page.Rows[0].Days), want) || !slices.Equal(marked(page.All.Days), want) ||
		slices.Contains(marked(page.Rows[1].Days), true) {
		t.Errorf("the 5-hour limits are marked on work's %v, side's %v and every account's %v, want work's second day and every account's",
			marked(page.Rows[0].Days), marked(page.Rows[1].Days), marked(page.All.Days))
	}
}

func TestShadedDaysShadeTheDaysGivenAlone(t *testing.T) {
	week := []views.DayUsed{{Used: 0.04}, {Used: 0.08}, {Used: 0.12}, {Used: 0.16, Limits: 1}, {}, {}, {}}
	held := slices.Concat(slices.Repeat([]views.DayUsed{{Used: 0.9}}, 28), make([]views.DayUsed, 7*47), week)
	var got []int
	for _, d := range views.ShadedDays(lastOf(held, 7)) {
		got = append(got, d.Level)
	}
	if want := []int{1, 2, 3, 4, 0, 0, 0}; !slices.Equal(got, want) {
		t.Errorf("the last week's days are at levels %v, want %v", got, want)
	}
	if all := views.ShadedDays(held); all[len(held)-4].Level >= 4 {
		t.Errorf("shaded with the year, the week's heaviest day is at level %d, want it dimmed by the heavier day", all[len(held)-4].Level)
	}
	if !views.ShadedDays(week)[3].Limit {
		t.Error("the day of a 5-hour limit isn't marked")
	}
}

// A year back reaches 53 weeks on the Monday, and 52 after it.
func TestByDayIsThePagesWeeksToThisOneItsDaysToComeCounted(t *testing.T) {
	for i := range 7 {
		now := on("2026-10-05").AddDate(0, 0, i).Add(13 * time.Hour)
		days := daysTo("2026-10-01", now, day("2026-10-01", rose("work", map[string]float64{"7d": 0.1})))
		in := input(days)
		in.Now = now
		page := views.NewPast(in, days).Accounts(views.LengthThisWeek.Now())
		weeks, first := 52, "2025-10-13"
		if i == 0 {
			weeks, first = 53, "2025-10-06"
		}
		t.Run(now.Weekday().String(), func(t *testing.T) {
			if page.ToCome != 6-i || len(page.Rows[0].Days) != 7*len(page.Weeks) || len(page.Weeks) != weeks || page.Weeks[0] != first ||
				page.Weeks[len(page.Weeks)-1] != "2026-10-05" {
				t.Errorf("on %v, %d of %d days are to come, of %d weeks from %s, want %d of %d weeks' from %s to 5 Oct",
					now.Weekday(), page.ToCome, len(page.Rows[0].Days), len(page.Weeks), page.Weeks[0], 6-i, weeks, first)
			}
			lastSix := lastOf(page.Rows[0].Days, 7*6)
			if slices.ContainsFunc(lastSix[:7*4], func(d views.DayUsed) bool { return d.Used > 0 }) {
				t.Errorf("the weeks of no use are at levels %v, want 0", lastSix[:7*4])
			}
		})
	}
}

func TestAPeriodRecordsARequestALimitOrAMinuteAtACapOrALimit(t *testing.T) {
	minutes := func(atCap, atLimit int) ledger.AccountDay {
		return ledger.AccountDay{Account: "side", MinutesAtCap: new(atCap), MinutesAtLimit: new(atLimit)}
	}
	tests := []struct {
		name     string
		day      ledger.AccountDay
		recorded bool
	}{
		{name: "windows read alone", day: windowsDay{highest: map[string]float64{"7d": 0.4}}.of("side")},
		{name: "minutes read as none", day: minutes(0, 0)},
		{name: "a request", day: account("side", sent("claude-opus-5-5", 1, inputUsage)), recorded: true},
		{name: "a limit", day: windowsDay{limits: []ledger.Limit{limit("5h", "2026-10-07", "09:00")}}.of("side"), recorded: true},
		{name: "a minute at its cap", day: minutes(1, 0), recorded: true},
		{name: "a minute at a limit", day: minutes(0, 1), recorded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := accountsPageOf(daysFrom("2026-10-05", day("2026-10-07", tt.day)), workAndSide)
			if page.Recorded != tt.recorded {
				t.Errorf("the period records anything: %v, want %v", page.Recorded, tt.recorded)
			}
		})
	}
}

func TestLeftAtItsLastResetIsItsLastWeeksWhateverThePeriod(t *testing.T) {
	days := daysFrom("2026-09-20",
		day("2026-09-23", windowsDay{limits: []ledger.Limit{limit("7d", "2026-09-23", "18:00"), limit("5h", "2026-09-27", "12:00")}}.of("work")),
		day("2026-09-28", windowsDay{resets: []ledger.Reset{reset("7d", "2026-09-28", "00:30", 1)}}.of("work"),
			windowsDay{resets: []ledger.Reset{reset("7d", "2026-09-28", "10:00", 0.85)}}.of("side")))
	in := input(days)
	in.Accounts = workAndSide
	for _, period := range []views.Period{views.LengthToday.Now(), views.LengthThisWeek.Now(), views.LengthTwelveWeeks.Now(), views.LengthTwelveMonths.Now()} {
		t.Run(period.Length().Name(), func(t *testing.T) {
			page := views.NewPast(in, days).Accounts(period)
			work, side := page.Rows[0], page.Rows[1]
			if shareRead(work.WeekLeft) != "0%" || work.RanOut != "2026-09-23" || shareRead(side.WeekLeft) != "15%" || side.RanOut != "" ||
				page.All.WeekLeft != nil || page.All.RanOut != "" {
				t.Errorf("work left %s, ran out %q; side %s, %q; every account %v, %q: want 0%% on 23 Sep, 15%%, and none",
					shareRead(work.WeekLeft), work.RanOut, shareRead(side.WeekLeft), side.RanOut, page.All.WeekLeft, page.All.RanOut)
			}
		})
	}
}

// The days read begin Monday 24 August, so a week that ended before it gives
// neither.
func TestLeftAtItsLastResetIsOfAWeekEndedInTheSixWeeksOrTheWeekBefore(t *testing.T) {
	tests := []struct {
		name, ended, left, ranOut string
	}{
		{name: "in the days read before the eight weeks", ended: "2026-08-12", left: "—"},
		{name: "in the first of the eight weeks", ended: "2026-08-20", left: "—"},
		{name: "in the week before the six", ended: "2026-08-27", left: "0%", ranOut: "2026-08-26"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := on(tt.ended).AddDate(0, 0, -1).Format(time.DateOnly)
			days := daysFrom("2026-08-10",
				day(ran, windowsDay{limits: []ledger.Limit{limit("7d", ran, "18:00")}}.of("work")),
				day(tt.ended, windowsDay{resets: []ledger.Reset{reset("7d", tt.ended, "10:00", 1)}}.of("work")))
			work := accountsPageOf(days, workAndSide).Rows[0]
			if got := shareRead(work.WeekLeft); got != tt.left || work.RanOut != tt.ranOut {
				t.Errorf("work, idle since its week ended on %s, left %s, ran out %q; want %s, %q", tt.ended, got, work.RanOut, tt.left, tt.ranOut)
			}
		})
	}
}

func TestTheWidestVersionNameIsOfEveryModelTheTablePrices(t *testing.T) {
	pricing := func(ids ...string) ledger.Table {
		table := ledger.Pricing
		table.Models = append(slices.Clone(ledger.Pricing.Models), ledger.Model{IDs: ids})
		return table
	}
	tests := []struct {
		name  string
		table ledger.Table
		want  int
	}{
		{name: "an empty table, none", table: ledger.Table{}, want: 0},
		{name: "the version table's, Sonnet 5.5", table: ledger.Pricing, want: len("Sonnet 5.5")},
		{
			name: "a model priced and named by the version table, by its name, not its id",
			table: ledger.Table{
				Models:   []ledger.Model{{IDs: []string{"claude-a-long-dated-id-20990101"}}},
				Versions: []ledger.Version{{IDs: []string{"claude-a-long-dated-id-20990101"}, Name: "Short"}},
			},
			want: len("Short"),
		},
		{name: "a model the config prices, by its id", table: pricing("claude-sonnet-4-20250514"), want: len("sonnet-4-20250514")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := views.VersionNameCells(tt.table); got != tt.want {
				t.Errorf("the widest version name is %d cells, want %d", got, tt.want)
			}
		})
	}
}

func TestThePagesLimitedWindowsAreEveryRowsLimits(t *testing.T) {
	page := views.AccountsPage{
		Rows: []views.AccountsRow{
			{Totals: views.AccountTotals{Limits: map[string]int{"5h": 2, "7d_oi": 1}}},
			{Totals: views.AccountTotals{Limits: map[string]int{"7d": 1}}},
		},
		All: views.AccountsRow{Totals: views.AccountTotals{Limits: map[string]int{"5h": 2, "7d": 1, "1d": 1}}},
	}
	if got, want := page.LimitedWindows(), []string{"1d", "5h", "7d", "7d_oi"}; !slices.Equal(got, want) {
		t.Errorf("the page's limited windows are %v, want %v", got, want)
	}
}

// Work's Ultra and side's Pro are $220 a month.
func TestAccountsOverTwelveMonthsAreTheYearsLastTwelveMonths(t *testing.T) {
	requests := []ledger.Summary{
		day("2025-10-07", account("work", sent("claude-opus-5-5", 5, inputUsage))),
		day("2025-10-08", account("work", sent("claude-opus-5-5", 2, inputUsage))),
		day("2026-03-16", account("side", sent("claude-opus-5-5", 3, inputUsage))),
		day("2026-10-07", account("work", sent("claude-opus-5-5", 1, inputUsage))),
	}
	tests := []struct {
		name, began    string
		requests       int
		worth, cost    string
		worthOverCosts float64
	}{
		{name: "the ledger begun before them, whole", began: "2025-09-01", requests: 6, worth: "$12", cost: "$2,640", worthOverCosts: 12.0 / 2640},
		{name: "the ledger begun part-way through them, from its first day", began: "2026-03-16", requests: 4, worth: "$8",
			cost: "$1,490", worthOverCosts: 8 / (220 * 12 * 206.0 / 365)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			days := daysTo(tt.began, now, requests...)
			in := input(days)
			in.Began = on(tt.began)
			past := views.NewPast(in, days)
			all, year := past.Accounts(views.LengthTwelveMonths.Now()).All, past.Year(views.YearAsk{}).Numbers
			if all.Totals.Requests != tt.requests || all.Totals.Amount.Dollars() != tt.worth || all.Plan.Cost.GroupedDollars() != tt.cost {
				t.Errorf("over 12 months, every account's %d requests are worth %s against %s, want %d worth %s against %s",
					all.Totals.Requests, all.Totals.Amount.Dollars(), all.Plan.Cost.GroupedDollars(), tt.requests, tt.worth, tt.cost)
			}
			if all.Plan.Ratio == nil || math.Abs(*all.Plan.Ratio-tt.worthOverCosts) > 1e-9 {
				t.Errorf("over 12 months, every account's worth is %v× its plans' cost, want %v×", all.Plan.Ratio, tt.worthOverCosts)
			}
			if got, want := jsonOf(t, all.Plan.Against), jsonOf(t, year.Against); got != want {
				t.Errorf("over 12 months, every account's against its price is\n%s\nthe Year's\n%s", got, want)
			}
			if all.Totals.Requests != year.Requests || jsonOf(t, all.Totals.Worth) != jsonOf(t, year.Worth) {
				t.Errorf("over 12 months, every account counts %d requests worth %s, the Year %d worth %s",
					all.Totals.Requests, jsonOf(t, all.Totals.Worth), year.Requests, jsonOf(t, year.Worth))
			}
		})
	}
}

func TestTwelveMonthsOfTheDaysReadTellARunBegunBeforeThem(t *testing.T) {
	days := daysFrom("2025-09-01",
		day("2025-10-03", windowsDay{limits: []ledger.Limit{limit("7d", "2025-10-03", "18:00")}}.of("work")),
		day("2025-10-08", windowsDay{resets: []ledger.Reset{reset("7d", "2025-10-08", "00:30", 1)}}.of("work")))
	read := views.DaysFrom(0, now, time.Monday).Format(time.DateOnly)
	held := slices.DeleteFunc(slices.Clone(days), func(s ledger.Summary) bool { return s.Day < read })
	in := input(days)
	work := views.NewPast(in, held).Accounts(views.LengthTwelveMonths.Now()).Rows[0].Totals
	in.From = views.LengthTwelveMonths.Now().From(now, time.Monday)
	if got, want := jsonOf(t, work), jsonOf(t, views.NewHistory(in).Totals.Accounts[0]); got != want {
		t.Errorf("over 12 months of the days read from %s, work counts\n%s\nhistory --since\n%s", read, got, want)
	}
	if left, ok := work.LeftAtReset["7d"]; work.RanOut["7d"] != "2025-10-03" || !ok || left != 0 {
		t.Errorf("work's week ran out %q, %v left at its reset; want 3 Oct 2025, none", work.RanOut["7d"], work.LeftAtReset)
	}
}
