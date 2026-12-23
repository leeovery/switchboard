package ledger_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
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
			got := summarised(t, noReadings, askedAs("1", tt.class, on(0, 9, 0))).Accounts[0].Models[0].Askers
			want := []ledger.AskerDay{{Asker: tt.want, Upstream: 1, Usage: usage(`{"input_tokens":10,"output_tokens":20}`)}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("a request of class %q is counted to %+v, want %+v", tt.class, got, want)
			}
		})
	}
}

func TestASummaryKeepsEachAskersUseBesideItsModels(t *testing.T) {
	unmetered := askedAs("4", "subagent", on(0, 9, 3))
	unmetered.Status, unmetered.Usage = 529, nil
	got := string(summaryJSON(t, noReadings, askedAs("1", "main", on(0, 9, 0)), askedAs("2", "subagent", on(0, 9, 1)), askedAs("3", "workflow", on(0, 9, 2)), unmetered))
	want := `"usage":{"input_tokens":30,"output_tokens":60},"askers":[` +
		`{"asker":"subagents","upstream":3,"no_usage":1,"usage":{"input_tokens":20,"output_tokens":40}},` +
		`{"asker":"conversations","upstream":1,"no_usage":0,"usage":{"input_tokens":10,"output_tokens":20}}]}],`
	if !strings.Contains(got, want) {
		t.Errorf("the summary is\n%s\nwant its model's askers in their order\n%s", got, want)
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

// Every count by its path, those of nothing left out.
func summedUsage(t *testing.T, usages ...json.RawMessage) map[string]int64 {
	t.Helper()
	sums := make(map[string]int64)
	var add func(path string, v any)
	add = func(path string, v any) {
		switch v := v.(type) {
		case float64:
			sums[path] += int64(v)
		case map[string]any:
			for name, within := range v {
				add(path+"."+name, within)
			}
		}
	}
	for _, u := range usages {
		if u == nil {
			continue
		}
		var counts any
		if err := json.Unmarshal(u, &counts); err != nil {
			t.Fatalf("the usage %s: %v", u, err)
		}
		add("", counts)
	}
	maps.DeleteFunc(sums, func(_ string, n int64) bool { return n == 0 })
	return sums
}

func askersAddUp(t *testing.T, s ledger.Summary) {
	t.Helper()
	for _, a := range s.Accounts {
		works := map[string]ledger.Work{"every pool": a.Work}
		for _, p := range a.Pools {
			works["pool "+p.Pool] = p.Work
		}
		for in, work := range works {
			for _, m := range work.Models {
				var upstream, noUsage int
				var usages []json.RawMessage
				for _, asker := range m.Askers {
					upstream, noUsage, usages = upstream+asker.Upstream, noUsage+asker.NoUsage, append(usages, asker.Usage)
				}
				if got, want := summedUsage(t, usages...), summedUsage(t, m.Usage); upstream != m.Upstream || noUsage != m.NoUsage || !maps.Equal(got, want) {
					t.Errorf("in %s, %q's askers of %s add up to %d requests upstream, %d without usage, using %v; want its %d, %d and %v",
						in, a.Account, m.Model, upstream, noUsage, got, m.Upstream, m.NoUsage, want)
				}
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

func upstreamByAsker(askers []ledger.AskerDay) map[ledger.Asker]int {
	upstream := make(map[ledger.Asker]int, len(askers))
	for _, a := range askers {
		upstream[a.Asker] = a.Upstream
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

func TestADaySummarisedAgainKnowsNoLessOfWhoAsked(t *testing.T) {
	sub1, sub2, main1 := askedAs("s1", "subagent", on(0, 9, 0)), askedAs("s2", "subagent", on(0, 10, 0)), askedAs("m1", "main", on(0, 11, 0))
	main2, main3 := askedAs("m2", "main", on(0, 12, 0)), askedAs("m3", "main", on(0, 13, 0))
	unmetered := askedAs("u1", "main", on(0, 14, 0))
	unmetered.Status, unmetered.Usage = 529, nil
	inHaiku := func(l ledger.Line) ledger.Line { return ofModel(l, haiku) }
	// Of version 8, made again from version 7 once the line of one of its two requests was lost.
	untold := heldWith(t, 8, 2, ledger.ModelDay{Model: opus, Upstream: 2, Hours: hoursAt(on(0, 9, 0), on(0, 11, 0)), Usage: usage(`{"input_tokens":20,"output_tokens":40}`),
		Askers: []ledger.AskerDay{{Asker: ledger.AskerConversations, Upstream: 1, Usage: usage(`{"input_tokens":10,"output_tokens":20}`)},
			{Asker: ledger.AskerUnknown, Upstream: 1, Usage: usage(`{"input_tokens":10,"output_tokens":20}`)}}})
	tests := []struct {
		name, held string
		// lines are what the day's files hold now.
		lines []ledger.Line
		want  map[ledger.Asker]int
		// nil for hours unknown.
		hours *[24]int
	}{
		{
			name: "of version 7, its lines kept: who asked, as they tell", held: heldFrom(t, 7, sub1, sub2, main1), lines: []ledger.Line{sub1, sub2, main1},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerConversations: 1}, hours: hoursAt(sub1.At, sub2.At, main1.At),
		},
		{
			name: "of version 7, one of its lines lost: the one lost of an unknown asker", held: heldFrom(t, 7, sub1, sub2, main1), lines: []ledger.Line{sub1, main1},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1, ledger.AskerUnknown: 1}, hours: hoursAt(sub1.At, sub2.At, main1.At),
		},
		{
			name: "of version 7, the line of its one request without usage lost, and another with usage filed since: one without still, of an unknown asker",
			held: heldFrom(t, 7, sub1, unmetered), lines: []ledger.Line{sub1, main1},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1, ledger.AskerUnknown: 0}, hours: hoursAt(sub1.At, main1.At),
		},
		{
			name: "a line filed since: one more of its asker", held: heldFrom(t, 8, sub1, main1), lines: []ledger.Line{sub1, main1, main2},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 2}, hours: hoursAt(sub1.At, main1.At, main2.At),
		},
		{
			name: "one asker's line lost, and two of another's filed since: each asker's the more of the two, the whole their sum, its hours unknown",
			held: heldFrom(t, 8, sub1, sub2, main1), lines: []ledger.Line{sub1, main1, main2, main3},
			want: map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerConversations: 3},
		},
		{
			name: "one request of an unknown asker, its line lost, and two filed since: still one of an unknown asker", held: untold, lines: []ledger.Line{main1, main2, main3},
			want: map[ledger.Asker]int{ledger.AskerConversations: 3, ledger.AskerUnknown: 1},
		},
		{
			name: "every line of the model lost, and three of another filed since: its askers as they were", held: heldFrom(t, 8, sub1, main1),
			lines: []ledger.Line{inHaiku(main1), inHaiku(main2), inHaiku(main3)},
			want:  map[ledger.Asker]int{ledger.AskerSubagents: 1, ledger.AskerConversations: 1}, hours: hoursAt(sub1.At, main1.At),
		},
	}
	for _, tt := range tests {
		for _, by := range []string{"the router", "a reader"} {
			t.Run(tt.name+", by "+by, func(t *testing.T) {
				state, dir, _ := stateDirs(t)
				writeFile(t, dir, "day-"+date+".json", []byte(tt.held+"\n"))
				holdLines(t, dir, date, tt.lines...)

				again := summaryAgain(t, by, state, dir, on(3, 10, 0), nil)
				m := modelsOf(t, again)[opus]
				if got := upstreamByAsker(m.Askers); !maps.Equal(got, tt.want) {
					t.Errorf("Opus's requests upstream are by %v, want %v", got, tt.want)
				}
				if !sameHours(m.Hours, tt.hours) {
					t.Errorf("Opus's hours are %v, want %v", m.Hours, tt.hours)
				}
				var got ledger.Summary
				if err := json.Unmarshal([]byte(again), &got); err != nil {
					t.Fatal(err)
				}
				askersAddUp(t, got)
			})
		}
	}
}

func TestAnAskersWorkInEachPoolKnowsNoLessAndTheWholeIsTheirSum(t *testing.T) {
	in := func(pool, request, class string, minute int) ledger.Line {
		return inPool(askedAs(request, class, on(0, 9, minute)), pool)
	}
	held := heldFrom(t, 8, in(acme, "1", "subagent", 1), in(acme, "2", "subagent", 2), in(first, "3", "main", 3))
	state, dir, _ := stateDirs(t)
	writeFile(t, dir, "day-"+date+".json", []byte(held+"\n"))
	// Acme's second request is lost, and two filed in the first pool since, one of them a
	// subagent's: the whole alone wouldn't tell of the loss.
	holdLines(t, dir, date, in(acme, "1", "subagent", 1), in(first, "3", "main", 3), in(first, "4", "subagent", 4), in(first, "5", "main", 5))

	var got ledger.Summary
	if err := json.Unmarshal([]byte(summaryAgain(t, "the router", state, dir, on(3, 10, 0), nil)), &got); err != nil {
		t.Fatal(err)
	}
	askersAddUp(t, got)
	work := accountOf(got, "work")
	byPool := map[string]map[ledger.Asker]int{"every pool": upstreamByAsker(work.Models[0].Askers)}
	for _, p := range work.Pools {
		byPool[p.Pool] = upstreamByAsker(p.Models[0].Askers)
	}
	want := map[string]map[ledger.Asker]int{
		"every pool": {ledger.AskerSubagents: 3, ledger.AskerConversations: 2},
		acme:         {ledger.AskerSubagents: 2},
		first:        {ledger.AskerSubagents: 1, ledger.AskerConversations: 2},
	}
	if !reflect.DeepEqual(byPool, want) {
		t.Errorf("work's requests upstream are by %v, want %v", byPool, want)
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
		// Named unknown, they'd count again beside those its lines tell of once it's summarised again.
		{name: "of version 7, still never kept", version: 7, want: map[ledger.Asker]int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "day-"+date+".json", []byte(heldFrom(t, tt.version, lines...)+"\n"))
			if err := openedIn(dir, on(3, 10, 0)).RenameSummary(date, lower); err != nil {
				t.Fatalf("RenameSummary() = %v", err)
			}
			m := modelsOf(t, string(summaryIn(t, dir)))[opus]
			if got := upstreamByAsker(m.Askers); m.Upstream != 3 || !maps.Equal(got, tt.want) {
				t.Errorf("work's %d requests upstream are by %v, want its 3, by %v", m.Upstream, got, tt.want)
			}
		})
	}
}

func TestAnAskerALaterReleaseAddedReadsAsUnknown(t *testing.T) {
	var got []ledger.AskerDay
	if err := json.Unmarshal([]byte(`[{"asker":"subagents","upstream":2},{"asker":"teammates","upstream":3}]`), &got); err != nil {
		t.Fatal(err)
	}
	if want := map[ledger.Asker]int{ledger.AskerSubagents: 2, ledger.AskerUnknown: 3}; !maps.Equal(upstreamByAsker(got), want) {
		t.Errorf("the askers read as %v, want %v", got, want)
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
		if got := heldSummary(t, w.dir, dayOf(days)); !strings.HasPrefix(got, `{"version":8,`) || !strings.Contains(got, `"askers":[`) {
			t.Errorf("the summary of %s is\n%s\nwant it summarised again, as version 8, its askers kept", dayOf(days), got)
		}
	}
	if len(digested) > 0 || heads > 0 {
		t.Errorf("once the days were summarised again, %q were digested, and %d heads built; want none, the oversized day's neither", digested, heads)
	}
}
