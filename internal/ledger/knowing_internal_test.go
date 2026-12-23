package ledger

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/readings"
)

func TestAResetSummarisedAgainKeepsTheReserveOfItsHigherUse(t *testing.T) {
	at := time.Date(2026, 10, 5, 11, 0, 0, 0, time.UTC)
	tests := []struct {
		name                     string
		afreshBefore, heldBefore float64
		afresh, held             *float64
		want                     *float64
	}{
		{name: "the summary it replaces read higher", afreshBefore: 0.8, heldBefore: 0.85, afresh: new(0.3), held: new(0.1), want: new(0.1)},
		{name: "summarised afresh higher", afreshBefore: 0.85, heldBefore: 0.8, afresh: new(0.1), held: new(0.3), want: new(0.1)},
		{name: "both alike, the higher reserve", afreshBefore: 0.85, heldBefore: 0.85, afresh: new(0.1), held: new(0.3), want: new(0.3)},
		{name: "both alike, the one that recorded one", afreshBefore: 0.85, heldBefore: 0.85, held: new(0.2), want: new(0.2)},
		{name: "recorded by neither", afreshBefore: 0.85, heldBefore: 0.85},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resetsKnowing([]Reset{{Window: "7d", At: at, Before: tt.afreshBefore, Reserve: tt.afresh}}, []Reset{{Window: "7d", At: at, Before: tt.heldBefore, Reserve: tt.held}})
			if len(got) != 1 || got[0].Before != 0.85 || (got[0].Reserve == nil) != (tt.want == nil) || tt.want != nil && *got[0].Reserve != *tt.want {
				t.Errorf("the resets are %+v, want one from 0.85 under %v", got, tt.want)
			}
		})
	}
}

// Every count of each model, by its path, those of nothing left out.
func countsByPath(w Work) map[string]int64 {
	counted := make(map[string]int64)
	add := func(path string, n int64) {
		if counted[path] += n; counted[path] == 0 {
			delete(counted, path)
		}
	}
	addUse := func(path string, u *use) {
		add(path+" upstream", int64(u.upstream))
		add(path+" no_usage", int64(u.noUsage))
		u.usage.each(path+" ", add)
	}
	for _, m := range w.Models {
		addUse(m.Model, m.use())
		for _, a := range m.Askers {
			addUse(m.Model+" "+string(a.Asker), a.use())
		}
	}
	return counted
}

func countsNoMore(counted, than map[string]int64) bool {
	for path, n := range counted {
		if n > than[path] {
			return false
		}
	}
	return true
}

func TestADayWrittenAgainAsItsLinesComeAndGoCountsNoneTwiceAndItsPoolsAddUp(t *testing.T) {
	const date = "2026-10-05"
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	r := rand.New(rand.NewPCG(7, 8))
	classes, models := []string{"main", "subagent", "workflow", "auxiliary", "compaction", "teammate", ""}, []string{"claude-opus-5-5", "claude-haiku-4-5"}
	filed := func(n int) Line {
		l := Line{At: at.Add(time.Duration(n) * time.Minute), Request: fmt.Sprint(n), Kind: KindMessage, Session: fmt.Sprint(n % 3), Model: models[r.IntN(2)], Account: "work",
			Pool: []string{"b2n8", "q7mt"}[r.IntN(2)], Class: classes[r.IntN(len(classes))], Status: 200, Attempts: 1}
		if r.IntN(5) > 0 {
			l.Usage = fmt.Appendf(nil, `{"input_tokens":%d,"cache_creation":{"ephemeral_1h_input_tokens":%d}}`, r.IntN(1000), r.IntN(1000))
		}
		return l
	}
	made := func(lines []Line) Summary {
		none := func(time.Time, time.Time) iter.Seq[readings.Reading] { return readNone }
		s, err := Summarise(date, slices.Values(lines), none, nil, Caps{}, at.AddDate(0, 0, 2))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for range 400 {
		var lines []Line
		var held *Summary
		for range 6 {
			for range r.IntN(4) {
				lines = append(lines, filed(len(lines)))
			}
			// Some are lost for now, and the release at hand may not know the class of others.
			var kept []Line
			for _, l := range lines {
				if r.IntN(3) == 0 {
					continue
				}
				if r.IntN(4) == 0 {
					l.Class = "teammate"
				}
				kept = append(kept, l)
			}
			again, fit := days{}.fitted(made(kept), held)
			again = again.made(len(kept), fit)
			all := made(lines)
			for i, a := range again.Accounts {
				got, truth, inFiles := countsByPath(a.Work), countsByPath(all.Accounts[i].Work), made(kept)
				if !countsNoMore(got, truth) {
					t.Fatalf("work's day counts\n%v\nwant no more than every line filed\n%v", got, truth)
				}
				if len(inFiles.Accounts) > 0 && !countsNoMore(countsByPath(inFiles.Accounts[0].Work), got) || held != nil && len(held.Accounts) > 0 && !countsNoMore(countsByPath(held.Accounts[0].Work), got) {
					t.Fatalf("work's day counts\n%v\nwant no less than its lines now, nor than the day before it", got)
				}
				if pools := countsByPath(wholeOf(a.Pools)); len(a.Pools) > 1 && !maps.Equal(pools, got) {
					t.Fatalf("work's pools add up to\n%v\nwant its whole\n%v", pools, got)
				}
			}
			held = &again
			if r.IntN(4) == 0 {
				held = beforeAskers(t, again)
			}
		}
	}
}

func beforeAskers(t *testing.T, s Summary) *Summary {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var old Summary
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	old.Version = 7
	for i := range old.Accounts {
		works := []*Work{&old.Accounts[i].Work}
		for j := range old.Accounts[i].Pools {
			works = append(works, &old.Accounts[i].Pools[j].Work)
		}
		for _, w := range works {
			for k := range w.Models {
				w.Models[k].Askers = nil
			}
		}
	}
	return &old
}
