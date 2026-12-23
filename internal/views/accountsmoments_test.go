package views_test

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

func accountsIn(am viewstest.AccountsMoment) views.HistoryInput {
	return views.HistoryInput{
		Ledger: ledgerOf(am.Days), From: on(am.Days[0].Day), Began: on(am.Days[0].Day), Now: am.Now, Prices: ledger.Pricing,
		Accounts: am.Accounts, WeekStarts: am.WeekStarts, WeekWindow: claude.WeekWindow, Family: claude.Provider{}.Family,
	}
}

func accountsAt(am viewstest.AccountsMoment) (views.AccountsPage, status.Moment) {
	m := am.Doc.At(am.Now, claude.Policy())
	return builtOf(am).At(m), m
}

func builtOf(am viewstest.AccountsMoment) views.AccountsPage {
	return pastOf(am).Accounts(am.Period)
}

func pastOf(am viewstest.AccountsMoment) views.Past {
	in := accountsIn(am)
	in.Now = cmp.Or(am.DaysRead, am.Now)
	return views.NewPast(in, am.Days)
}

func rowOf(t *testing.T, page views.AccountsPage, id string) views.AccountsRow {
	t.Helper()
	if id == "" {
		return page.All
	}
	i := slices.IndexFunc(page.Rows, func(r views.AccountsRow) bool { return r.Totals.Account == id })
	if i < 0 {
		t.Fatalf("the page has no row of %s", id)
	}
	return page.Rows[i]
}

func pageFigures(page views.AccountsPage) viewstest.Figures {
	recorded := "no"
	if page.Recorded {
		recorded = "yes"
	}
	return viewstest.Figures{
		viewstest.FigureRecorded: recorded,
		viewstest.FigureWeeks:    strings.Join(lastOf(page.Weeks, 6), " "),
		viewstest.FigureToCome:   strconv.Itoa(page.ToCome),
	}
}

func rowFigures(t *testing.T, am viewstest.AccountsMoment, page views.AccountsPage, m status.Moment, id string) viewstest.Figures {
	t.Helper()
	row := rowOf(t, page, id)
	totals := row.Totals
	f := viewstest.Figures{
		viewstest.FigureRequests: strconv.Itoa(totals.Requests),
		viewstest.FigureSessions: strconv.Itoa(totals.Sessions),
		viewstest.FigureMoved:    fmt.Sprintf("on %d off %d", totals.MovedOn, totals.MovedOff),
		viewstest.FigureLimits:   limitsRead(totals.Limits),
		viewstest.FigureMinutes:  minutesRead(totals),
		viewstest.FigurePartial:  "",
		viewstest.FigureLeft:     shareRead(row.WeekLeft),
		viewstest.FigureRanOut:   row.RanOut,
		viewstest.FigurePlan:     planRead(row),
		viewstest.FigureWorth:    cmpOrDash(totals.Dollars()),
		viewstest.FigureAgainst:  againstRead(row.Plan.Against),
		viewstest.FigurePeaks:    peaksRead(lastOf(row.Peaks, 6)),
		viewstest.FigureFacts:    factsRead(row.Facts(weeksJudged)),
		viewstest.FigureWeekUsed: weekUsedRead(m, id),
		viewstest.FigureRunning:  runningRead(m, am, id),
		viewstest.FigureLately:   latelyRead(views.AccountLately(m, id, 3, views.SessionDirs{})),
	}
	if len(totals.Partial) > 0 {
		f[viewstest.FigurePartial] = "partial"
	}
	if id == "" {
		known, of := page.All.Plan.Plans.Known, page.All.Plan.Plans.Of
		f[viewstest.FigurePlansOf] = fmt.Sprintf("%d of %d", known, of)
	}
	return f
}

func limitsRead(limits map[string]int) string {
	var read []string
	for _, key := range slices.SortedFunc(maps.Keys(limits), quota.CompareKeys) {
		read = append(read, key+"×"+strconv.Itoa(limits[key]))
	}
	return strings.Join(read, " ")
}

func minutesRead(t views.AccountTotals) string {
	if t.MinutesAtCap == nil || t.MinutesAtLimit == nil {
		return "—"
	}
	return strconv.Itoa(*t.MinutesAtCap + *t.MinutesAtLimit)
}

func planRead(row views.AccountsRow) string {
	switch {
	case row.Plan.Price == nil:
		return cmpOrDash(row.PlanName)
	case row.Plan.All:
		return row.PlanName + row.Plan.Monthly()
	}
	return row.PlanName + " " + row.Plan.Monthly()
}

func againstRead(a views.Against) string {
	if a.Ratio == nil || a.Cost == nil {
		return "—"
	}
	return prose.Ratio(*a.Ratio) + " of " + a.Cost.GroupedDollars()
}

func cmpOrDash(said string) string {
	if said == "" {
		return "—"
	}
	return said
}

func weekUsedRead(m status.Moment, id string) string {
	for _, a := range m.Accounts {
		if a.ID != id {
			continue
		}
		if w, ok := a.Window(claude.WeekWindow); ok {
			return prose.Percent(w.Used)
		}
	}
	return ""
}

func runningRead(m status.Moment, am viewstest.AccountsMoment, id string) string {
	var ids []string
	for _, r := range views.RunningOn(views.RunningOf(m, views.ListLive{Running: am.Sessions, Stream: am.Stream}, views.HeldSessions{}), id) {
		ids = append(ids, status.ShownID(r.Session))
	}
	return strings.Join(ids, " ")
}

func latelyRead(sentences []views.Sentence) string {
	read := make([]string, len(sentences))
	for i, s := range sentences {
		read[i] = s.Full.String()
	}
	return strings.Join(read, " | ")
}

func TestAccountsGivesEachFigureWantedAtEachHardMoment(t *testing.T) {
	for _, am := range viewstest.AccountsMoments() {
		t.Run(am.Name, func(t *testing.T) {
			page, m := accountsAt(am)
			got := pageFigures(page)
			for name, want := range am.Page {
				if got[name] != want {
					t.Errorf("the page's %s is %q, want %q", name, got[name], want)
				}
			}
			for _, id := range slices.Sorted(maps.Keys(am.Want)) {
				got := rowFigures(t, am, page, m, id)
				for _, name := range slices.Sorted(maps.Keys(am.Want[id])) {
					if want := am.Want[id][name]; got[name] != want {
						t.Errorf("%q's %s is %q, want %q", id, name, got[name], want)
					}
				}
			}
		})
	}
}
