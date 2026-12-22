package views_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// peaking are the days, of no requests, from the Monday each account's first
// week began on to today, on which each account's week reset at 00:30 each
// Monday, its weeks' peaks those given, oldest first, the last of them the
// week before this one's.
func peaking(peaks map[string][]float64) []ledger.Summary {
	return peakingTo(now, peaks)
}

// peakingTo are the days peaking gives, to the day last falls on, this week
// the one it falls in, from Monday.
func peakingTo(last time.Time, peaks map[string][]float64) []ledger.Summary {
	this := on(last.Format(time.DateOnly))
	this = this.AddDate(0, 0, -(int(this.Weekday())+6)%7)
	first := this.Format(time.DateOnly)
	resets := make(map[string][]ledger.AccountDay)
	for _, id := range slices.Sorted(maps.Keys(peaks)) {
		n := len(peaks[id])
		for i, p := range peaks[id] {
			ended := this.AddDate(0, 0, -7*(n-1-i))
			date := ended.Format(time.DateOnly)
			resets[date] = append(resets[date], windowsDay{resets: []ledger.Reset{reset("7d", date, "00:30", p)}}.of(id))
			first = min(first, ended.AddDate(0, 0, -7).Format(time.DateOnly))
		}
	}
	var days []ledger.Summary
	for date, accounts := range resets {
		days = append(days, day(date, accounts...))
	}
	return daysTo(first, last, days...)
}

// The accounts the capacity's tests configure.
var (
	workAndSide = config.Accounts{{ID: "work"}, {ID: "side"}}
	workAlone   = config.Accounts{{ID: "work"}}
)

func TestCapacityIsWeeksVerdictsFromReplayingEachWholeWeek(t *testing.T) {
	tests := []struct {
		name     string
		accounts config.Accounts
		peaks    map[string][]float64
		want     string
	}{
		{
			// Work hit its limit once. Without either, the other's peak
			// rises by all of its, each counting as one, being on no plan:
			// 3 weeks short. With one more, none.
			name: "about right", accounts: workAndSide,
			peaks: map[string][]float64{"work": {1, 0.6, 0.5, 0.5, 0.4, 0.7, 0.4}, "side": {0.5, 0.5, 0.6, 0.3, 0.3, 0.2, 0.5}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":1,"with_one_fewer":3,"with_one_more":0,"verdict":"about right","accounts":[` +
				`{"account":"work","label":"work","verdict":"plenty to spare most weeks","weeks":7,"limits":1,"left_at_reset":0.4142857142857143,"without_it":3},` +
				`{"account":"side","label":"side","verdict":"plenty to spare most weeks","weeks":7,"limits":0,"left_at_reset":0.5857142857142857,"without_it":3},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":1,"left_at_reset":0.5}]}`,
		},
		{
			name: "one too few: short on 4 or more of 7, and one more would halve it", accounts: workAndSide,
			peaks: map[string][]float64{"work": {1, 1, 1, 1, 0.5, 0.6, 1}, "side": {1, 0.9, 1, 0.8, 0.4, 0.5, 0.9}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":5,"with_one_fewer":6,"with_one_more":0,"verdict":"one too few","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":5,"left_at_reset":0.12857142857142856,"without_it":6},` +
				`{"account":"side","label":"side","verdict":"ends most weeks with room","weeks":7,"limits":2,"left_at_reset":0.21428571428571427,"without_it":6},` +
				`{"all":true,"verdict":"little to spare together","weeks":7,"limits":5,"left_at_reset":0.17142857142857143}]}`,
		},
		{
			// By their plans, 10, 5 and 1 Pros, the rest cover side or
			// spare: of the two, spare used less, so it's the one to drop.
			// Without it, work covers side too, though side can't cover
			// work: without work, 5 weeks are short, all but those work
			// peaked at 40%. Spare could go; side, used more than a tenth,
			// is barely used.
			name:     "one more than you need, by the accounts' plans",
			accounts: config.Accounts{{ID: "work", Plan: "ultra"}, {ID: "side", Plan: "max"}, {ID: "spare", Plan: "pro"}},
			peaks: map[string][]float64{"work": {0.5, 0.6, 0.4, 0.5, 0.6, 0.5, 0.4}, "side": {0.2, 0.2, 0.3, 0.2, 0.2, 0.3, 0.2},
				"spare": {0.05, 0.1, 0, 0.05, 0.1, 0.05, 0}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":0,"with_one_fewer":0,"with_two_fewer":0,"with_one_more":0,"drop":"spare","drop_label":"spare","verdict":"one more than you need","accounts":[` +
				`{"account":"work","label":"work","verdict":"plenty to spare most weeks","weeks":7,"limits":0,"left_at_reset":0.5,"without_it":5},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":7,"limits":0,"left_at_reset":0.7714285714285715,"without_it":0},` +
				`{"account":"spare","label":"spare","verdict":"could go","weeks":7,"limits":0,"left_at_reset":0.95,"without_it":0},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":0,"left_at_reset":0.7404761904761905}]}`,
		},
		{
			// Without either, the same 3 weeks are short: side, used less,
			// is the one to drop. With two accounts, two fewer would leave
			// none, so it isn't given.
			name: "a tie in the replay: the account used less is dropped", accounts: workAndSide,
			peaks: map[string][]float64{"work": {1, 0.6, 1, 0.5, 1, 0.7, 0.4}, "side": {0.2, 0.3, 0.1, 0.2, 0.3, 0.1, 0.2}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":3,"with_one_fewer":3,"with_one_more":0,"drop":"side","drop_label":"side","verdict":"one more than you need","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":3,"left_at_reset":0.2571428571428571,"without_it":3},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":7,"limits":0,"left_at_reset":0.8,"without_it":3},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":3,"left_at_reset":0.5285714285714286}]}`,
		},
		{
			// Short every week, so one fewer can be no worse: one too few
			// holds before one more than you need, and names no account to
			// drop, nor one that could go.
			name: "short most weeks, one fewer no worse: one too few", accounts: workAndSide,
			peaks: map[string][]float64{"work": {1, 1, 1, 1, 1, 1, 1}, "side": {0, 0, 0, 0, 0, 0, 0}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":7,"with_one_fewer":7,"with_one_more":0,"verdict":"one too few","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":7,"left_at_reset":0,"without_it":7},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":7,"limits":0,"left_at_reset":1,"without_it":7},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":7,"left_at_reset":0.5}]}`,
		},
		{
			// Work's week peaked at twice its room in four weeks: with one
			// more, those four are still short, which isn't half. Short every
			// week, the set has no account to spare, though one fewer is no
			// worse.
			name: "short every week, one more short on 4 of 7: too few, none to drop", accounts: workAndSide,
			peaks: map[string][]float64{"work": {2, 2, 2, 2, 1, 1, 1}, "side": {0, 0, 0, 0, 0, 0, 0}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":7,"with_one_fewer":7,"with_one_more":4,"verdict":"too few","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":7,"left_at_reset":0,"without_it":7},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":7,"limits":0,"left_at_reset":1,"without_it":7},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":7,"left_at_reset":0.5}]}`,
		},
		{
			// Short on 4 of 7, the design's short, and one more would leave
			// 3, which doesn't halve it: too few, and still none to drop.
			name: "short on 4 of 7, one more not halving it: too few, none to drop", accounts: workAndSide,
			peaks: map[string][]float64{"work": {2, 2, 2, 1, 0.5, 0.5, 0.5}, "side": {0, 0, 0, 0, 0, 0, 0}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":4,"with_one_fewer":4,"with_one_more":3,"verdict":"too few","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":4,"left_at_reset":0.21428571428571427,"without_it":4},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":7,"limits":0,"left_at_reset":1,"without_it":4},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":4,"left_at_reset":0.6071428571428571}]}`,
		},
		{
			// Short on 4 of 7, and one more would leave 2, exactly half.
			name: "short on 4 of 7, one more halving it: one too few", accounts: workAndSide,
			peaks: map[string][]float64{"work": {2, 2, 1, 1, 0.5, 0.5, 0.5}, "side": {0, 0, 0, 0, 0, 0, 0}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":4,"with_one_fewer":4,"with_one_more":2,"verdict":"one too few","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":4,"left_at_reset":0.21428571428571427,"without_it":4},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":7,"limits":0,"left_at_reset":1,"without_it":4},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":4,"left_at_reset":0.6071428571428571}]}`,
		},
		{
			// Side, on no plan, counts as Ultra, as work is: without
			// either, the other's peak rises by all of its, 7 weeks short.
			// Counted as one, side's loss would short none.
			name: "an account on no plan counts as the plan most of the others have", accounts: config.Accounts{{ID: "work", Plan: "ultra"}, {ID: "side"}},
			peaks: map[string][]float64{"work": {0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5}, "side": {0.6, 0.6, 0.6, 0.6, 0.6, 0.6, 0.6}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":0,"with_one_fewer":7,"with_one_more":0,"verdict":"about right","accounts":[` +
				`{"account":"work","label":"work","verdict":"plenty to spare most weeks","weeks":7,"limits":0,"left_at_reset":0.5,"without_it":7},` +
				`{"account":"side","label":"side","verdict":"plenty to spare most weeks","weeks":7,"limits":0,"left_at_reset":0.4,"without_it":7},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":0,"left_at_reset":0.45}]}`,
		},
		{
			// Side's peaks are known in the last 3 weeks alone: the replay
			// judges those, rather than taking side to have had no room in
			// the 4 before, and work's own verdict is over the same 3.
			name: "weeks some account's peak isn't known in", accounts: workAndSide,
			peaks: map[string][]float64{"work": {1, 1, 1, 1, 0.5, 0.4, 0.3}, "side": {0.2, 0.3, 0.1}},
			want: `{"weeks":3,"judged":["2026-09-14","2026-09-21","2026-09-28"],"short":0,"with_one_fewer":0,"with_one_more":0,"drop":"side","drop_label":"side","verdict":"one more than you need","accounts":[` +
				`{"account":"work","label":"work","verdict":"plenty to spare most weeks","weeks":3,"limits":0,"left_at_reset":0.6,"without_it":0},` +
				`{"account":"side","label":"side","verdict":"barely used","weeks":3,"limits":0,"left_at_reset":0.8,"without_it":0},` +
				`{"all":true,"verdict":"room to spare together","weeks":3,"limits":0,"left_at_reset":0.7}]}`,
		},
		{
			name: "one account: none fewer, and none without it", accounts: workAlone,
			peaks: map[string][]float64{"work": {1, 1, 1, 1, 0.5, 0.2, 0.3}},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":4,"with_one_more":0,"verdict":"one too few","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":7,"limits":4,"left_at_reset":0.2857142857142857},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":4,"left_at_reset":0.2857142857142857}]}`,
		},
		{
			// 3 limits of 7 is 1 of 2: most weeks.
			name: "two weeks: the thresholds of 7 in proportion", accounts: workAlone,
			peaks: map[string][]float64{"work": {1, 0.3}},
			want: `{"weeks":2,"judged":["2026-09-21","2026-09-28"],"short":1,"with_one_more":0,"verdict":"about right","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":2,"limits":1,"left_at_reset":0.35},` +
				`{"all":true,"verdict":"room to spare together","weeks":2,"limits":1,"left_at_reset":0.35}]}`,
		},
		{
			// 1 of 3 is fewer than 3 of 7.
			name: "three weeks: the thresholds of 7 in proportion", accounts: workAlone,
			peaks: map[string][]float64{"work": {1, 0.3, 0.2}},
			want: `{"weeks":3,"judged":["2026-09-14","2026-09-21","2026-09-28"],"short":1,"with_one_more":0,"verdict":"about right","accounts":[` +
				`{"account":"work","label":"work","verdict":"plenty to spare most weeks","weeks":3,"limits":1,"left_at_reset":0.5},` +
				`{"all":true,"verdict":"room to spare together","weeks":3,"limits":1,"left_at_reset":0.5}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(peaking(tt.peaks))
			in.Accounts = tt.accounts
			if got := jsonOf(t, views.NewHistory(in).Capacity); got != tt.want {
				t.Errorf("the capacity is\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// Weeks judges an account short at its cap, where the router stops sending
// it new sessions: 100% less its reserve, as the config has it, else 100%.
func TestCapacityJudgesEachAccountAtItsCap(t *testing.T) {
	reserved := func(id string) config.Account { return config.Account{ID: id, Reserve: 0.05} }
	tests := []struct {
		name     string
		accounts config.Accounts
		peaks    map[string][]float64
		want     string
	}{
		{
			// Work's cap is 95%: at 96% it hit it, at 94% it didn't.
			name: "a reserved account peaking past its cap is short, and short of it isn't", accounts: config.Accounts{reserved("work")},
			peaks: map[string][]float64{"work": {0.96, 0.94, 0.5}},
			want: `{"weeks":3,"judged":["2026-09-14","2026-09-21","2026-09-28"],"short":1,"with_one_more":0,"verdict":"about right","accounts":[` +
				`{"account":"work","label":"work","verdict":"ends most weeks with room","weeks":3,"limits":1,"left_at_reset":0.2},` +
				`{"all":true,"verdict":"little to spare together","weeks":3,"limits":1,"left_at_reset":0.2}]}`,
		},
		{
			// Without work, side's 50% rises by work's 46%, to 96%: past
			// side's cap, though short of its limit. Without side, work,
			// without a reserve, rises to 96%, short of its limit.
			name: "a replay without an account hands a reserved one no load past its cap", accounts: config.Accounts{{ID: "work"}, reserved("side")},
			peaks: map[string][]float64{"work": slices.Repeat([]float64{0.46}, 7), "side": slices.Repeat([]float64{0.5}, 7)},
			want: `{"weeks":7,"judged":["2026-08-17","2026-08-24","2026-08-31","2026-09-07","2026-09-14","2026-09-21","2026-09-28"],"short":0,"with_one_fewer":0,"with_one_more":0,"drop":"side","drop_label":"side","verdict":"one more than you need","accounts":[` +
				`{"account":"work","label":"work","verdict":"plenty to spare most weeks","weeks":7,"limits":0,"left_at_reset":0.54,"without_it":7},` +
				`{"account":"side","label":"side","verdict":"plenty to spare most weeks","weeks":7,"limits":0,"left_at_reset":0.5,"without_it":0},` +
				`{"all":true,"verdict":"room to spare together","weeks":7,"limits":0,"left_at_reset":0.52}]}`,
		},
		{
			// With one more, work's 190% falls to 95%: its cap, though short
			// of its limit.
			name: "a replay with one more judges a reserved account at its cap", accounts: config.Accounts{reserved("work")},
			peaks: map[string][]float64{"work": {1.9, 0.5}},
			want: `{"weeks":2,"judged":["2026-09-21","2026-09-28"],"short":1,"with_one_more":1,"verdict":"about right","accounts":[` +
				`{"account":"work","label":"work","verdict":"hits its limit most weeks","weeks":2,"limits":1,"left_at_reset":0.25},` +
				`{"all":true,"verdict":"room to spare together","weeks":2,"limits":1,"left_at_reset":0.25}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(peaking(tt.peaks))
			in.Accounts = tt.accounts
			if got := jsonOf(t, views.NewHistory(in).Capacity); got != tt.want {
				t.Errorf("the capacity is\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// Weeks judges each week's peak at the cap the reserve its reset recorded
// gives, the peak's own, so a reserve changed mid-week is judged by the one
// in force at the peak; and at the config's cap where its summary recorded
// none, as one from before resets kept it. The week's mark says the same.
func TestCapacityJudgesEachWeekAtTheCapItsPeakRecorded(t *testing.T) {
	tests := []struct {
		name string
		// configured is work's reserve now; peak its week's peak, recorded
		// under recorded, nil where its summary recorded none.
		configured, peak float64
		recorded         *float64
		short            bool
	}{
		{name: "past the cap a fifth recorded then sets, short of today's", configured: 0.05, peak: 0.85, recorded: new(0.2), short: true},
		{name: "changed mid-week, short of the cap the peak's tenth sets, past today's", configured: 0.2, peak: 0.85, recorded: new(0.1)},
		{name: "under a pin then, which spent its reserve", configured: 0.05, peak: 0.97, recorded: new(0.0)},
		{name: "recorded none, past today's cap", configured: 0.05, peak: 0.97, short: true},
		{name: "recorded none, short of today's cap", configured: 0.05, peak: 0.85},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			days := peaking(map[string][]float64{"work": {tt.peak, 0.5}})
			recordedUnder(days, "work", tt.peak, tt.recorded)
			in := input(days)
			in.Accounts = config.Accounts{{ID: "work", Reserve: tt.configured}}
			c := views.NewHistory(in).Capacity
			if want := map[bool]int{true: 1}[tt.short]; c.Short != want || c.Accounts[0].Limits != want {
				t.Errorf("the weeks short are %d, work's limits %d; want %d of each", c.Short, c.Accounts[0].Limits, want)
			}
			if mark, ok := markOf(views.NewPast(in, days).Weeks().Accounts[0].Peaks, tt.peak); !ok || mark.AtCap != tt.short {
				t.Errorf("work's week at %v is marked %+v, %v; want at its cap %v", tt.peak, mark, ok, tt.short)
			}
		})
	}
}

// recordedUnder has the resets of the account with the given id's week in
// days, before them peak, recorded under the reserve given.
func recordedUnder(days []ledger.Summary, id string, peak float64, reserve *float64) {
	for _, d := range days {
		for _, a := range d.Accounts {
			for k, r := range a.Resets {
				if a.Account == id && r.Window == "7d" && r.Before == peak {
					a.Resets[k].Reserve = reserve
				}
			}
		}
	}
}

// markOf is the week among peaks at share, reporting false where none is.
func markOf(peaks []views.WeekPeak, share float64) (views.WeekPeak, bool) {
	i := slices.IndexFunc(peaks, func(p views.WeekPeak) bool { return p.Share != nil && *p.Share == share })
	if i < 0 {
		return views.WeekPeak{}, false
	}
	return peaks[i], true
}

// The account to drop, and each account's verdict, are labelled as the config
// labels them, apart from their ids.
func TestCapacityLabelsTheAccountToDropAndEachVerdict(t *testing.T) {
	in := input(peaking(map[string][]float64{"b6s7": {1, 0.6, 1, 0.5, 1, 0.7, 0.4}, "m2x7": {0.2, 0.3, 0.1, 0.2, 0.3, 0.1, 0.2}}))
	in.Accounts = config.Accounts{{ID: "b6s7", Label: "work"}, {ID: "m2x7", Label: "side"}}
	c := views.NewHistory(in).Capacity
	if c.Drop != "m2x7" || c.DropLabel != "side" || c.DropName != (status.AccountName{Label: "side"}) {
		t.Errorf("the capacity drops %s, labelled %q, named %+v; want m2x7, labelled side", c.Drop, c.DropLabel, c.DropName)
	}
	for i, want := range []string{"work", "side"} {
		if got := c.Accounts[i].Label; got != want {
			t.Errorf("verdict %d is labelled %q, want %s", i, got, want)
		}
	}
}

// Each verdict is judged on what its account's weeks left at a reset, on
// average, as the figure beside it says it, a whole percentage, so a figure
// at a cut never sits beside the verdict for under it.
func TestAVerdictIsJudgedOnTheFigureBesideIt(t *testing.T) {
	sevenOf := func(peak float64) []float64 { return slices.Repeat([]float64{peak}, 7) }
	tests := []struct {
		name     string
		accounts config.Accounts
		peaks    map[string][]float64
		account  string
		verdict  string
		left     string
	}{
		{name: "39.6% left, said 40%: plenty to spare", accounts: workAlone, peaks: map[string][]float64{"work": sevenOf(0.604)}, account: "work", verdict: views.PlentyToSpare, left: "40%"},
		{name: "39.4% left, said 39%: ends with room", accounts: workAlone, peaks: map[string][]float64{"work": sevenOf(0.606)}, account: "work", verdict: views.EndsWithRoom, left: "39%"},
		{name: "74.6% left, said 75%: barely used", accounts: workAlone, peaks: map[string][]float64{"work": sevenOf(0.254)}, account: "work", verdict: views.BarelyUsed, left: "75%"},
		{name: "24.6% left together, said 25%: room to spare", accounts: workAlone, peaks: map[string][]float64{"work": sevenOf(0.754)}, verdict: views.RoomToSpare, left: "25%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(peaking(tt.peaks))
			in.Accounts = tt.accounts
			accounts := views.NewHistory(in).Capacity.Accounts
			i := slices.IndexFunc(accounts, func(v views.AccountVerdict) bool { return v.Account == tt.account })
			if i < 0 || accounts[i].LeftAtReset == nil {
				t.Fatalf("no verdict on %q with its share left in %+v", tt.account, accounts)
			}
			if v := accounts[i]; v.Verdict != tt.verdict || prose.Percent(*v.LeftAtReset) != tt.left {
				t.Errorf("%q's verdict = %q, %s left; want %q, %s left", tt.account, v.Verdict, prose.Percent(*v.LeftAtReset), tt.verdict, tt.left)
			}
		})
	}
}

func TestCapacityReplaysOnlyWholeWeeksTheDaysSpan(t *testing.T) {
	tests := []struct {
		name string
		days []ledger.Summary
	}{
		{name: "the empty ledger", days: daysFrom("2026-10-07")},
		{
			// The week of the 28th began before the days asked for.
			name: "a week begun before the first day",
			days: daysFrom("2026-09-30", day("2026-10-05", windowsDay{resets: []ledger.Reset{reset("7d", "2026-10-05", "00:30", 1)}}.of("work"))),
		},
		{
			// Work's week begun on Monday has hit its limit so far, but it's
			// still running.
			name: "this week",
			days: daysFrom("2026-10-05",
				day("2026-10-05", windowsDay{resets: []ledger.Reset{reset("7d", "2026-10-05", "00:30", 0.5)}}.of("work")),
				day("2026-10-06", windowsDay{highest: map[string]float64{"7d": 1}}.of("work"))),
		},
		{
			name: "a week no account's peak is known in",
			days: daysFrom("2026-09-21", day("2026-09-23", account("work", sent("claude-opus-5-5", 1, inputUsage)))),
		},
	}
	want := `{"weeks":0,"judged":[],"short":0,"with_one_fewer":0,"with_one_more":0,"accounts":[` +
		`{"account":"work","label":"work","weeks":0,"limits":0,"without_it":0},{"account":"side","label":"side","weeks":0,"limits":0,"without_it":0},{"all":true,"weeks":0,"limits":0}]}`
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(tt.days)
			in.Accounts = workAndSide
			if got := jsonOf(t, views.NewHistory(in).Capacity); got != want {
				t.Errorf("the capacity is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// readLedger is a ledger as the real one reads: Days gives the summaries it
// holds from the day asked for, which it notes.
type readLedger struct {
	held []ledger.Summary
	from string
}

func (l *readLedger) Days(from time.Time) []ledger.Summary {
	l.from = from.Format(time.DateOnly)
	i := slices.IndexFunc(l.held, func(s ledger.Summary) bool { return s.Day >= l.from })
	if i < 0 {
		return nil
	}
	return l.held[i:]
}

// augustOn are the first days of the seven weeks from 17 August to the one
// before this, and trio the last three of them.
var (
	augustOn = []string{"2026-08-17", "2026-08-24", "2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21", "2026-09-28"}
	trio     = augustOn[4:]
)

// Asked to judge seven weeks, the capacity is over the latest seven that can
// be judged, of the eight before this one, whatever days are asked for;
// asked for none, over the whole weeks of those days, as every other block
// always is. No more is read than those weeks, with the week before them
// that tells the resets. Each account's verdict is over the same seven.
func TestCapacityJudgesTheWeeksAskedFor(t *testing.T) {
	// Work hit its limit in each of its first six weeks, from 10 August.
	long := peaking(map[string][]float64{"work": {1, 1, 1, 1, 1, 1, 0.6, 0.5}, "side": {0.2, 0.2, 0.2, 0.2, 0.2, 0.2, 0.3, 0.1}})
	short := peaking(map[string][]float64{"work": {1, 0.6, 0.5}, "side": {0.2, 0.3, 0.1}})
	sideLater := peaking(map[string][]float64{"work": {1, 1, 1, 1, 1, 1, 0.6, 0.5}, "side": {0.2, 0.3, 0.1}})
	tests := []struct {
		name   string
		held   []ledger.Summary
		from   string
		weeks  int
		starts time.Weekday
		// wantRead is the first day asked of the ledger.
		wantRead    string
		wantJudged  []string
		wantShort   int
		wantVerdict string
	}{
		{name: "the days' own", held: long, from: "2026-09-08", starts: time.Monday, wantRead: "2026-09-01", wantJudged: trio, wantShort: 1, wantVerdict: views.OneMoreThanYouNeed},
		{name: "seven, more than the days hold", held: long, from: "2026-09-08", weeks: views.VerdictWeeks, starts: time.Monday, wantRead: "2026-08-03", wantJudged: augustOn, wantShort: 5, wantVerdict: views.OneTooFew},
		{name: "seven, fewer than the days hold", held: long, from: "2026-08-10", weeks: views.VerdictWeeks, starts: time.Monday, wantRead: "2026-08-03", wantJudged: augustOn, wantShort: 5, wantVerdict: views.OneTooFew},
		{name: "seven, of three recorded", held: short, from: "2026-09-08", weeks: views.VerdictWeeks, starts: time.Monday, wantRead: "2026-08-03", wantJudged: trio, wantShort: 1, wantVerdict: views.OneMoreThanYouNeed},
		{name: "seven, side added three weeks ago", held: sideLater, from: "2026-09-08", weeks: views.VerdictWeeks, starts: time.Monday, wantRead: "2026-08-03", wantJudged: trio, wantShort: 1, wantVerdict: views.OneMoreThanYouNeed},
		{
			// Last week's own weeks, begun on Thursday the 1st, still run.
			name: "seven, the accounts' weeks resetting on Thursdays", held: thursdays(), from: "2026-09-08", weeks: views.VerdictWeeks, starts: time.Monday, wantRead: "2026-08-03",
			wantJudged: []string{"2026-08-10", "2026-08-17", "2026-08-24", "2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21"}, wantShort: 0, wantVerdict: views.AboutRight,
		},
		{
			name: "seven, weeks starting on Sundays", held: long, from: "2026-09-08", weeks: views.VerdictWeeks, starts: time.Sunday, wantRead: "2026-08-02",
			wantJudged: []string{"2026-08-16", "2026-08-23", "2026-08-30", "2026-09-06", "2026-09-13", "2026-09-20", "2026-09-27"}, wantShort: 5, wantVerdict: views.OneTooFew,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := &readLedger{held: tt.held}
			in := input(nil)
			in.Ledger, in.From, in.Accounts, in.VerdictWeeks, in.WeekStarts = read, on(tt.from), workAndSide, tt.weeks, tt.starts

			h := views.NewHistory(in)

			c := h.Capacity
			if !slices.Equal(c.Judged, tt.wantJudged) || c.Weeks != len(tt.wantJudged) || c.Short != tt.wantShort || c.Verdict != tt.wantVerdict {
				t.Errorf("the capacity is %+v, want the weeks %q judged, %d short, %s", c, tt.wantJudged, tt.wantShort, tt.wantVerdict)
			}
			for _, v := range c.Accounts {
				if v.Weeks != len(tt.wantJudged) {
					t.Errorf("%q's verdict is over %d weeks, want the %d judged", v.Account, v.Weeks, len(tt.wantJudged))
				}
			}
			if read.from != tt.wantRead {
				t.Errorf("the ledger was read from %s, want %s", read.from, tt.wantRead)
			}
			in.VerdictWeeks = 0
			asAsked := views.NewHistory(in)
			h.Capacity = asAsked.Capacity
			if got, want := jsonOf(t, h), jsonOf(t, asAsked); got != want {
				t.Errorf("the blocks but the capacity are\n%s\nwant those of the days asked for\n%s", got, want)
			}
		})
	}
}

// thursdays are days on which work's and side's weeks each reset at 10:00 on
// a Thursday, from 6 August to 1 October, each at a peak of 60%.
func thursdays() []ledger.Summary {
	var resets []ledger.Summary
	for at := on("2026-08-06"); !at.After(on("2026-10-01")); at = at.AddDate(0, 0, 7) {
		date := at.Format(time.DateOnly)
		w := windowsDay{resets: []ledger.Reset{reset("7d", date, "10:00", 0.6)}}
		resets = append(resets, day(date, w.of("side"), w.of("work")))
	}
	return daysFrom("2026-08-03", resets...)
}

// alsoOn are days with the account's day given on each of the dates too.
func alsoOn(days []ledger.Summary, a ledger.AccountDay, dates ...string) []ledger.Summary {
	also := slices.Clone(days)
	for i, d := range also {
		if slices.Contains(dates, d.Day) {
			also[i].Accounts = append(slices.Clone(d.Accounts), a)
		}
	}
	return also
}

// inPool is the account's day, its work all in the pool with the given id.
func inPool(a ledger.AccountDay, pool string) ledger.AccountDay {
	a.Pool = pool
	return a
}

// The verdicts start after the last week an account gone since worked in, as
// those left did the work alone only from then: over the days asked for and
// the latest seven weeks alike, each account's own verdict and every
// account's over the same weeks. An account gone is one removed, or in
// another pool now, and one removed by its work until that day alone, as what
// it did after was on another Mac: never one only another Mac configures, nor
// an id nothing knows. A pool's read has the pool's work alone, so an account that worked
// in another never counts as gone.
func TestCapacityStartsAfterTheLastWeekAnAccountGoneWorkedIn(t *testing.T) {
	// Work and side coped at 45% until 13 September, and have each hit their
	// limit since.
	held := peaking(map[string][]float64{"work": {0.45, 0.45, 0.45, 0.45, 0.45, 1, 1, 1}, "side": {0.45, 0.45, 0.45, 0.45, 0.45, 1, 1, 1}})
	until := []string{"2026-08-12", "2026-08-19", "2026-08-26", "2026-09-02", "2026-09-09"}
	request := sent("claude-opus-5-5", 1, inputUsage)
	// Team was removed on Monday 5 October, and spare on 9 September, though
	// another Mac has it still.
	removed := status.RemovedAccounts{
		{ID: "h7c2", Label: "team", Removed: onAt("2026-10-05", "16:00").UTC()}, {ID: "r4n8", Label: "spare", Removed: onAt("2026-09-09", "16:00").UTC()}, elsewhereHome,
	}
	team := account("h7c2", request)
	checked := account("h7c2", ledger.ModelDay{Model: "claude-haiku-4-5", Checks: 3, Counts: 2})
	acmes := status.MovedAccounts{{ID: "team2", Label: "team 2", Pool: "q7mt", PoolLabel: "Acme"}}
	pools := map[string]string{"work": "b2n8", "side": "b2n8", "team2": "q7mt"}
	dflt := views.PoolRead{ID: "b2n8", First: "b2n8", PoolOf: func(id string) (string, bool) { pool, ok := pools[id]; return pool, ok }}
	tests := []struct {
		name        string
		starts      time.Weekday
		days        []ledger.Summary
		pool        views.PoolRead
		wantJudged  []string
		wantVerdict string
	}{
		{name: "one removed", starts: time.Monday, days: alsoOn(held, team, until...), wantJudged: trio, wantVerdict: views.OneTooFew},
		{name: "one removed, named in another case", starts: time.Monday, days: alsoOn(held, account("H7C2", request), until...), wantJudged: trio, wantVerdict: views.OneTooFew},
		{name: "one removed, at work in the middle alone", starts: time.Monday, days: alsoOn(held, team, "2026-09-02", "2026-09-13"), wantJudged: trio, wantVerdict: views.OneTooFew},
		{name: "one removed, at work on the last day of last week", starts: time.Monday, days: alsoOn(held, team, "2026-10-04")},
		{name: "one removed, at work until a Sunday weeks start on", starts: time.Sunday, days: alsoOn(held, team, "2026-09-13"), wantJudged: []string{"2026-09-20", "2026-09-27"}, wantVerdict: views.OneTooFew},
		{name: "one removed, at work until that day here and since on another Mac", starts: time.Monday, days: alsoOn(held, account("r4n8", request), "2026-09-02", "2026-09-09", "2026-09-16", "2026-09-30", "2026-10-06"), wantJudged: trio, wantVerdict: views.OneTooFew},
		{name: "one removed, at work this week", starts: time.Monday, days: alsoOn(held, team, "2026-10-05")},
		{name: "one removed that sent checks and counts alone", starts: time.Monday, days: alsoOn(held, checked, until...), wantJudged: augustOn, wantVerdict: views.OneMoreThanYouNeed},
		{name: "requests no account answered", starts: time.Monday, days: alsoOn(held, account("", request), until...), wantJudged: augustOn, wantVerdict: views.OneMoreThanYouNeed},
		{name: "one only another Mac configures", starts: time.Monday, days: alsoOn(held, account(elsewhereHome.ID, request), until...), wantJudged: augustOn, wantVerdict: views.OneMoreThanYouNeed},
		{name: "an id nothing knows", starts: time.Monday, days: alsoOn(held, account("zzzz", request), until...), wantJudged: augustOn, wantVerdict: views.OneMoreThanYouNeed},
		{name: "one in another pool now, that worked in this one", starts: time.Monday, days: alsoOn(held, inPool(account("team2", request), "b2n8"), until...), pool: dflt, wantJudged: trio, wantVerdict: views.OneTooFew},
		{name: "one in another pool now, that worked in this one before pools", starts: time.Monday, days: alsoOn(held, account("team2", request), until...), pool: dflt, wantJudged: trio, wantVerdict: views.OneTooFew},
		{name: "one that worked in another pool alone", starts: time.Monday, days: alsoOn(held, inPool(account("team2", request), "q7mt"), until...), pool: dflt, wantJudged: augustOn, wantVerdict: views.OneMoreThanYouNeed},
	}
	for _, tt := range tests {
		for _, asked := range []struct {
			name, from string
			weeks      int
		}{
			{name: "the days from 17 August", from: "2026-08-17"},
			{name: "the latest seven", from: "2026-09-08", weeks: views.VerdictWeeks},
		} {
			t.Run(tt.name+", "+asked.name, func(t *testing.T) {
				in := input(nil)
				in.Ledger, in.Accounts, in.Removed, in.Moved = tt.pool.Days(ledgerOf(tt.days)), workAndSide, removed, acmes
				in.From, in.VerdictWeeks, in.WeekStarts = on(asked.from), asked.weeks, tt.starts

				c := views.NewHistory(in).Capacity

				if !slices.Equal(c.Judged, tt.wantJudged) || c.Verdict != tt.wantVerdict {
					t.Errorf("the capacity is %+v, want the weeks %q judged, %q", c, tt.wantJudged, tt.wantVerdict)
				}
				for _, v := range c.Accounts {
					if v.Weeks != len(tt.wantJudged) {
						t.Errorf("%q's verdict is over %d weeks, want the %d judged", v.Account, v.Weeks, len(tt.wantJudged))
					}
				}
			})
		}
	}
}

// An account gone leaves the dashboard's weeks as they are: what they tell of
// every account is a count of the weeks some account was short in, whoever
// else worked then.
func TestAccountsWeeksCountThoseAnAccountGoneWorkedIn(t *testing.T) {
	in := input(nil)
	in.Accounts, in.Removed = workAndSide, status.RemovedAccounts{removedTeam}
	held := peaking(map[string][]float64{"work": {0.45, 1, 1}, "side": {0.45, 1, 1}})
	days := alsoOn(held, account(removedTeam.ID, sent("claude-opus-5-5", 1, inputUsage)), "2026-09-16", "2026-09-23")

	all := views.NewPast(in, days).WeeksOver(4).All

	if all.Weeks != 3 || all.Limits != 2 {
		t.Errorf("Accounts' weeks tell of every account %+v, want it short in 2 of 3", all.AccountVerdict)
	}
}
