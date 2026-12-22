package views_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

// weeksPageOf is Weeks' page of the days given, the accounts configured as
// given.
func weeksPageOf(days []ledger.Summary, configured config.Accounts) views.WeeksPage {
	in := input(days)
	in.Accounts = configured
	return views.NewPast(in, days).Weeks()
}

// peaksText reads a row's peaks as Weeks' table draws them: a percentage,
// this week's with … after it, or — where it isn't known.
func peaksText(row views.WeeksRow) string {
	var peaks []string
	for _, p := range row.Peaks {
		switch {
		case p.Share == nil:
			peaks = append(peaks, "—")
		case p.Open:
			peaks = append(peaks, prose.Percent(*p.Share)+"…")
		default:
			peaks = append(peaks, prose.Percent(*p.Share))
		}
	}
	return strings.Join(peaks, " ")
}

func TestWeeksPageIsTheEightWeeksToThisOneEachAccountsPeakInEach(t *testing.T) {
	// Work's and side's weeks reset each Monday at 00:30, the last 5 Oct's,
	// which began this week: work's use since has reached 34%, side's isn't
	// known. Side's first week began on 24 Aug, the one before the ledger
	// began, of the eight.
	days := peaking(map[string][]float64{"work": {1, 0.6, 0.5, 0.5, 0.4, 0.7, 0.4}, "side": {0.5, 0.6, 0.3, 0.3, 0.2, 0.5}})
	days = append(days[:len(days)-1], day("2026-10-07", windowsDay{highest: map[string]float64{"7d": 0.34}}.of("work")))
	page := weeksPageOf(days, config.Accounts{{ID: "work", Label: "Work"}, {ID: "side"}})

	if want := []string{"2026-08-17", "2026-08-24", "2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21", "2026-09-28", "2026-10-05"}; !slices.Equal(page.Weeks, want) {
		t.Errorf("the weeks are %v, want %v", page.Weeks, want)
	}
	tests := []struct {
		name string
		row  views.WeeksRow
		want string
	}{
		{name: "work", row: page.Accounts[0], want: "100% 60% 50% 50% 40% 70% 40% 34%…"},
		{name: "side", row: page.Accounts[1], want: "— 50% 60% 30% 30% 20% 50% —"},
		{name: "all accounts, the mean of those known", row: page.All, want: "100% 55% 55% 40% 35% 45% 45% 34%…"},
	}
	for _, tt := range tests {
		if got := peaksText(tt.row); got != tt.want {
			t.Errorf("%s's peaks are %s, want %s", tt.name, got, tt.want)
		}
	}
	work := page.Accounts[0]
	if work.Account != "work" || work.Label != "Work" || page.Accounts[1].Account != "side" || !page.All.All {
		t.Errorf("the rows are %+v and %+v, all %+v: want work, labelled, then side, then all accounts", work, page.Accounts[1], page.All)
	}
	// Work hit its limit in the week side's peak isn't known in.
	if all := page.All; all.Weeks != 6 || all.Limits != 0 || work.Limits != 1 || work.Verdict != views.PlentyToSpare {
		t.Errorf("every account is judged over %d weeks, %d short, work's limits %d, its verdict %q: want the 6 whole weeks both accounts' peaks are known in, none short, work's own 7 weeks with 1 limit, %q",
			all.Weeks, all.Limits, work.Limits, work.Verdict, views.PlentyToSpare)
	}
}

// peaksAtCap are a row's peaks marked at their cap, of the weeks its peak is
// known in.
func peaksAtCap(row views.WeeksRow) []bool {
	var at []bool
	for _, p := range row.Peaks {
		if p.Share != nil {
			at = append(at, p.AtCap)
		}
	}
	return at
}

// A week's peak is marked at its cap where it hit its limit as Weeks counts
// one: work keeps 5% back, so its cap is 95%; side keeps none, so its 99.6%,
// said 100%, is short of its limit. Every account's first week is at its cap
// through work's alone.
func TestWeeksPageMarksEachPeakAtItsAccountsCap(t *testing.T) {
	days := peaking(map[string][]float64{"work": {0.96, 0.94, 1}, "side": {0.996, 1, 1}})
	page := weeksPageOf(days, config.Accounts{{ID: "work", Reserve: 0.05}, {ID: "side"}})
	tests := []struct {
		name string
		row  views.WeeksRow
		want []bool
	}{
		{name: "work", row: page.Accounts[0], want: []bool{true, false, true}},
		{name: "side", row: page.Accounts[1], want: []bool{false, true, true}},
		{name: "all accounts", row: page.All, want: []bool{true, true, true}},
	}
	for _, tt := range tests {
		if got := peaksAtCap(tt.row); !slices.Equal(got, tt.want) {
			t.Errorf("%s's peaks at its cap are %v, want %v", tt.name, got, tt.want)
		}
	}
	if work := page.Accounts[0]; work.Limits != 2 {
		t.Errorf("work hit its limit in %d weeks, want the 2 its peaks are marked at its cap in", work.Limits)
	}
}

// Every account's week is marked at its cap where any account's peak is, a
// week short as Capacity counts one: an account whose peak isn't known
// marks nothing.
func TestWeeksPageMarksEveryAccountsWeekAtItsCapWhereAnyAccountsIs(t *testing.T) {
	days := peaking(map[string][]float64{
		"work":  {0.5, 1, 0.5, 1},
		"side":  {0.5, 0.5, 0.5, 1},
		"spare": {0.5, 0.5, 1},
	})
	page := weeksPageOf(days, config.Accounts{{ID: "work"}, {ID: "side"}, {ID: "spare"}})
	// Spare's peak isn't known in the first week; then one of three is at
	// its cap, then none, then every one.
	if got, want := peaksAtCap(page.All), []bool{false, true, false, true}; !slices.Equal(got, want) {
		t.Errorf("every account's peaks at their cap are %v, want %v: of spare unknown, one of three, none, every one", got, want)
	}
}

// An account that could go is judged on what it used as a whole percentage,
// so its verdict agrees with the share left said beside it: 10.4% used is
// judged as 10%, its 90% left, so it could go.
func TestWeeksPageJudgesAnAccountThatCouldGoOnTheFigureBesideIt(t *testing.T) {
	days := peaking(map[string][]float64{"work": slices.Repeat([]float64{0.5}, 7), "spare": slices.Repeat([]float64{0.104}, 7)})
	page := weeksPageOf(days, config.Accounts{{ID: "work", Plan: "ultra"}, {ID: "spare", Plan: "pro"}})
	spare := page.Accounts[1]
	if spare.LeftAtReset == nil {
		t.Fatalf("spare's share left isn't given, its verdict %q", spare.Verdict)
	}
	if left := prose.Percent(*spare.LeftAtReset); spare.Verdict != views.CouldGo || left != "90%" {
		t.Errorf("spare's verdict = %q, with %s left; want %q, with 90%% left", spare.Verdict, left, views.CouldGo)
	}
}

func TestWeeksPageJudgesTheLast7WholeWeeksAlone(t *testing.T) {
	// Ten weeks, the three oldest short: of the eight, the last 7 whole
	// weeks have none.
	days := peaking(map[string][]float64{"work": {1, 1, 1, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5}, "side": slices.Repeat([]float64{0.2}, 10)})
	page := weeksPageOf(days, workAndSide)

	if all := page.All; all.Weeks != 7 || all.Limits != 0 || page.Accounts[0].Limits != 0 {
		t.Errorf("every account is judged over %d weeks, %d short, work's limits %d, want the 7 whole weeks of the eight, none short", all.Weeks, all.Limits, page.Accounts[0].Limits)
	}
}

func TestWeeksPageOfAnEmptyLedgerJudgesNoWeek(t *testing.T) {
	page := weeksPageOf(nil, workAndSide)

	if page.All.Weeks != 0 || len(page.Weeks) != 8 || peaksText(page.Accounts[0]) != "— — — — — — — —" || page.Accounts[0].LeftAtReset != nil {
		t.Errorf("the empty ledger's page judges %d weeks, its weeks %v, work's peaks %s, left %v: want none judged, eight weeks, none known",
			page.All.Weeks, page.Weeks, peaksText(page.Accounts[0]), page.Accounts[0].LeftAtReset)
	}
}
