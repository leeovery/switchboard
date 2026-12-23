package views_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

var usedAcrossTwoMonths = daysFrom("2026-09-28",
	day("2026-09-29", account("work", sent("claude-opus-5-5", 1, inputUsage))),
	day("2026-10-03", account("work", sent("claude-opus-5-5", 1, inputUsage), sent("claude-haiku-4-5", 1, inputUsage))),
	day("2026-10-05", account("side", sent("claude-opus-5-5", 1, inputUsage))),
	day("2026-10-07", account("work", sent("claude-opus-5-5", 1, inputUsage))),
)

func TestTokensIsEachPeriodNewestFirstLeavingOutThoseWithNothingRecorded(t *testing.T) {
	tests := []struct {
		name     string
		period   views.Period
		first    []string
		versions []int
		soFar    []bool
	}{
		{
			name: "by day, over 30 days", period: views.LengthThirtyDays.Now(),
			first: []string{"2026-10-07", "2026-10-05", "2026-10-03", "2026-09-29"}, versions: []int{1, 1, 2, 1}, soFar: []bool{true, false, false, false},
		},
		{
			name: "by week, over 12 weeks", period: views.LengthTwelveWeeks.Now(),
			first: []string{"2026-10-05", "2026-09-28"}, versions: []int{1, 2}, soFar: []bool{true, false},
		},
		{
			name: "by month, over 12 months", period: views.LengthTwelveMonths.Now(),
			first: []string{"2026-10", "2026-09"}, versions: []int{2, 1}, soFar: []bool{true, false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := views.NewPast(input(usedAcrossTwoMonths), usedAcrossTwoMonths).TokensOver(tt.period)
			var first []string
			var versions []int
			var soFar []bool
			for _, p := range page.Periods {
				first, versions, soFar = append(first, p.First), append(versions, p.Versions), append(soFar, p.SoFar)
			}
			if !slices.Equal(first, tt.first) || !slices.Equal(versions, tt.versions) || !slices.Equal(soFar, tt.soFar) {
				t.Errorf("the periods are %q, of %v versions, so far %v; want %q, of %v, so far %v", first, versions, soFar, tt.first, tt.versions, tt.soFar)
			}
		})
	}
}

func TestTokensLeavesOutTheRunningPeriodWithNothingRecordedYet(t *testing.T) {
	days := daysFrom("2026-09-28", day("2026-09-29", account("work", sent("claude-opus-5-5", 1, inputUsage))))
	page := views.NewPast(input(days), days).TokensOver(views.LengthTwelveMonths.Now())
	if len(page.Periods) != 1 || page.Periods[0].First != "2026-09" || page.Periods[0].SoFar {
		t.Errorf("the periods are %+v, want September's alone, not so far", page.Periods)
	}
}

func TestTokensPricesEachPeriodAgainstItsShareOfAMonth(t *testing.T) {
	tests := []struct {
		name   string
		period views.Period
		began  string
		costs  string
	}{
		{name: "by day", period: views.LengthThirtyDays.Now(), costs: "7.232876712328 7.232876712328 7.232876712328 7.232876712328"},
		{name: "by week", period: views.LengthTwelveWeeks.Now(), costs: "50.769230769231 50.769230769231"},
		{name: "by month, the days held begun part-way through September", period: views.LengthTwelveMonths.Now(), costs: "220 220"},
		{name: "by month, the ledger begun on the 29th", period: views.LengthTwelveMonths.Now(), began: "2026-09-29", costs: "220 14.465753424658"},
		{name: "by week, the ledger begun on the 29th", period: views.LengthTwelveWeeks.Now(), began: "2026-09-29", costs: "50.769230769231 43.397260273973"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(usedAcrossTwoMonths)
			asked := usedAcrossTwoMonths
			if tt.began != "" {
				in.Began = on(tt.began)
				asked = asked[slices.IndexFunc(asked, func(s ledger.Summary) bool { return s.Day >= tt.began }):]
			}
			var costs []string
			for _, p := range views.NewPast(in, asked).TokensOver(tt.period).Periods {
				costs = append(costs, jsonOf(t, p.Cost))
			}
			if got := strings.Join(costs, " "); got != tt.costs {
				t.Errorf("the periods cost %s, want %s", got, tt.costs)
			}
		})
	}
}

func TestTokensPageSaysWhatAWholePeriodCostsThePlans(t *testing.T) {
	tests := []struct {
		name     string
		period   views.Period
		accounts config.Accounts
		want     string
	}{
		{name: "by day", period: views.LengthThirtyDays.Now(), accounts: accounts, want: "7.232876712328"},
		{name: "by week", period: views.LengthTwelveWeeks.Now(), accounts: accounts, want: "50.769230769231"},
		{name: "by month", period: views.LengthTwelveMonths.Now(), accounts: accounts, want: "220"},
		{name: "no plan known", period: views.LengthTwelveMonths.Now(), accounts: config.Accounts{{ID: "work"}, {ID: "side"}}, want: "null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(usedAcrossTwoMonths)
			in.Accounts = tt.accounts
			for _, days := range [][]ledger.Summary{usedAcrossTwoMonths, nil} {
				page := views.NewPast(in, days).TokensOver(tt.period)
				if got := jsonOf(t, page.PeriodCost); got != tt.want {
					t.Errorf("of %d days, a whole period costs %s, want %s", len(days), got, tt.want)
				}
			}
		})
	}
}

func TestTokensListsTheAccountsInTheConfigsOrder(t *testing.T) {
	days := daysFrom("2026-10-07", day("2026-10-07",
		account("", sent("claude-opus-5-5", 1, "")),
		account("extra", sent("claude-opus-5-5", 1, inputUsage)),
		account("side", sent("claude-opus-5-5", 1, inputUsage)),
		account("work", sent("claude-opus-5-5", 1, inputUsage))))

	var listed []string
	for _, a := range views.NewPast(input(days), days).TokensOver(views.LengthThisWeek.Now()).Periods[0].ByAccount {
		listed = append(listed, a.Account)
	}
	if want := []string{"work", "side", "", "extra"}; !slices.Equal(listed, want) {
		t.Errorf("today's tokens are by the accounts %q, want %q", listed, want)
	}
}

func TestTokensLabelsEachAccountAsTheConfigDoes(t *testing.T) {
	days := daysFrom("2026-10-07", day("2026-10-07",
		account("", sent("claude-opus-5-5", 1, "")),
		account("extra", sent("claude-opus-5-5", 1, inputUsage)),
		account("side", sent("claude-opus-5-5", 1, inputUsage)),
		account("work", sent("claude-opus-5-5", 1, inputUsage))))
	in := input(days)
	in.Accounts = config.Accounts{{ID: "work", Label: "Work laptop"}, {ID: "side"}}

	var labels []string
	for _, a := range views.NewPast(in, days).TokensOver(views.LengthThisWeek.Now()).Periods[0].ByAccount {
		labels = append(labels, a.Label)
	}
	if want := []string{"Work laptop", "side", "", "extra"}; !slices.Equal(labels, want) {
		t.Errorf("today's accounts are labelled %q, want %q", labels, want)
	}
}

func TestAVersionsAccountsAreTheOneItWasWorthMostOnFirst(t *testing.T) {
	twice := `{"input_tokens":2000000}`
	days := daysFrom("2026-10-07", day("2026-10-07",
		account("extra", sent("claude-haiku-4-5", 1, inputUsage)),
		account("side", sent("claude-haiku-4-5", 1, inputUsage)),
		account("work", sent("claude-haiku-4-5", 1, twice))))

	on := views.NewPast(input(days), days).TokensOver(views.LengthThisWeek.Now()).Periods[0].ByModel[0].On
	if want := []string{"work", "extra", "side"}; !slices.Equal(on, want) {
		t.Errorf("Claude Haiku 4.5 ran on %q, want %q", on, want)
	}
}

func TestTokensOfNothingRecordedHasNoPeriods(t *testing.T) {
	days := daysFrom("2026-10-01")
	page := views.NewPast(input(days), days).TokensOver(views.LengthThisWeek.Now())
	if len(page.Periods) != 0 || page.PricesAsOf != ledger.Pricing.AsOf {
		t.Errorf("Tokens is %+v, want no periods, its prices as of %s", page, ledger.Pricing.AsOf)
	}
}

func TestTokensOverEachPeriodIsItsRowsNewestFirst(t *testing.T) {
	tests := []struct {
		period views.Period
		rows   views.TokensPeriod
		first  []string
		total  string
	}{
		{period: views.LengthToday.Now(), rows: views.TokensByDay, total: "2026-10-07"},
		{period: views.LengthThisWeek.Now(), rows: views.TokensByDay, first: []string{"2026-10-07", "2026-10-05"}, total: "2026-10-05"},
		{period: views.LengthThirtyDays.Now(), rows: views.TokensByDay, first: []string{"2026-10-07", "2026-10-05", "2026-10-03", "2026-09-29"}, total: "2026-09-08"},
		{period: views.LengthTwelveWeeks.Now(), rows: views.TokensByWeek, first: []string{"2026-10-05", "2026-09-28"}, total: "2026-07-20"},
		{period: views.LengthTwelveMonths.Now(), rows: views.TokensByMonth, first: []string{"2026-10", "2026-09"}, total: "2025-10-08"},
	}
	for _, tt := range tests {
		t.Run(tt.period.Length().Name(), func(t *testing.T) {
			if got := tt.period.Length().Rows(); got != tt.rows {
				t.Errorf("its rows are by %s, want by %s", got.Name(), tt.rows.Name())
			}
			page := views.NewPast(input(usedAcrossTwoMonths), usedAcrossTwoMonths).TokensOver(tt.period)
			var first []string
			for _, p := range page.Periods {
				first = append(first, p.First)
			}
			if !slices.Equal(first, tt.first) {
				t.Errorf("its rows are %q, want %q", first, tt.first)
			}
			if page.Total == nil || page.Total.First != tt.total || !page.Total.SoFar {
				t.Fatalf("its total is %+v, want the period from %s, so far", page.Total, tt.total)
			}
		})
	}
}

func TestTokensOverTotalIsItsRowsSummedAndItsVersionsCountedOnce(t *testing.T) {
	page := views.NewPast(input(usedAcrossTwoMonths), usedAcrossTwoMonths).TokensOver(views.LengthThirtyDays.Now())
	var tokens views.Tokens
	var worth ledger.Picodollars
	byAccount := map[string]int{}
	for _, p := range page.Periods {
		tokens.Input, tokens.Total = tokens.Input+p.Input, tokens.Total+p.Total
		worth += *p.Amount
		for _, a := range p.ByAccount {
			byAccount[a.Account] += a.Total
		}
	}
	total := page.Total
	if total.Input != tokens.Input || total.Total != tokens.Total || *total.Amount != worth {
		t.Errorf("the total is %d input of %d, worth %v; its rows sum %d of %d, worth %v", total.Input, total.Total, *total.Amount, tokens.Input, tokens.Total, worth)
	}
	for _, a := range total.ByAccount {
		if a.Total != byAccount[a.Account] {
			t.Errorf("%s's total is %d tokens, its rows sum %d", a.Account, a.Total, byAccount[a.Account])
		}
	}
	if total.Versions != 2 {
		t.Errorf("the total used %d versions, want 2", total.Versions)
	}
}

// The days before add one request to each period a step back.
func TestTokensOverTotalIsAgainstItsPriceAsAccountsHasIt(t *testing.T) {
	days := daysFrom("2024-10-01", slices.Concat(usedAcrossTwoMonths, []ledger.Summary{
		day("2025-03-10", account("side", sent("claude-opus-5-5", 2, inputUsage))),
		day("2026-05-05", account("work", sent("claude-haiku-4-5", 1, inputUsage))),
		day("2026-08-20", account("side", sent("claude-opus-5-5", 1, inputUsage))),
		day("2026-10-06", account("work", sent("claude-opus-5-5", 1, inputUsage))),
	})...)
	past := views.NewPast(input(days), days)
	for _, length := range views.Lengths() {
		back, _ := length.Now().Back(now, time.Monday, time.Time{})
		for _, period := range []views.Period{length.Now(), back} {
			t.Run(views.DialOf(period, now, time.Monday, time.Time{}).Name(), func(t *testing.T) {
				total := past.TokensOver(period).Total
				if total == nil {
					t.Fatal("the period has no total, want one of its request's")
				}
				if got, want := jsonOf(t, total.Against), jsonOf(t, past.Accounts(period).All.Plan.Against); got != want {
					t.Errorf("the total is against %s, Accounts' all accounts %s", got, want)
				}
			})
		}
	}
}

// 24 days of October, from the 8th.
func TestTokensOverTwelveMonthsPricesTheirPartMonthByItsDays(t *testing.T) {
	in := input(overTheYear)
	in.From = views.YearFrom(0, now, time.Monday)
	past := views.NewPast(in, overTheYear)
	rows := past.TokensOver(views.LengthTwelveMonths.Now()).Periods
	oldest := rows[len(rows)-1]
	if oldest.First != "2025-10" {
		t.Fatalf("the oldest month is %s, want 2025-10", oldest.First)
	}
	year := past.Year(views.YearAsk{}).ByMonth
	i := slices.IndexFunc(year, func(m views.MonthRow) bool { return m.Month.Month == oldest.First })
	if got, want := jsonOf(t, oldest.Against), jsonOf(t, year[i].Against); got != want {
		t.Errorf("October costs %s, the Year's %s", got, want)
	}
	if got, want := jsonOf(t, oldest.Cost), "173.58904109589"; got != want {
		t.Errorf("October costs %s, want %s, 24 days of $220 a month", got, want)
	}
}

func TestTokensOverNothingRecordedHasNoTotal(t *testing.T) {
	days := daysFrom("2026-10-01")
	page := views.NewPast(input(days), days).TokensOver(views.LengthThisWeek.Now())
	if page.Total != nil || len(page.Periods) != 0 {
		t.Errorf("Tokens over this week is %+v, want no total and no rows", page)
	}
}

func TestTokensOverTotalIsOfTheDaysItsRowsHold(t *testing.T) {
	checked := ledger.Summary{Version: 4, Day: "2026-10-06", Accounts: []ledger.AccountDay{
		account("work", ledger.ModelDay{Model: "claude-opus-5-5", Checks: 3, Usage: []byte(inputUsage)}),
	}}
	days := daysFrom("2026-09-28",
		day("2026-10-05", account("side", sent("claude-opus-5-5", 1, inputUsage))),
		checked,
		day("2026-10-07", account("work", sent("claude-opus-5-5", 1, inputUsage))),
	)
	page := views.NewPast(input(days), days).TokensOver(views.LengthThisWeek.Now())
	var first []string
	var input int
	var worth ledger.Picodollars
	for _, p := range page.Periods {
		if p.Amount == nil {
			t.Fatalf("the row of %s has no worth; want one", p.First)
		}
		first, input, worth = append(first, p.First), input+p.Input, worth+*p.Amount
	}
	if want := []string{"2026-10-07", "2026-10-05"}; !slices.Equal(first, want) {
		t.Fatalf("the rows are %q, want %q, the day of checks alone left out", first, want)
	}
	total := page.Total
	if total == nil || total.Amount == nil {
		t.Fatalf("the total is %+v; want one with its worth", total)
	}
	if total.Input != input || *total.Amount != worth {
		t.Errorf("the total is %d input, worth %v; its rows sum %d, worth %v", total.Input, *total.Amount, input, worth)
	}
}
