package router

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	u.spent = append(u.spent, pace.Request{At: time.Now(), Session: of.session, Subagent: of.subagent, Dollars: points * pointDollars})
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
	t    *testing.T
	cfg  Config
	up   *weekUpstream
	stop func()
}

// Each account is an Ultra, 40% through a week that resets in 100 hours, so one
// alone can take 0.6% of it an hour.
func newPacedWorld(t *testing.T, accounts config.Accounts, pools config.Pools) *pacedWorld {
	t.Helper()
	cfg := testConfig(time.Now, &stubProber{}, poolTokens.Read)
	cfg.Accounts, cfg.Pools, cfg.StateDir = slices.Clone(accounts), pools, t.TempDir()
	week := quota.Window{Key: "7d", Utilization: 0.4, ResetsAt: time.Now().Add(100 * time.Hour)}
	up := &weekUpstream{weeks: make(map[string]quota.Window), asks: make(asks)}
	for i := range cfg.Accounts {
		cfg.Accounts[i].Plan = config.PlanUltra
	}
	for _, token := range poolTokens {
		up.weeks[token] = week
	}
	w := &pacedWorld{t: t, cfg: cfg, up: up}
	w.start(true)
	return w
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
			w.ask(of, "")
		}
		time.Sleep(time.Minute)
	}
}

func (w *pacedWorld) ask(of asker, pool string) {
	w.t.Helper()
	req := claudeCodeAsks(w.t.Context(), "/v1/messages", of.session, strings.NewReader(opusAsked))
	req.Header.Set(claude.AgentHeader, of.subagent)
	req.Header.Set(DirHeader, "~/Code/"+of.session)
	req.Header.Set(ProjectHeader, "~/Code/"+of.session)
	req.Header.Set(NameHeader, of.session+" (named)")
	req.Header.Set(PoolHeader, pool)
	rec := httptest.NewRecorder()
	w.Proxy().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%+v's request was answered %d: %s", of, rec.Code, rec.Body)
	}
}

func (w *pacedWorld) told(session string) (status.PaceTold, bool) {
	w.t.Helper()
	rec := askControl(w.t, w.Router, http.MethodPost, "/pace/told?session="+session, "")
	if rec.Code == http.StatusNoContent && rec.Body.Len() == 0 {
		return status.PaceTold{}, false
	}
	var told status.PaceTold
	decodedOK(w.t, rec, &told)
	return told, true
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

		gone, leave := context.WithCancel(t.Context())
		leave()
		w.Control().ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(gone, http.MethodPost, "/pace/told?session="+apiBuild, nil))
		told, ok := w.told(apiBuild)
		if !ok {
			t.Fatalf("api-build, whose first hook had given up, was told nothing three hours in, the pool's pace %+v", w.pace(""))
		}
		// 0.54 of the week is left for some 97 hours.
		can := 0.54 / 97
		for _, f := range []struct {
			name      string
			got, want float64
		}{
			{"pool_used", told.PoolUsed, 0.02}, {"can_take", told.CanTake, can}, {"used", told.Used, 0.02}, {"come_to", told.ComeTo, can},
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

		var paced []status.Event
		for _, e := range w.recent.events() {
			if e.Kind == status.EventPaced {
				paced = append(paced, e)
			}
		}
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

func TestSessionsAreToldTheSameProportionAndAShortOneNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPacedWorld(t, onlyWork, nil)
		uses := asks{mainOf(apiBuild): 1.5, {docsBuild, "b1"}: 0.5}
		w.work(150*time.Minute, uses)
		uses[mainOf(web)] = 1
		w.work(30*time.Minute, uses)

		api, apiTold := w.told(apiBuild)
		docs, docsTold := w.told(docsBuild)
		if !apiTold || !docsTold {
			t.Fatalf("told api-build %t and docs-build %t, want both", apiTold, docsTold)
		}
		if share := api.CanTake / api.PoolUsed; !about(api.ComeTo/api.Used, share, 1e-9) || !about(docs.ComeTo/docs.Used, share, 1e-9) {
			t.Errorf("api-build was told to come from %v to %v, and docs-build from %v to %v, want each to come to %v of its use", api.Used, api.ComeTo, docs.Used, docs.ComeTo, share)
		}
		w.checkUntold(web, "it's only half an hour old")
		w.checkUntold("never-seen", "the router doesn't know it")

		p := w.pace("")
		untold := make(map[string]status.Untold)
		for _, s := range p.Sessions {
			untold[s.ID] = s.Untold
		}
		if want := map[string]status.Untold{apiBuild: "", docsBuild: "", web: status.UntoldNew}; !reflect.DeepEqual(untold, want) {
			t.Errorf("the pace has why each session isn't told as %q, want %q", untold, want)
		}
		if p.Sessions[0].Name != "api-build (named)" {
			t.Errorf("the first session is named %q, want api-build's name", p.Sessions[0].Name)
		}
	})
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
		w.ask(mainOf(apiBuild), "")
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
		if !about(idle.CanTake, 0.54/96, 0.02) || !idle.Until.Equal(w.up.weeks[workToken].ResetsAt) || idle.Used != 0 || idle.Advice != "" {
			t.Errorf("asked, the idle pool's pace is %+v, want what it can take and until when, and no advice", idle)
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
