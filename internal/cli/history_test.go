package cli_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// weeksDeps are ledgerDeps whose ledger also holds the summaries of Mondays
// in September and October, of no requests, on which work's and side's weeks
// reset at 00:30, their peaks those of the weeks ending then: work hit its
// limit in the week of the 14th.
func weeksDeps(t *testing.T) cli.Deps {
	t.Helper()
	return mondaysDeps(t, []mondayPeaks{
		{day: 14, month: time.September, work: 0.7, side: 0.4},
		{day: 21, month: time.September, work: 1, side: 0.2},
		{day: 28, month: time.September, work: 0.6, side: 0.3},
		{day: 5, month: time.October, work: 0.5, side: 0.1},
	})
}

// mondayPeaks are work's and side's peaks of the weeks ending as their weeks
// reset at 00:30 on a Monday, by its day of the month.
type mondayPeaks struct {
	day        int
	month      time.Month
	work, side float64
}

// mondaysDeps are ledgerDeps whose ledger also holds the summaries of the
// Mondays given, of no requests, on which work's and side's weeks reset.
func mondaysDeps(t *testing.T, mondays []mondayPeaks) cli.Deps {
	t.Helper()
	deps, _ := ledgerDeps(t)
	fileMondays(t, deps, mondays)
	return deps
}

// fileMondays writes the summaries of the Mondays given to the request ledger
// in deps' state directory.
func fileMondays(t *testing.T, deps cli.Deps, mondays []mondayPeaks) {
	t.Helper()
	for _, p := range mondays {
		at := time.Date(2026, p.month, p.day, 0, 30, 0, 0, time.Local)
		date := at.Format(time.DateOnly)
		reset := func(id string, before float64) ledger.AccountDay {
			return ledger.AccountDay{Account: id, SessionIDs: []string{}, Rise: map[string]float64{"7d": 0}, MinutesAtCap: new(0), MinutesAtLimit: new(0),
				Resets: []ledger.Reset{{Window: "7d", At: at.UTC(), Before: before}}}
		}
		fileSummary(t, deps, date, reset("side", p.side), reset("work", p.work))
	}
}

// fileSummary writes the summary of the day with the given date, of the
// accounts given, to the request ledger in deps' state directory.
func fileSummary(t *testing.T, deps cli.Deps, date string, accounts ...ledger.AccountDay) {
	t.Helper()
	data, err := json.Marshal(ledger.Summary{Version: 2, Day: date, Accounts: accounts})
	if err != nil {
		t.Fatal(err)
	}
	writeStateFile(t, ledger.Dir(stateDir(t, deps)), "day-"+date+".json", append(data, '\n'))
}

// fileWork writes a request of the account with the given id, in the pool
// given, to the request ledger in deps' state directory, on each day with the
// dates given.
func fileWork(t *testing.T, deps cli.Deps, id, pool string, dates ...string) {
	t.Helper()
	for _, date := range dates {
		fileSummary(t, deps, date, ledger.AccountDay{Account: id, Pool: pool, SessionIDs: []string{},
			Models: []ledger.ModelDay{{Model: "claude-opus-5-5", Upstream: 1}}})
	}
}

// copedThenShort are the Mondays from 10 August on, work and side each at 45%
// in the weeks to 13 September, and at their limits in the three since.
var copedThenShort = []mondayPeaks{
	{day: 10, month: time.August, work: 0.45, side: 0.45},
	{day: 17, month: time.August, work: 0.45, side: 0.45},
	{day: 24, month: time.August, work: 0.45, side: 0.45},
	{day: 31, month: time.August, work: 0.45, side: 0.45},
	{day: 7, month: time.September, work: 0.45, side: 0.45},
	{day: 14, month: time.September, work: 0.45, side: 0.45},
	{day: 21, month: time.September, work: 1, side: 1},
	{day: 28, month: time.September, work: 1, side: 1},
	{day: 5, month: time.October, work: 1, side: 1},
}

func TestHistoryPrintsEachWeeksPeaksAndWeeksVerdicts(t *testing.T) {
	deps := weeksDeps(t)

	// Of three whole weeks, work hit its limit, its cap at 90%, in one. Both
	// count as one, on no plan: without side, work's peaks rise by all of
	// side's, to 120%, 90% and 60%, so two weeks are short at its cap; without
	// work, side's rise to the same, short at its limit in one alone, so work
	// is the one to drop. Two fewer would leave none, so one more keeps its
	// place. This week's so far is work's highest since Monday's reset,
	// today's; side's isn't known.
	want := `
Weeks at their peaks  14 Sep  21 Sep  28 Sep  5 Oct
  work                100%    60%     50%     41%…
  side                20%     30%     10%     -
  all accounts        60%     45%     30%     41%…

Weeks: two is one more than you need
  as now: short on 1 of 3 weeks  ·  with one fewer: short on 1  ·  with one more: short on none
  work: ends most weeks with room  ·  limit hit 1 of 3 weeks  ·  30% left at a reset, on average  ·  without it, the rest: short on 1
  side: barely used  ·  limit hit 0 of 3 weeks  ·  80% left at a reset, on average  ·  without it, the rest: short on 2
  all accounts: room to spare together  ·  55% left at a reset, on average
  work is the one to drop
  an estimate, from replaying 3 whole weeks since 14 Sep with one account fewer or more
` + historyPricedAt
	got := run(t, deps, "history", "--pretty", "--since", "2026-09-14")
	if !strings.HasSuffix(got.stdout, want) || got.code != 0 {
		t.Errorf("switchboard history --since 2026-09-14 printed\n%s(%d, %s)\nwant it to end\n%s", got.stdout, got.code, got.stderr, want)
	}
}

func TestHistorySaysTooFewWhereOneMoreWouldStillLeaveWeeksShort(t *testing.T) {
	// Work's week peaked at twice its room each week from the 7th: with one
	// more account every peak falls by a third, still over its room.
	deps := mondaysDeps(t, []mondayPeaks{
		{day: 7, month: time.September, work: 0.5, side: 0.1},
		{day: 14, month: time.September, work: 2, side: 0.1},
		{day: 21, month: time.September, work: 2, side: 0.1},
		{day: 28, month: time.September, work: 2, side: 0.1},
		{day: 5, month: time.October, work: 2, side: 0.1},
	})

	text := run(t, deps, "history", "--pretty", "--since", "2026-09-07")
	want := "\nWeeks: two is too few\n  as now: short on 4 of 4 weeks  ·  with one fewer: short on 4  ·  with one more: short on 4\n"
	if !strings.Contains(text.stdout, want) || text.code != 0 {
		t.Errorf("switchboard history --since 2026-09-07 printed\n%s(%d, %s)\nwant it to say\n%s", text.stdout, text.code, text.stderr, want)
	}
	got := run(t, deps, "history", "--json", "--since", "2026-09-07")
	var doc struct {
		Capacity views.Capacity `json:"capacity"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || got.code != 0 || doc.Capacity.Verdict != "too few" {
		t.Errorf("switchboard history --json gives the verdict %q (%v, %d), want too few", doc.Capacity.Verdict, err, got.code)
	}
}

// lightThenShort are the Mondays from 10 August on, work and side each light
// in the weeks to 6 September, and at their limits in each since.
var lightThenShort = []mondayPeaks{
	{day: 10, month: time.August, work: 0.1, side: 0.1},
	{day: 17, month: time.August, work: 0.1, side: 0.1},
	{day: 24, month: time.August, work: 0.1, side: 0.1},
	{day: 31, month: time.August, work: 0.1, side: 0.1},
	{day: 7, month: time.September, work: 0.1, side: 0.1},
	{day: 14, month: time.September, work: 1, side: 1},
	{day: 21, month: time.September, work: 1, side: 1},
	{day: 28, month: time.September, work: 1, side: 1},
	{day: 5, month: time.October, work: 1, side: 1},
	{day: 12, month: time.October, work: 1, side: 1},
}

// recordRemoved has the accounts record keep team, removed on 1 October, and
// home, which only another Mac configures.
func recordRemoved(t *testing.T, deps cli.Deps) {
	t.Helper()
	state := stateDir(t, deps)
	writeStateFile(t, state, "accounts.json", []byte(`{"version":1,"accounts":[`+
		`{"id":"h7c2","label":"team","added":"2026-08-01T09:00:00Z","removed":"2026-10-01T16:00:00Z"},`+
		`{"id":"p4m2","label":"home","added":"2026-08-01T09:00:00Z"}]}`+"\n"))
	markMoved(t, state)
}

// The verdicts start again after the last week an account removed since
// worked in, with --since or without: never on the weeks before it came,
// which say nothing of how those left cope now. An account only another Mac
// configures leaves them as they are.
func TestHistorysVerdictStartsAgainOnceAnAccountIsRemoved(t *testing.T) {
	worked := []string{"2026-09-09", "2026-09-16", "2026-09-23", "2026-09-30"}
	const none = "\nWeeks: not enough weeks yet\n"
	since := []string{"--since", "2026-08-10"}
	oneWeek := []string{
		"\nWeeks: two is one too few\n  as now: short on 1 of 1 week  ·  with one fewer: short on 1  ·  with one more: short on none\n",
		"  work: hits its limit most weeks  ·  limit hit 1 of 1 week  ·  0% left at a reset, on average  ·  without it, the rest: short on 1\n",
		"  an estimate, from replaying 1 whole week since 5 Oct with one account fewer or more\n",
	}
	tests := []struct {
		name   string
		id     string
		worked []string
		now    time.Time
		args   []string
		want   []string
		judged []string
	}{
		{name: "the week after it went", id: "h7c2", worked: worked, now: october(7, 13, 12, 0), want: []string{none}, judged: []string{}},
		{name: "the week after it went, --since", id: "h7c2", worked: worked, now: october(7, 13, 12, 0), args: since, want: []string{none}, judged: []string{}},
		{name: "once a whole week has passed", id: "h7c2", worked: worked, now: october(14, 13, 12, 0), want: oneWeek, judged: []string{"2026-10-05"}},
		{name: "once a whole week has passed, --since", id: "h7c2", worked: worked, now: october(14, 13, 12, 0), args: since, want: oneWeek, judged: []string{"2026-10-05"}},
		{
			name: "at work in the middle alone", id: "h7c2", worked: []string{"2026-09-09"}, now: october(7, 13, 12, 0),
			want:   []string{"short on 3 of 3 weeks  ·", "limit hit 3 of 3 weeks  ·", "replaying 3 whole weeks since 14 Sep with"},
			judged: []string{"2026-09-14", "2026-09-21", "2026-09-28"},
		},
		{
			name: "at work in the middle alone, --since", id: "h7c2", worked: []string{"2026-09-09"}, now: october(7, 13, 12, 0), args: since,
			want:   []string{"short on 3 of 3 weeks  ·", "limit hit 3 of 3 weeks  ·", "replaying 3 whole weeks since 14 Sep with"},
			judged: []string{"2026-09-14", "2026-09-21", "2026-09-28"},
		},
		{
			name: "one only another Mac configures", id: "p4m2", worked: worked, now: october(7, 13, 12, 0),
			want:   []string{"short on 4 of 7 weeks  ·", "limit hit 4 of 7 weeks  ·", "replaying 7 whole weeks since 17 Aug with"},
			judged: []string{"2026-08-17", "2026-08-24", "2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21", "2026-09-28"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := ledgerDeps(t)
			deps.Now = func() time.Time { return tt.now }
			fileMondays(t, deps, slices.DeleteFunc(slices.Clone(lightThenShort), func(p mondayPeaks) bool {
				return time.Date(2026, p.month, p.day, 0, 30, 0, 0, time.Local).After(tt.now)
			}))
			fileWork(t, deps, tt.id, "", tt.worked...)
			recordRemoved(t, deps)

			text := run(t, deps, append([]string{"history", "--pretty"}, tt.args...)...)
			for _, want := range tt.want {
				if !strings.Contains(text.stdout, want) {
					t.Errorf("switchboard history printed\n%s(%d, %s)\nwant it to say\n%s", text.stdout, text.code, text.stderr, want)
				}
			}
			c := capacityIn(t, run(t, deps, append([]string{"history", "--json"}, tt.args...)...))
			if !slices.Equal(c.Judged, tt.judged) {
				t.Errorf("switchboard history --json gives the weeks judged %q, want %q", c.Judged, tt.judged)
			}
			for _, v := range c.Accounts {
				if v.Weeks != c.Weeks {
					t.Errorf("switchboard history --json gives %q's verdict over %d weeks, want the capacity's %d", v.Account, v.Weeks, c.Weeks)
				}
			}
		})
	}
}

// A pool's history judges the pool's weeks: side, in Default now, worked in
// Acme until 9 September, so Acme's verdict starts after that week, work alone
// there since; and Default's is over seven, work never having worked there.
func TestHistoryOfAPoolJudgesTheWeeksItsAccountsNowDidAlone(t *testing.T) {
	deps := pooledDeps(t, false)
	fileMondays(t, deps, copedThenShort)
	fileWork(t, deps, "side", "q7mt", "2026-08-12", "2026-08-19", "2026-08-26", "2026-09-02", "2026-09-09")
	fileWork(t, deps, "work", "q7mt", "2026-08-13", "2026-08-20", "2026-08-27", "2026-09-03", "2026-09-10", "2026-09-17")
	tests := []struct {
		pool, wantFirst string
		wantWeeks       int
	}{
		{pool: "q7mt", wantFirst: "2026-09-14", wantWeeks: 3},
		{pool: "b2n8", wantFirst: "2026-08-17", wantWeeks: 7},
	}
	for _, tt := range tests {
		t.Run(tt.pool, func(t *testing.T) {
			c := capacityIn(t, run(t, deps, "history", "--json", "--pool", tt.pool))
			if c.Weeks != tt.wantWeeks || len(c.Judged) != tt.wantWeeks || c.Judged[0] != tt.wantFirst {
				t.Errorf("switchboard history --pool %s judges %d weeks, %q, want %d from %s", tt.pool, c.Weeks, c.Judged, tt.wantWeeks, tt.wantFirst)
			}
		})
	}
}

// capacityIn is the capacity history's JSON gives.
func capacityIn(t *testing.T, got result) views.Capacity {
	t.Helper()
	var doc struct {
		Capacity views.Capacity `json:"capacity"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || got.code != 0 {
		t.Fatalf("switchboard history --json = %+v (%v), want the capacity", got, err)
	}
	return doc.Capacity
}

// Given no --since, the verdicts are over the last seven whole weeks, though
// the 30 days hold three; everything else history prints is as it is of the
// same days asked for with --since, whose verdicts are over the weeks they
// hold.
func TestHistoryJudgesSevenWholeWeeksUnlessDaysAreAskedFor(t *testing.T) {
	// Work hit its limit in each week from the 10th of August to the 20th of
	// September. With one more account, its peaks would fall by a third.
	deps := mondaysDeps(t, []mondayPeaks{
		{day: 10, month: time.August, work: 0.7, side: 0.4},
		{day: 17, month: time.August, work: 1, side: 0.2},
		{day: 24, month: time.August, work: 1, side: 0.2},
		{day: 31, month: time.August, work: 1, side: 0.2},
		{day: 7, month: time.September, work: 1, side: 0.2},
		{day: 14, month: time.September, work: 1, side: 0.2},
		{day: 21, month: time.September, work: 1, side: 0.2},
		{day: 28, month: time.September, work: 0.6, side: 0.3},
		{day: 5, month: time.October, work: 0.5, side: 0.1},
	})
	const verdicts = "\nWeeks: "
	tests := []struct {
		name        string
		args        []string
		want        string
		wantWeeks   int
		wantJudged  string
		wantVerdict string
	}{
		{
			name: "no --since: the last seven",
			want: `two is one too few
  as now: short on 5 of 7 weeks  ·  with one fewer: short on 5  ·  with one more: short on none
  work: hits its limit most weeks  ·  limit hit 5 of 7 weeks  ·  13% left at a reset, on average  ·  without it, the rest: short on 5
  side: barely used  ·  limit hit 0 of 7 weeks  ·  80% left at a reset, on average  ·  without it, the rest: short on 6
  all accounts: room to spare together  ·  46% left at a reset, on average
  an estimate, from replaying 7 whole weeks since 17 Aug with one account fewer or more
`,
			wantWeeks: 7, wantJudged: "2026-08-17", wantVerdict: "one too few",
		},
		{
			name: "the same days given", args: []string{"--since", "2026-09-08"},
			want: `two is one more than you need
  as now: short on 1 of 3 weeks  ·  with one fewer: short on 1  ·  with one more: short on none
  work: ends most weeks with room  ·  limit hit 1 of 3 weeks  ·  30% left at a reset, on average  ·  without it, the rest: short on 1
  side: barely used  ·  limit hit 0 of 3 weeks  ·  80% left at a reset, on average  ·  without it, the rest: short on 2
  all accounts: room to spare together  ·  55% left at a reset, on average
  work is the one to drop
  an estimate, from replaying 3 whole weeks since 14 Sep with one account fewer or more
`,
			wantWeeks: 3, wantJudged: "2026-09-14", wantVerdict: "one more than you need",
		},
	}
	var above []string
	var others []map[string]json.RawMessage
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := run(t, deps, append([]string{"history", "--pretty"}, tt.args...)...)
			blocks, judged, _ := strings.Cut(text.stdout, verdicts)
			if judged != tt.want+historyPricedAt || text.code != 0 {
				t.Errorf("switchboard history printed\n%s(%d, %s)\nwant its verdicts\n%s", text.stdout, text.code, text.stderr, tt.want)
			}
			above = append(above, blocks)

			got := run(t, deps, append([]string{"history", "--json"}, tt.args...)...)
			var doc map[string]json.RawMessage
			if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || got.code != 0 {
				t.Fatalf("switchboard history --json = %+v (%v), want the blocks", got, err)
			}
			var c views.Capacity
			if err := json.Unmarshal(doc["capacity"], &c); err != nil {
				t.Fatal(err)
			}
			if c.Weeks != tt.wantWeeks || len(c.Judged) != tt.wantWeeks || c.Judged[0] != tt.wantJudged || c.Verdict != tt.wantVerdict || c.Accounts[0].Weeks != tt.wantWeeks {
				t.Errorf("the JSON's capacity = %+v, want %d weeks judged from %s, %s", c, tt.wantWeeks, tt.wantJudged, tt.wantVerdict)
			}
			delete(doc, "capacity")
			others = append(others, doc)
		})
	}
	if len(above) != 2 || above[0] != above[1] {
		t.Errorf("above the verdicts, history prints\n%s\nwant the same with --since and without", strings.Join(above, "\nand\n"))
	}
	if len(others) != 2 || !reflect.DeepEqual(others[0], others[1]) {
		t.Errorf("history --json's other blocks are\n%s\nwant the same with --since and without", others)
	}
	windows, given := run(t, deps, "history", "--windows"), run(t, deps, "history", "--windows", "--since", "2026-09-08")
	if windows != given || windows.code != 0 {
		t.Errorf("history --windows = %+v, want what it prints of the same days given, %+v", windows, given)
	}
}

func TestHistoryOfTodayAloneGivesThisWeeksPeakSoFar(t *testing.T) {
	deps := weeksDeps(t)

	// Asked for today alone, the reset that began this week, on Monday, is
	// read from the days before for that alone: work's limit of the 6th
	// isn't among today's.
	got := run(t, deps, "history", "--json", "--since", "10:00")
	var doc struct {
		Weeks json.RawMessage `json:"weeks"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || got.code != 0 {
		t.Fatalf("switchboard history --json = %+v (%v), want the blocks", got, err)
	}
	want := `[{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.41},"open":["7d"]},{"account":"side","label":"side","open":["7d"]},` +
		`{"all":true,"peaks":{"7d":0.41},"open":["7d"]}]}]`
	var compact bytes.Buffer
	if err := json.Compact(&compact, doc.Weeks); err != nil || compact.String() != want {
		t.Errorf("switchboard history --json --since 10:00 gives the weeks\n%s (%v)\nwant\n%s", compact.String(), err, want)
	}
}

func TestHistoryJSONGivesEachWeeksPeaksAndTheCapacity(t *testing.T) {
	deps := weeksDeps(t)

	got := run(t, deps, "history", "--json", "--since", "2026-09-14")
	var doc struct {
		Weeks    json.RawMessage `json:"weeks"`
		Capacity json.RawMessage `json:"capacity"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || got.code != 0 {
		t.Fatalf("switchboard history --json = %+v (%v), want the blocks", got, err)
	}
	// Work's limit of the 6th is in its week begun on Monday.
	tests := []struct {
		block     string
		got, want json.RawMessage
	}{
		{block: "weeks", got: doc.Weeks, want: json.RawMessage(`[` +
			`{"week":"2026-09-14","accounts":[{"account":"work","label":"work","peaks":{"7d":1}},{"account":"side","label":"side","peaks":{"7d":0.2}},{"all":true,"peaks":{"7d":0.6}}]},` +
			`{"week":"2026-09-21","accounts":[{"account":"work","label":"work","peaks":{"7d":0.6}},{"account":"side","label":"side","peaks":{"7d":0.3}},{"all":true,"peaks":{"7d":0.45}}]},` +
			`{"week":"2026-09-28","accounts":[{"account":"work","label":"work","peaks":{"7d":0.5}},{"account":"side","label":"side","peaks":{"7d":0.1}},{"all":true,"peaks":{"7d":0.3}}]},` +
			`{"week":"2026-10-05","accounts":[{"account":"work","label":"work","peaks":{"7d":0.41},"open":["7d"],"limits":{"5h":1}},{"account":"side","label":"side","open":["7d"]},{"all":true,"peaks":{"7d":0.41},"open":["7d"]}]}]`)},
		{block: "capacity", got: doc.Capacity, want: json.RawMessage(`{"weeks":3,"judged":["2026-09-14","2026-09-21","2026-09-28"],"short":1,"with_one_fewer":1,"with_one_more":0,"drop":"work","drop_label":"work",` +
			`"verdict":"one more than you need","accounts":[` +
			`{"account":"work","label":"work","verdict":"ends most weeks with room","weeks":3,"limits":1,"left_at_reset":0.3,"without_it":1},` +
			`{"account":"side","label":"side","verdict":"barely used","weeks":3,"limits":0,"left_at_reset":0.8,"without_it":2},` +
			`{"all":true,"verdict":"room to spare together","weeks":3,"limits":1,"left_at_reset":0.55}]}`)},
	}
	for _, tt := range tests {
		var compact bytes.Buffer
		if err := json.Compact(&compact, tt.got); err != nil || compact.String() != string(tt.want) {
			t.Errorf("switchboard history --json gives the %s\n%s (%v)\nwant\n%s", tt.block, compact.String(), err, tt.want)
		}
	}
}

// History's JSON gives each account removed that its days name by its id,
// the label it showed last and when it was removed, as the accounts record
// keeps them, of the days from the pool's first work, 4 October: one that
// only a day before it names, none.
func TestHistoryJSONGivesTheAccountsRemovedItsDaysName(t *testing.T) {
	tests := []struct {
		name, day, removed, want string
	}{
		{name: "named on a day of the pool's work", day: "2026-10-05", removed: "2026-10-05T16:00:00Z", want: `[{"id":"h7c2","label":"team","removed":"2026-10-05T16:00:00Z"}]`},
		{name: "named only before the pool's first work", day: "2026-09-21", removed: "2026-09-25T16:00:00Z", want: `[]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := ledgerDeps(t)
			state := stateDir(t, deps)
			day, err := json.Marshal(ledger.Summary{Version: 2, Day: tt.day, Accounts: []ledger.AccountDay{{Account: "h7c2", SessionIDs: []string{}}}})
			if err != nil {
				t.Fatal(err)
			}
			writeStateFile(t, ledger.Dir(state), "day-"+tt.day+".json", append(day, '\n'))
			writeStateFile(t, state, "accounts.json", []byte(`{"version":1,"accounts":[`+
				`{"id":"h7c2","label":"team","added":"2026-08-01T09:00:00Z","removed":"`+tt.removed+`"},`+
				`{"id":"k3f9","label":"spare","added":"2026-08-01T09:00:00Z","removed":"2026-08-02T16:00:00Z"}]}`+"\n"))
			markMoved(t, state)

			got := run(t, deps, "history", "--json", "--since", "2026-09-14")
			var doc struct {
				Removed json.RawMessage `json:"removed"`
			}
			if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || got.code != 0 {
				t.Fatalf("switchboard history --json = %+v (%v), want the blocks", got, err)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, doc.Removed); err != nil || compact.String() != tt.want {
				t.Errorf("switchboard history --json gives the accounts removed\n%s (%v)\nwant\n%s", compact.String(), err, tt.want)
			}
		})
	}
}

// windowsFromThe6th are the readings history --windows gives from the 6th:
// work's week, then its 5-hour window reaching its limit, in the order of
// care, then side's 5-hour window, each a reading at a time, the configured
// accounts in the config's order.
const windowsFromThe6th = `work  Week
  Wed 7 Oct 09:00  41%  resets Mon 12 Oct 10:00  allowed  answer

work  5-hour
  Tue 6 Oct 21:00  90%   resets Tue 6 Oct 23:10  allowed   answer
  Tue 6 Oct 22:14  100%  resets Tue 6 Oct 23:10  rejected  answer
  Wed 7 Oct 09:00  30%   resets Wed 7 Oct 14:00  allowed   answer

side  5-hour
  Tue 6 Oct 22:15  10%  resets Wed 7 Oct 03:15  allowed  answer
  Wed 7 Oct 10:00  5%   resets Wed 7 Oct 15:00  allowed  answer
`

func TestHistoryWindowsPrintsEachAccountsWindowsReadings(t *testing.T) {
	deps, _ := ledgerDeps(t)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "from a day", args: []string{"--since", "2026-10-06"}, want: windowsFromThe6th},
		{name: "from the day of a time today, whatever the time", args: []string{"--since", "10:00"}, want: `work  Week
  Wed 7 Oct 09:00  41%  resets Mon 12 Oct 10:00  allowed  answer

work  5-hour
  Wed 7 Oct 09:00  30%  resets Wed 7 Oct 14:00  allowed  answer

side  5-hour
  Wed 7 Oct 10:00  5%  resets Wed 7 Oct 15:00  allowed  answer
`},
	}
	for _, tt := range tests {
		for _, form := range prettyForms() {
			t.Run(tt.name+", "+form.name, func(t *testing.T) {
				got := form.run(t, deps, append([]string{"history", "--windows"}, tt.args...)...)
				if got.stdout != tt.want || got.code != 0 {
					t.Errorf("switchboard history --windows %s %s printed\n%s(%d, %s)\nwant\n%s",
						strings.Join(tt.args, " "), strings.Join(form.args, " "), got.stdout, got.code, got.stderr, tt.want)
				}
			})
		}
	}
}

func TestHistoryWindowsJSONGivesEachReadingAsTheReadingsHistoryHoldsIt(t *testing.T) {
	deps, _ := ledgerDeps(t)
	// A reading is as ledgerDeps writes it: when it was read in UTC, and
	// when its window resets as fixtureReadings give it.
	reading := func(when time.Time, use string, resets time.Time, status string) string {
		return `{"at":"` + when.UTC().Format(time.RFC3339) + `","utilization":` + use + `,"resets_at":"` + resets.Format(time.RFC3339) +
			`","status":"` + status + `","source":"answer"}`
	}
	want := `{"schema":1,"pool":"b2n8","pool_label":"Default","windows":[` +
		`{"account":"work","label":"work","window":"5h","readings":[` + reading(october(6, 21, 0, 0), "0.9", october(6, 23, 10, 0), "allowed") + `,` +
		reading(october(6, 22, 14, 0), "1", october(6, 23, 10, 0), "rejected") + `,` + reading(october(7, 9, 0, 0), "0.3", october(7, 14, 0, 0), "allowed") + `]},` +
		`{"account":"work","label":"work","window":"7d","readings":[` + reading(october(7, 9, 0, 0), "0.41", october(12, 10, 0, 0), "allowed") + `]},` +
		`{"account":"side","label":"side","window":"5h","readings":[` + reading(october(6, 22, 15, 0), "0.1", october(7, 3, 15, 0), "allowed") + `,` +
		reading(october(7, 10, 0, 0), "0.05", october(7, 15, 0, 0), "allowed") + `]}]}`
	for _, form := range jsonForms() {
		t.Run(form.name, func(t *testing.T) {
			got := form.run(t, deps, "history", "--windows", "--since", "2026-10-06")
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(got.stdout)); err != nil || got.code != 0 || compact.String() != want {
				t.Errorf("switchboard history --windows %s printed\n%s(%v, %d, %s)\nwant\n%s", strings.Join(form.args, " "), compact.String(), err, got.code, got.stderr, want)
			}
		})
	}
}

func TestHistoryWindowsSaysSoWhereThereAreNoReadings(t *testing.T) {
	deps := testDeps(nil, t.TempDir())
	deps.Now = func() time.Time { return ledgerNow }
	configure(t, deps)
	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"history", "--windows", "--pretty"}, want: "no readings since Tue 8 Sep 2026\n"},
		{args: []string{"history", "--windows", "--json"}, want: "{\n  \"schema\": 1,\n  \"pool\": \"b2n8\",\n  \"pool_label\": \"Default\",\n  \"windows\": []\n}\n"},
	}
	for _, tt := range tests {
		if got := run(t, deps, tt.args...); got != (result{stdout: tt.want}) {
			t.Errorf("switchboard %s = %+v, want it to print\n%s", strings.Join(tt.args, " "), got, tt.want)
		}
	}
}

// The lines of today's of fixtureLines that aren't requests: work's quota
// check, of no session it counts, and its count of tokens, of session A.
var (
	worksCheck = fixtureLines["2026-10-07"][0]
	worksCount = fixtureLines["2026-10-07"][5]
)

// checksAloneDeps are deps whose ledger holds today's lines given alone, by a
// clock stopped at ledgerNow, and whose readings history holds the readings
// given.
func checksAloneDeps(t *testing.T, today []ledger.Line, read ...readings.Reading) cli.Deps {
	t.Helper()
	deps := testDeps(nil, t.TempDir())
	deps.Now = func() time.Time { return ledgerNow }
	configure(t, deps)
	var lines bytes.Buffer
	for _, line := range today {
		line.At = line.At.UTC()
		data, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		lines.Write(append(data, '\n'))
	}
	writeStateFile(t, ledger.Dir(stateDir(t, deps)), "requests-2026-10-07.jsonl", lines.Bytes())
	writeReadings(t, readings.Dir(stateDir(t, deps)), read...)
	return deps
}

func TestHistoryOfDaysWithoutRequestsSaysSoThenNotesTheirLimitsAndWeeksReset(t *testing.T) {
	const none = "no requests since Wed 7 Oct 2026\n"
	tests := []struct {
		name  string
		today []ledger.Line
		read  []readings.Reading
		// want is the text, the blocks and the prices left out, as they tell
		// of no request.
		want string
	}{
		{name: "a quota check alone", today: []ledger.Line{worksCheck}, want: none},
		// Work's count of tokens is of a session, which makes no note on a day
		// of no requests.
		{name: "a check and a count", today: []ledger.Line{worksCheck, worksCount}, want: none},
		// Each account's highest use alone makes no note either.
		{name: "a check and a count, each account's windows read", today: []ledger.Line{worksCheck, worksCount}, read: fixtureReadings, want: none},
		{
			name: "a check and a count, work's session reaching its limit", today: []ledger.Line{worksCheck, worksCount},
			read: append(slices.Clone(fixtureReadings), readings.Reading{At: october(7, 9, 30, 0), Account: "work", Key: "5h", Utilization: 1,
				ResetsAt: october(7, 14, 0, 0), Status: quota.StatusRejected}),
			want: none + "\nWed 7 Oct 2026, so far\n  work: 1 session  ·  limits: 5-hour at 09:30  ·  highest: week 41%, 5-hour 100%\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, checksAloneDeps(t, tt.today, tt.read...), "history", "--pretty", "--since", "10:00")
			if got != (result{stdout: tt.want}) {
				t.Errorf("switchboard history --pretty = %+v, want it to print\n%s", got, tt.want)
			}
		})
	}
}

func TestHistoryNotesAnAccountThatServedNoRequestOnlyWhereALimitWasReachedOrAWeekReset(t *testing.T) {
	// Work's request of claude-opus-9, side serving none, its windows read.
	worksRequest := fixtureLines["2026-10-07"][4]
	const busy = "Wed 7 Oct 2026, so far\n  work  claude-opus-9  1 request  110 tokens  1 session  unpriced\n"
	const works = "  work: 1 session  ·  highest: week 41%, 5-hour 30%\n\n"
	tests := []struct {
		name string
		read []readings.Reading
		want string
	}{
		{name: "its highest use alone, its session reset", read: fixtureReadings, want: busy + works},
		{
			name: "a limit reached",
			read: append(slices.Clone(fixtureReadings), readings.Reading{At: october(7, 10, 30, 0), Account: "side", Key: "5h", Utilization: 1,
				ResetsAt: october(7, 15, 0, 0), Status: quota.StatusRejected}),
			want: busy + "  side: no sessions  ·  limits: 5-hour at 10:30  ·  highest: 5-hour 100%\n" + works,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, checksAloneDeps(t, []ledger.Line{worksRequest}, tt.read...), "history", "--pretty", "--since", "10:00")
			if !strings.HasPrefix(got.stdout, tt.want) || got.code != 0 {
				t.Errorf("switchboard history --pretty printed\n%s(%d, %s)\nwant it to begin\n%s", got.stdout, got.code, got.stderr, tt.want)
			}
		})
	}
}

func TestHistoryJSONOfQuotaChecksAndCountsAloneHoldsThem(t *testing.T) {
	deps := checksAloneDeps(t, []ledger.Line{worksCheck, worksCount})
	// The JSON holds the day as the ledger does, its check and count among it.
	got := run(t, deps, "history", "--json", "--since", "10:00")
	var doc struct {
		Days []struct {
			Accounts []struct {
				Models []struct {
					Upstream, Checks, Counts int
				} `json:"models"`
			} `json:"accounts"`
		} `json:"days"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || len(doc.Days) != 1 || len(doc.Days[0].Accounts) != 1 {
		t.Fatalf("switchboard history --json = %+v (%v), want today's day, work's alone", got, err)
	}
	var checks, counts, upstream int
	for _, m := range doc.Days[0].Accounts[0].Models {
		checks, counts, upstream = checks+m.Checks, counts+m.Counts, upstream+m.Upstream
	}
	if checks != 1 || counts != 1 || upstream != 0 {
		t.Errorf("switchboard history --json gives today %d checks, %d counts and %d requests upstream, want 1, 1 and none", checks, counts, upstream)
	}
}

// aDayOfARequest is a day of work's, of a request.
var aDayOfARequest = []views.Day{{Version: 2, Day: "2026-10-07", Accounts: []ledger.PricedAccount{
	{Account: "work", Sessions: 1, Models: []ledger.PricedModel{{Model: "claude-opus-5-5", Upstream: 1}}},
}}}

func TestHistorysTextOfBlocksNotBuiltAsHistoryBuildsThemWritesWhatTheyGive(t *testing.T) {
	work, all := views.AccountTotals{Account: "work"}, views.AccountTotals{All: true}
	tests := []struct {
		name    string
		history views.History
	}{
		{name: "no blocks"},
		{name: "totals without plans", history: views.History{Totals: views.Totals{Accounts: []views.AccountTotals{work, all}}}},
		{name: "totals without every account's", history: views.History{Totals: views.Totals{Accounts: []views.AccountTotals{work}},
			Plans: []views.PlanCost{{Account: "side"}}}},
		{name: "weeks whose accounts differ", history: views.History{Weeks: []views.Week{
			{Week: "2026-09-28", Accounts: []views.AccountWeek{{Account: "work"}, {Account: "side"}, {All: true}}},
			{Week: "2026-10-05", Accounts: []views.AccountWeek{{All: true, Peaks: map[string]float64{"7d": 0.5}}}},
		}}},
		{name: "weeks judged, no account's verdict", history: views.History{Capacity: views.Capacity{Weeks: 2, Verdict: "about right"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.history.Days = aDayOfARequest
			var out bytes.Buffer
			if err := cli.WriteHistory(&out, tt.history, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil || !strings.Contains(out.String(), "Wed 7 Oct 2026") {
				t.Errorf("history of %s printed\n%s(%v)\nwant the day, and what the blocks give", tt.name, out.String(), err)
			}
		})
	}
}

func TestHistorysTextCountsOneAsOne(t *testing.T) {
	price := ledger.Picodollars(200_000_000_000_000)
	history := views.History{
		Days:   aDayOfARequest,
		Totals: views.Totals{Accounts: []views.AccountTotals{{Account: "work", LongestRun: 1}, {All: true, LongestRun: 1}}},
		Plans: []views.PlanCost{
			{Account: "work", Plan: "ultra", Price: &price}, {All: true, Price: &price, Plans: views.PlansKnown{Known: 1, Of: 1}},
		},
		Capacity: views.Capacity{Weeks: 1, Verdict: "about right", Accounts: []views.AccountVerdict{{Account: "work", Verdict: "hits its limit most weeks", Weeks: 1, Limits: 1, LeftAtReset: new(0.0)}}},
	}

	var out bytes.Buffer
	if err := cli.WriteHistory(&out, history, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$200/mo · 1 plan\n", "1 day ", "Weeks: one is about right", "short on none of 1 week  ·", "from replaying 1 whole week with", "limit hit 1 of 1 week  ·"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("history printed\n%s\nwant it to say %q", out.String(), want)
		}
	}
}

// The estimate's line names the first week judged with its year where that
// isn't this one, as in January by default, or over a long --since.
func TestHistorysEstimateNamesTheYearOfAWeekInAnother(t *testing.T) {
	tests := []struct {
		name  string
		now   time.Time
		first string
		want  string
	}{
		{name: "this year", now: ledgerNow, first: "2026-08-17", want: "replaying 7 whole weeks since 17 Aug with"},
		{name: "in January", now: time.Date(2027, time.January, 6, 13, 12, 0, 0, time.Local), first: "2026-11-16", want: "replaying 7 whole weeks since 16 Nov 2026 with"},
		{name: "over a long --since", now: ledgerNow, first: "2025-10-06", want: "replaying 7 whole weeks since 6 Oct 2025 with"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			history := views.History{Days: aDayOfARequest, Capacity: views.Capacity{Weeks: 7, Judged: []string{tt.first}, Verdict: "about right"}}
			var out bytes.Buffer
			if err := cli.WriteHistory(&out, history, status.Names{}, ledger.Pricing, tt.now, tt.now); err != nil || !strings.Contains(out.String(), tt.want) {
				t.Errorf("history printed\n%s(%v)\nwant it to say %q", out.String(), err, tt.want)
			}
		})
	}
}

func TestHistorysTotalsSetTheirThousandsApart(t *testing.T) {
	history := views.History{Days: aDayOfARequest, Totals: views.Totals{Accounts: []views.AccountTotals{
		{Account: "work", Requests: 12345, Sessions: 1240}, {All: true, Requests: 12345, Sessions: 1240},
	}}}

	var out bytes.Buffer
	if err := cli.WriteHistory(&out, history, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"12,345  12,345\n", "1,240   1,240\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("history printed\n%s\nwant it to say %q", out.String(), want)
		}
	}
}

func TestHistorysTotalsSayTheirFiguresAsTheDashboardDoes(t *testing.T) {
	dollars := func(cents int64) *ledger.Picodollars {
		p := ledger.Picodollars(cents * 10_000_000_000)
		return &p
	}
	tests := []struct {
		name   string
		totals views.AccountTotals
		plan   views.PlanCost
		want   string
	}{
		{name: "worth under half a cent, as more than none", totals: views.AccountTotals{Amount: new(ledger.Picodollars(4_000_000_000))},
			want: "  worth                   <$0.01\n"},
		{name: "worth part unpriced", totals: views.AccountTotals{Amount: dollars(150), Unpriced: []string{"no_usage"}},
			want: "  worth                   $1.50+\n"},
		{name: "the plan's price a month, its thousands set apart", plan: views.PlanCost{Plan: "ultra", Price: dollars(100_000)},
			want: "  plan                    Ultra · $1,000/mo\n"},
		{name: "against its price to a tenth, a half rounded to the even one", plan: views.PlanCost{Cost: dollars(4600), Ratio: new(3.85)},
			want: "  against its price       3.8× its $46\n"},
		{name: "against a price of thousands, set apart", plan: views.PlanCost{Cost: dollars(138_000), Ratio: new(1.0)},
			want: "  against its price       1.0× its $1,380\n"},
		{name: "each window left at its reset named as status names it", totals: views.AccountTotals{LeftAtReset: map[string]float64{"5h": 0, "7d": 0.59}},
			want: "  left at its last reset  week 59% · 5-hour 0%\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.totals.Account, tt.plan.Account = "work", "work"
			history := views.History{Days: aDayOfARequest, Totals: views.Totals{Accounts: []views.AccountTotals{tt.totals}}, Plans: []views.PlanCost{tt.plan}}

			var out bytes.Buffer
			if err := cli.WriteHistory(&out, history, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil || !strings.Contains(out.String(), tt.want) {
				t.Errorf("history printed\n%s(%v)\nwant it to say\n%s", out.String(), err, tt.want)
			}
		})
	}
}

// Every account's plan says how many of the accounts' plans are known where
// some aren't, and its worth against them that it's over those alone, as the
// dashboard says them.
func TestHistorysTotalsOfEveryAccountSayHowManyPlansAreKnown(t *testing.T) {
	price, cost := ledger.Picodollars(220_000_000_000_000), ledger.Picodollars(92_000_000_000_000)
	tests := []struct {
		name  string
		known views.PlansKnown
		want  []string
	}{
		{name: "2 of 3", known: views.PlansKnown{Known: 2, Of: 3},
			want: []string{"  $220/mo · 2 of 3 plans\n", "  4.4× its $92 · 2 of 3 plans known\n"}},
		{name: "every one", known: views.PlansKnown{Known: 3, Of: 3}, want: []string{"  $220/mo · 3 plans\n", "  4.4× its $92\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			all := views.PlanCost{All: true, Price: &price, Cost: &cost, Ratio: new(4.4), Plans: tt.known}
			history := views.History{Days: aDayOfARequest, Totals: views.Totals{Accounts: []views.AccountTotals{{Account: "work"}, {All: true}}},
				Plans: []views.PlanCost{{Account: "work"}, all}}

			var out bytes.Buffer
			if err := cli.WriteHistory(&out, history, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil {
				t.Fatal(err)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("history printed\n%s\nwant it to say %q", out.String(), want)
				}
			}
		})
	}
}

func TestHistorysTotalsOfEveryAccountCountTheirLimitsAndMovesWithTheirThousandsApart(t *testing.T) {
	all := views.AccountTotals{All: true, MovedOn: 1240, Limits: map[string]int{"5h": 1200, "7d": 34}}
	work := views.AccountTotals{Account: "work", MovedOn: 1240, MovedOff: 1100}
	history := views.History{Days: aDayOfARequest, Totals: views.Totals{Accounts: []views.AccountTotals{work, all}}}

	var out bytes.Buffer
	if err := cli.WriteHistory(&out, history, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  sessions moved          1,240 in · 1,100 out  1,240 moves\n", "  limits hit              none                  1,234\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("history printed\n%s\nwant it to say %q", out.String(), want)
		}
	}
}

func TestHistorysDayOfAModelThatSpentNothingSaysNoWorthAsTheTotalsDo(t *testing.T) {
	// The ledger prices none of a model it doesn't know that spent nothing,
	// and names nothing unpriced: its worth is none, not unknown.
	day := []views.Day{{Version: 2, Day: "2026-10-07", Accounts: []ledger.PricedAccount{
		{Account: "work", Sessions: 1, Models: []ledger.PricedModel{{Model: "claude-opus-9", Upstream: 1, Sessions: 1}}},
	}}}

	var out bytes.Buffer
	const want = "  work  claude-opus-9  1 request  0 tokens  1 session  -\n"
	if err := cli.WriteHistory(&out, views.History{Days: day}, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil || !strings.Contains(out.String(), want) {
		t.Errorf("history printed\n%s(%v)\nwant it to say\n%s", out.String(), err, want)
	}
}

func TestHistorysDayCountsABillionTokensInBillions(t *testing.T) {
	day := []views.Day{{Version: 2, Day: "2026-10-07", Accounts: []ledger.PricedAccount{
		{Account: "work", Sessions: 1, Models: []ledger.PricedModel{{Model: "claude-opus-9", Upstream: 1, Sessions: 1,
			Usage: json.RawMessage(`{"input_tokens":1000000000,"cache_read_input_tokens":500000000}`)}}},
	}}}

	var out bytes.Buffer
	const want = "  work  claude-opus-9  1 request  1.5B tokens  1 session"
	if err := cli.WriteHistory(&out, views.History{Days: day}, status.Names{}, ledger.Pricing, october(7, 0, 0, 0), ledgerNow); err != nil || !strings.Contains(out.String(), want) {
		t.Errorf("history printed\n%s(%v)\nwant it to say\n%s", out.String(), err, want)
	}
}

// behindLocal is a time zone twelve hours behind local time at ledgerNow, in
// which each local midnight falls at noon the day before.
func behindLocal() *time.Location {
	_, offset := ledgerNow.Zone()
	return time.FixedZone("behind", offset-12*60*60)
}

func TestHistoryNamesEachDayByItsLocalDateWhateverZoneNowIsIn(t *testing.T) {
	var out bytes.Buffer
	if err := cli.WriteHistory(&out, views.History{Days: aDayOfARequest}, status.Names{}, ledger.Pricing, october(5, 0, 0, 0), ledgerNow.In(behindLocal())); err != nil ||
		!strings.HasPrefix(out.String(), "Wed 7 Oct 2026, so far\n") {
		t.Errorf("history at %v printed\n%s(%v)\nwant today's table headed Wed 7 Oct 2026, so far", ledgerNow.In(behindLocal()), out.String(), err)
	}
}

func TestHistorySaysItHasNoRequestsSinceTheLocalDayItStartsWhateverZoneNowIsIn(t *testing.T) {
	var out bytes.Buffer
	const want = "no requests since Mon 5 Oct 2026\n"
	if err := cli.WriteHistory(&out, views.History{}, status.Names{}, ledger.Pricing, october(5, 0, 0, 0), ledgerNow.In(behindLocal())); err != nil || out.String() != want {
		t.Errorf("history at %v printed\n%s(%v)\nwant\n%s", ledgerNow.In(behindLocal()), out.String(), err, want)
	}
}

func TestHistoryWindowsSaysItHasNoReadingsSinceTheLocalDayItStartsWhateverZoneNowIsIn(t *testing.T) {
	deps := testDeps(nil, t.TempDir())
	deps.Now = func() time.Time { return ledgerNow.In(behindLocal()) }
	configure(t, deps)
	const want = "no readings since Tue 8 Sep 2026\n"
	if got := run(t, deps, "history", "--windows", "--pretty"); got != (result{stdout: want}) {
		t.Errorf("switchboard history --windows --pretty at %v = %+v, want it to print\n%s", ledgerNow.In(behindLocal()), got, want)
	}
}

func TestHistoryPassesOverADayOfNoAccountsUnread(t *testing.T) {
	// A day of no accounts whose date isn't one never fails the text.
	days := append([]views.Day{{Version: 2, Day: "2026-13-45"}}, aDayOfARequest...)

	var out bytes.Buffer
	if err := cli.WriteHistory(&out, views.History{Days: days}, status.Names{}, ledger.Pricing, october(6, 0, 0, 0), ledgerNow); err != nil || !strings.HasPrefix(out.String(), "Wed 7 Oct 2026") {
		t.Errorf("history printed\n%s(%v)\nwant today's table, the empty day passed over", out.String(), err)
	}
}
