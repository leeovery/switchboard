package ledger_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
)

func askedAs(request, class string, at time.Time) ledger.Line {
	l := asked(request, at)
	l.Class = class
	return l
}

func TestARequestIsCountedToWhoAskedByItsClass(t *testing.T) {
	tests := []struct {
		name, class string
		want        ledger.Asker
	}{
		{name: "a subagent's", class: "subagent", want: ledger.AskerSubagents},
		{name: "a workflow's, with the subagents'", class: "workflow", want: ledger.AskerSubagents},
		{name: "a conversation's turn", class: "main", want: ledger.AskerConversations},
		{name: "a side request", class: "auxiliary", want: ledger.AskerSideRequests},
		{name: "a compaction", class: "compaction", want: ledger.AskerCompactions},
		{name: "one that named no class", want: ledger.AskerUnknown},
		{name: "one of a class Claude Code has added since", class: "teammate", want: ledger.AskerUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			day := summarised(t, noReadings, askedAs("1", tt.class, on(0, 9, 0)))
			var want []ledger.AskerDay
			if tt.want != ledger.AskerUnknown {
				want = []ledger.AskerDay{{Asker: tt.want, Upstream: 1, Usage: usage(`{"input_tokens":10,"output_tokens":20}`)}}
			}
			if got := day.Accounts[0].Models[0].Askers; !reflect.DeepEqual(got, want) {
				t.Errorf("a request of class %q is kept as asked by %+v, want %+v", tt.class, got, want)
			}
			read := ledger.Pricing.Priced(day, today).Accounts[0].Models[0].ByAsker
			if len(read) != 1 || read[0].Asker != tt.want || read[0].Tokens != (quota.Tokens{Input: 10, Output: 20}) {
				t.Errorf("a request of class %q reads as asked by %+v, want %s alone, of its tokens", tt.class, read, tt.want)
			}
		})
	}
}

func TestASummaryKeepsEachNamedAskersUseBesideItsModels(t *testing.T) {
	unmetered := askedAs("4", "subagent", on(0, 9, 3))
	unmetered.Status, unmetered.Usage = 529, nil
	got := string(summaryJSON(t, noReadings, askedAs("1", "main", on(0, 9, 0)), askedAs("2", "subagent", on(0, 9, 1)), askedAs("3", "workflow", on(0, 9, 2)), unmetered,
		askedAs("5", "teammate", on(0, 9, 4))))
	want := `"usage":{"input_tokens":40,"output_tokens":80},"askers":[` +
		`{"asker":"conversations","upstream":1,"no_usage":0,"usage":{"input_tokens":10,"output_tokens":20}},` +
		`{"asker":"subagents","upstream":3,"no_usage":1,"usage":{"input_tokens":20,"output_tokens":40}}]}],`
	if !strings.Contains(got, want) {
		t.Errorf("the summary is\n%s\nwant its model's named askers by name, the unknown one's use in the model's alone\n%s", got, want)
	}
}

func TestWhatNoAskerIsCountedForIsAsBeforeAskers(t *testing.T) {
	check := askedAs("1", "main", on(0, 9, 0))
	check.Kind = ledger.KindCheck
	count := askedAs("1", "main", on(0, 9, 0))
	count.Kind, count.Usage = ledger.KindCount, nil
	unsent := askedAs("1", "main", on(0, 9, 0))
	unsent.Attempts, unsent.Status, unsent.Usage = 0, 429, nil
	for name, line := range map[string]ledger.Line{"a quota check": check, "a count of tokens": count, "a request the router answered itself": unsent} {
		t.Run(name, func(t *testing.T) {
			if got := string(summaryJSON(t, noReadings, line)); strings.Contains(got, `"askers"`) {
				t.Errorf("the summary is\n%s\nwant no askers of it, as nothing was sent on for one", got)
			}
		})
	}
}

func askersAddUp(t *testing.T, s ledger.Summary) {
	t.Helper()
	for _, a := range ledger.Pricing.Priced(s, today).Accounts {
		for _, m := range a.Models {
			var tokens quota.Tokens
			var worth ledger.Picodollars
			for _, asker := range m.ByAsker {
				tokens.Input, tokens.Output = tokens.Input+asker.Tokens.Input, tokens.Output+asker.Tokens.Output
				tokens.CacheRead, tokens.CacheWrite = tokens.CacheRead+asker.Tokens.CacheRead, tokens.CacheWrite+asker.Tokens.CacheWrite
				if asker.Worth != nil {
					worth += *asker.Worth
				}
			}
			if tokens != m.Tokens() || m.Worth != nil && worth != *m.Worth {
				t.Errorf("%q's askers of %s add up to %+v, worth %s; want its %+v, worth %v", a.Account, m.Model, tokens, worth.Cents(), m.Tokens(), m.Worth)
			}
		}
	}
}

// busyDay's lines, each of the next class, and a count of tokens that gave a usage.
func classedDay() ([]ledger.Line, heldReadings) {
	lines, history := busyDay()
	count := asked("13", on(0, 18, 0))
	count.Kind = ledger.KindCount
	lines = append(lines, count)
	classes := []string{"subagent", "main", "workflow", "", "auxiliary", "compaction", "teammate"}
	for i := range lines {
		lines[i].Class = classes[i%len(classes)]
	}
	return lines, history
}

func TestAModelsAskersAddUpToItWhicheverWayItsDaySplitsByPool(t *testing.T) {
	lines, history := classedDay()
	for _, tt := range splits {
		t.Run(tt.name, func(t *testing.T) {
			askersAddUp(t, summarised(t, history, pooled(lines, tt.pool)...))
		})
	}
}

// Those of the unknown are what the named leave.
func upstreamByAsker(m ledger.ModelDay) map[ledger.Asker]int {
	upstream, rest := make(map[ledger.Asker]int), m.Upstream
	for _, a := range m.Askers {
		upstream[a.Asker] = a.Upstream
		rest -= a.Upstream
	}
	if rest != 0 {
		upstream[ledger.AskerUnknown] = rest
	}
	return upstream
}

func heldFrom(t *testing.T, version int, lines ...ledger.Line) string {
	t.Helper()
	held := string(summaryJSON(t, noReadings, lines...))
	if version < 8 {
		return ofVersion(held, version)
	}
	return held
}

func TestADaySummarisedAgainKnowsNoLessOfWhoAskedAndCountsNoRequestTwice(t *testing.T) {
	sub1, sub2, main1 := askedAs("s1", "subagent", on(0, 9, 0)), askedAs("s2", "subagent", on(0, 10, 0)), askedAs("m1", "main", on(0, 11, 0))
	main2, main3 := askedAs("m2", "main", on(0, 12, 0)), askedAs("m3", "main", on(0, 13, 0))
	unmetered := askedAs("u1", "main", on(0, 14, 0))
	unmetered.Status, unmetered.Usage = 529, nil
	inHaiku := func(l ledger.Line) ledger.Line { return ofModel(l, haiku) }
	unclassed := func(l ledger.Line) ledger.Line {
		l.Class = "teammate"
		return l
	}
	byTeammates := heldWith(t, 8, 2, ledger.ModelDay{Model: opus, Upstream: 2, Hours: hoursAt(sub1.At, sub2.At), Usage: usage(`{"input_tokens":20,"output_tokens":40}`),
		Askers: []ledger.AskerDay{{Asker: "teammates", Upstream: 2, Usage: usage(`{"input_tokens":20,"output_tokens":40}`)}}})
	tests := []struct {
		name, held string
		// files are what the day's hold at each time it's summarised, in turn.
		files   [][]ledger.Line
		want    map[ledger.Asker]int
		noUsage int
		// nil for hours unknown.
		hours *[24]int
	}{
		{
			name: "of version 7, its lines kept: who asked, as they tell", held: heldFrom(t, 7, sub1, sub2, main1), files: [][]ledger.Line{{sub1, sub2, main1}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerConversations: 1}, hours: hoursAt(sub1.At, sub2.At, main1.At),
		},
		{
			name: "of version 7, one of its lines lost: the one lost of an unknown asker", held: heldFrom(t, 7, sub1, sub2, main1), files: [][]ledger.Line{{sub1, main1}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1, ledger.AskerUnknown: 1}, hours: hoursAt(sub1.At, sub2.At, main1.At),
		},
		{
			name: "of version 7, one of its lines lost, then back, and one more filed: each once, of its own asker",
			held: heldFrom(t, 7, sub1, sub2, main1), files: [][]ledger.Line{{sub1, main1}, {sub1, main1, sub2, main2}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerConversations: 2}, hours: hoursAt(sub1.At, sub2.At, main1.At, main2.At),
		},
		{
			name: "of version 7, the line of its one request without usage lost, and another with usage filed since: one without still",
			held: heldFrom(t, 7, sub1, unmetered), files: [][]ledger.Line{{sub1, main1}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1}, noUsage: 1, hours: hoursAt(sub1.At, main1.At),
		},
		{
			name: "of a class the release that summarised it didn't know: each once, of the asker it's known by now",
			held: heldFrom(t, 7, unclassed(sub1), unclassed(sub2)), files: [][]ledger.Line{{sub1, sub2}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 2}, hours: hoursAt(sub1.At, sub2.At),
		},
		{
			name: "of an asker a later release added, whose class this one doesn't know: each once, still by that name",
			held: ofVersion(byTeammates, 7), files: [][]ledger.Line{{unclassed(sub1), unclassed(sub2)}},
			want: map[ledger.Asker]int{ledger.AskerUnknown: 2}, hours: hoursAt(sub1.At, sub2.At),
		},
		{
			name: "of an asker a later release added, one of its lines filed since: each once, those it named still by its name",
			held: byTeammates, files: [][]ledger.Line{{unclassed(sub1), unclassed(sub2), unclassed(main1)}},
			want: map[ledger.Asker]int{"teammates": 2, ledger.AskerUnknown: 1}, hours: hoursAt(sub1.At, sub2.At, main1.At),
		},
		{
			name: "a line filed since: one more of its asker", held: heldFrom(t, 8, sub1, main1), files: [][]ledger.Line{{sub1, main1, main2}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 2}, hours: hoursAt(sub1.At, main1.At, main2.At),
		},
		{
			name: "one asker's line lost, and two of another's filed since: each asker's the more of the two, the whole their sum, its hours unknown",
			held: heldFrom(t, 8, sub1, sub2, main1), files: [][]ledger.Line{{sub1, main1, main2, main3}},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerConversations: 3},
		},
		{
			name: "one request of an unknown asker, its line lost, and two filed since: one short, as they may be it",
			held: heldFrom(t, 7, sub1, main1), files: [][]ledger.Line{{main1}, {main1, main2, main3}},
			want: map[ledger.Asker]int{ledger.AskerConversations: 3}, hours: hoursAt(main1.At, main2.At, main3.At),
		},
		{
			name: "every line of the model lost, and three of another filed since: its askers as they were", held: heldFrom(t, 8, sub1, main1),
			files: [][]ledger.Line{{inHaiku(main1), inHaiku(main2), inHaiku(main3)}},
			want:  map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1}, hours: hoursAt(sub1.At, main1.At),
		},
	}
	for _, tt := range tests {
		for _, by := range []string{"the router", "a reader"} {
			t.Run(tt.name+", by "+by, func(t *testing.T) {
				again := remadeOf(t, by, tt.held, tt.files...)
				m := modelsOf(t, again)[opus]
				if got := upstreamByAsker(m); !maps.Equal(got, tt.want) || m.NoUsage != tt.noUsage {
					t.Errorf("Opus's requests upstream are by %v, %d without usage; want %v, %d", got, m.NoUsage, tt.want, tt.noUsage)
				}
				if !sameHours(m.Hours, tt.hours) {
					t.Errorf("Opus's hours are %v, want %v", m.Hours, tt.hours)
				}
				askersAddUp(t, summaryOfJSON(t, again))
			})
		}
	}
}

// Each time but the last is the router's.
func remadeOf(t *testing.T, by, held string, files ...[]ledger.Line) string {
	t.Helper()
	state, dir, _ := stateDirs(t)
	writeFile(t, dir, "day-"+date+".json", []byte(held+"\n"))
	var again string
	for i, lines := range files {
		if i > 0 {
			// The router's round compressed it.
			removeFile(t, dir, "requests-"+date+".jsonl.gz")
		}
		holdLines(t, dir, date, lines...)
		made := "the router"
		if i == len(files)-1 {
			made = by
		}
		again = summaryAgain(t, made, state, dir, on(3, 10, i), nil)
	}
	return again
}

func summaryOfJSON(t *testing.T, summary string) ledger.Summary {
	t.Helper()
	var s ledger.Summary
	if err := json.Unmarshal([]byte(summary), &s); err != nil {
		t.Fatalf("the summary %s: %v", summary, err)
	}
	return s
}

// How many times the tests' day was.
func summarisedOf(logged *logstest.Log) int {
	n := 0
	for _, line := range logged.Lines() {
		if strings.Contains(line, `msg="summarised a day of the request ledger"`) && strings.Contains(line, "day="+date) {
			n++
		}
	}
	return n
}

func TestARequestsLineThatComesBackAloneIsItsAskersOnceItsDayIsSummarisedAgainForIt(t *testing.T) {
	sub1, sub2, main1 := askedAs("s1", "subagent", on(0, 9, 0)), askedAs("s2", "subagent", on(0, 10, 0)), askedAs("m1", "main", on(0, 11, 0))
	logged := logstest.Capture(t)
	state, dir, _ := stateDirs(t)
	writeFile(t, dir, "day-"+date+".json", []byte(heldFrom(t, 7, sub1, sub2, main1)+"\n"))
	summarised := func(lines ...ledger.Line) (map[ledger.Asker]int, int) {
		if err := os.WriteFile(filepath.Join(dir, "requests-"+date+".jsonl"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		holdLines(t, dir, date, lines...)
		before := summarisedOf(logged)
		// Opened afresh, as at a start, and round after round.
		for range 3 {
			openedIn(dir, on(3, 10, 0)).SummariseEnded(on(3, 10, 0))
		}
		return upstreamByAsker(modelsOf(t, heldSummary(t, dir, date))[opus]), summarisedOf(logged) - before
	}

	lost, both := map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1, ledger.AskerUnknown: 1}, map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerConversations: 1}
	if got, times := summarised(sub1, main1); !maps.Equal(got, lost) || times != 1 {
		t.Fatalf("one line lost, Opus's requests upstream are by %v, summarised %d times; want %v, once", got, times, lost)
	}
	// Readers leave it to the router's round, as reading every line at each read would be slow.
	holdLines(t, dir, date, sub2)
	if got := upstreamByAsker(readerAt(state, on(3, 10, 0)).Days(on(0, 0, 0))[0].Accounts[0].Models[0]); !maps.Equal(got, lost) {
		t.Errorf("the line back, a reader gives %v, want the summary as it is until the router's round, %v", got, lost)
	}
	if got, times := summarised(sub1, main1, sub2); !maps.Equal(got, both) || times != 1 {
		t.Errorf("the line back, Opus's requests upstream are by %v, summarised %d times; want %v, once", got, times, both)
	}
	if got, times := summarised(sub1, main1); !maps.Equal(got, both) || times != 0 {
		t.Errorf("a line lost of a day that names every asker, its requests are by %v, summarised %d times; want %v, never again", got, times, both)
	}
}

func TestADayOfUnknownAskersIsSummarisedAgainOnlyOnceItsLinesChange(t *testing.T) {
	logged := logstest.Capture(t)
	dir := t.TempDir()
	holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
	// Its readings are kept, so it could be summarised again from them once its lines are gone.
	history := readingsOf(historyBegan, workRead(on(0, 9, 0), "5h", 0.4, on(0, 13, 0), quota.StatusAllowed))
	opened := func() *ledger.Ledger {
		return ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(3, 10, 0) }, history, caps, logs.For("router"))
	}
	times := func() int {
		for range 3 {
			opened().SummariseEnded(on(3, 10, 0))
		}
		return summarisedOf(logged)
	}
	if got := times(); got != 1 {
		t.Fatalf("the day was summarised %d times, want once", got)
	}
	running(t, opened())()
	if _, err := os.Stat(filepath.Join(dir, "requests-"+date+".jsonl.gz")); err != nil {
		t.Fatalf("the day's lines were never compressed: %v", err)
	}
	if got := times(); got != 1 {
		t.Errorf("once compressed, the day was summarised %d times in all, want 1: its lines are the same", got)
	}
	removeFile(t, dir, "requests-"+date+".jsonl.gz")
	holdLines(t, dir, date, asked("1", on(0, 9, 0)))
	compressFile(t, dir, "requests-"+date+".jsonl")
	if got := times(); got != 2 {
		t.Errorf("its compressed file changed, the day was summarised %d times in all, want 2: once more, and never again", got)
	}
	removeFile(t, dir, "requests-"+date+".jsonl.gz")
	if got := times(); got != 2 {
		t.Errorf("its lines gone, the day was summarised %d times in all, want 2: it can name none", got)
	}
}

func TestAnAccountKeepsTheHoursItsPoolsKnowOnceRaisedToThem(t *testing.T) {
	in := func(pool, request, class string, hour int) ledger.Line {
		return inPool(askedAs(request, class, on(0, hour, 0)), pool)
	}
	held := heldFrom(t, 8, in(acme, "1", "subagent", 9), in(acme, "2", "subagent", 10))
	m := modelsOf(t, remadeOf(t, "the router", held, []ledger.Line{in(first, "3", "main", 11), in(first, "4", "main", 12), in(first, "5", "main", 13)}))[opus]
	if want := hoursAt(on(0, 9, 0), on(0, 10, 0), on(0, 11, 0), on(0, 12, 0), on(0, 13, 0)); m.Upstream != 5 || !sameHours(m.Hours, want) {
		t.Errorf("the account's %d requests are at %v, want the 5 its pools hold, at %v", m.Upstream, m.Hours, want)
	}
}

func TestAnAccountsPoolsAddUpToItOnceADaysSummarisedAgain(t *testing.T) {
	in := func(pool, request, class string, minute int) ledger.Line {
		return inPool(askedAs(request, class, on(0, 9, minute)), pool)
	}
	inAcme := []ledger.Line{in(acme, "a1", "subagent", 1), in(acme, "a2", "subagent", 2), in(acme, "a3", "main", 3)}
	inFirst := []ledger.Line{in(first, "f1", "main", 4), in(first, "f2", "subagent", 5), in(first, "f3", "main", 6)}
	whole := slices.Concat(inAcme, inFirst)
	tests := []struct {
		name, held string
		files      [][]ledger.Line
		want       map[string]map[ledger.Asker]int
	}{
		{
			name:  "one asker's line lost in one pool, and two filed in the other since, one of them that asker's",
			held:  heldFrom(t, 8, in(acme, "1", "subagent", 1), in(acme, "2", "subagent", 2), in(first, "3", "main", 3)),
			files: [][]ledger.Line{{in(acme, "1", "subagent", 1), in(first, "3", "main", 3), in(first, "4", "subagent", 4), in(first, "5", "main", 5)}},
			want: map[string]map[ledger.Asker]int{
				"every pool": {ledger.AskerSubagents: 3, ledger.AskerConversations: 2},
				acme:         {ledger.AskerSubagents: 2},
				first:        {ledger.AskerSubagents: 1, ledger.AskerConversations: 2},
			},
		},
		{
			name: "of version 7, one pool's lines lost, then lines filed in both",
			held: heldFrom(t, 7, whole...), files: [][]ledger.Line{inFirst, append(slices.Clone(inFirst), in(first, "f4", "main", 7), in(first, "f5", "main", 8), in(acme, "a4", "main", 9), in(acme, "a5", "main", 10))},
			want: map[string]map[ledger.Asker]int{
				"every pool": {ledger.AskerSubagents: 1, ledger.AskerConversations: 6, ledger.AskerUnknown: 1},
				acme:         {ledger.AskerConversations: 2, ledger.AskerUnknown: 1},
				first:        {ledger.AskerSubagents: 1, ledger.AskerConversations: 4},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work := accountOf(summaryOfJSON(t, remadeOf(t, "the router", tt.held, tt.files...)), "work")
			byPool := map[string]map[ledger.Asker]int{"every pool": upstreamByAsker(work.Models[0])}
			for _, p := range work.Pools {
				byPool[p.Pool] = upstreamByAsker(p.Models[0])
			}
			if !reflect.DeepEqual(byPool, tt.want) {
				t.Errorf("work's requests upstream are by %v, want %v", byPool, tt.want)
			}
		})
	}
}

func TestTwoAccountsThatBecomeOneHaveTheirAskersMerged(t *testing.T) {
	of := func(account string, l ledger.Line) ledger.Line {
		l.Account = account
		return l
	}
	lines := []ledger.Line{of("Work", askedAs("1", "main", on(0, 9, 0))), of("work", askedAs("2", "main", on(0, 10, 0))), of("work", askedAs("3", "subagent", on(0, 11, 0)))}
	lower := ledger.Renaming{Account: strings.ToLower}
	tests := []struct {
		name    string
		version int
		want    map[ledger.Asker]int
	}{
		{name: "of version 8, each asker's together", version: 8, want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 2}},
		{name: "of version 7, all still of unknown ones", version: 7, want: map[ledger.Asker]int{ledger.AskerUnknown: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "day-"+date+".json", []byte(heldFrom(t, tt.version, lines...)+"\n"))
			if err := openedIn(dir, on(3, 10, 0)).RenameSummary(date, lower); err != nil {
				t.Fatalf("RenameSummary() = %v", err)
			}
			m := modelsOf(t, string(summaryIn(t, dir)))[opus]
			if got := upstreamByAsker(m); m.Upstream != 3 || !maps.Equal(got, tt.want) {
				t.Errorf("work's %d requests upstream are by %v, want its 3, by %v", m.Upstream, got, tt.want)
			}
		})
	}
}

func TestAnAskerALaterReleaseAddedReadsAsUnknown(t *testing.T) {
	used := func(n int) json.RawMessage { return usage(fmt.Sprintf(`{"input_tokens":%d}`, n)) }
	m := ledger.ModelDay{Model: opus, Upstream: 6, Usage: used(60), Askers: []ledger.AskerDay{
		{Asker: ledger.AskerSubagents, Upstream: 2, Usage: used(20)}, {Asker: "teammates", Upstream: 3, Usage: used(30)}}}
	want := map[ledger.Asker]int{ledger.AskerSubagents: 20, ledger.AskerUnknown: 40}
	got := make(map[ledger.Asker]int)
	for _, a := range pricedOn(m, today).ByAsker {
		got[a.Asker] = a.Tokens.Input
	}
	if !maps.Equal(got, want) {
		t.Errorf("the askers read as %v, want %v: what the named don't tell of, once", got, want)
	}
}

func TestEveryAskerARequestCanBeCountedToIsListed(t *testing.T) {
	want := []ledger.Asker{ledger.AskerSubagents, ledger.AskerConversations, ledger.AskerSideRequests, ledger.AskerCompactions, ledger.AskerUnknown}
	if got := ledger.Askers(); !slices.Equal(got, want) {
		t.Errorf("Askers() = %q, want %q", got, want)
	}
}

func TestADaySummarisedAgainForANewVersionHasNothingBuiltOfItsLinesBuiltAgain(t *testing.T) {
	w := newCrowdedWorld(t)
	lined := []int{-3, -2, 0, 1}
	for _, days := range lined {
		writeFile(t, w.dir, "day-"+dayOf(days)+".json", []byte(ofVersion(heldSummary(t, w.dir, dayOf(days)), 7)))
	}

	w.summarise()
	digested, heads := w.digestAfresh()
	for _, days := range lined {
		if got := heldSummary(t, w.dir, dayOf(days)); !strings.HasPrefix(got, `{"version":8,`) {
			t.Errorf("the summary of %s is\n%s\nwant it summarised again, as version 8", dayOf(days), got)
		}
	}
	if len(digested) > 0 || heads > 0 {
		t.Errorf("once the days were summarised again, %q were digested, and %d heads built; want none, the oversized day's neither", digested, heads)
	}
}
