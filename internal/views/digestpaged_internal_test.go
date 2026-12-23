package views

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

func daily(models ...string) []ledger.Line {
	var lines []ledger.Line
	for day, model := range models {
		at := time.Date(2026, 10, 7+day, 12, 0, 0, 0, time.Local)
		use := strconv.FormatFloat(0.1*float64(day+1), 'f', 2, 64)
		resets := strconv.FormatInt(at.Add(4*time.Hour).Unix(), 10)
		lines = append(lines, ledger.Line{
			At: at.UTC(), Request: fmt.Sprintf("r%d", day), Kind: ledger.KindMessage, Session: "s", Model: model, Account: "work", Reason: "sticky",
			Status: 200, Attempts: 1, TotalMS: 3000, Class: ledger.ClassMain, Prompt: "p", Usage: json.RawMessage(foldUsages[2]),
			Limits: map[string]string{
				"5h-utilization": use, "5h-reset": resets, "7d-utilization": use, "7d-reset": resets, "7d_sonnet-utilization": use, "7d_sonnet-reset": resets,
			},
		})
	}
	return lines
}

func dateOn(days int) string {
	return dayfile.DateOf(time.Date(2026, 10, 7+days, 12, 0, 0, 0, time.Local))
}

func TestAPageItsPointsCantTakeADayInOnIsFoldedWholeThenRestedOn(t *testing.T) {
	c := newDigestChain(t, "a model first reading a window only some models share", 0, daily(foldSonnet, foldOpus, foldOpus))
	c.digestDayByDay(func(LedgerDay) {})
	if refused, again := c.digests.refused[dateOn(1)]["s"]; !again || refused.base != dateOn(0) || c.digests.bases[dateOn(1)]["s"] != nil {
		t.Errorf("s on %s: given no state resting on %q, %t, then folded on %+v; want it given none resting on %s, then folded whole",
			dateOn(1), refused.base, again, c.digests.bases[dateOn(1)]["s"], dateOn(0))
	}
	if base := c.digests.bases[dateOn(2)]["s"]; base == nil || base.Date != dateOn(1) {
		t.Errorf("s on %s: folded on %+v, want on its whole state of %s", dateOn(2), base, dateOn(1))
	}
	c.checkChained()
	if paged := c.checkPaged(); paged != 3 {
		t.Errorf("%d pages restored from their chains, want one of each day", paged)
	}
	c.checkRested(c.at, ledger.RestOnPage, dateOn(1), dateOn(2))
}

func TestAStateLeftOutMidChainHasTheNextFoldedOnTheOneBefore(t *testing.T) {
	tests := []struct {
		name  string
		alter func(folded map[string]ledger.Folded)
		state string
	}{
		{name: "no state given", alter: func(folded map[string]ledger.Folded) { delete(folded, "s") }, state: dateOn(0)},
		{name: "a page JSON can't carry", alter: func(folded map[string]ledger.Folded) { folded["s"] = pageless(t, folded["s"]) }, state: dateOn(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newDigestChain(t, tt.name, 0, daily(foldSonnet, foldSonnet, foldSonnet, foldSonnet))
			c.digests.alter = func(date string, folded map[string]ledger.Folded) {
				if date == dateOn(1) {
					tt.alter(folded)
				}
			}
			c.digestDayByDay(func(day LedgerDay) {
				if day.Date == dateOn(2) {
					now := day.Start.Add(12 * time.Hour)
					c.checkRested(now, ledger.RestOnState, tt.state)
					c.checkRested(now, ledger.RestOnPage, dateOn(0))
				}
			})
			if base := c.digests.bases[dateOn(2)]["s"]; base == nil || base.Date != dateOn(0) {
				t.Errorf("s on %s: folded on %+v, want on its state of %s", dateOn(2), base, dateOn(0))
			}
			if paged := c.checkPaged(); paged != 3 {
				t.Errorf("%d pages restored from their chains, want one of each day but the one left out", paged)
			}
			c.checkRested(c.at, ledger.RestOnPage, dateOn(0), dateOn(2), dateOn(3))
		})
	}
}

func pageless(t *testing.T, f ledger.Folded) ledger.Folded {
	t.Helper()
	var st storedSession
	if err := json.Unmarshal(f.State, &st); err != nil {
		t.Fatal(err)
	}
	st.Page = nil
	state, err := st.put()
	if err != nil {
		t.Fatal(err)
	}
	return ledger.Folded{State: state}
}

func (c *digestChain) checkRested(now time.Time, rest ledger.Rest, dates ...string) {
	c.t.Helper()
	follower := ledger.NewFollower(c.state, func() time.Time { return now }, ledger.CapsOf(nil, nil), DigestVersion, quiet)
	from := follower.SessionsOf(nil, []string{"s"}, func(string) ledger.Rest { return rest }, nil)["s"]
	var chain []string
	for _, p := range from.Parts {
		chain = append(chain, p.Date)
	}
	want := dates
	if rest != ledger.RestOnPage {
		want = nil
	}
	if from.BaseDate() != dates[len(dates)-1] || !slices.Equal(chain, want) {
		c.t.Errorf("%s: s rested %s at %v on the state of %q, its chain of the parts of %q; want on that of %s, its chain %q",
			c.name, rest, now, from.BaseDate(), chain, dates[len(dates)-1], want)
	}
}

func TestAnswersTakenAreEachAsAnsweredOfThePageAsked(t *testing.T) {
	for seed := range uint64(20) {
		lines, _ := pagedRun(seed)
		byDate := linesByDate(lines)
		taken := make(takenAnswers)
		for _, date := range slices.Sorted(maps.Keys(byDate)) {
			for _, l := range byDate[date] {
				taken.take(date, l)
			}
		}
		for _, id := range append(sessionsIn(lines), "none") {
			for _, after := range append([]string{""}, slices.Sorted(maps.Keys(byDate))...) {
				got := taken.of(id, after)
				want := answersOf(byDate, id)
				maps.DeleteFunc(want, func(date string, _ []answered) bool { return date <= after })
				if !reflect.DeepEqual(got, want) {
					t.Errorf("seed %d, session %s, after %q: the answers taken are\n%v\nwant, as answered of its page\n%v", seed, id, after, got, want)
				}
				for date, answers := range got {
					if !slices.ContainsFunc(answers, func(a answered) bool { return a.ours }) && &answers[0] != &taken[date].answers[0] {
						t.Errorf("seed %d, session %s: the answers of %s, none its own, are a copy, want those taken", seed, id, date)
					}
				}
			}
		}
	}
}
