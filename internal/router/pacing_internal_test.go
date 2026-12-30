package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	apiBuild  = "api-build"
	docsBuild = "docs-build"
	web       = "web"
	// What the upstream has a hundredth of an account's week cost, at opus's price
	// of $20 a million tokens out.
	pointDollars = 40.0
	pointTokens  = 2_000_000
)

// asker is a session's main conversation, or one of its subagents.
type asker struct{ session, subagent string }

// asks is what each uses, in hundredths of an account's week an hour.
type asks map[asker]float64

func mainOf(session string) asker { return asker{session: session} }

// weekUpstream answers each request as using what its asker does in a minute.
type weekUpstream struct {
	now   func() time.Time
	mu    sync.Mutex
	weeks map[string]quota.Window
	asks  asks
	spent []pace.Request
}

func (u *weekUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	_ = r.Body.Close()
	u.mu.Lock()
	defer u.mu.Unlock()
	of := asker{session: r.Header.Get(claude.SessionHeader), subagent: r.Header.Get(claude.AgentHeader)}
	points := u.asks[of] / 60
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	week := u.weeks[token]
	week.Utilization += points / 100
	u.weeks[token] = week
	u.spent = append(u.spent, pace.Request{At: u.now(), Session: of.session, Subagent: of.subagent, Dollars: points * pointDollars})
	h := http.Header{"Content-Type": {"application/json"}}
	h.Set("Anthropic-Ratelimit-Unified-7d-Utilization", strconv.FormatFloat(week.Utilization, 'f', -1, 64))
	h.Set("Anthropic-Ratelimit-Unified-7d-Reset", strconv.FormatInt(week.ResetsAt.Unix(), 10))
	h.Set("Anthropic-Ratelimit-Unified-7d-Status", string(quota.StatusAllowed))
	return respond(r, http.StatusOK, h, fmt.Sprintf(`{"type":"message","model":%q,"usage":{"output_tokens":%d}}`, opus, int(math.Round(points*pointTokens)))), nil
}

// In dollars, over the hour to to.
func (u *weekUpstream) inHourTo(to time.Time, session string) float64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	var total float64
	for _, r := range u.spent {
		if r.Session == session && !r.At.Before(to.Add(-time.Hour)) && r.At.Before(to) {
			total += r.Dollars
		}
	}
	return total
}

type pacedWorld struct {
	*Router
	t   *testing.T
	cfg Config
	up  *weekUpstream
	// The account a session is pinned to, if any.
	on map[string]string
	// The sessions started in Acme, on its primary's token.
	inAcme map[string]bool
	// pass lets time by, each pool judged as it does.
	pass func(time.Duration)
	stop func()
}

// newPacedWorld's time is synctest's, and the router's goroutines run.
func newPacedWorld(t *testing.T, accounts config.Accounts, pools config.Pools) *pacedWorld {
	t.Helper()
	w := pacedWorldOn(t, time.Now, accounts, pools)
	w.pass = time.Sleep
	w.start(true)
	return w
}

// newSteppedWorld's time goes only as pass says, a minute at a time, and none of
// the router's goroutines run.
func newSteppedWorld(t *testing.T, now func() time.Time, pass func(time.Duration)) *pacedWorld {
	t.Helper()
	w := pacedWorldOn(t, now, onlyWork, nil)
	w.pass = func(d time.Duration) {
		pass(d)
		w.pacing.judge()
	}
	w.Router = newTestRouterOf(t, w.cfg)
	w.proxy.transport = w.up
	return w
}

// Each account is an Ultra, 40% through a week that resets in 100 hours, so one
// alone can take 0.6% of it an hour.
func pacedWorldOn(t *testing.T, now func() time.Time, accounts config.Accounts, pools config.Pools) *pacedWorld {
	t.Helper()
	cfg := testConfig(now, &stubProber{}, poolTokens.Read)
	cfg.Accounts, cfg.Pools, cfg.StateDir, cfg.Pace = slices.Clone(accounts), pools, t.TempDir(), config.Pace{Tell: true}
	week := quota.Window{Key: "7d", Utilization: 0.4, ResetsAt: now().Add(100 * time.Hour)}
	up := &weekUpstream{now: now, weeks: make(map[string]quota.Window), asks: make(asks)}
	for i := range cfg.Accounts {
		cfg.Accounts[i].Plan = config.PlanUltra
	}
	for _, token := range poolTokens {
		up.weeks[token] = week
	}
	return &pacedWorld{t: t, cfg: cfg, up: up, on: make(map[string]string), inAcme: make(map[string]bool)}
}

var onlyWork = config.Accounts{{ID: "work", Label: "Work", Primary: true}}

// As Run does, but for its listeners. If judging isn't set, no pool's pace is
// taken up nor judged until the caller runs it.
func (w *pacedWorld) start(judging bool) {
	w.t.Helper()
	r := newTestRouterOf(w.t, w.cfg)
	r.proxy.transport = w.up
	r.file.load(filepath.Join(w.cfg.StateDir, stateFileName))
	r.openHistory()
	r.openLedger(ledger.Dir(w.cfg.StateDir))
	ctx, cancel := context.WithCancel(w.t.Context())
	runs := []func(context.Context){r.history.run, r.ledger.run, r.file.keep, r.eventFiles.Run}
	if judging {
		runs = append(runs, r.pacing.run)
	}
	var running sync.WaitGroup
	for _, run := range runs {
		running.Go(func() { run(ctx) })
	}
	w.Router = r
	w.stop = sync.OnceFunc(func() {
		cancel()
		running.Wait()
	})
	w.t.Cleanup(w.stop)
}

// Each asker makes a request a minute.
func (w *pacedWorld) work(long time.Duration, uses asks) {
	w.t.Helper()
	w.up.mu.Lock()
	w.up.asks = uses
	w.up.mu.Unlock()
	for range int(long / time.Minute) {
		for of := range uses {
			w.ask(of)
		}
		w.pass(time.Minute)
	}
}

func (w *pacedWorld) ask(of asker) {
	w.t.Helper()
	req := claudeCodeAsks(w.t.Context(), "/v1/messages", of.session, strings.NewReader(opusAsked))
	req.Header.Set(claude.AgentHeader, of.subagent)
	req.Header.Set(DirHeader, "~/Code/"+of.session)
	req.Header.Set(ProjectHeader, "~/Code/"+of.session)
	req.Header.Set(NameHeader, of.session+" (named)")
	req.Header.Set(PinHeader, w.on[of.session])
	if w.inAcme[of.session] {
		req.Header.Set(PoolHeader, acmePool)
		req.Header.Set("Authorization", "Bearer "+personalToken)
	}
	rec := httptest.NewRecorder()
	w.Proxy().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%+v's request was answered %d: %s", of, rec.Code, rec.Body)
	}
}

func (w *pacedWorld) told(session string) (status.PaceTold, bool) {
	w.t.Helper()
	return w.toldBy(session, "&"+untilQuery+"="+untilSaid(w.cfg.Now().Add(toldTimeout)))
}

func (w *pacedWorld) toldBy(session, until string) (status.PaceTold, bool) {
	w.t.Helper()
	rec := askControl(w.t, w.Router, http.MethodPost, "/pace/told?session="+session+until, "")
	if rec.Code == http.StatusNoContent && rec.Body.Len() == 0 {
		return status.PaceTold{}, false
	}
	var told status.PaceTold
	decodedOK(w.t, rec, &told)
	return told, true
}

func (w *pacedWorld) toldEvents() []status.Event {
	return slices.DeleteFunc(w.recent.events(), func(e status.Event) bool { return e.Kind != status.EventPaced })
}

func (w *pacedWorld) checkUntold(session, why string) {
	w.t.Helper()
	if told, ok := w.told(session); ok {
		w.t.Errorf("%s was told %+v, want nothing: %s", session, told, why)
	}
}

func (w *pacedWorld) pace(pool string) status.Pace {
	w.t.Helper()
	var p status.Pace
	decodedOK(w.t, askControl(w.t, w.Router, http.MethodGet, withPool("/pace", pool), ""), &p)
	return p
}

// within is a share of want.
func about(got, want, within float64) bool {
	return math.Abs(got-want) <= within*math.Abs(want)
}

func TestALongRunningSessionIsToldOfItsPoolsPaceOnceInAnHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		uses := asks{mainOf(apiBuild): 1, {apiBuild, "a1"}: 0.4, {apiBuild, "a2"}: 0.6}
		w.work(3*time.Hour, uses)

		told, ok := w.told(apiBuild)
		if !ok {
			t.Fatalf("api-build was told nothing three hours in, the pool's pace %+v", w.pace(""))
		}
		// 0.54 of the week is left for some 97 hours, a quarter of what it used.
		can := 0.54 / 97
		for _, f := range []struct {
			name      string
			got, want float64
		}{
			{"pool_used", told.PoolUsed, 0.02}, {"can_take", told.CanTake, can}, {"used", told.Used, 0.02}, {"come_to", told.ComeTo, 0.015}, {"rank", float64(told.Rank), 1}, {"long_running", float64(told.LongRunning), 1},
			{"subagents", float64(told.Subagents), 2}, {"lowest", told.Lowest, 0.004}, {"highest", told.Highest, 0.006},
		} {
			if !about(f.got, f.want, 0.02) {
				t.Errorf("api-build was told a %s of %v, want about %v", f.name, f.got, f.want)
			}
		}
		if told.Advice != pace.AdviceEase {
			t.Errorf("api-build was told %q, want to ease off", told.Advice)
		}
		w.checkUntold(apiBuild, "it was told a moment ago")
		w.work(59*time.Minute, uses)
		w.checkUntold(apiBuild, "it was told within the hour")
		w.work(time.Minute, uses)
		if again, ok := w.told(apiBuild); !ok || again.Advice != pace.AdviceEase {
			t.Errorf("api-build was told %+v, %t an hour on, want to ease off again", again, ok)
		}

		paced := w.toldEvents()
		if len(paced) != 2 {
			t.Fatalf("the router tells of %d sessions told, want one for each of the two times", len(paced))
		}
		first := paced[1]
		want := status.Event{ID: first.ID, At: first.At, Kind: status.EventPaced, Session: apiBuild, Dir: "~/Code/api-build", Project: "~/Code/api-build",
			Advice: pace.AdviceEase, Used: told.Used, ComeTo: told.ComeTo}
		if !reflect.DeepEqual(first, want) {
			t.Errorf("the first telling's event is %+v, want %+v", first, want)
		}
	})
}

func TestTheBiggestSessionIsToldToEaseAndTheRestNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		uses := asks{mainOf(apiBuild): 1.5, {docsBuild, "b1"}: 0.21}
		w.work(150*time.Minute, uses)
		uses[mainOf(web)] = 0.2
		w.work(30*time.Minute, uses)

		w.checkUntold(docsBuild, "others use more")
		w.checkUntold(web, "it used too little")
		w.checkUntold("never-seen", "the router doesn't know it")
		if told, ok := w.told(apiBuild); !ok || !about(told.ComeTo, 0.75*told.Used, 1e-9) || told.Rank != 1 || told.LongRunning != 2 {
			t.Errorf("api-build was told %+v, %t, want to ease by a quarter, as the most of 2", told, ok)
		}
		if paced := w.toldEvents(); len(paced) != 1 || paced[0].Session != apiBuild {
			t.Errorf("the router tells of the sessions told %+v, want api-build alone", paced)
		}

		p := w.pace("")
		untold := make(map[string]status.Untold)
		for _, s := range p.Sessions {
			untold[s.ID] = s.Untold
			if (s.ComeTo > 0) != (s.ID == apiBuild) {
				t.Errorf("the pace has %s come to %v, want only api-build asked", s.ID, s.ComeTo)
			}
		}
		if want := map[string]status.Untold{apiBuild: "", docsBuild: status.UntoldLighter, web: status.UntoldSmall}; !reflect.DeepEqual(untold, want) {
			t.Errorf("the pace has why each session isn't told as %q, want %q", untold, want)
		}
		if p.Sessions[0].Name != "api-build (named)" {
			t.Errorf("the first session is named %q, want api-build's name", p.Sessions[0].Name)
		}
	})
}

func TestTheConfigSaysWhichPoolsSessionsAreTold(t *testing.T) {
	tests := []struct {
		name string
		pace config.Pace
		// api-build runs in Default, and docs-build in Acme.
		wantAPI, wantDocs bool
	}{
		{name: "every pool's", pace: config.Pace{Tell: true}, wantAPI: true, wantDocs: true},
		{name: "none", pace: config.Pace{}},
		{name: "all but one pool's", pace: config.Pace{Tell: true, ByPool: map[string]bool{acmePool: false}}, wantAPI: true},
		{name: "one pool's alone", pace: config.Pace{ByPool: map[string]bool{acmePool: true}}, wantDocs: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPacedWorld(t, pooledAccounts(), testPools)
				w.stop()
				w.cfg.Pace = tt.pace
				w.start(true)
				w.inAcme[docsBuild] = true
				w.work(3*time.Hour, asks{mainOf(apiBuild): 2, mainOf(docsBuild): 2})

				var events []string
				for _, of := range []struct {
					session, pool string
					want          bool
				}{{apiBuild, defaultPool, tt.wantAPI}, {docsBuild, acmePool, tt.wantDocs}} {
					if told, ok := w.told(of.session); ok != of.want {
						t.Errorf("%s was told %+v, %t, want it told %t", of.session, told, ok, of.want)
					}
					if of.want {
						events = append(events, of.session)
					}
					p := w.pace(of.pool)
					if saysOff := p.Told != nil && !*p.Told; saysOff == of.want || of.want && p.Told != nil {
						t.Errorf("the pace of %s has told %v, want false only if its sessions aren't told", of.pool, p.Told)
					}
					if len(p.Sessions) != 1 || !about(p.Sessions[0].ComeTo, 0.015, 0.02) {
						t.Errorf("the pace of %s is %+v, want its session's figures, told or not", of.pool, p)
					}
				}
				var filed []string
				for _, e := range w.toldEvents() {
					filed = append(filed, e.Session)
				}
				if slices.Sort(filed); !slices.Equal(filed, events) {
					t.Errorf("the router tells of %q told, want %q", filed, events)
				}
			})
		})
	}
}

func TestAChangeToWhoIsToldIsTakenUpWithoutARestart(t *testing.T) {
	const account = "[[account]]\nid = \"work\"\nplan = \"ultra\"\n"
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(account + "[pace]\ntell = false\n")
	clock := newSleepingClock(t)
	w := pacedWorldOn(t, clock.read, onlyWork, nil)
	w.cfg.ConfigFile, w.cfg.Pace = Watch(path), config.Pace{}
	w.pass = func(d time.Duration) {
		clock.pass(d)
		w.pacing.judge()
	}
	w.Router = newTestRouterOf(t, w.cfg)
	w.proxy.transport = w.up
	w.work(3*time.Hour, asks{mainOf(apiBuild): 2})
	w.upkeep.look()
	w.checkUntold(apiBuild, "the config says to tell none")

	write(account)
	w.upkeep.look()
	if _, ok := w.told(apiBuild); !ok {
		t.Error("api-build was told nothing with telling back on, want it told at once, as it never was")
	}

	write(account + "[pace]\ntell = false\n")
	w.upkeep.look()
	w.work(time.Hour, asks{mainOf(apiBuild): 2})
	w.checkUntold(apiBuild, "the config says to tell none again")
}

func TestASessionIsToldThatTheresRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		// A worth takes three points in a day, and the pool can take 0.6 an hour.
		uses := asks{mainOf(apiBuild): 2}
		w.work(2*time.Hour, uses)
		w.work(3*time.Hour, asks{mainOf(apiBuild): 0.3})

		if told, ok := w.told(apiBuild); !ok || told.Advice != pace.AdviceRoom || told.ComeTo <= told.Used {
			t.Errorf("api-build was told %+v, %t, want that there's room to use more", told, ok)
		}
	})
}

func TestASessionIsToldNothingOnceItsPoolHasSlowedByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		w.work(3*time.Hour, asks{{apiBuild, "a1"}: 2})
		if stood, _ := w.state.paces.reading(""); stood.Advice != pace.AdviceEase {
			t.Fatalf("the verdict is %q three hours in, want it standing at %q", stood.Advice, pace.AdviceEase)
		}

		w.work(22*time.Minute, asks{mainOf(apiBuild): 0.3})

		w.checkUntold(apiBuild, "the pool has slowed")
		p := w.pace("")
		if p.Recent == nil || !about(*p.Recent, 0.003, 0.1) || p.Used < 2*p.CanTake || len(p.Sessions) != 1 || p.Sessions[0].ComeTo != 0 {
			t.Errorf("the pace is %+v, want the hour well over, the last 20 minutes at 0.3%% an hour, and nothing asked", p)
		}
	})
}

func TestARestartTakesUpWhatThePoolsUsedAndCountsNothingTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		uses := asks{mainOf(apiBuild): 1.5, {docsBuild, "b1"}: 0.5}
		w.work(3*time.Hour, uses)
		before := w.pace("")
		w.stop()
		time.Sleep(10 * time.Second)

		w.start(false)
		if p := w.pace(""); p.Unknown != status.PaceStarting || len(p.Sessions) != 0 || !p.From.IsZero() {
			t.Errorf("before what was used is taken up, the pace is %+v, want none, as it's starting", p)
		}
		w.checkUntold(apiBuild, "what was used isn't taken up yet")
		// Its line is in the ledger before the ledger is read.
		w.ask(mainOf(apiBuild))
		time.Sleep(time.Second)
		synctest.Wait()
		if lines := ledgerLines(t, ledger.Dir(w.cfg.StateDir)); lines[len(lines)-1].At.Before(w.pacing.started) {
			t.Fatal("the ledger hasn't the new router's request yet, so this proves nothing")
		}
		ctx, cancel := context.WithCancel(t.Context())
		var judging sync.WaitGroup
		judging.Go(func() { w.pacing.run(ctx) })
		time.Sleep(time.Minute)
		synctest.Wait()
		after := w.pace("")
		cancel()
		judging.Wait()

		if after.Unknown != "" || !about(after.PercentWorth, before.PercentWorth, 0.01) || !about(after.PercentWorth, pointDollars, 0.01) {
			t.Errorf("a percent is worth $%v after the restart (%q), want the $%v it was", after.PercentWorth, after.Unknown, before.PercentWorth)
		}
		got := make(map[string]float64)
		for _, s := range after.Sessions {
			got[s.ID] = s.Worth
		}
		for _, session := range []string{apiBuild, docsBuild} {
			// The tokens are whole, and one request is a sixtieth of the hour.
			if want := w.up.inHourTo(after.To, session); !about(got[session], want, 0.001) {
				t.Errorf("%s spent $%v in the last hour after the restart, want $%v, each request once", session, got[session], want)
			}
		}
		if len(after.Sessions) != 2 {
			t.Errorf("the pace has %d sessions, want the two", len(after.Sessions))
		}
	})
}

func TestARestartLeavesOutTheRequestsOfAnAccountWhoseRisesItLeavesOut(t *testing.T) {
	both := config.Accounts{{ID: "work", Label: "Work", Pool: defaultPool, Primary: true}, {ID: "side", Label: "Side", Pool: defaultPool}}
	tests := []struct {
		name  string
		after func(cfg *Config)
	}{
		{name: "an account configured no more", after: func(cfg *Config) { cfg.Accounts = cfg.Accounts[:1] }},
		{name: "an account in no pool now", after: func(cfg *Config) { cfg.Accounts[1].Pool = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPacedWorld(t, both, onePool)
				w.on[apiBuild], w.on[docsBuild] = "work", "side"
				w.work(6*time.Hour, asks{mainOf(apiBuild): 1, mainOf(docsBuild): 3})
				w.stop()

				tt.after(&w.cfg)
				w.start(true)
				time.Sleep(time.Second)
				synctest.Wait()
				p := w.pace(defaultPool)
				if !about(p.PercentWorth, pointDollars, 0.02) || !about(p.Used, 0.01, 0.02) || len(p.Sessions) != 1 || p.Sessions[0].ID != apiBuild {
					t.Errorf("without side, the pace is %+v, want a percent worth $%v, and work's use alone, 1%% of an account", p, pointDollars)
				}
			})
		})
	}
}

func TestAHookThatGaveUpLeavesItsSessionToBeTold(t *testing.T) {
	var ago atomic.Int64
	ago.Store(int64(3 * time.Hour))
	w := newSteppedWorld(t, func() time.Time { return time.Now().Add(-time.Duration(ago.Load())) }, func(d time.Duration) { ago.Add(-int64(d)) })
	w.work(3*time.Hour, asks{mainOf(apiBuild): 2})
	path := filepath.Join(shortDir(t), "control.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}

	began := time.Now()
	if _, _, err := NewClient(path).PaceTold(t.Context(), apiBuild); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("PaceTold() error = %v before the router serves, want it given up on", err)
	}
	gaveUp := time.Now()
	control, answered := w.Control(), make(chan time.Time, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		control.ServeHTTP(rw, r)
		answered <- untilIn(r.URL.Query())
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	select {
	case until := <-answered:
		if until.Before(began.Add(toldTimeout).Truncate(time.Millisecond)) || until.After(gaveUp) {
			t.Errorf("the client said it would give up at %v, want when it did, from %v to %v", until, began.Add(toldTimeout), gaveUp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the router never took up the request given up on")
	}

	if paced := w.toldEvents(); len(paced) != 0 {
		t.Errorf("the router tells of api-build told, %+v, want no event of a hook that gave up", paced)
	}
	if _, ok := w.toldBy(apiBuild, "&until="+untilSaid(time.Now().Add(time.Hour))); !ok {
		t.Error("api-build was told nothing by the next hook, want it told")
	}
}

func TestASessionIsToldNothingWithoutAWholeWaitToHearIt(t *testing.T) {
	clock := newSleepingClock(t)
	w := newSteppedWorld(t, clock.read, clock.pass)
	w.work(3*time.Hour, asks{mainOf(apiBuild): 2})
	for name, until := range map[string]string{
		"no deadline":                  "",
		"a deadline that doesn't read": "&until=soon",
		"a deadline now":               "&until=" + untilSaid(clock.read()),
		"a deadline past":              "&until=" + untilSaid(clock.read().Add(-time.Second)),
	} {
		if told, ok := w.toldBy(apiBuild, until); ok {
			t.Errorf("with %s, api-build was told %+v, want nothing", name, told)
		}
	}
	// So the wait for the pool counts.
	w.state.paces.ask("", apiBuild, clock.read(), func() time.Time {
		if w.state.paces.mu.TryLock() {
			w.state.paces.mu.Unlock()
			t.Error("the time was read before the pool was held, want it read once it is")
		}
		return clock.read()
	})
	if _, ok := w.told(apiBuild); !ok || len(w.toldEvents()) != 1 {
		t.Errorf("a hook in time was told %t, and %d tellings have an event, want it told, and it alone", ok, len(w.toldEvents()))
	}
}

func TestASleepIsntTheLastHour(t *testing.T) {
	clock := newSleepingClock(t)
	w := newSteppedWorld(t, clock.read, clock.pass)
	uses := asks{mainOf(apiBuild): 2}
	w.work(3*time.Hour, uses)

	clock.sleep(8 * time.Hour)
	w.checkUntold(apiBuild, "the last judgement is from before a night asleep")
	w.pass(time.Minute)
	w.checkUntold(apiBuild, "the pool used nothing in the last hour, all of it asleep")
}

func TestATellingsHourRunsOnThroughASleep(t *testing.T) {
	clock := newSleepingClock(t)
	w := newSteppedWorld(t, clock.read, clock.pass)
	uses := asks{mainOf(apiBuild): 4}
	w.work(3*time.Hour, uses)
	if _, ok := w.told(apiBuild); !ok {
		t.Fatal("api-build was told nothing three hours in")
	}
	// The sleep starts the half hour a verdict must stand again.
	clock.sleep(20 * time.Minute)
	w.work(39*time.Minute, uses)
	w.checkUntold(apiBuild, "it was told 59 minutes ago, 20 of them asleep")
	w.work(time.Minute, uses)
	if _, ok := w.told(apiBuild); !ok {
		t.Error("api-build was told nothing an hour on, 20 minutes of it asleep, want it told again")
	}
}

func TestAPoolThatUsedNothingForAnHourIsPlayedOnlyWhenAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		w.work(3*time.Hour, asks{mainOf(apiBuild): 2})
		if last := w.state.paces.lastPlayed(""); last.at.IsZero() {
			t.Fatal("the pool wasn't played while it was in use")
		}
		time.Sleep(62 * time.Minute)
		synctest.Wait()

		if last := w.state.paces.lastPlayed(""); !last.at.IsZero() {
			t.Errorf("the pool was played at %v, want no play an hour after its last request", last.at)
		}
		w.checkUntold(apiBuild, "the pool is idle")
		idle := w.pace("")
		if !about(idle.CanTake, 0.54/96, 0.02) || !idle.Until.Equal(w.up.weeks[workToken].ResetsAt) || idle.Used != 0 {
			t.Errorf("asked, the idle pool's pace is %+v, want what it can take and until when, with nothing used", idle)
		}
		asked := w.state.paces.lastPlayed("")
		time.Sleep(time.Second)
		w.pace("")
		if again := w.state.paces.lastPlayed(""); again.at.IsZero() || !again.at.Equal(asked.at) {
			t.Errorf("asked again a second on, it was played at %v, want it kept from %v", again.at, asked.at)
		}
	})
}

func TestAnAccountThatChangesPoolsTakesNoPaceWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		accounts := pooledAccounts()
		w := newPacedWorld(t, accounts, testPools)
		w.work(2*time.Hour, asks{mainOf(apiBuild): 2})
		was := w.pace(defaultPool)

		moved := slices.Clone(w.cfg.Accounts)
		moved[0].Pool, moved[2].Primary = acmePool, true
		w.state.pools.follow(moved, testPools)
		time.Sleep(2 * time.Minute)
		synctest.Wait()

		stays, takes := w.pace(defaultPool), w.pace(acmePool)
		if stays.PoolLabel != "Default" || !about(stays.PercentWorth, was.PercentWorth, 1e-6) || len(stays.Sessions) != 1 {
			t.Errorf("work gone, Default's pace is %+v, want what it had used kept, as in %+v", stays, was)
		}
		if takes.PoolID != acmePool || takes.Unknown != status.PaceTooLittleUse || len(takes.Sessions) != 0 {
			t.Errorf("work joined, Acme's pace is %+v, want none of what work had used", takes)
		}
	})
}

func TestTheFirstPoolTakesThePaceKeptFromBeforePools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		w.work(3*time.Hour, asks{mainOf(apiBuild): 2})
		was := w.pace("")
		pooled := slices.Clone(w.cfg.Accounts)
		pooled[0].Pool = defaultPool
		w.state.pools.follow(pooled, testPools)

		p := w.pace(defaultPool)
		if p.PercentWorth != was.PercentWorth || len(p.Sessions) != 1 {
			t.Errorf("with pools, the first's pace is %+v, want the %+v from before", p, was)
		}
		if other := w.pace(acmePool); len(other.Sessions) != 0 {
			t.Errorf("with pools, Acme's pace is %+v, want nothing from before them", other)
		}
		if _, ok := w.told(apiBuild); !ok {
			t.Error("api-build, last routed before pools, was told nothing in the first pool, want it told")
		}
	})
}

func TestOnlyPricedWorkIsUseOfAPool(t *testing.T) {
	line := ledger.Line{At: start, TotalMS: 90_000, Kind: ledger.KindMessage, Session: "one", Name: "API build", Model: opus, Attempts: 1,
		AgentID: "a1", Usage: json.RawMessage(`{"output_tokens":100000}`)}
	tests := []struct {
		name string
		of   func(l *ledger.Line)
		want pace.Request
		ok   bool
	}{
		{name: "a request, as of when it ended", want: pace.Request{At: start.Add(90 * time.Second), Session: "one", Subagent: "a1", Name: "API build", Dollars: 2}, ok: true},
		{name: "a quota check", of: func(l *ledger.Line) { l.Kind = ledger.KindCheck }},
		{name: "a count of tokens", of: func(l *ledger.Line) { l.Kind = ledger.KindCount }},
		{name: "a model with no price", of: func(l *ledger.Line) { l.Model = "claude-test-2" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := line
			if tt.of != nil {
				tt.of(&l)
			}
			got, ok := spentOn(&l)
			if ok != tt.ok || ok && got != tt.want {
				t.Errorf("spentOn() = %+v, %t, want %+v, %t", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestThePaceIsAskedOfAPoolThereIs(t *testing.T) {
	r := newPoolsRouter(t, at(start), true)
	rec := askControl(t, r, http.MethodGet, "/pace?pool="+unconfigured, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), unconfigured) {
		t.Errorf("GET /pace of a pool there isn't was answered %d: %s, want it refused", rec.Code, rec.Body)
	}
}
