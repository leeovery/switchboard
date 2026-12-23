package views_test

import (
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/views"
)

type windowsDay struct {
	highest, rise map[string]float64
	resets        []ledger.Reset
	limits        []ledger.Limit
}

func (w windowsDay) of(id string) ledger.AccountDay {
	return ledger.AccountDay{Account: id, Highest: w.highest, Rise: w.rise, Resets: w.resets, Limits: w.limits,
		SessionIDs: []string{}, MinutesAtCap: new(0), MinutesAtLimit: new(0)}
}

func worksDays(first string, given map[string]windowsDay) []ledger.Summary {
	var days []ledger.Summary
	for date, w := range given {
		days = append(days, day(date, w.of("work")))
	}
	return daysFrom(first, days...)
}

var onThursdays = worksDays("2026-09-14", map[string]windowsDay{
	"2026-09-15": {limits: []ledger.Limit{limit("5h", "2026-09-15", "16:00")}},
	"2026-09-17": {resets: []ledger.Reset{reset("7d", "2026-09-17", "10:00", 0.3)}},
	"2026-09-24": {resets: []ledger.Reset{reset("7d", "2026-09-24", "10:00", 0.6)}},
	"2026-09-30": {limits: []ledger.Limit{limit("7d", "2026-09-30", "18:00")}},
	"2026-10-01": {resets: []ledger.Reset{reset("7d", "2026-10-01", "10:00", 1)}},
	"2026-10-06": {highest: map[string]float64{"7d": 0.25}},
})

func TestWeeksPlaceEachAccountsOwnWeeksUnderTheWeekTheyBeganNearest(t *testing.T) {
	tests := []struct {
		name       string
		days       []ledger.Summary
		weekStarts time.Weekday
		want       string
	}{
		{
			// The first week, whose start the days don't give, began a week before its end, so
			// falls before the 14th. The week begun on the 1st is this week's, so the 28th has
			// none.
			name: "weeks from Monday", days: onThursdays, weekStarts: time.Monday,
			want: `[{"week":"2026-09-14","accounts":[{"account":"work","label":"work","peaks":{"7d":0.6}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.6}}]},` +
				`{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":1},"limits":{"7d":1}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":1}}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"account":"side","label":"side"},{"all":true}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.25},"open":["7d"]},{"account":"side","label":"side"},` +
				`{"all":true,"peaks":{"7d":0.25},"open":["7d"]}]}]`,
		},
		{
			name: "weeks from Sunday", days: onThursdays, weekStarts: time.Sunday,
			want: `[{"week":"2026-09-13","accounts":[{"account":"work","label":"work","peaks":{"7d":0.3},"limits":{"5h":1}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.3}}]},` +
				`{"week":"2026-09-20","accounts":[{"account":"work","label":"work","peaks":{"7d":0.6}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.6}}]},` +
				`{"week":"2026-09-27","accounts":[{"account":"work","label":"work","peaks":{"7d":1},"limits":{"7d":1}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":1}}]},` +
				`{"week":"2026-10-04","accounts":[{"account":"work","label":"work","peaks":{"7d":0.25},"open":["7d"]},{"account":"side","label":"side"},` +
				`{"all":true,"peaks":{"7d":0.25},"open":["7d"]}]}]`,
		},
		{
			// Reset by hand on Wednesday the 23rd: two weeks fall under the 21st, and its peak is
			// the higher.
			name: "a week reset by hand", weekStarts: time.Monday,
			days: worksDays("2026-09-14", map[string]windowsDay{
				"2026-09-21": {resets: []ledger.Reset{reset("7d", "2026-09-21", "00:30", 0.5)}},
				"2026-09-23": {resets: []ledger.Reset{reset("7d", "2026-09-23", "13:30", 0.9)}},
				"2026-09-30": {resets: []ledger.Reset{reset("7d", "2026-09-30", "13:30", 0.4)}},
				"2026-10-06": {highest: map[string]float64{"7d": 0.1}},
			}),
			want: `[{"week":"2026-09-14","accounts":[{"account":"work","label":"work","peaks":{"7d":0.5}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.5}}]},` +
				`{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":0.9}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.9}}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"account":"side","label":"side"},{"all":true}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.1},"open":["7d"]},{"account":"side","label":"side"},` +
				`{"all":true,"peaks":{"7d":0.1},"open":["7d"]}]}]`,
		},
		{
			// Fable's week resets on Thursdays, so its limit is under the 21st though the account's
			// week it fell in is under the 28th. A 5-hour window has no weeks.
			name: "a model's own week", weekStarts: time.Monday,
			days: worksDays("2026-09-21", map[string]windowsDay{
				"2026-09-21": {resets: []ledger.Reset{reset("7d", "2026-09-21", "00:30", 0.5)}},
				"2026-09-24": {resets: []ledger.Reset{reset("7d_oi", "2026-09-24", "10:00", 0.6)}},
				"2026-09-25": {resets: []ledger.Reset{reset("5h", "2026-09-25", "12:00", 1)}},
				"2026-09-28": {resets: []ledger.Reset{reset("7d", "2026-09-28", "00:30", 0.4)}},
				"2026-09-29": {limits: []ledger.Limit{limit("7d_oi", "2026-09-29", "07:00")}},
				"2026-10-01": {resets: []ledger.Reset{reset("7d_oi", "2026-10-01", "10:00", 0.9)}},
				"2026-10-05": {resets: []ledger.Reset{reset("7d", "2026-10-05", "00:30", 0.3)}, limits: []ledger.Limit{limit("5h", "2026-10-05", "00:10")}},
			}),
			want: `[{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":0.4,"7d_oi":0.9},"limits":{"7d_oi":1}},{"account":"side","label":"side"},` +
				`{"all":true,"peaks":{"7d":0.4,"7d_oi":0.9}}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work","peaks":{"7d":0.3},"limits":{"5h":1}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.3}}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","open":["7d","7d_oi"]},{"account":"side","label":"side"},{"all":true,"open":["7d","7d_oi"]}]}]`,
		},
		{
			// The week reset on the 24th isn't part of the next, which began a week before its end.
			name: "a reset the days don't give", weekStarts: time.Monday,
			days: worksDays("2026-09-14", map[string]windowsDay{
				"2026-09-17": {resets: []ledger.Reset{reset("7d", "2026-09-17", "10:00", 0.3)}},
				"2026-10-01": {resets: []ledger.Reset{reset("7d", "2026-10-01", "10:00", 0.8)}},
				"2026-10-03": {highest: map[string]float64{"7d": 0.2}},
			}),
			want: `[{"week":"2026-09-14","accounts":[{"account":"work","label":"work"},{"account":"side","label":"side"},{"all":true}]},` +
				`{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":0.8}},{"account":"side","label":"side"},{"all":true,"peaks":{"7d":0.8}}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"account":"side","label":"side"},{"all":true}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.2},"open":["7d"]},{"account":"side","label":"side"},` +
				`{"all":true,"peaks":{"7d":0.2},"open":["7d"]}]}]`,
		},
		{
			// Today's highest, 80%, is the ended week's: this one rose 15% less the 10% that week
			// rose from yesterday's 70%.
			name: "this week, begun today", weekStarts: time.Monday,
			days: worksDays("2026-10-05", map[string]windowsDay{
				"2026-10-06": {highest: map[string]float64{"7d": 0.7}, rise: map[string]float64{"7d": 0.1}},
				"2026-10-07": {highest: map[string]float64{"7d": 0.8}, rise: map[string]float64{"7d": 0.15}, resets: []ledger.Reset{reset("7d", "2026-10-07", "09:00", 0.8)}},
			}),
			want: `[{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.05},"open":["7d"]},{"account":"side","label":"side"},` +
				`{"all":true,"peaks":{"7d":0.05},"open":["7d"]}]}]`,
		},
		{
			name: "a day of a summary of version 1, which gave no resets", weekStarts: time.Monday,
			days: daysFrom("2026-10-05", ledger.Summary{Version: 1, Day: "2026-10-06", Accounts: []ledger.AccountDay{
				{Account: "work", Models: []ledger.ModelDay{sent("claude-opus-5-5", 1, inputUsage)}, Sessions: 1, Highest: map[string]float64{"7d": 0.4}},
			}}),
			want: `[{"week":"2026-10-05","accounts":[{"account":"work","label":"work"},{"account":"side","label":"side"},{"all":true}]}]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(tt.days)
			in.WeekStarts, in.Accounts = tt.weekStarts, config.Accounts{{ID: "work"}, {ID: "side"}}
			if got := jsonOf(t, views.NewHistory(in).Weeks); got != tt.want {
				t.Errorf("the weeks are\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func summarised(t *testing.T, first string, requested []string, read historyOf) []ledger.Summary {
	t.Helper()
	var days []ledger.Summary
	for d := on(first); !d.After(now); d = d.AddDate(0, 0, 1) {
		date := d.Format(time.DateOnly)
		var lines []ledger.Line
		if slices.Contains(requested, date) {
			lines = append(lines, ledger.Line{At: onAt(date, "12:00"), Request: date, Kind: ledger.KindMessage, Session: "one", Model: "claude-opus-5-5",
				Account: "work", Reason: "sticky", Status: 200, Attempts: 1})
		}
		summary, err := ledger.Summarise(date, slices.Values(lines), read.Between, nil, ledger.Caps{Shared: []string{"5h", "7d"}}, now)
		if err != nil {
			t.Fatal(err)
		}
		days = append(days, summary)
	}
	return days
}

func TestAWeekThatResetOnADayOfNoRequestsHasItsPeakFromItsSummary(t *testing.T) {
	// The 24th and the 1st served no request; each was last read the evening before.
	days := summarised(t, "2026-09-14", []string{"2026-09-21", "2026-09-23", "2026-09-28", "2026-09-30", "2026-10-05"}, historyOf{
		weekRead("2026-09-21", 0.2, "2026-09-24"), weekRead("2026-09-23", 0.7, "2026-09-24"),
		weekRead("2026-09-28", 0.3, "2026-10-01"), weekRead("2026-09-30", 0.55, "2026-10-01"),
		weekRead("2026-10-05", 0.1, "2026-10-08"),
	})
	quiet := slices.Clone(days)
	for i, d := range quiet {
		if !slices.ContainsFunc(d.Accounts, func(a ledger.AccountDay) bool { return len(a.Models) > 0 }) {
			quiet[i].Accounts = nil
		}
	}
	tests := []struct {
		name string
		days []ledger.Summary
		want string
	}{
		{
			name: "each reset, and the peak before it, from the quiet day's summary", days: days,
			want: `[{"week":"2026-09-14","accounts":[{"account":"work","label":"work","peaks":{"7d":0.7}},{"all":true,"peaks":{"7d":0.7}}]},` +
				`{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":0.55}},{"all":true,"peaks":{"7d":0.55}}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"all":true}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.1},"open":["7d"]},{"all":true,"peaks":{"7d":0.1},"open":["7d"]}]}]`,
		},
		{
			name: "no week known, where the quiet days gave no account, as before", days: quiet,
			want: `[{"week":"2026-09-14","accounts":[{"account":"work","label":"work"},{"all":true}]},{"week":"2026-09-21","accounts":[{"account":"work","label":"work"},{"all":true}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"all":true}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work"},{"all":true}]}]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(tt.days)
			in.Accounts = config.Accounts{{ID: "work"}}
			if got := jsonOf(t, views.NewHistory(in).Weeks); got != tt.want {
				t.Errorf("the weeks are\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func weekRead(date string, use float64, resets string) readings.Reading {
	r := reading("work", "7d", date, "18:00", use)
	r.ResetsAt = onAt(resets, "10:00").UTC()
	return r
}

func TestAWeekBegunAfterADipHasItsPeakSoFarFromWhatItRoseToSinceIt(t *testing.T) {
	read := func(date, clock string, use float64, resets, at string) readings.Reading {
		r := reading("work", "7d", date, clock, use)
		r.ResetsAt = onAt(resets, at).UTC()
		return r
	}
	// This week so far is yesterday's 5% plus today's 3% rise less the 5% the ended week rose to,
	// not the nothing it last read.
	days := summarised(t, "2026-10-05", nil, historyOf{
		read("2026-10-06", "18:00", 0.05, "2026-10-08", "10:00"), read("2026-10-07", "09:00", 0, "2026-10-08", "10:00"),
		read("2026-10-07", "12:00", 0.03, "2026-10-14", "12:00"),
	})
	want := `[{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.03},"open":["7d"]},{"all":true,"peaks":{"7d":0.03},"open":["7d"]}]}]`
	in := input(days)
	in.Accounts = config.Accounts{{ID: "work"}}
	if got := jsonOf(t, views.NewHistory(in).Weeks); got != want {
		t.Errorf("the weeks are\n%s\nwant\n%s", got, want)
	}
}

func TestAWeekStillRunningIsUnderThisWeekAndNeverReplayed(t *testing.T) {
	saturday := time.Date(2026, 10, 10, 12, 0, 0, 0, time.Local)
	worksReset := func(date, clock string, before float64) ledger.Summary {
		return day(date, windowsDay{resets: []ledger.Reset{reset("7d", date, clock, before)}}.of("work"))
	}
	tests := []struct {
		name            string
		now             time.Time
		days            []ledger.Summary
		weeks           string
		replayed, short int
	}{
		{
			// Resetting at 00:30 on Thursdays: the week begun on the 1st is nearer the 28th but
			// still running, so only the 21st's is replayed.
			name: "begun early in its calendar week", now: now,
			days: daysTo("2026-09-21", now,
				worksReset("2026-09-24", "00:30", 0.5), worksReset("2026-10-01", "00:30", 1),
				day("2026-10-06", windowsDay{highest: map[string]float64{"7d": 1}}.of("work"))),
			weeks: `[{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":1}},{"all":true,"peaks":{"7d":1}}]},` +
				`{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"all":true}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":1},"open":["7d"]},{"all":true,"peaks":{"7d":1},"open":["7d"]}]}]`,
			replayed: 1, short: 1,
		},
		{
			name: "begun late in its calendar week, read on a Saturday", now: saturday,
			days: daysTo("2026-09-28", saturday,
				worksReset("2026-10-02", "18:00", 0.6), worksReset("2026-10-09", "18:00", 0.8),
				day("2026-10-10", windowsDay{highest: map[string]float64{"7d": 0.1}}.of("work"))),
			weeks: `[{"week":"2026-09-28","accounts":[{"account":"work","label":"work","peaks":{"7d":0.6}},{"all":true,"peaks":{"7d":0.6}}]},` +
				`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.1},"open":["7d"]},{"all":true,"peaks":{"7d":0.1},"open":["7d"]}]}]`,
			replayed: 1, short: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(tt.days)
			in.Now, in.Accounts = tt.now, config.Accounts{{ID: "work"}}
			history := views.NewHistory(in)
			if got := jsonOf(t, history.Weeks); got != tt.weeks {
				t.Errorf("the weeks are\n%s\nwant\n%s", got, tt.weeks)
			}
			if c := history.Capacity; c.Weeks != tt.replayed || c.Short != tt.short {
				t.Errorf("the replay judges %d weeks, %d short, want %d, %d short", c.Weeks, c.Short, tt.replayed, tt.short)
			}
		})
	}
}

func TestTheWeekBeforeTheDaysAskedForGivesTheirWeeksResetsAlone(t *testing.T) {
	days := daysFrom("2026-09-24",
		day("2026-09-26", windowsDay{resets: []ledger.Reset{reset("7d", "2026-09-26", "18:00", 0.5)}}.of("work")),
		day("2026-10-02", account("work", sent("claude-opus-5-5", 1, inputUsage)),
			windowsDay{limits: []ledger.Limit{limit("5h", "2026-10-02", "12:00")}}.of("side")),
		day("2026-10-03", windowsDay{resets: []ledger.Reset{reset("7d", "2026-10-03", "18:00", 0.9)}}.of("work")),
		day("2026-10-06", windowsDay{highest: map[string]float64{"7d": 0.2}}.of("work")),
	)
	in := input(days)
	in.From, in.Accounts = on("2026-10-04"), config.Accounts{{ID: "work"}, {ID: "side"}}
	history := views.NewHistory(in)

	want := `[{"week":"2026-09-28","accounts":[{"account":"work","label":"work"},{"account":"side","label":"side"},{"all":true}]},` +
		`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.2},"open":["7d"]},{"account":"side","label":"side"},` +
		`{"all":true,"peaks":{"7d":0.2},"open":["7d"]}]}]`
	if got := jsonOf(t, history.Weeks); got != want {
		t.Errorf("the weeks are\n%s\nwant\n%s", got, want)
	}
	if first, requests := history.Days[0].Day, history.Totals.Accounts[0].Requests; first != "2026-10-04" || requests != 0 {
		t.Errorf("the days begin on %s, work's requests %d, want the 4th, and none", first, requests)
	}
}

func TestAWeekIsPlacedByTheDateItBeganOnAcrossAClockChange(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	// 11:30 UTC is 12:30 in London's summer time, 11:30 from 25 October.
	worksReset := func(date string, before float64) ledger.Summary {
		midnight, _ := time.Parse(time.DateOnly, date)
		return day(date, windowsDay{resets: []ledger.Reset{{Window: "7d", At: midnight.Add(11*time.Hour + 30*time.Minute), Before: before}}}.of("work"))
	}
	thursday := time.Date(2026, 11, 5, 15, 0, 0, 0, london)
	in := input(daysTo("2026-10-19", thursday,
		worksReset("2026-10-22", 0.3), worksReset("2026-10-29", 0.6), worksReset("2026-11-05", 0.8)))
	in.Now, in.Accounts = thursday, config.Accounts{{ID: "work"}}

	want := `[{"week":"2026-10-19","accounts":[{"account":"work","label":"work","peaks":{"7d":0.6}},{"all":true,"peaks":{"7d":0.6}}]},` +
		`{"week":"2026-10-26","accounts":[{"account":"work","label":"work","peaks":{"7d":0.8}},{"all":true,"peaks":{"7d":0.8}}]},` +
		`{"week":"2026-11-02","accounts":[{"account":"work","label":"work","open":["7d"]},{"all":true,"open":["7d"]}]}]`
	if got := jsonOf(t, views.NewHistory(in).Weeks); got != want {
		t.Errorf("the weeks are\n%s\nwant\n%s", got, want)
	}
}

func TestEveryAccountsPeakIsTheMeanOfThoseThatHaveOne(t *testing.T) {
	days := daysFrom("2026-09-28", day("2026-10-05",
		windowsDay{resets: []ledger.Reset{reset("7d", "2026-10-05", "00:30", 0.3)}}.of("side"),
		windowsDay{resets: []ledger.Reset{reset("7d", "2026-10-05", "00:30", 0.6)}}.of("work"),
	))

	want := `{"week":"2026-09-28","accounts":[{"account":"work","label":"work","peaks":{"7d":0.6}},{"account":"side","label":"side","peaks":{"7d":0.3}},{"account":"spare","label":"spare"},` +
		`{"all":true,"peaks":{"7d":0.45}}]}`
	if got := jsonOf(t, views.NewHistory(input(days)).Weeks[0]); got != want {
		t.Errorf("the week is\n%s\nwant\n%s", got, want)
	}
}
