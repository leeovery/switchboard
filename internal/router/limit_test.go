package router_test

import (
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

func TestAnOverallRejectionBarsItsAccountUntilItsReset(t *testing.T) {
	r := newRouted(t)
	// A request can be rejected overall while every window reads with room.
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	reset := now.Add(30 * time.Minute)
	r.api.script(workToken, rejectedUntil(reset, session, weekOf(0.5, 24*time.Hour)))

	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Until: reset})
	if best := r.rt.Status().Best; best != "side" {
		t.Errorf("the best account is %q, want side: work is barred", best)
	}
	r.clock.advance(30*time.Minute - time.Second)
	if got := r.ask(t, "two", opus, ""); got != "side" {
		t.Errorf("a new session just before work's reset went to %s, want side", got)
	}
	r.clock.advance(time.Second)
	if got := r.ask(t, "three", opus, ""); got != "work" {
		t.Errorf("a new session at work's reset went to %s, want work again", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{})
}

func TestARejectionReadBelowTheUseLastReadBarsItsAccount(t *testing.T) {
	log := logstest.Capture(t)
	r := newRouted(t)
	nearlySpent := session
	nearlySpent.Utilization = 0.99
	r.readsAs(workToken, nearlySpent, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	// The 429 reads the session a little lower, but its request was sent later,
	// so it's the latest word.
	rejected := nearlySpent
	rejected.Utilization, rejected.Status = 0.98, quota.StatusRejected
	r.api.script(workToken, limitReached("You've hit your limit", rejected))

	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	if work, _ := r.rt.Status().Account("work"); !reflect.DeepEqual(asRead(work.Windows)[0], rejected) {
		t.Fatalf("work's session reads %+v, want %+v: the 429's reading", work.Windows[0], rejected)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Windows: []string{"5h"}, Until: session.ResetsAt})
	r.clock.advance(time.Minute)
	if got := r.ask(t, "two", opus, ""); got != "side" {
		t.Errorf("a new session went to %s, want side: work's session rejected it", got)
	}
	waitForLine(t, log, "level=WARN", `msg="limit reached"`, "account=work", "windows=5h", "until=")
	want := router.LimitReached{Account: "work", Windows: []string{"5h"}, Until: session.ResetsAt, Limit: 1}
	if got := r.events.heard(); len(got) == 0 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("events = %+v, want %+v first", got, want)
	}
}

func TestALimitThatDoesntSayForHowLongHoldsFiveMinutes(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	r.api.script(workToken, limitReached("You've hit your limit", session, weekOf(0.5, 24*time.Hour)))

	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Until: now.Add(5 * time.Minute)})
	r.clock.advance(5*time.Minute - time.Second)
	if got := r.ask(t, "two", opus, ""); got != "side" {
		t.Errorf("a new session just under five minutes on went to %s, want side", got)
	}
	r.clock.advance(time.Second)
	if got := r.ask(t, "three", opus, ""); got != "work" {
		t.Errorf("a new session five minutes on went to %s, want work again", got)
	}
}

func TestAReadingShowingRoomLiftsALimitEarly(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	shortSpent := quota.Window{Key: "5h", Label: "Session", Utilization: 1, ResetsAt: now.Add(30 * time.Minute), Status: quota.StatusRejected}
	r.api.script(workToken, rejectedUntil(now.Add(2*time.Hour), shortSpent, weekOf(0.5, 24*time.Hour)))
	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Windows: []string{"5h"}, Until: now.Add(2 * time.Hour)})

	// By then work's reading is stale, so it's probed.
	r.clock.advance(31 * time.Minute)
	fresh := quota.Window{Key: "5h", Label: "Session", Utilization: 0.01, ResetsAt: now.Add(5*time.Hour + 30*time.Minute), Status: quota.StatusAllowed}
	r.readsAs(workToken, fresh, weekOf(0.5, 24*time.Hour))
	if got := r.ask(t, "two", opus, ""); got != "work" {
		t.Errorf("once a probe read work's session afresh, a new session went to %s, want work", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{})
	checkLiftedAt(t, r, "work", 1, now.Add(31*time.Minute))
}

func TestALimitReachedAfterOneLiftedEarlyHolds(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	shortSpent := quota.Window{Key: "5h", Label: "Session", Utilization: 1, ResetsAt: now.Add(30 * time.Minute), Status: quota.StatusRejected}
	r.api.script(workToken, rejectedUntil(now.Add(2*time.Hour), shortSpent, weekOf(0.5, 24*time.Hour)))
	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	r.clock.advance(31 * time.Minute)
	fresh := quota.Window{Key: "5h", Label: "Session", Utilization: 0.01, ResetsAt: now.Add(5*time.Hour + 30*time.Minute), Status: quota.StatusAllowed}
	r.readsAs(workToken, fresh, weekOf(0.5, 24*time.Hour))
	if got := r.ask(t, "two", opus, ""); got != "work" {
		t.Fatalf("once a probe read work's session afresh, a new session went to %s, want work", got)
	}
	checkLiftedAt(t, r, "work", 1, now.Add(31*time.Minute))

	r.clock.advance(time.Minute)
	spentAgain := fresh
	spentAgain.Utilization, spentAgain.Status = 1, quota.StatusRejected
	r.api.script(workToken, rejectedUntil(spentAgain.ResetsAt, spentAgain, weekOf(0.5, 24*time.Hour)))
	if got := r.ask(t, "two", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it again", got)
	}
	held := status.Limit{ID: 2, Windows: []string{"5h"}, Until: spentAgain.ResetsAt}
	checkLimit(t, r.rt, "work", held)
	events := r.rt.Status().Events
	i := slices.IndexFunc(events, func(e status.Event) bool { return e.Kind == status.EventLimit && e.Limit == held.ID })
	if i < 0 || !events[i].Until.Equal(held.Until) {
		t.Fatalf("the status document's events are %+v, want limit 2's holding till %v", events, held.Until)
	}
}

func TestAnOlderLimitLiftsWhileALaterOneHolds(t *testing.T) {
	r := newRouted(t)
	fable := quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 0.5, ResetsAt: now.Add(72 * time.Hour), Status: quota.StatusAllowed}
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour), fable)
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	fableSpent := fable
	fableSpent.Utilization, fableSpent.Status = 1, quota.StatusRejected
	r.api.script(workToken, rejectedUntil(fableSpent.ResetsAt, fableSpent))
	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	r.clock.advance(time.Minute)
	sessionSpent := quota.Window{Key: "5h", Label: "Session", Utilization: 1, ResetsAt: now.Add(3 * time.Hour), Status: quota.StatusRejected}
	r.api.script(workToken, rejectedUntil(sessionSpent.ResetsAt, sessionSpent))
	if got := r.ask(t, "two", haiku, "work"); got != "side" {
		t.Fatalf("the request pinned to work went to %s last, want side, work having rejected it", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 2, Windows: []string{"5h"}, Until: sessionSpent.ResetsAt})

	r.clock.advance(time.Minute)
	r.readsAs(workToken, sessionSpent, weekOf(0.5, 24*time.Hour), quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 0.01, ResetsAt: now.Add(7 * 24 * time.Hour), Status: quota.StatusAllowed})
	if _, err := router.NewClient(serveControl(t, r.rt)).Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	checkLiftedAt(t, r, "work", 1, now.Add(2*time.Minute))
	checkLimit(t, r.rt, "work", status.Limit{ID: 2, Windows: []string{"5h"}, Until: sessionSpent.ResetsAt})
}

func TestAResetMadeByHandIsSeenOnceTheRouterRefreshes(t *testing.T) {
	keptReset := spentWeek()
	keptReset.Utilization, keptReset.Status = 0.01, quota.StatusAllowed
	tests := []struct {
		name string
		week quota.Window
	}{
		{name: "a new week begun", week: weekOf(0.01, 7*24*time.Hour)},
		{name: "the week's use dropped, its reset kept", week: keptReset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, client := limitedOnItsWeek(t)
			r.clock.advance(5 * time.Hour)
			checkLapsed(t, r.rt, "work")
			fresh := quota.Window{Key: "5h", Label: "Session", Utilization: 0.01, ResetsAt: now.Add(10 * time.Hour), Status: quota.StatusAllowed}
			r.readsAs(workToken, fresh, tt.week)

			if _, err := client.Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
				t.Fatalf("Refresh() error = %v", err)
			}
			checkLimit(t, r.rt, "work", status.Limit{})
			if got := r.ask(t, "two", opus, ""); got != "work" {
				t.Errorf("a new session went to %s, want work, its week reset", got)
			}
			if got := limitsReached(r.events.heard()); got != 1 {
				t.Errorf("%d limits reached, want 1: the probe's reading lifted it", got)
			}
		})
	}
}

func TestAResetMadeByHandJustAfterTheLimitIsSeenOnceTheRouterRefreshes(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	if got := r.ask(t, "one", opus, ""); got != "work" {
		t.Fatalf("the request went to %s, want work, its quota needing using first", got)
	}
	r.clock.advance(5 * time.Minute)
	r.api.script(workToken, limitReached("You've hit your weekly limit", session, spentWeek()))
	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	r.clock.advance(30 * time.Second)
	r.readsAs(workToken, session, weekOf(0.01, 7*24*time.Hour))

	if _, err := router.NewClient(serveControl(t, r.rt)).Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	checkLimit(t, r.rt, "work", status.Limit{})
	if got := r.ask(t, "two", opus, ""); got != "work" {
		t.Errorf("a new session went to %s, want work, its week reset", got)
	}
}

func TestALimitFromBeforeAResetMadeByHandIsPassedOver(t *testing.T) {
	log := logstest.Capture(t)
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	arrived, release := make(chan struct{}), make(chan struct{})
	r.api.script(workToken, func(w http.ResponseWriter, req *http.Request) {
		close(arrived)
		select {
		case <-release:
		case <-time.After(5 * time.Second):
			t.Error("the request sent before the reset was never let go")
		}
		limitReached("You've hit your limit", sessionSpent, weekOf(0.5, 24*time.Hour))(w, req)
	})
	answered := make(chan int, 1)
	client := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	t.Cleanup(client.CloseIdleConnections)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.proxy+"/v1/messages", strings.NewReader(messages))
		if err != nil {
			t.Error(err)
			answered <- 0
			return
		}
		req.Header = claudeCode(workToken)
		resp, err := client.Do(req)
		if err != nil {
			t.Error(err)
			answered <- 0
			return
		}
		_ = resp.Body.Close()
		answered <- resp.StatusCode
	}()
	<-arrived
	reset := session
	reset.Utilization = 0.02
	r.readsAs(workToken, reset, weekOf(0.5, 24*time.Hour))
	if got := r.ask(t, "two", opus, ""); got != "work" {
		t.Errorf("the request sent second went to %s, want work, its quota needing using first", got)
	}
	close(release)

	if got := <-answered; got != http.StatusOK {
		t.Errorf("the request sent first was answered %d, want 200, sent again on work since its reset", got)
	}
	if got := r.api.accounts(); !slices.Equal(got, []string{"work", "work", "work"}) {
		t.Errorf("the requests went out on %q, want work each time", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{})
	if work, _ := r.rt.Status().Account("work"); !slices.ContainsFunc(work.Windows, func(w quota.Window) bool {
		return w.Key == "5h" && w.Utilization == reset.Utilization && w.Status == quota.StatusAllowed
	}) {
		t.Errorf("work reads %+v, want its session as the reset left it: the 429 is from before", work.Windows)
	}
	if got := limitsReached(r.events.heard()); got != 0 {
		t.Errorf("%d limits reached, want none", got)
	}
	for _, want := range [][]string{
		{"level=INFO", `msg="limit from before a reset passed over"`, "account=work", "windows=5h"},
		{"level=INFO", "msg=replaying", "attempt=2", "from=work", "to=work", `why="was reset by hand"`},
	} {
		waitForLine(t, log, want...)
	}
}

func TestALimitReachedInNoWindowNamedLiftsOnceAProbeSinceIsTaken(t *testing.T) {
	tests := []struct {
		name      string
		admitted  bool
		wantLimit status.Limit
		// When the limit's event then ends, zero if it isn't lifted.
		liftedAt time.Time
	}{
		{name: "a probe answered with success", admitted: true, liftedAt: now.Add(2 * time.Minute)},
		{name: "a probe answered with the limit", wantLimit: status.Limit{ID: 1, Until: now.Add(2 * time.Hour)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouted(t)
			r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
			r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
			r.api.script(workToken, rejectedUntil(now.Add(2*time.Hour), session, weekOf(0.5, 24*time.Hour)))
			if got := r.ask(t, "one", opus, ""); got != "side" {
				t.Fatalf("the request went to %s last, want side, work having rejected it", got)
			}
			checkLimit(t, r.rt, "work", status.Limit{ID: 1, Until: now.Add(2 * time.Hour)})

			r.clock.advance(2 * time.Minute)
			r.prober.answer(workToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, weekOf(0.5, 24*time.Hour)}}, admitted: tt.admitted})
			probes := r.prober.probes(workToken)
			if _, err := router.NewClient(serveControl(t, r.rt)).Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
				t.Fatalf("Refresh() error = %v", err)
			}
			if r.prober.probes(workToken) == probes {
				t.Fatal("work wasn't probed, want it probed: it can take no request, and nothing has been read of it for longer than the refresh asks")
			}
			checkLimit(t, r.rt, "work", tt.wantLimit)
			checkLiftedAt(t, r, "work", 1, tt.liftedAt)
		})
	}
}

func TestALimitReachedInNoWindowNamedLiftsOnceARequestSentSinceIsTaken(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	until := now.Add(2 * time.Hour)
	r.api.script(workToken, rejectedUntil(until, session, weekOf(0.5, 24*time.Hour)))
	r.api.script(sideToken, rejectedUntil(until, session, weekOf(0.5, 5*24*time.Hour)))
	r.ask(t, "one", opus, "")
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Until: until})
	checkLimit(t, r.rt, "side", status.Limit{ID: 2, Until: until})

	// Counting a message's tokens spends no quota, so says nothing of the
	// limit.
	body := `{"model":"` + opus + `","messages":[{"role":"user","content":"hello"}]}`
	readAll(t, send(t, http.MethodPost, r.proxy+"/v1/messages/count_tokens", claudeCode(workToken), strings.NewReader(body)))
	if got := r.api.lastAccount(); got != "work" {
		t.Fatalf("counting tokens went to %s, want work, its client's", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Until: until})
	if got := r.ask(t, "two", opus, ""); got != "work" {
		t.Fatalf("the request went to %s, want work, its client's", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{})
	checkLimit(t, r.rt, "side", status.Limit{ID: 2, Until: until})
	checkLiftedAt(t, r, "work", 1, now)
	checkLiftedAt(t, r, "side", 2, time.Time{})
}

func TestALimitLiftedEarlyWhileItsCapHoldsEndsItsEventThen(t *testing.T) {
	r := newRouted(t, func(cfg *router.Config) { cfg.Accounts[0].Reserve = 0.1 })
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	shortSpent := quota.Window{Key: "5h", Label: "Session", Utilization: 1, ResetsAt: now.Add(30 * time.Minute), Status: quota.StatusRejected}
	r.api.script(workToken, rejectedUntil(now.Add(2*time.Hour), shortSpent, weekOf(0.5, 24*time.Hour)))
	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}

	r.clock.advance(31 * time.Minute)
	capped := quota.Window{Key: "5h", Label: "Session", Utilization: 0.95, ResetsAt: now.Add(5*time.Hour + 30*time.Minute), Status: quota.StatusAllowed}
	r.readsAs(workToken, capped, weekOf(0.5, 24*time.Hour))
	if _, err := router.NewClient(serveControl(t, r.rt)).Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if work, _ := r.rt.Status().Account("work"); !slices.Equal(work.AtReserve, []string{"5h"}) {
		t.Fatalf("work is at its reserve in %v, want its session's: its cap holds it back", work.AtReserve)
	}
	checkLimit(t, r.rt, "work", status.Limit{})
	checkLiftedAt(t, r, "work", 1, now.Add(31*time.Minute))
}

func TestAProbeAnsweredWithTheLimitKeepsItsBar(t *testing.T) {
	r, client := limitedOnItsWeek(t)
	r.clock.advance(5 * time.Hour)
	checkLapsed(t, r.rt, "work")
	fresh := quota.Window{Key: "5h", Label: "Session", Utilization: 0, ResetsAt: now.Add(10 * time.Hour), Status: quota.StatusAllowed}
	r.readsAs(workToken, fresh, spentWeek())
	probes := r.prober.probes(workToken)

	if _, err := client.Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if r.prober.probes(workToken) == probes {
		t.Fatal("work wasn't probed, want it probed: its limit holds back every request, so its session lapsing doesn't stop a probe")
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Windows: []string{"7d"}, Until: spentWeek().ResetsAt})
	if got := r.ask(t, "two", opus, ""); got != "side" {
		t.Errorf("a new session went to %s, want side: work's week is still spent", got)
	}
	if got := limitsReached(r.events.heard()); got != 1 {
		t.Errorf("%d limits reached, want 1: a probe reading the limit is no news", got)
	}
}

func limitedOnItsWeek(t *testing.T) (*routed, *router.Client) {
	t.Helper()
	r := newRouted(t)
	r.readsAs(workToken, session, weekOf(0.5, 24*time.Hour))
	r.readsAs(sideToken, session, weekOf(0.5, 5*24*time.Hour))
	r.api.script(workToken, limitReached("You've hit your weekly limit", session, spentWeek()))
	if got := r.ask(t, "one", opus, ""); got != "side" {
		t.Fatalf("the request went to %s last, want side, work having rejected it", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Windows: []string{"7d"}, Until: spentWeek().ResetsAt})
	return r, router.NewClient(serveControl(t, r.rt))
}

func spentWeek() quota.Window {
	w := weekOf(1, 24*time.Hour)
	w.Status = quota.StatusRejected
	return w
}

func limitsReached(events []router.Event) int {
	n := 0
	for _, e := range events {
		if _, ok := e.(router.LimitReached); ok {
			n++
		}
	}
	return n
}

func TestAWindowRejectedWithoutItsUseBarsTheRequestsItCountsAlone(t *testing.T) {
	r := newRouted(t)
	models := map[string][]string{"5h": {haiku, fable}, "7d": {haiku, fable}, "7d_oi": {fable}}
	for token, left := range map[string]time.Duration{workToken: 24 * time.Hour, sideToken: 5 * 24 * time.Hour} {
		windows := []quota.Window{session, weekOf(0.5, left), fableWeek}
		r.prober.answer(token, probeResult{usage: quota.Usage{Windows: windows}, models: models})
		r.api.set(token, windows...)
	}
	reset := now.Add(48 * time.Hour)
	r.api.script(workToken, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Anthropic-Ratelimit-Unified-7d_oi-Status", "rejected")
		w.Header().Set("Anthropic-Ratelimit-Unified-7d_oi-Reset", strconv.FormatInt(reset.Unix(), 10))
		limitReached("You've hit your Fable limit", session, weekOf(0.5, 24*time.Hour))(w, req)
	})

	if got := r.ask(t, "writing", fable, ""); got != "side" {
		t.Fatalf("the Fable request went to %s last, want side, work having rejected it", got)
	}
	checkLimit(t, r.rt, "work", status.Limit{ID: 1, Windows: []string{"7d_oi"}, Until: reset})
	if got := r.ask(t, "titling", haiku, ""); got != "work" {
		t.Errorf("a Haiku session went to %s, want work: its Fable week doesn't count Haiku", got)
	}
	if got := r.ask(t, "drafting", fable, ""); got != "side" {
		t.Errorf("another Fable session went to %s, want side: work's Fable week rejected Fable", got)
	}
}

func rejectedUntil(until time.Time, windows ...quota.Window) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Anthropic-Ratelimit-Unified-Reset", strconv.FormatInt(until.Unix(), 10))
		limitReached("You've hit your limit", windows...)(w, r)
	}
}

func checkLapsed(t *testing.T, rt *router.Router, id string) {
	t.Helper()
	if got, _ := rt.Status().Account(id); !slices.Contains(got.Lapsed, "5h") {
		t.Fatalf("%s's lapsed windows are %q, want its session among them", id, got.Lapsed)
	}
}

// If at is zero, it checks that no such lifting was told.
func checkLiftedAt(t *testing.T, r *routed, id string, limit int, at time.Time) {
	t.Helper()
	lifted := router.LimitLifted{Account: id, Limit: limit}
	told := slices.IndexFunc(r.events.heard(), func(e router.Event) bool { return e == router.Event(lifted) })
	if at.IsZero() {
		if told >= 0 {
			t.Errorf("the router told of %+v, want it not lifted early", lifted)
		}
		return
	}
	if told < 0 {
		t.Errorf("the router told of no %+v, want it lifted early", lifted)
	}
	i := slices.IndexFunc(r.rt.Status().Events, func(e status.Event) bool { return e.Kind == status.EventLimit && e.Limit == limit })
	if i < 0 {
		t.Fatalf("the status document has no event of limit %d", limit)
	}
	if got := r.rt.Status().Events[i].Until; !got.Equal(at) {
		t.Errorf("limit %d's event holds till %v, want %v, as it lifted", limit, got, at)
	}
}

func checkLimit(t *testing.T, rt *router.Router, id string, want status.Limit) {
	t.Helper()
	if got, _ := rt.Status().Account(id); !reflect.DeepEqual(got.Limit, want) {
		t.Errorf("%s's limit = %+v, want %+v", id, got.Limit, want)
	}
}
