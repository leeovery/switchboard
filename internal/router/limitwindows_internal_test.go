package router

import (
	"cmp"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// reachingEach is a limit reached in each window given till it resets, where
// that's known, the account having room again at until, zero where the answer
// doesn't say.
func reachingEach(until time.Time, windows ...quota.Window) quota.Outcome {
	reached := quota.Outcome{Verdict: quota.LimitReached, LimitedUntil: until, Resets: make(map[string]time.Time)}
	for _, w := range windows {
		reached.Rejected = append(reached.Rejected, w.Key)
		if !w.ResetsAt.IsZero() {
			reached.Resets[w.Key] = w.ResetsAt
		}
	}
	return reached
}

// eachTill is a limit reached in the windows resets gives, by key, till each
// resets, the account having room again as the last does.
func eachTill(resets map[string]time.Time) quota.Outcome {
	windows := make([]quota.Window, 0, len(resets))
	var last time.Time
	for _, key := range slices.Sorted(maps.Keys(resets)) {
		windows = append(windows, quota.Window{Key: key, ResetsAt: resets[key]})
		last = score.Later(last, resets[key])
	}
	return reachingEach(last, windows...)
}

// A 429 to a Fable request names side's session, back in an hour, and its
// Fable week, back in five days, which is its overall reset.
func TestALimitInSeveralWindowsLiftsOffEachRequestAsTheWindowsThatCountItReset(t *testing.T) {
	clock := &testClock{now: start}
	r := outRouterAt(t, clock.read, testTokens, nil, nil)
	workOut := spent("7d", 6*day)
	sideOut := []quota.Window{spent("5h", time.Hour), used("7d", 0.5, 3*day), spent("7d_oi", 5*day)}
	readWindows(r, map[string][]quota.Window{"work": {workOut}, "side": {used("5h", 0.5, time.Hour), used("7d", 0.5, 3*day), used("7d_oi", 0.5, 5*day)}})
	upstream := answering(r, map[string]answer{"work": atLimit(workOut), "side": atLimit(sideOut...)})
	ask := func(session, model string) *http.Response {
		return routeAsking(t.Context(), r, session, `{"model":"`+model+`","max_tokens":1}`).Result()
	}
	if resp := ask("fable", fable); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("the Fable request was answered %d, want 429", resp.StatusCode)
	}

	// An Opus request, which the Fable week doesn't count, is told of the hour.
	checkTold(t, routeAsking(t.Context(), r, "opus", `{"model":"`+opus+`","max_tokens":1}`), limitTold{claim: "five_hour", reset: start.Add(time.Hour)})
	checkSideLimit(t, r, status.Limit{ID: 1, Windows: []string{"5h", "7d_oi"}, Until: start.Add(5 * day), Resets: map[string]time.Time{"5h": start.Add(time.Hour)}}, start.Add(time.Hour))

	upstream.answers[sideToken] = []answer{served}
	for _, step := range []struct {
		name    string
		after   time.Duration
		model   string
		want    []string
		limited status.Limit
	}{
		{
			name: "Opus just before the session resets, to its client's", after: time.Hour - time.Second, model: opus, want: []string{"work"},
			limited: status.Limit{ID: 1, Windows: []string{"5h", "7d_oi"}, Until: start.Add(5 * day), Resets: map[string]time.Time{"5h": start.Add(time.Hour)}},
		},
		{
			name: "Opus as the session resets", after: time.Hour, model: opus, want: []string{"side"},
			limited: status.Limit{ID: 1, Windows: []string{"7d_oi"}, Until: start.Add(5 * day)},
		},
		{
			name: "Fable, till its week resets", after: 2 * time.Hour, model: fable, want: []string{"work"},
			limited: status.Limit{ID: 1, Windows: []string{"7d_oi"}, Until: start.Add(5 * day)},
		},
	} {
		clock.now = start.Add(step.after)
		before := len(upstream.sent())

		ask(step.name, step.model)

		if got := upstream.sent()[before:]; !slices.Equal(got, step.want) {
			t.Errorf("%s: the request went out on %q, want %q", step.name, got, step.want)
		}
		if side, _ := r.Status().Account("side"); !reflect.DeepEqual(side.Limit, step.limited) {
			t.Errorf("%s: side's limit = %+v, want %+v", step.name, side.Limit, step.limited)
		}
	}
}

// checkSideLimit checks that the status document gives side the limit want,
// and has it back at back.
func checkSideLimit(t *testing.T, r *Router, want status.Limit, back time.Time) {
	t.Helper()
	doc := r.Status()
	if side, _ := doc.Account("side"); !reflect.DeepEqual(side.Limit, want) {
		t.Errorf("side's limit = %+v, want %+v", side.Limit, want)
	}
	i := slices.IndexFunc(doc.At(doc.GeneratedAt, claude.Policy()).Accounts, func(a status.AccountNow) bool { return a.ID == "side" })
	if got := doc.At(doc.GeneratedAt, claude.Policy()).Accounts[i].Back; !got.Equal(back) {
		t.Errorf("side is back at %v, want %v, with room for Opus", got, back)
	}
}

func TestWhenALimitLiftsOffEachWindowItNames(t *testing.T) {
	session, week, fableWeek := spent("5h", time.Hour), spent("7d", 3*day), spent("7d_oi", 5*day)
	tests := []struct {
		name    string
		reached quota.Outcome
		// resetByHand has the week reset by hand since the request was sent.
		resetByHand bool
		want        status.Limit
	}{
		{
			name:    "each as it resets, the last with the overall reset",
			reached: reachingEach(fableWeek.ResetsAt, session, week, fableWeek),
			want:    status.Limit{Windows: []string{"5h", "7d", "7d_oi"}, Until: fableWeek.ResetsAt, Resets: map[string]time.Time{"5h": session.ResetsAt, "7d": week.ResetsAt}},
		},
		{
			name:    "one whose reset isn't given, with the overall reset",
			reached: reachingEach(fableWeek.ResetsAt, session, unresetting(fableWeek)),
			want:    status.Limit{Windows: []string{"5h", "7d_oi"}, Until: fableWeek.ResetsAt, Resets: map[string]time.Time{"5h": session.ResetsAt}},
		},
		{
			name:    "past the overall reset, where one resets after it",
			reached: reachingEach(session.ResetsAt, session, week),
			want:    status.Limit{Windows: []string{"5h", "7d"}, Until: week.ResetsAt, Resets: map[string]time.Time{"5h": session.ResetsAt}},
		},
		{
			name:    "all with the overall reset, where it comes after each",
			reached: reachingEach(fableWeek.ResetsAt, session, week),
			want:    status.Limit{Windows: []string{"5h", "7d"}, Until: fableWeek.ResetsAt},
		},
		{
			name:    "five minutes on, one whose reset is a moment past",
			reached: reachingEach(fableWeek.ResetsAt, spent("5h", -2*time.Second), week, fableWeek),
			want:    status.Limit{Windows: []string{"5h", "7d", "7d_oi"}, Until: fableWeek.ResetsAt, Resets: map[string]time.Time{"5h": start.Add(5 * time.Minute), "7d": week.ResetsAt}},
		},
		{
			name:    "five minutes on, one whose reset is a moment past, beside one that resets sooner than that",
			reached: reachingEach(start.Add(time.Minute), spent("5h", 0), spent("7d", time.Minute)),
			want:    status.Limit{Windows: []string{"5h", "7d"}, Until: start.Add(5 * time.Minute), Resets: map[string]time.Time{"7d": start.Add(time.Minute)}},
		},
		{
			name:        "but one reset by hand since the request was sent, the overall reset among it",
			reached:     reachingEach(week.ResetsAt, session, week),
			resetByHand: true,
			want:        status.Limit{Windows: []string{"5h"}, Until: session.ResetsAt},
		},
		{
			name:    "all five minutes on, where the answer gives no reset",
			reached: reachingEach(time.Time{}, unresetting(session), unresetting(week)),
			want:    status.Limit{Windows: []string{"5h", "7d"}, Until: start.Add(5 * time.Minute)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestState(&testClock{now: start})
			s.record("work", []quota.Window{used("5h", 0.9, time.Hour), used("7d", 0.9, 3*day), used("7d_oi", 0.9, 5*day)}, s.mark())
			sent := s.mark()
			if tt.resetByHand {
				s.record("work", []quota.Window{used("7d", 0.01, 3*day)}, s.mark())
			}

			if _, ok := s.reachLimit("work", tt.reached, sent); !ok {
				t.Fatal("reachLimit() reports no limit")
			}

			work, _ := s.document().Account("work")
			tt.want.ID = 1
			if !reflect.DeepEqual(work.Limit, tt.want) {
				t.Errorf("work's limit = %+v, want %+v", work.Limit, tt.want)
			}
		})
	}
}

// A limit's session, reached again once it has reset, is another limit's: the
// first, though its Fable week holds on, let the session go.
func TestAWindowReachedAgainOnceALimitLiftedOffItIsAnotherLimits(t *testing.T) {
	clock := &testClock{now: start}
	s := newTestState(clock)
	s.record("work", []quota.Window{used("5h", 0.9, time.Hour), used("7d_oi", 0.9, 5*day)}, s.mark())
	s.reachLimit("work", reachingEach(start.Add(5*day), spent("5h", time.Hour), spent("7d_oi", 5*day)), s.mark())

	clock.now = start.Add(time.Hour - time.Second)
	if got, _ := s.reachLimit("work", reachingEach(start.Add(5*day), spent("5h", time.Hour), spent("7d_oi", 5*day)), s.mark()); got.Limit != 1 || !got.Again {
		t.Errorf("reached before the session resets, the limit is %+v, want the first reached again", got)
	}
	clock.now = start.Add(time.Hour - time.Millisecond)
	if got, _ := s.reachLimit("work", reachingEach(start.Add(5*day), spent("7d_oi", 5*day)), s.mark()); got.Limit != 1 || !got.Again {
		t.Errorf("reached in the Fable week alone, the limit is %+v, want the first reached again", got)
	}
	clock.now = start.Add(3 * time.Hour)
	if got, _ := s.reachLimit("work", reachingEach(start.Add(6*time.Hour), spent("5h", 6*time.Hour)), s.mark()); got.Limit != 2 || got.Again {
		t.Errorf("reached once the session has reset, the limit is %+v, want a second", got)
	}
	clock.now = start.Add(4 * time.Hour)
	if got, _ := s.reachLimit("work", reachingEach(start.Add(5*day), spent("7d_oi", 5*day)), s.mark()); got.Limit != 1 || !got.Again {
		t.Errorf("reached in the Fable week, which the first holds still, the limit is %+v, want the first reached again", got)
	}
}

// An answer naming a limit's session alone says nothing of its Fable week,
// which the limit holds on, whatever becomes of the session.
func TestALimitReachedAgainInItsSessionAloneHoldsItsFableWeekStill(t *testing.T) {
	fresh, stillSpent := used("5h", 0.01, 6*time.Hour), spent("7d_oi", 5*day)
	tests := []struct {
		name string
		// read is work's windows as read after since, if any, and lifted
		// whether that tells of the limit lifting.
		after  time.Duration
		read   []quota.Window
		lifted bool
		// reached are the windows reached next, at next, two hours on where
		// it's zero, and want whether they're that limit reached again.
		next    time.Duration
		reached []quota.Window
		want    bool
	}{
		{name: "as its session has reset", reached: []quota.Window{stillSpent}, want: true},
		{name: "read since its session reset", after: 90 * time.Minute, read: []quota.Window{fresh, stillSpent}, reached: []quota.Window{stillSpent}, want: true},
		{name: "its session reset by hand", after: time.Minute, read: []quota.Window{fresh, stillSpent}, reached: []quota.Window{stillSpent}, want: true},
		{
			name: "its session reset by hand, then reached again before it would have reset", after: time.Minute, read: []quota.Window{fresh, stillSpent},
			next: 30 * time.Minute, reached: []quota.Window{spent("5h", 6*time.Hour)},
		},
		{
			name: "both reset by hand", after: time.Minute, read: []quota.Window{fresh, used("7d_oi", 0.01, 7*day)}, lifted: true,
			reached: []quota.Window{spent("7d_oi", 7*day)},
		},
		{
			name: "both reset by hand, its session having reset", after: 90 * time.Minute, read: []quota.Window{fresh, used("7d_oi", 0.01, 7*day)}, lifted: true,
			reached: []quota.Window{spent("7d_oi", 7*day)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: start}
			s := newTestState(clock)
			s.record("work", []quota.Window{used("5h", 0.9, time.Hour), used("7d_oi", 0.9, 5*day)}, s.mark())
			s.reachLimit("work", reachingEach(start.Add(5*day), spent("5h", time.Hour), stillSpent), s.mark())
			s.reachLimit("work", reachingEach(start.Add(time.Hour), spent("5h", time.Hour)), s.mark())
			if tt.read != nil {
				clock.now = start.Add(tt.after)
				if got := slices.Contains(s.record("work", tt.read, s.mark()), LimitLifted{Account: "work", Limit: 1}); got != tt.lifted {
					t.Errorf("the reading tells of the limit lifting: %v, want %v", got, tt.lifted)
				}
			}
			clock.now = start.Add(cmp.Or(tt.next, 2*time.Hour))

			got, _ := s.reachLimit("work", reachingEach(tt.reached[0].ResetsAt, tt.reached...), s.mark())

			if again := got.Limit == 1 && got.Again; again != tt.want {
				t.Errorf("reached next, the limit is %+v, want it the first reached again: %v", got, tt.want)
			}
		})
	}
}

// The upstream's latest word on a window takes the place of the one before,
// where it gives no reset of the window's own too.
func TestALimitReachedAgainHoldsAWindowTillItsLatestReset(t *testing.T) {
	clock := &testClock{now: start}
	s := newTestState(clock)
	s.reachLimit("work", eachTill(map[string]time.Time{"5h": start.Add(time.Hour), "7d_oi": start.Add(5 * day)}), s.mark())
	s.limit("work", []string{"5h"}, start.Add(3*time.Hour), s.mark())

	clock.now = start.Add(2 * time.Hour)
	if got, _ := s.limit("work", []string{"5h"}, start.Add(3*time.Hour), s.mark()); got.Limit != 1 || !got.Again {
		t.Errorf("reached past the session's first reset and before its latest, the limit is %+v, want the first reached again", got)
	}

	// Its latest word brings the session's reset sooner.
	s.limit("work", []string{"5h"}, start.Add(150*time.Minute), s.mark())
	clock.now = start.Add(150 * time.Minute)
	if got, _ := s.limit("work", []string{"5h"}, start.Add(8*time.Hour), s.mark()); got.Limit != 2 || got.Again {
		t.Errorf("reached past the session's latest reset, brought sooner, the limit is %+v, want a second", got)
	}
}

func TestALimitInSeveralWindowsLiftedByHandLifts(t *testing.T) {
	reset := []quota.Window{used("5h", 0.01, 6*time.Hour), used("7d_oi", 0.01, 7*day)}
	spentAgain := []quota.Window{spent("5h", 6*time.Hour), used("7d_oi", 0.01, 7*day)}
	tests := []struct {
		name  string
		after time.Duration
		read  []quota.Window
		want  bool
	}{
		{name: "both read with room", after: time.Minute, read: reset, want: true},
		{name: "one read with room, the other holding still", after: time.Minute, read: reset[:1]},
		{name: "the Fable week read with room, the session spent again since it reset", after: 2 * time.Hour, read: spentAgain, want: true},
		{name: "the session read with room as it reset, the Fable week holding still", after: 2 * time.Hour, read: reset[:1]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: start}
			s := newTestState(clock)
			s.record("work", []quota.Window{used("5h", 0.9, time.Hour), used("7d_oi", 0.9, 5*day)}, s.mark())
			s.reachLimit("work", reachingEach(start.Add(5*day), spent("5h", time.Hour), spent("7d_oi", 5*day)), s.mark())
			clock.now = start.Add(tt.after)

			lifted := s.record("work", tt.read, s.mark())

			if got := slices.Contains(lifted, LimitLifted{Account: "work", Limit: 1}); got != tt.want {
				t.Errorf("the reading tells of %+v, want the limit lifted: %v", lifted, tt.want)
			}
		})
	}
}

// The notification counts its own limit alone: the account is back once it
// lifts off the windows every model shares.
func TestALimitsNotificationSaysTheAccountIsBackOnceItTakesRequestsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newNotifying(t, config.Notifications{Limits: true})
		h.read("2", h.session(1, 3*time.Hour), h.fableWeek(1, 4*day))
		h.start()
		reached := quota.Outcome{
			Verdict: quota.LimitReached, Rejected: []string{"5h", "7d_oi"}, LimitedUntil: h.began.Add(4 * day),
			Resets: map[string]time.Time{"5h": h.began.Add(3 * time.Hour), "7d_oi": h.began.Add(4 * day)},
		}

		for range 2 {
			news, _ := h.state.reachLimit("2", reached, h.state.mark())
			h.hear(news)
		}
		h.after(gatherFor)

		h.expect("2 · two hit its 5-hour and Fable week limits, back at Sat 03:00")
	})
}
