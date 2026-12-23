package views_test

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

const (
	aSecondBefore  = "a week at its limit at 20:59:59, a second before it resets"
	beforeTheRead  = "a week reset at 21:00, at 21:00:01, before the router reads it again"
	onceItsReFiled = "a week reset at 21:00, reread at 21:00:30, the reset filed"
	rereadUnfiled  = "a week reset at 21:00, reread at 21:00:30, the days read before it"
)

func accountsMoment(t *testing.T, name string) viewstest.AccountsMoment {
	t.Helper()
	for _, am := range viewstest.AccountsMoments() {
		if am.Name == name {
			return am
		}
	}
	t.Fatalf("no moment %q", name)
	return viewstest.AccountsMoment{}
}

func weeksSaid(page views.AccountsPage) string {
	var said []string
	for _, row := range append(page.Rows, page.All) {
		said = append(said, fmt.Sprintf("%s: left %s, ran out %q, peaks %s, %s", row.Totals.Account,
			shareRead(row.WeekLeft), row.RanOut, peaksRead(row.Peaks), factsRead(row.Facts(weeksJudged))))
	}
	return strings.Join(said, "\n")
}

func TestAWeekResetBeforeTheRereadChangesItsWeeksAsFiled(t *testing.T) {
	before, _ := accountsAt(accountsMoment(t, aSecondBefore))
	unread, _ := accountsAt(accountsMoment(t, beforeTheRead))
	reread, _ := accountsAt(accountsMoment(t, rereadUnfiled))
	filed, _ := accountsAt(accountsMoment(t, onceItsReFiled))

	if got, want := weeksSaid(unread), weeksSaid(filed); got != want {
		t.Errorf("before the reread, the weeks say\n%s\nwant them as once the reset is filed\n%s", got, want)
	}
	if got, want := weeksSaid(reread), weeksSaid(filed); got != want {
		t.Errorf("reread before the days file the reset, the weeks say\n%s\nwant them as once it's filed\n%s", got, want)
	}
	if got, was := weeksSaid(unread), weeksSaid(before); got == was {
		t.Errorf("at 21:00:01, the weeks say as at 20:59:59\n%s\nwant them changed by the reset", got)
	}
}

func TestAWeekResetTheDaysHoldIsntCountedTwice(t *testing.T) {
	filed := accountsMoment(t, onceItsReFiled)
	want, _ := accountsAt(filed)
	for _, used := range []float64{1, 0.9} {
		stale := weekReadAs(accountsMoment(t, beforeTheRead), "work", used)
		stale.Days = filed.Days
		got, _ := accountsAt(stale)
		if weeksSaid(got) != weeksSaid(want) {
			t.Errorf("with the reset filed, its document read before it at %v, the weeks say\n%s\nwant\n%s", used, weeksSaid(got), weeksSaid(want))
		}
	}
}

// Claude gives a reset to the second or so, so the run it reads starts a little
// off the one filed.
func TestARereadWeekStartingOffTheFiledResetIsCountedOnce(t *testing.T) {
	want, _ := accountsAt(accountsMoment(t, onceItsReFiled))
	for _, name := range []string{onceItsReFiled, rereadUnfiled} {
		for _, off := range []time.Duration{-90 * time.Second, 90 * time.Second} {
			got, _ := accountsAt(weekResetsOff(accountsMoment(t, name), "work", off))
			if weeksSaid(got) != weeksSaid(want) {
				t.Errorf("%s, the week starting %v off, the weeks say\n%s\nwant\n%s", name, off, weeksSaid(got), weeksSaid(want))
			}
		}
	}
}

func TestAFiledResetWithUseReadSinceIsntCountedAgainAtARunStartingAfterTheRead(t *testing.T) {
	am := weekRisenToday(weekReadAs(weekResetsOff(accountsMoment(t, onceItsReFiled), "work", 90*time.Second), "work", 0.02), "work", 0.02)
	page, _ := accountsAt(am)
	if got := shareRead(rowOf(t, page, "work").WeekLeft); got != "0%" {
		t.Errorf("read at %v, the week starting 21:01:30, work's week had %s left as it reset, want 0%%", am.Now.Format(time.TimeOnly), got)
	}
}

func weekRisenToday(am viewstest.AccountsMoment, id string, more float64) viewstest.AccountsMoment {
	days := slices.Clone(am.Days)
	today := &days[len(days)-1]
	today.Accounts = slices.Clone(today.Accounts)
	for j, a := range today.Accounts {
		if a.Account == id {
			today.Accounts[j].Rise = maps.Clone(a.Rise)
			today.Accounts[j].Rise[claude.WeekWindow] += more
		}
	}
	am.Days = days
	return am
}

func TestAPageBuiltAfterItsDaysWereReadFoldsAResetSinceAsOneBuiltAsTheyLanded(t *testing.T) {
	am := accountsMoment(t, rereadUnfiled)
	want, _ := accountsAt(accountsMoment(t, onceItsReFiled))
	got := pastOf(am).Since(nil, am.Now).Accounts(am.Period).At(am.Doc.At(am.Now, claude.Policy()))
	if weeksSaid(got) != weeksSaid(want) {
		t.Errorf("built at %v of days read at %v, the weeks say\n%s\nwant them as once the reset is filed\n%s",
			am.Now.Format(time.TimeOnly), am.DaysRead.Format(time.TimeOnly), weeksSaid(got), weeksSaid(want))
	}
}

func weekResetsOff(am viewstest.AccountsMoment, id string, off time.Duration) viewstest.AccountsMoment {
	am.Doc.Accounts = slices.Clone(am.Doc.Accounts)
	for i, a := range am.Doc.Accounts {
		if a.ID != id {
			continue
		}
		windows := slices.Clone(a.Windows)
		for j := range windows {
			if windows[j].Key == claude.WeekWindow {
				windows[j].ResetsAt = windows[j].ResetsAt.Add(off)
			}
		}
		am.Doc.Accounts[i].Windows = windows
	}
	return am
}

func TestAWeekResetBeforeTheRereadClosesAtTheMostReadOfIt(t *testing.T) {
	tests := []struct {
		name string
		am   viewstest.AccountsMoment
		want string
	}{
		{name: "read at 90%, the days' highest 100%", am: weekReadAs(accountsMoment(t, beforeTheRead), "work", 0.9), want: "0%"},
		{name: "read at 100%, the days' highest 80%", am: weekHighestAtMost(accountsMoment(t, beforeTheRead), "work", "2026-09-29", 0.8), want: "0%"},
		{name: "reread at 50% of the next week, the days' highest 40%",
			am: weekHighestAtMost(weekReadAs(accountsMoment(t, rereadUnfiled), "work", 0.5), "work", "2026-09-29", 0.4), want: "60%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page, _ := accountsAt(tt.am)
			if got := shareRead(rowOf(t, page, "work").WeekLeft); got != tt.want {
				t.Errorf("work's week had %s left as it reset, want %s", got, tt.want)
			}
		})
	}
}

func TestAWeekResetBeforeTheRereadClosesAtTheMostReadInTheWeekItEnded(t *testing.T) {
	for _, from := range []string{"2026-08-10", "2026-09-14"} {
		am := weekReadAs(accountsMoment(t, beforeTheRead), "work", 0.4)
		am = weekHighestAtMost(withoutWeekResets(am, "work", from), "work", "2026-09-29", 0.4)
		page, _ := accountsAt(am)
		if got := shareRead(rowOf(t, page, "work").WeekLeft); got != "60%" {
			t.Errorf("work's resets from %s gone, its week had %s left as it reset, want 60%%, the 40%% read of it", from, got)
		}
	}
}

func withoutWeekResets(am viewstest.AccountsMoment, id, from string) viewstest.AccountsMoment {
	days := slices.Clone(am.Days)
	for i := range days {
		if days[i].Day < from {
			continue
		}
		days[i].Accounts = slices.Clone(days[i].Accounts)
		for j, a := range days[i].Accounts {
			if a.Account == id {
				days[i].Accounts[j].Resets = slices.DeleteFunc(slices.Clone(a.Resets), func(r ledger.Reset) bool { return r.Window == claude.WeekWindow })
			}
		}
	}
	am.Days = days
	return am
}

func TestAWeekResetBeforeTheRereadOfNothingReadIsntFoldedIn(t *testing.T) {
	am := weekHighestAtMost(weekReadAs(accountsMoment(t, beforeTheRead), "work", 0), "work", "2026-09-29", 0)
	built := views.NewPast(accountsIn(am), am.Days).Accounts(am.Period)
	if stood := built.At(am.Doc.At(am.Now, claude.Policy())); weeksSaid(stood) != weeksSaid(built) {
		t.Errorf("standing the page at a reset of nothing read, its weeks say\n%s\nwant them as built\n%s", weeksSaid(stood), weeksSaid(built))
	}
}

func TestAWeekBegunWithNoResetTheDaysHoldEndsNoneBeforeIt(t *testing.T) {
	for _, name := range []string{
		"a fresh install", "an account added part-way through the period",
		"a week lapsed before the one the router reads", "a week of no use before the one the router reads",
	} {
		t.Run(name, func(t *testing.T) {
			am := accountsMoment(t, name)
			built := builtOf(am)
			if stood := built.At(am.Doc.At(am.Now, claude.Policy())); weeksSaid(stood) != weeksSaid(built) {
				t.Errorf("standing the page, its weeks say\n%s\nwant them as built\n%s", weeksSaid(stood), weeksSaid(built))
			}
		})
	}
}

func weekReadAs(am viewstest.AccountsMoment, id string, used float64) viewstest.AccountsMoment {
	am.Doc.Accounts = slices.Clone(am.Doc.Accounts)
	for i, a := range am.Doc.Accounts {
		if a.ID != id {
			continue
		}
		windows := slices.Clone(a.Windows)
		for j := range windows {
			if windows[j].Key == claude.WeekWindow {
				windows[j].Utilization = used
			}
		}
		am.Doc.Accounts[i].Windows = windows
	}
	return am
}

func weekHighestAtMost(am viewstest.AccountsMoment, id, from string, most float64) viewstest.AccountsMoment {
	days := slices.Clone(am.Days)
	for i := range days {
		if days[i].Day < from {
			continue
		}
		days[i].Accounts = slices.Clone(days[i].Accounts)
		for j, a := range days[i].Accounts {
			if highest, ok := a.Highest[claude.WeekWindow]; ok && a.Account == id {
				days[i].Accounts[j].Highest = maps.Clone(a.Highest)
				days[i].Accounts[j].Highest[claude.WeekWindow] = min(highest, most)
			}
		}
	}
	am.Days = days
	return am
}

func TestStandingThePageAtAResetLeavesTheBuiltPageAndThePeriodAsTheyWere(t *testing.T) {
	am := accountsMoment(t, beforeTheRead)
	built := views.NewPast(accountsIn(am), am.Days).Accounts(am.Period)
	was := weeksSaid(built)
	stood := built.At(am.Doc.At(am.Now, claude.Policy()))

	if weeksSaid(built) != was {
		t.Errorf("standing the page changed the page it stood: its weeks say\n%s\nwant\n%s", weeksSaid(built), was)
	}
	if weeksSaid(stood) == was {
		t.Errorf("standing the page at the reset left its weeks as built\n%s", was)
	}
	for i, row := range stood.Rows {
		if !reflect.DeepEqual(row.Totals, built.Rows[i].Totals) || !reflect.DeepEqual(row.Plan, built.Rows[i].Plan) || !slices.Equal(row.Days, built.Rows[i].Days) {
			t.Errorf("row %d stood counts %+v, %+v and %v, want as built, %+v, %+v and %v", i,
				row.Totals, row.Plan, row.Days, built.Rows[i].Totals, built.Rows[i].Plan, built.Rows[i].Days)
		}
	}
}

func TestStandingThePageADayOnStandsItsWeeksFromOneCount(t *testing.T) {
	for _, tt := range []struct {
		moment string
		filed  bool
	}{{moment: aSecondBefore}, {moment: beforeTheRead, filed: true}} {
		am := accountsMoment(t, tt.moment)
		m := am.Doc.At(am.Now, claude.Policy())
		crossed := false
		for starts := time.Sunday; starts <= time.Saturday; starts++ {
			t.Run(fmt.Sprintf("%s, weeks from %s", tt.moment, starts), func(t *testing.T) {
				in := accountsIn(am)
				in.WeekStarts = starts
				fresh := views.NewPast(in, am.Days).Accounts(views.LengthTwelveMonths.Now())
				in.Now = am.Now.AddDate(0, 0, -1)
				built := views.NewPast(in, am.Days).Accounts(views.LengthTwelveMonths.Now())
				crossed = crossed || len(built.Weeks) != len(fresh.Weeks)
				stood := built.At(m)
				if stood.Reaches != fresh.Reaches || !slices.Equal(stood.Weeks, fresh.Weeks) || stood.ToCome != fresh.ToCome {
					t.Errorf("stood a day on, the page reaches over %d of the weeks %v, %d days to come; want %d of %v, %d, as built that day",
						stood.Reaches, stood.Weeks, stood.ToCome, fresh.Reaches, fresh.Weeks, fresh.ToCome)
				}
				for i, row := range append(stood.Rows, stood.All) {
					want := append(fresh.Rows, fresh.All)[i]
					if !slices.Equal(row.Days, want.Days) {
						t.Errorf("stood a day on, row %d's days are %v, want %v, as built that day", i, row.Days, want.Days)
					}
					if !tt.filed && !reflect.DeepEqual(row.Peaks, want.Peaks) {
						t.Errorf("stood a day on, row %d's peaks are %s, want %s, as built that day", i, peaksRead(row.Peaks), peaksRead(want.Peaks))
					}
				}
			})
		}
		if !crossed {
			t.Errorf("at %s, no day the week can start on drops the weeks held a day on: the test doesn't cross the edge", tt.moment)
		}
	}
}

func TestAResetOfAWindowButTheAccountsWeekLeavesThePageAsBuilt(t *testing.T) {
	am := accountsMoment(t, aSecondBefore)
	fable := quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 0.5, ResetsAt: am.Now.Add(-15 * time.Second)}
	am = withWindow(am, "work", fable)
	built := views.NewPast(accountsIn(am), am.Days).Accounts(am.Period)
	m := am.Doc.At(am.Now, claude.Policy())
	if filed := built.Unfiled(m); len(filed) > 0 {
		t.Errorf("standing the page at Fable's week reset files %q, want nothing filed", filed)
	}
	if stood := built.At(m); weeksSaid(stood) != weeksSaid(built) {
		t.Errorf("standing the page at Fable's week reset says its weeks\n%s\nwant them as built\n%s", weeksSaid(stood), weeksSaid(built))
	}

	reset := accountsMoment(t, beforeTheRead)
	page := views.NewPast(accountsIn(reset), reset.Days).Accounts(reset.Period)
	if filed, want := page.Unfiled(reset.Doc.At(reset.Now, claude.Policy())), []string{"work " + claude.WeekWindow}; !slices.Equal(filed, want) {
		t.Errorf("standing the page at work's week reset files %q, want %q", filed, want)
	}
}

func withWindow(am viewstest.AccountsMoment, id string, w quota.Window) viewstest.AccountsMoment {
	am.Doc.Accounts = slices.Clone(am.Doc.Accounts)
	for i, a := range am.Doc.Accounts {
		if a.ID == id {
			am.Doc.Accounts[i].Windows = append(slices.Clone(a.Windows), w)
		}
	}
	return am
}

func TestAPageStandsAlikeTillUntil(t *testing.T) {
	for _, am := range viewstest.AccountsMoments() {
		t.Run(am.Name, func(t *testing.T) {
			page := builtOf(am)
			m := am.Doc.At(am.Now, claude.Policy())
			until := page.Until(m)
			if !until.After(am.Now) {
				t.Fatalf("Accounts' page stands till %v, want after %v", until, am.Now)
			}
			stood := page.At(m)
			for _, at := range []time.Time{am.Now.Add(until.Sub(am.Now) / 2), until.Add(-time.Millisecond)} {
				later := am.Doc.At(at, claude.Policy())
				if got := page.At(later); weeksSaid(got) != weeksSaid(stood) {
					t.Errorf("at %v, before %v, Accounts' page stands\n%s\nwant as at %v\n%s", at, until, weeksSaid(got), am.Now, weeksSaid(stood))
				}
			}
		})
	}
	am := accountsMoment(t, aSecondBefore)
	page, m := builtOf(am), am.Doc.At(am.Now, claude.Policy())
	if until, want := page.Until(m), am.Now.Add(time.Second); !until.Equal(want) {
		t.Fatalf("a second before work's week resets, the page stands till %v, want %v", until, want)
	}
	if after := page.At(am.Doc.At(am.Now.Add(2*time.Second), claude.Policy())); weeksSaid(after) == weeksSaid(page.At(m)) {
		t.Errorf("past work's week's reset, the page stands as it did before it, want the week closed")
	}
}
