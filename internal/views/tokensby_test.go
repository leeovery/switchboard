package views_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

func askedBy(m ledger.ModelDay, askers ...ledger.AskerDay) ledger.ModelDay {
	m.Askers = askers
	return m
}

func askerDay(asker ledger.Asker, n int, usage string) ledger.AskerDay {
	return ledger.AskerDay{Asker: asker, Upstream: n, Usage: json.RawMessage(usage)}
}

func newest(t *testing.T, days []ledger.Summary, period views.Period) views.TokenPeriod {
	t.Helper()
	page := views.NewPast(input(days), days).TokensOver(period)
	if page.Total == nil {
		t.Fatalf("Tokens over %v has no total, want one", period)
	}
	return *page.Total
}

// Each row as "subagents: 3 versions, 4000000 tokens, $2.00, 25%".
func askersSaid(rows []views.AskerTokens) []string {
	said := make([]string, len(rows))
	for i, r := range rows {
		share, ok := views.ShareSaid(r.Share)
		if !ok {
			share = "no share"
		}
		said[i] = fmt.Sprintf("%s: %d versions, %d tokens, %s, %s", r.Asker, r.Versions, r.Total, r.Cents(), share)
	}
	return said
}

func kindsSaid(rows []views.KindWorth) []string {
	said := make([]string, len(rows))
	for i, r := range rows {
		share, ok := views.ShareSaid(r.Share)
		if !ok {
			share = "no share"
		}
		said[i] = fmt.Sprintf("%s: %s, %s", r.Kind, r.Cents(), share)
	}
	return said
}

const twiceInput = `{"input_tokens":2000000}`

func TestTokensSplitsAPeriodByWhoAskedDaysThatNeverKeptThemOfUnknownOnes(t *testing.T) {
	days := daysFrom("2026-10-05",
		// Before askers were kept.
		day("2026-10-05", account("work", sent("claude-opus-5-5", 1, inputUsage))),
		day("2026-10-06",
			account("work",
				askedBy(sent("claude-opus-5-5", 3, `{"input_tokens":3000000}`), askerDay(ledger.AskerSubagents, 2, twiceInput), askerDay(ledger.AskerConversations, 1, inputUsage)),
				// Two ids of one version, which count once.
				askedBy(sent("claude-haiku-4-5", 1, inputUsage), askerDay(ledger.AskerSubagents, 1, inputUsage)),
				askedBy(sent("claude-haiku-4-5-20251001", 1, inputUsage), askerDay(ledger.AskerSubagents, 1, inputUsage))),
			account("side", askedBy(sent("claude-sonnet-5-5", 2, twiceInput), askerDay(ledger.AskerSubagents, 1, inputUsage), askerDay(ledger.AskerCompactions, 1, inputUsage)))),
	)
	got := newest(t, days, views.LengthThisWeek.Now())
	// Of $22: $4 on the 5th, and $12 of Opus, $2 of Haiku and $4 of Sonnet on the 6th.
	want := []string{
		"subagents: 3 versions, 5000000 tokens, $12.00, 55%",
		"conversations: 1 versions, 1000000 tokens, $4.00, 18%",
		"compactions: 1 versions, 1000000 tokens, $2.00, 9%",
		"unknown: 1 versions, 1000000 tokens, $4.00, 18%",
	}
	if said := askersSaid(got.ByAsker); !slices.Equal(said, want) {
		t.Errorf("the week's askers are\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
	addsUpToThePeriod(t, got)
}

func addsUpToThePeriod(t *testing.T, p views.TokenPeriod) {
	t.Helper()
	var tokens int
	var askers, kinds ledger.Picodollars
	var shares, kindShares float64
	for _, a := range p.ByAsker {
		tokens, askers, shares = tokens+a.Total, askers+*a.Amount, shares+*a.Share
	}
	for _, k := range p.ByKind {
		kinds, kindShares = kinds+*k.Amount, kindShares+*k.Share
	}
	if tokens != p.Total || askers != *p.Amount || math.Abs(shares-1) > 1e-9 {
		t.Errorf("the askers add up to %d tokens, %s, a share of %v; want the period's %d, %s, all of it", tokens, askers.Cents(), shares, p.Total, p.Cents())
	}
	if kinds != *p.Amount || math.Abs(kindShares-1) > 1e-9 {
		t.Errorf("the kinds add up to %s, a share of %v; want the period's %s, all of it", kinds.Cents(), kindShares, p.Cents())
	}
}

func TestTokensSaysWhatAPeriodsWorthWentOn(t *testing.T) {
	usOnly := sent("claude-opus-5-5", 1, inputUsage)
	usOnly.InferenceGeo = "us"
	tests := []struct {
		name   string
		models []ledger.ModelDay
		want   []string
	}{
		{
			name: "every kind of token", models: []ledger.ModelDay{sent("claude-opus-5-5", 1, opusUsage)},
			want: []string{"cache_read: $0.60, 8%", "cache_write: $1.00, 13%", "output: $2.00, 26%", "input: $4.00, 53%"},
		},
		{
			name:   "the cache's writes of both lifetimes together, over two models",
			models: []ledger.ModelDay{sent("claude-opus-5-5", 1, cacheHourUsage), sent("claude-sonnet-5-5", 1, `{"cache_creation_input_tokens":800000,"cache_creation":{"ephemeral_5m_input_tokens":800000}}`)},
			want:   []string{"cache_write: $10.00, 100%"},
		},
		{
			name: "web searches, beyond the tokens", models: []ledger.ModelDay{sent("claude-opus-5-5", 1, `{"input_tokens":1000000,"server_tool_use":{"web_search_requests":400}}`)},
			want: []string{"input: $4.00, 50%", "web_search: $4.00, 50%"},
		},
		{name: "in the US, a tenth more", models: []ledger.ModelDay{usOnly}, want: []string{"input: $4.40, 100%"}},
		{
			name: "part unpriced: of what's priced", models: []ledger.ModelDay{sent("claude-opus-5-5", 1, inputUsage), sent("claude-opus-9", 1, inputUsage)},
			want: []string{"input: $4.00, 100%"},
		},
		{name: "nothing priced", models: []ledger.ModelDay{sent("claude-opus-9", 1, inputUsage)}},
		{name: "nothing used", models: []ledger.ModelDay{{Model: "claude-opus-5-5", Unsent: 1}}},
		// Each some $8 million, past the $9.2 million a worth holds together.
		{name: "one kind too large to count", models: []ledger.ModelDay{sent("claude-opus-5-5", 1, `{"output_tokens":400000000000}`), sent("claude-opus-5", 1, `{"output_tokens":320000000000}`)}},
		{name: "kinds that fit, too large together", models: []ledger.ModelDay{sent("claude-opus-5-5", 1, `{"output_tokens":400000000000}`), sent("claude-opus-5-5", 1, `{"input_tokens":2000000000000}`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			days := daysFrom("2026-10-07", day("2026-10-07", account("work", tt.models...)))
			if got := kindsSaid(newest(t, days, views.LengthToday.Now()).ByKind); !slices.Equal(got, tt.want) {
				t.Errorf("today's worth went on %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAnAskersShareIsOfWhatsPricedOfThePeriodsWorth(t *testing.T) {
	const huge, dearer = `{"output_tokens":400000000000}`, `{"output_tokens":320000000000}`
	tests := []struct {
		name   string
		models []ledger.ModelDay
		want   []string
	}{
		{
			name: "part unpriced: the priced part's, and none of an asker priced none",
			models: []ledger.ModelDay{
				askedBy(sent("claude-opus-5-5", 2, twiceInput), askerDay(ledger.AskerSubagents, 1, inputUsage), askerDay(ledger.AskerConversations, 1, inputUsage)),
				askedBy(sent("claude-opus-9", 2, twiceInput), askerDay(ledger.AskerSubagents, 1, inputUsage), askerDay(ledger.AskerSideRequests, 1, inputUsage))},
			want: []string{"subagents: 2 versions, 2000000 tokens, $4.00+, 50%", "conversations: 1 versions, 1000000 tokens, $4.00, 50%",
				"side_requests: 1 versions, 1000000 tokens, unpriced, no share"},
		},
		{
			name:   "worth nothing: none",
			models: []ledger.ModelDay{askedBy(ledger.ModelDay{Model: "claude-opus-5-5", Upstream: 1, NoUsage: 1}, ledger.AskerDay{Asker: ledger.AskerConversations, Upstream: 1, NoUsage: 1})},
			want:   []string{"conversations: 1 versions, 0 tokens, $0.00+, no share"},
		},
		{
			name: "too large to count: none, though each asker's own fits",
			models: []ledger.ModelDay{
				askedBy(sent("claude-opus-5-5", 1, huge), askerDay(ledger.AskerSubagents, 1, huge)),
				askedBy(sent("claude-opus-5", 1, dearer), askerDay(ledger.AskerConversations, 1, dearer))},
			want: []string{"subagents: 1 versions, 400000000000 tokens, $8000000.00, no share", "conversations: 1 versions, 320000000000 tokens, $8000000.00, no share"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			days := daysFrom("2026-10-07", day("2026-10-07", account("work", tt.models...)))
			if got := askersSaid(newest(t, days, views.LengthToday.Now()).ByAsker); !slices.Equal(got, tt.want) {
				t.Errorf("today's askers are %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAnAskerOfQuotaChecksAloneHasNoRowAsAnAccountOfThemHasNone(t *testing.T) {
	// As before version 5, which kept a check's usage.
	checked := ledger.ModelDay{Model: "claude-haiku-4-5", Checks: 1, Usage: json.RawMessage(inputUsage)}
	days := daysFrom("2026-10-07", day("2026-10-07", account("side", checked),
		account("work", askedBy(sent("claude-opus-5-5", 1, inputUsage), askerDay(ledger.AskerConversations, 1, inputUsage)))))
	got := newest(t, days, views.LengthToday.Now())
	if len(got.ByAccount) != 1 || len(got.ByAsker) != 1 || got.ByAsker[0].Asker != ledger.AskerConversations {
		t.Errorf("today's accounts are %+v and its askers %q, want work's alone, and conversations", got.ByAccount, askersSaid(got.ByAsker))
	}
}

func classedLines(day int) []ledger.Line {
	var lines []ledger.Line
	for i, class := range []string{"main", "subagent", "workflow", "auxiliary", "compaction", ""} {
		l := ledger.Line{At: october(day, 9, i), Request: fmt.Sprintf("%d-%d", day, i), Kind: ledger.KindMessage, Session: "one", Model: opusVersion, Account: "work",
			Reason: "sticky", Status: 200, Attempts: 1, Class: class, Usage: json.RawMessage(opusUsage), Pool: "b2n8"}
		if i%2 == 1 {
			l.Pool = "q7mt"
		}
		lines = append(lines, l)
	}
	return lines
}

func TestAPeriodsAskersInOnePoolAreThoseOfItsRequestsAlone(t *testing.T) {
	var days []ledger.Summary
	for _, s := range summarisedDays(t, classedLines(7), nil, func(l ledger.Line) string { return l.Pool }) {
		days = append(days, s.InPool("q7mt", "b2n8"))
	}
	got := newest(t, days, views.LengthToday.Now())
	want := []string{"subagents: 1 versions, 4300000 tokens, $7.60, 33%", "side_requests: 1 versions, 4300000 tokens, $7.60, 33%", "unknown: 1 versions, 4300000 tokens, $7.60, 33%"}
	if said := askersSaid(got.ByAsker); !slices.Equal(said, want) {
		t.Errorf("the pool's askers are %q, want %q", said, want)
	}
	addsUpToThePeriod(t, got)
}

func TestTodayUnsummarisedReadsByAskerAndKindAsAPastDayDoes(t *testing.T) {
	state := t.TempDir()
	dir := ledger.Dir(state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, day := range []int{6, 7} {
		var data []byte
		for _, l := range classedLines(day) {
			line, err := json.Marshal(l)
			if err != nil {
				t.Fatal(err)
			}
			data = append(append(data, line...), '\n')
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("requests-2026-10-%02d.jsonl", day)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := func() time.Time { return now }
	ledger.Open(dir, 400*24*time.Hour, at, ledger.HistoryIn(nil), ledger.Caps{}, slog.New(slog.DiscardHandler)).SummariseEnded(now)
	if dates, err := ledger.SummaryDates(dir); err != nil || !slices.Equal(dates, []string{"2026-10-06"}) {
		t.Fatalf("the days summarised are %q (%v), want yesterday alone", dates, err)
	}

	days := ledger.NewReader(state, at, ledger.Caps{}, slog.New(slog.DiscardHandler)).Days(on("2026-10-06"))
	rows := views.NewPast(input(days), days).TokensOver(views.LengthThirtyDays.Now()).Periods
	if len(rows) != 2 || !rows[0].SoFar || len(rows[0].ByAsker) != 5 || len(rows[0].ByKind) != 4 {
		t.Fatalf("the rows are %+v, want today's and yesterday's, today's of five askers and four kinds", rows)
	}
	if !reflect.DeepEqual(rows[0].ByAsker, rows[1].ByAsker) || !reflect.DeepEqual(rows[0].ByKind, rows[1].ByKind) {
		t.Errorf("today's askers are %q and its worth went on %q, want yesterday's, %q and %q, of the same requests",
			askersSaid(rows[0].ByAsker), kindsSaid(rows[0].ByKind), askersSaid(rows[1].ByAsker), kindsSaid(rows[1].ByKind))
	}
}

func TestWorthKindsListsEveryKindInTheOrderAPeriodGivesThem(t *testing.T) {
	every := `{"input_tokens":1000000,"output_tokens":1000000,"cache_creation_input_tokens":1000000,"cache_read_input_tokens":1000000,
		"cache_creation":{"ephemeral_5m_input_tokens":1000000},"server_tool_use":{"web_search_requests":400}}`
	var given []views.WorthKind
	for _, k := range newest(t, daysFrom("2026-10-07", day("2026-10-07", account("work", sent("claude-opus-5-5", 1, every)))), views.LengthToday.Now()).ByKind {
		given = append(given, k.Kind)
	}
	if got := views.WorthKinds(); len(got) != 5 || !slices.Equal(got, given) {
		t.Errorf("WorthKinds lists %v, want all five as a day of every kind gives them, %v", got, given)
	}
}
