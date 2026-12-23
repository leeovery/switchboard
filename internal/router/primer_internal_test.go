package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

// daytime is the day the tests prime over. Work, the first account with a
// token, is primed just after 04:10, and side just after 06:40.
var daytime = config.Prime{Day: config.Day{Start: 8 * time.Hour, End: 23 * time.Hour}}

// local is the tests' local time zone: an hour east of UTC.
var local = time.FixedZone("UTC+1", 60*60)

// onDay is a time on the given day of September 2026, in local time.
func onDay(day, hour, minute int) time.Time {
	return time.Date(2026, time.September, 27+day, hour, minute, 0, 0, local)
}

// afterResets is t moved on by the few seconds a prime waits after each of n
// resets, or slots.
func afterResets(t time.Time, n int) time.Time {
	return t.Add(time.Duration(n) * 5 * time.Second)
}

func TestTheRouterPrimesEachAccountThroughTheDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newBubbleClock(onDay(1, 0, 0))
		upstream := newWindowsUpstream(clock)
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		stop := startPriming(r)
		defer stop()

		time.Sleep(29 * time.Hour)
		synctest.Wait()
		// Each prime goes out a few seconds after its slot or the reset
		// before, and starts its window at the ten-minute mark it falls in,
		// as the upstream does, so the resets keep to their marks.
		want := map[string][]time.Time{
			workToken: {afterResets(onDay(1, 4, 10), 1), afterResets(onDay(1, 9, 10), 1), afterResets(onDay(1, 14, 10), 1), afterResets(onDay(1, 19, 10), 1), afterResets(onDay(2, 4, 10), 1)},
			sideToken: {afterResets(onDay(1, 6, 40), 1), afterResets(onDay(1, 11, 40), 1), afterResets(onDay(1, 16, 40), 1), afterResets(onDay(1, 21, 40), 1)},
		}
		if got := upstream.probes(); !reflect.DeepEqual(got, want) {
			t.Errorf("primed at\n%v\nwant each at its slot, just after each reset through the day, and none once it ends till the next day's slot\n%v", got, want)
		}
	})
}

func TestAnAccountWhoseWindowRunsAtItsSlotIsPrimedAsItResets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newBubbleClock(onDay(1, 1, 0))
		upstream := newWindowsUpstream(clock)
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		// Work's session runs from a late night till 06:00.
		r.state.record("work", []quota.Window{{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: onDay(1, 6, 0)}, week}, r.state.mark())
		stop := startPriming(r)
		defer stop()

		time.Sleep(6 * time.Hour)
		synctest.Wait()
		want := map[string][]time.Time{workToken: {afterResets(onDay(1, 6, 0), 1)}, sideToken: {afterResets(onDay(1, 6, 40), 1)}}
		if got := upstream.probes(); !reflect.DeepEqual(got, want) {
			t.Errorf("primed at %v, want %v: work's session was running at its slot, 04:10, so it's primed just after that resets", got, want)
		}
	})
}

func TestAPrimeMissedWhileTheMacSleptGoesOutAsItWakes(t *testing.T) {
	tests := []struct {
		name string
		// sleep is how long the Mac sleeps, from 03:00.
		sleep time.Duration
		want  map[string][]time.Time
	}{
		{
			name:  "waking before the day ends",
			sleep: 6 * time.Hour,
			want:  map[string][]time.Time{workToken: {onDay(1, 9, 1)}, sideToken: {onDay(1, 9, 1)}},
		},
		{
			name:  "waking once the day has ended",
			sleep: 20*time.Hour + 30*time.Minute,
			want:  map[string][]time.Time{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				clock := newBubbleClock(onDay(1, 3, 0))
				upstream := newWindowsUpstream(clock)
				r := newPrimingRouter(t, clock.read, upstream, daytime)
				stop := startPriming(r)
				defer stop()
				synctest.Wait()

				clock.sleep(tt.sleep)
				time.Sleep(time.Minute)
				synctest.Wait()
				if got := upstream.probes(); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("a minute after waking, primed at %v, want %v", got, tt.want)
				}
			})
		})
	}
}

func TestAPrimeThatFailsIsSentAgainFiveMinutesOnOrOnItsRoundsBackoffWhereItsReadWasRefused(t *testing.T) {
	tests := []struct {
		name string
		// fail has the upstream fail side's probes.
		fail func(u *windowsUpstream)
		err  string
		// want are the minutes past 06:00 side is primed at, after its
		// session's reset.
		want []int
	}{
		{
			name: "the upstream overloaded: every five minutes",
			fail: func(u *windowsUpstream) { u.overload(sideToken) }, err: "HTTP 529 · Overloaded",
			want: []int{40, 45, 50, 55},
		},
		{
			name: "its token refused: on its rounds' backoff where that's longer, 8 minutes after the third",
			fail: func(u *windowsUpstream) { u.refuse(sideToken) }, err: "HTTP 401 · Invalid bearer token",
			want: []int{40, 45, 50, 58},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := logstest.Capture(t)
				clock := newBubbleClock(onDay(1, 6, 0))
				upstream := newWindowsUpstream(clock)
				tt.fail(upstream)
				r := newPrimingRouter(t, clock.read, upstream, daytime)
				stop := startPriming(r)
				defer stop()

				time.Sleep(time.Hour)
				synctest.Wait()
				var want []time.Time
				for _, minute := range tt.want {
					want = append(want, afterResets(onDay(1, 6, minute), 1))
				}
				if got := upstream.probes()[sideToken]; !reflect.DeepEqual(got, want) {
					t.Errorf("side was primed at %v, want %v: once at its slot, then again as its failures allow", got, want)
				}
				if !log.Has("level=WARN", `msg="prime failed"`, "account=side", `error="`+tt.err+`"`) {
					t.Errorf("log reads\n%s\nwant the prime's failure", log)
				}
			})
		})
	}
}

func TestAPrimeThatDoesntStartTheWindowIsSentAgainFiveMinutesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 6, 0))
		upstream := newWindowsUpstream(clock)
		upstream.leaveIdle(sideToken, onDay(1, 1, 0))
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		stop := startPriming(r)
		defer stop()

		time.Sleep(time.Hour)
		synctest.Wait()
		want := []time.Time{afterResets(onDay(1, 6, 40), 1), afterResets(onDay(1, 6, 45), 1), afterResets(onDay(1, 6, 50), 1), afterResets(onDay(1, 6, 55), 1)}
		if got := upstream.probes()[sideToken]; !reflect.DeepEqual(got, want) {
			t.Errorf("side, whose session a prime doesn't start, was primed at %v, want %v: once at its slot, then every five minutes", got, want)
		}
		if !log.Has("level=WARN", `msg="prime didn't start the window"`, "account=side", "window=5h") {
			t.Errorf("log reads\n%s\nwant side's primes noted as not starting its session", log)
		}
		if log.Has("msg=primed", "account=side") {
			t.Errorf("log reads\n%s\nwant no prime of side noted as done", log)
		}
	})
}

func TestEachPrimeIsLoggedWithTheResetItRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 4, 0))
		r := newPrimingRouter(t, clock.read, newWindowsUpstream(clock), daytime)
		stop := startPriming(r)
		defer stop()

		time.Sleep(20 * time.Minute)
		synctest.Wait()
		resets := onDay(1, 9, 10).Local().Format("2006-01-02T15:04:05.000-07:00")
		if !log.Has("level=INFO", "msg=primed", "account=work", "resets="+resets) {
			t.Errorf("log reads\n%s\nwant work's prime, with its session's reset", log)
		}
	})
}

func TestAPrimeThatStartsItsWindowIsAnEventInTheStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newBubbleClock(onDay(1, 4, 0))
		upstream := newWindowsUpstream(clock)
		upstream.leaveIdle(sideToken, onDay(1, 1, 0))
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		stop := startPriming(r)
		defer stop()

		time.Sleep(3 * time.Hour)
		synctest.Wait()
		rec := httptest.NewRecorder()
		r.Control().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/status", nil))
		var doc status.Document
		if err := json.NewDecoder(rec.Body).Decode(&doc); err != nil {
			t.Fatalf("GET /status answered %d, %v", rec.Code, err)
		}
		want := []status.Event{{ID: 1, At: afterResets(onDay(1, 4, 10), 1).UTC(), Kind: status.EventPrimed, Account: "work", Windows: []string{"5h"}, Until: onDay(1, 9, 10).UTC()}}
		if !reflect.DeepEqual(doc.Events, want) {
			t.Errorf("GET /status gives the events %+v, want %+v: work's prime alone, as side's primes didn't start its session", doc.Events, want)
		}
	})
}

func TestAPrimeThatFindsItsWindowRunningAlreadyIsNoEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 4, 0))
		upstream := newWindowsUpstream(clock)
		// The Claude apps started work's session at 02:20, which the router
		// knows nothing of as work's slot, 04:10, comes; side's primes start
		// nothing.
		upstream.startElsewhere(workToken, onDay(1, 7, 20))
		upstream.leaveIdle(sideToken, onDay(1, 1, 0))
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		stop := startPriming(r)
		defer stop()

		time.Sleep(20 * time.Minute)
		synctest.Wait()
		resets := onDay(1, 7, 20).Local().Format("2006-01-02T15:04:05.000-07:00")
		if !log.Has("level=INFO", "msg=primed", "account=work", "resets="+resets) {
			t.Errorf("log reads\n%s\nwant work's prime, with the reset it read", log)
		}
		if got := r.recent.events(); got != nil {
			t.Errorf("events() = %+v, want none: work's prime found its session running already", got)
		}
	})
}

func TestAPrimesWindowIsTheOneItStarted(t *testing.T) {
	sent := onDay(1, 4, 10).Add(5 * time.Second)
	tests := []struct {
		name   string
		resets time.Time
		want   bool
	}{
		{name: "five hours on from the ten-minute mark it fell in", resets: onDay(1, 9, 10), want: true},
		{name: "five hours less ten minutes on, to the second", resets: sent.Add(5*time.Hour - 10*time.Minute), want: true},
		{name: "a window started before it", resets: onDay(1, 7, 20)},
		{name: "a reset not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Primed{Account: "work", Window: "5h", ResetsAt: tt.resets}
			if got := p.startedBy(sent); got != tt.want {
				t.Errorf("startedBy() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAnAccountThatCantStartAWindowIsntPrimed(t *testing.T) {
	far := onDay(4, 0, 0)
	spentWeek := week
	spentWeek.Utilization, spentWeek.Status = 1, quota.StatusRejected
	tests := []struct {
		name string
		// holdBack holds side back as its slot comes.
		holdBack func(s *state)
		wantDue  bool
	}{
		{name: "held back by nothing", holdBack: func(*state) {}, wantDue: true},
		{name: "a limit holding back every request", holdBack: func(s *state) { s.limit("side", []string{"7d"}, far, s.mark()) }},
		{name: "a limit in no window named", holdBack: func(s *state) { s.limit("side", nil, far, s.mark()) }},
		{name: "its week spent", holdBack: func(s *state) { s.record("side", []quota.Window{spentWeek}, s.mark()) }},
		{name: "its token refused", holdBack: func(s *state) { s.refuse("side", http.StatusUnauthorized, someRequest, s.mark()) }},
		{
			name:     "a limit on its Fable week alone, which other models' requests go out beside",
			holdBack: func(s *state) { s.limit("side", []string{"7d_oi"}, far, s.mark()) },
			wantDue:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: onDay(1, 1, 0)}
			r := newPrimingRouter(t, clock.read, &stubProber{}, daytime)
			// Side's session ran till 01:00, and has lapsed since.
			lapsed := quota.Window{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: onDay(1, 1, 0)}
			r.state.record("side", []quota.Window{lapsed, week}, r.state.mark())
			clock.now = afterResets(onDay(1, 6, 40), 1)
			tt.holdBack(r.state)

			if due := r.primer.due("side", clock.now); due != tt.wantDue {
				t.Errorf("side due a prime at its slot = %v, want %v", due, tt.wantDue)
			}
		})
	}
}

func TestAnAccountThatCantStartAWindowIsPrimedOnceItCan(t *testing.T) {
	// Past side's slot, 06:40, it can take no request until half a minute
	// past 06:45, between the primer's looks a minute apart.
	freed := onDay(1, 6, 45).Add(30 * time.Second)
	spent := quota.Window{Key: "5h", Label: "Session", Utilization: 1, ResetsAt: freed.UTC(), Status: quota.StatusRejected}
	tests := []struct {
		name string
		// holdBack holds side back till freed, from ten minutes before.
		holdBack func(s *state)
		want     time.Time
	}{
		{
			name:     "its session spent till its reset",
			holdBack: func(s *state) { s.record("side", []quota.Window{spent, week}, s.mark()) },
			want:     afterResets(freed, 1),
		},
		{
			name:     "a limit holding back its every request",
			holdBack: func(s *state) { s.limit("side", nil, freed, s.mark()) },
			want:     freed,
		},
		{
			name: "a limit in its week, and in its Fable week for days after",
			holdBack: func(s *state) {
				s.reachLimit("side", eachTill(map[string]time.Time{"7d": freed, "7d_oi": freed.Add(3 * day)}), s.mark())
			},
			want: freed,
		},
		{
			name:     "its token refused",
			holdBack: func(s *state) { s.refuse("side", http.StatusUnauthorized, someRequest, s.mark()) },
			want:     freed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				clock := newBubbleClock(onDay(1, 6, 0))
				upstream := newWindowsUpstream(clock)
				r := newPrimingRouter(t, clock.read, upstream, daytime)
				// Side's session ran till 01:00, and has lapsed since.
				lapsed := quota.Window{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: onDay(1, 1, 0).UTC()}
				r.state.record("side", []quota.Window{lapsed, week}, r.state.mark())
				stop := startPriming(r)
				defer stop()

				time.Sleep(freed.Sub(clock.read()) - refusedFor)
				tt.holdBack(r.state)
				time.Sleep(90 * time.Minute)
				synctest.Wait()
				if got, want := upstream.probes()[sideToken], []time.Time{tt.want}; !reflect.DeepEqual(got, want) {
					t.Errorf("side was primed at %v, want %v: as soon as it can start a window", got, want)
				}
			})
		})
	}
}

func TestAPrimeThatSharesAProbeUnderWayIsLoggedAsAPrime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		prober := &stubProber{gate: make(chan struct{}), readings: map[string]quota.Probe{workToken: probed(nil, session, week)}}
		r := newPrimingRouter(t, at(start), prober, daytime)
		defer r.probes.stop()
		always := func(string, time.Time) bool { return true }
		work := r.accounts.only([]string{"work"})

		// A choice's probe of work is under way as work falls due a prime.
		r.probes.start(work, always)
		r.probes.prime(work, always)
		close(prober.gate)
		synctest.Wait()
		if n := prober.counts()[workToken]; n != 1 {
			t.Errorf("work was probed %d times, want once, the prime sharing the probe", n)
		}
		if !log.Has("level=INFO", "msg=primed", "account=work") || log.Has(`msg="probed account"`) {
			t.Errorf("log reads\n%s\nwant the probe logged as a prime", log)
		}
	})
}

func TestAPrimeOnTheTokenBeforeStandsAsTheAccountsPrime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 4, 0))
		upstream := newWindowsUpstream(clock)
		prober := &lateProber{prober: upstream, token: workToken, held: make(chan struct{})}
		files := &changingFiles{files: testTokens}
		r := newPrimingRouterReading(t, clock.read, prober, daytime, files.read)
		stop := startPriming(r)
		defer stop()

		// Work's prime starts its session at its slot, 04:10, and its answer
		// comes once work has taken up another token.
		time.Sleep(10*time.Minute + 30*time.Second)
		synctest.Wait()
		files.set(tokenstest.Files{"work": renewedToken, "side": sideToken})
		r.upkeep.tokens.look()
		close(prober.held)
		time.Sleep(time.Hour)
		synctest.Wait()

		if got, want := upstream.probes(), map[string][]time.Time{workToken: {afterResets(onDay(1, 4, 10), 1)}}; !reflect.DeepEqual(got, want) {
			t.Errorf("primed at %v, want %v: the prime on the token before started work's session, so none goes out on the new one", got, want)
		}
		resets := onDay(1, 9, 10)
		if !log.Has("level=INFO", "msg=primed", "account=work", "resets="+resets.Local().Format("2006-01-02T15:04:05.000-07:00")) {
			t.Errorf("log reads\n%s\nwant work's prime, with its session's reset", log)
		}
		if !slices.ContainsFunc(r.recent.events(), func(e status.Event) bool { return e.Kind == status.EventPrimed && e.Account == "work" }) {
			t.Errorf("events() = %+v, want work's prime", r.recent.events())
		}
		if work, _ := r.Status().Account("work"); len(work.Windows) == 0 || !work.Windows[0].ResetsAt.Equal(resets) {
			t.Errorf("work's windows read %+v, want its session resetting at %v, as the prime read it", work.Windows, resets)
		}
	})
}

func TestAPrimeOnTheTokenBeforeIsJudgedOnceAsToldAndAsThePrimerChooses(t *testing.T) {
	tests := []struct {
		name string
		// idle has the upstream start no session on work's token.
		idle bool
		// wantLog is how the prime is told, and wantFailed whether the primer
		// judges it failed, as it chooses how long to wait before the next.
		wantLog    []string
		wantFailed bool
	}{
		{name: "starting work's session", wantLog: []string{"level=INFO", "msg=primed", "account=work"}},
		{
			name:       "starting nothing",
			idle:       true,
			wantLog:    []string{"level=WARN", `msg="prime didn't start the window"`, "account=work", "window=5h"},
			wantFailed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := logstest.Capture(t)
				clock := newBubbleClock(onDay(1, 4, 10))
				upstream := newWindowsUpstream(clock)
				if tt.idle {
					upstream.leaveIdle(workToken, onDay(1, 1, 0))
				}
				prober := &lateProber{prober: upstream, token: workToken, held: make(chan struct{})}
				files := &changingFiles{files: testTokens}
				r := newPrimingRouterReading(t, clock.read, prober, daytime, files.read)
				defer r.probes.stop()

				// Work's prime reads it, and its answer comes once work has
				// taken up another token.
				underway := r.probes.prime(r.accounts.only([]string{"work"}), func(string, time.Time) bool { return true })
				synctest.Wait()
				files.set(tokenstest.Files{"work": renewedToken, "side": sideToken})
				r.upkeep.tokens.look()
				close(prober.held)
				<-underway[0].done

				if !log.Has(tt.wantLog...) {
					t.Errorf("log reads\n%s\nwant a line with %q", log, tt.wantLog)
				}
				if got := r.state.primeFailed("work"); got != tt.wantFailed {
					t.Errorf("work's prime failed, as the primer judges it, = %v, want %v, as it was told", got, tt.wantFailed)
				}
			})
		})
	}
}

func TestAPrimeThatFailsOnTheTokenBeforeIsWarnedOfThoughItHoldsTheNewOneBackNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 4, 0))
		upstream := newWindowsUpstream(clock)
		upstream.refuse(workToken)
		prober := &lateProber{prober: upstream, token: workToken, held: make(chan struct{})}
		files := &changingFiles{files: testTokens}
		r := newPrimingRouterReading(t, clock.read, prober, daytime, files.read)
		stop := startPriming(r)
		defer stop()

		// Work's prime at its slot, 04:10, is refused, and the answer comes
		// at 04:10:30, once work has taken up another token.
		time.Sleep(10*time.Minute + 30*time.Second)
		synctest.Wait()
		files.set(tokenstest.Files{"work": renewedToken, "side": sideToken})
		r.upkeep.tokens.look()
		close(prober.held)
		time.Sleep(10 * time.Minute)
		synctest.Wait()

		if !log.Has("level=WARN", `msg="prime failed"`, "account=work", `error="HTTP 401 · Invalid bearer token"`) {
			t.Errorf("log reads\n%s\nwant the prime's failure warned of", log)
		}
		if got, want := upstream.probes()[renewedToken], []time.Time{onDay(1, 4, 10).Add(30 * time.Second)}; !reflect.DeepEqual(got, want) {
			t.Errorf("work primed on its new token at %v, want %v: at once, not five minutes on, as the failure on the token before isn't kept", got, want)
		}
	})
}

// lateProber probes as prober does, but holds the answer to each probe of
// token, which has reached the upstream, until held is closed, or the probe's
// context ends.
type lateProber struct {
	prober Prober
	token  string
	held   chan struct{}
}

func (p *lateProber) Probe(ctx context.Context, token string, transport http.RoundTripper) (quota.Probe, error) {
	probed, err := p.prober.Probe(ctx, token, transport)
	if token != p.token {
		return probed, err
	}
	select {
	case <-p.held:
		return probed, err
	case <-ctx.Done():
		return quota.Probe{}, ctx.Err()
	}
}

func TestTheRoutersDocumentGivesTheScheduleAndWhenEachAccountIsNextPrimed(t *testing.T) {
	clock := &testClock{now: onDay(1, 5, 0)}
	r := newPrimingRouter(t, clock.read, &stubProber{}, daytime)
	running := quota.Window{Key: "5h", Label: "Session", Utilization: 0.1, ResetsAt: onDay(1, 9, 10)}
	r.state.record("work", []quota.Window{running, week}, r.state.mark())

	want := status.Prime{
		Day:    "08:00-23:00",
		Window: "5h",
		Slots: []status.Slot{
			{Account: "work", At: "04:10", Next: afterResets(onDay(1, 9, 10), 1).UTC()},
			{Account: "side", At: "06:40", Next: afterResets(onDay(1, 6, 40), 1).UTC()},
		},
	}
	if got := r.Status().Prime; !reflect.DeepEqual(got, want) {
		t.Errorf("the document's schedule is\n%+v\nwant\n%+v", got, want)
	}
	if got := newTestRouter(t, clock.read, &stubProber{}).Status().Prime; !reflect.DeepEqual(got, status.Prime{}) {
		t.Errorf("without a day, the document's schedule is %+v, want none", got)
	}
}

func TestTheRoutersDocumentSaysNothingOfWhenAnAccountThatCantStartAWindowIsNextPrimed(t *testing.T) {
	far := onDay(4, 0, 0)
	spentWeek := week
	spentWeek.Utilization, spentWeek.Status = 1, quota.StatusRejected
	// Side's session ran till 01:00, and has lapsed since.
	lapsed := quota.Window{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: onDay(1, 1, 0).UTC()}
	tests := []struct {
		name string
		// holdBack holds side back.
		holdBack func(s *state)
	}{
		{name: "its token refused", holdBack: func(s *state) { s.refuse("side", http.StatusUnauthorized, someRequest, s.mark()) }},
		{name: "a limit holding back its every request", holdBack: func(s *state) { s.limit("side", nil, far, s.mark()) }},
		{name: "its week spent", holdBack: func(s *state) { s.record("side", []quota.Window{lapsed, spentWeek}, s.mark()) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: onDay(1, 5, 0)}
			r := newPrimingRouter(t, clock.read, &stubProber{}, daytime)
			tt.holdBack(r.state)

			want := []status.Slot{
				{Account: "work", At: "04:10", Next: onDay(1, 5, 0).UTC()},
				{Account: "side", At: "06:40"},
			}
			if got := r.Status().Prime.Slots; !reflect.DeepEqual(got, want) {
				t.Errorf("the document's slots are\n%+v\nwant\n%+v: side's without when it's next primed", got, want)
			}
		})
	}
}

func TestTheScheduleIsWorkedOutAgainAsAnAccountGainsOrLosesItsToken(t *testing.T) {
	clock := &testClock{now: onDay(1, 2, 0)}
	files := &changingFiles{files: testTokens}
	r := newPrimingRouterReading(t, clock.read, &stubProber{}, daytime, files.read)
	if got, want := slotsOf(r), []string{"work 04:10", "side 06:40"}; !slices.Equal(got, want) {
		t.Fatalf("as the router starts, the slots are %q, want %q", got, want)
	}

	files.set(tokenstest.Files{"work": workToken, "personal": personalToken, "side": sideToken})
	r.upkeep.tokens.look()
	if got, want := slotsOf(r), []string{"work 03:50", "personal 05:30", "side 07:10"}; !slices.Equal(got, want) {
		t.Errorf("with personal's token, the slots are %q, want %q", got, want)
	}

	// A token is lost once its file holds none two looks in a row.
	files.set(tokenstest.Files{"personal": personalToken, "side": sideToken})
	r.upkeep.tokens.look()
	r.upkeep.tokens.look()
	if got, want := slotsOf(r), []string{"personal 04:10", "side 06:40"}; !slices.Equal(got, want) {
		t.Errorf("without work's token, the slots are %q, want %q", got, want)
	}

	files.set(tokenstest.Files{})
	r.upkeep.tokens.look()
	r.upkeep.tokens.look()
	if got := r.Status().Prime; !reflect.DeepEqual(got, status.Prime{}) {
		t.Errorf("with no account's token, the schedule is %+v, want none", got)
	}
}

func TestTheScheduleWorkedOutAgainAsAnAccountGainsItsTokenLeavesOutOneWithoutASessionAndSaysSoOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 2, 0))
		files := &changingFiles{files: testTokens}
		r := newPrimingRouterReading(t, clock.read, newWindowsUpstream(clock), daytime, files.read)
		stop := startPriming(r)
		defer stop()
		synctest.Wait()

		// Between two of the primer's looks, side's answers stop reporting its
		// session, and personal gains its token.
		r.state.recordAnswer("side", []quota.Window{week}, r.state.mark(), true)
		files.set(tokenstest.Files{"work": workToken, "personal": personalToken, "side": sideToken})
		r.upkeep.tokens.look()
		time.Sleep(primeLookEvery)
		synctest.Wait()
		if got, want := slotsOf(r), []string{"work 04:10", "personal 06:40"}; !slices.Equal(got, want) {
			t.Errorf("with personal's token, the slots are %q, want %q: side's answers no longer report its session", got, want)
		}
		if got := linesWith(log, `msg="priming schedule worked out again"`); len(got) != 1 || !log.Has("level=INFO", `msg="priming schedule worked out again"`, "accounts=work,personal") {
			t.Errorf("log reads\n%s\nwant the schedule worked out again over work and personal, told of once", log)
		}
	})
}

func TestAnAccountThatGainsItsTokenIsPrimedAtItsSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newBubbleClock(onDay(1, 2, 0))
		upstream := newWindowsUpstream(clock)
		files := &changingFiles{files: testTokens}
		r := newPrimingRouterReading(t, clock.read, upstream, daytime, files.read)
		stop := startPriming(r)
		defer stop()

		time.Sleep(30 * time.Minute)
		files.set(tokenstest.Files{"work": workToken, "personal": personalToken, "side": sideToken})
		r.upkeep.tokens.look()
		time.Sleep(6 * time.Hour)
		synctest.Wait()
		want := map[string][]time.Time{
			workToken:     {afterResets(onDay(1, 3, 50), 1)},
			personalToken: {afterResets(onDay(1, 5, 30), 1)},
			sideToken:     {afterResets(onDay(1, 7, 10), 1)},
		}
		if got := upstream.probes(); !reflect.DeepEqual(got, want) {
			t.Errorf("once personal has its token, primed at %v, want each at its slot in the schedule of three %v", got, want)
		}
	})
}

func TestAnAccountWhoseAnswersStoppedReportingItsSessionIsNeverPrimed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newBubbleClock(onDay(1, 0, 0))
		upstream := newWindowsUpstream(clock)
		upstream.noSession(sideToken)
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		// Side's answers stopped reporting its session before the day.
		r.state.recordAnswer("side", []quota.Window{week}, r.state.mark(), true)
		stop := startPriming(r)
		defer stop()

		time.Sleep(29 * time.Hour)
		synctest.Wait()
		// Work alone has a slot, 05:30, its window's first reset halfway
		// through the day's first five hours.
		want := map[string][]time.Time{
			workToken: {afterResets(onDay(1, 5, 30), 1), afterResets(onDay(1, 10, 30), 1), afterResets(onDay(1, 15, 30), 1), afterResets(onDay(1, 20, 30), 1)},
		}
		if got := upstream.probes(); !reflect.DeepEqual(got, want) {
			t.Errorf("primed at\n%v\nwant work alone, on a schedule of its own\n%v", got, want)
		}
	})
}

func TestTheFirstPrimeOfAnAccountWithoutASessionRetiresTheOneTheStateFileKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 6, 0))
		upstream := newWindowsUpstream(clock)
		upstream.noSession(sideToken)
		r := newPrimingRouter(t, clock.read, upstream, daytime)
		// The state file kept side's session as a router read it before its
		// answers stopped reporting it: it ran till 01:00.
		r.state.recall(savedUsage{Readings: map[string]savedReading{"side": {Windows: []quota.Window{lapsedAtOne, week}}}}, stillHeld)
		stop := startPriming(r)
		defer stop()

		time.Sleep(3 * time.Hour)
		synctest.Wait()
		if got, want := upstream.probes()[sideToken], []time.Time{afterResets(onDay(1, 6, 40), 1)}; !reflect.DeepEqual(got, want) {
			t.Errorf("side primed at %v, want %v: at its slot, and never again once it read no session", got, want)
		}
		for _, want := range [][]string{
			{"level=INFO", `msg="no longer reports the window"`, "account=side", "window=5h"},
			{"level=INFO", `msg="no window to prime"`, "account=side", "window=5h"},
		} {
			if !log.Has(want...) {
				t.Errorf("log reads\n%s\nwant a line with %q", log, want)
			}
		}
		if log.Has(`msg="prime didn't start the window"`) || log.Has("msg=primed", "account=side") {
			t.Errorf("log reads\n%s\nwant side's prime told of as finding no window, neither failing nor priming", log)
		}
	})
}

func TestTheScheduleIsWorkedOutAgainAsAnAccountsSessionGoesAndComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 2, 0))
		r := newPrimingRouter(t, clock.read, newWindowsUpstream(clock), daytime)
		stop := startPriming(r)
		defer stop()
		synctest.Wait()
		if got, want := slotsOf(r), []string{"work 04:10", "side 06:40"}; !slices.Equal(got, want) {
			t.Fatalf("as the router starts, the slots are %q, want %q", got, want)
		}

		r.state.recordAnswer("side", []quota.Window{week}, r.state.mark(), true)
		time.Sleep(primeLookEvery)
		synctest.Wait()
		if got, want := slotsOf(r), []string{"work 05:30"}; !slices.Equal(got, want) {
			t.Errorf("once side's answers stop reporting its session, the slots are %q, want %q", got, want)
		}
		if !log.Has("level=INFO", `msg="priming schedule worked out again"`, "accounts=work") {
			t.Errorf("log reads\n%s\nwant the schedule worked out again over work alone", log)
		}

		r.state.record("side", []quota.Window{session, week}, r.state.mark())
		time.Sleep(primeLookEvery)
		synctest.Wait()
		if got, want := slotsOf(r), []string{"work 04:10", "side 06:40"}; !slices.Equal(got, want) {
			t.Errorf("once side's session is read again, the slots are %q, want %q", got, want)
		}
		if !log.Has("level=INFO", `msg="priming schedule worked out again"`, "accounts=work,side") {
			t.Errorf("log reads\n%s\nwant the schedule worked out again over both", log)
		}
	})
}

func TestTheScheduleIsWorkedOutAgainOnlyAsAnAccountsWindowToPrimeGoesOrComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 2, 0))
		r := newPrimingRouter(t, clock.read, newWindowsUpstream(clock), daytime)
		// Side's answers stopped reporting its session before the primer
		// first looked; from then on its answers and work's read as before.
		r.state.recordAnswer("side", []quota.Window{week}, r.state.mark(), true)
		var answering sync.WaitGroup
		answering.Go(func() {
			for range 40 {
				time.Sleep(3 * time.Minute)
				r.state.recordAnswer("side", []quota.Window{week}, r.state.mark(), true)
				r.state.recordAnswer("work", []quota.Window{session, week}, r.state.mark(), true)
			}
		})
		stop := startPriming(r)
		defer stop()

		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if got := linesWith(log, `msg="priming schedule worked out again"`); len(got) != 1 {
			t.Errorf("the schedule was worked out again %d times, want once, as the primer first looked: %q", len(got), got)
		}
		if got := linesWith(log, `msg="no longer reports the window"`); len(got) != 1 {
			t.Errorf("side's session was told of as no longer reported %d times, want once: %q", len(got), got)
		}
		answering.Wait()
	})
}

func TestAnAccountNeverReadKeepsItsSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		clock := newBubbleClock(onDay(1, 2, 0))
		r := newPrimingRouter(t, clock.read, newWindowsUpstream(clock), daytime)
		r.state.recordAnswer("work", []quota.Window{session, week}, r.state.mark(), true)
		stop := startPriming(r)
		defer stop()

		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got, want := slotsOf(r), []string{"work 04:10", "side 06:40"}; !slices.Equal(got, want) {
			t.Errorf("the slots are %q, want %q: side, never read, has a window to prime", got, want)
		}
		if log.Has(`msg="priming schedule worked out again"`) {
			t.Errorf("log reads\n%s\nwant the schedule as it was worked out as the router started", log)
		}
	})
}

// slotsOf returns the slots of the router's schedule, each as its account and
// its time of day.
func slotsOf(r *Router) []string {
	var slots []string
	for _, slot := range r.Status().Prime.Slots {
		slots = append(slots, slot.Account+" "+slot.At)
	}
	return slots
}

// newPrimingRouter builds a router of testConfigured that primes on the
// schedule prime gives, on now's time, probing with prober.
func newPrimingRouter(t *testing.T, now func() time.Time, prober Prober, prime config.Prime) *Router {
	t.Helper()
	return newPrimingRouterReading(t, now, prober, prime, testTokens.Read)
}

// newPrimingRouterReading builds a router as newPrimingRouter does, reading
// the accounts' tokens with read.
func newPrimingRouterReading(t *testing.T, now func() time.Time, prober Prober, prime config.Prime, read func(id string) (tokens.Token, error)) *Router {
	t.Helper()
	r, err := New(Config{
		Accounts: testConfigured,
		Token:    read,
		Upstream: "http://127.0.0.1:1",
		Provider: claude.Provider{},
		Prober:   prober,
		Policy:   testPolicy,
		Prime:    prime,
		Now:      now,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return r
}

// startPriming runs the router's primer until the stop it returns is called,
// which waits for it, and its probes, to end.
func startPriming(r *Router) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var priming sync.WaitGroup
	priming.Go(func() { r.primer.run(ctx) })
	return func() {
		cancel()
		priming.Wait()
		r.probes.stop()
	}
}

// bubbleClock reads the wall clock in a synctest bubble, from base on: time
// passes on it as the bubble's does, and it jumps on as a Mac sleeps, which
// the bubble's timers don't see. It's safe for concurrent use.
type bubbleClock struct {
	base, began time.Time

	mu    sync.Mutex
	slept time.Duration
}

func newBubbleClock(base time.Time) *bubbleClock {
	return &bubbleClock{base: base, began: time.Now()}
}

func (c *bubbleClock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base.Add(time.Since(c.began) + c.slept)
}

// sleep has the Mac sleep for d: the wall clock moves on, and the bubble's
// timers don't.
func (c *bubbleClock) sleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slept += d
}

// windowsUpstream answers probes as the upstream answers a request on an
// account, by clock's time: a request starts the account's session when it
// isn't running, at the ten-minute mark it falls in, and it resets five hours
// after that mark. It notes when each token was
// probed, refuses or overloads on the tokens it's told to, starts no session
// on those it's told to leave idle, and answers those it's told have no
// session with success, reporting their week alone. Every account's week
// reads as week does, unless it's told otherwise.
type windowsUpstream struct {
	clock *bubbleClock

	mu          sync.Mutex
	sessions    map[string]time.Time
	failing     map[string]error
	idle        map[string]bool
	sessionless map[string]bool
	probed      map[string][]time.Time
	week        quota.Window
}

func newWindowsUpstream(clock *bubbleClock) *windowsUpstream {
	return &windowsUpstream{
		clock:       clock,
		sessions:    make(map[string]time.Time),
		failing:     make(map[string]error),
		idle:        make(map[string]bool),
		sessionless: make(map[string]bool),
		probed:      make(map[string][]time.Time),
		week:        week,
	}
}

func (u *windowsUpstream) Probe(_ context.Context, token string, _ http.RoundTripper) (quota.Probe, error) {
	now := u.clock.read()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.probed[token] = append(u.probed[token], now)
	if err := u.failing[token]; err != nil {
		return quota.Probe{}, err
	}
	if u.sessionless[token] {
		return quota.Probe{Windows: []quota.Window{u.week}, Admitted: true}, nil
	}
	if reset, running := u.sessions[token]; !u.idle[token] && (!running || !reset.After(now)) {
		u.sessions[token] = now.Truncate(10 * time.Minute).Add(5 * time.Hour)
	}
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.01, ResetsAt: u.sessions[token].UTC(), Status: quota.StatusAllowed}
	return probed(nil, session, u.week), nil
}

// readWeek has every account's week read as w from now on.
func (u *windowsUpstream) readWeek(w quota.Window) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.week = w
}

// refuse has the upstream refuse token from now on.
func (u *windowsUpstream) refuse(token string) {
	u.fail(token, claudetest.ErrTokenRefused)
}

// overload has the upstream answer token as overloaded from now on.
func (u *windowsUpstream) overload(token string) {
	u.fail(token, errUnreadable)
}

// fail has every probe on token fail with err from now on.
func (u *windowsUpstream) fail(token string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.failing[token] = err
}

// startElsewhere has the session of the account whose token is token run
// till reset, started elsewhere, as by the Claude apps.
func (u *windowsUpstream) startElsewhere(token string, reset time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sessions[token] = reset
}

// leaveIdle has the upstream start no session on token from now on: its
// probes read the session as it last ran, till it reset at lapsed.
func (u *windowsUpstream) leaveIdle(token string, lapsed time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.idle[token] = true
	u.sessions[token] = lapsed
}

// noSession has the upstream answer token with success from now on,
// reporting its week alone, as it answers an account whose plan has no
// session.
func (u *windowsUpstream) noSession(token string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sessionless[token] = true
}

// probes returns when each token was probed, by the token.
func (u *windowsUpstream) probes() map[string][]time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	probes := make(map[string][]time.Time, len(u.probed))
	for token, times := range u.probed {
		for _, t := range times {
			probes[token] = append(probes[token], t.In(local))
		}
	}
	return probes
}
