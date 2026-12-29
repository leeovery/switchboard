package router

import (
	"context"
	"maps"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

const (
	workToken = "test-token-work"
	sideToken = "test-token-side"
	// For a refusal whose request doesn't matter.
	someRequest = "a1b2c3d4"
)

// Sonnet's thinking is bound to the account that produced it.
const (
	opus   = "claude-opus-5-5"
	haiku  = "claude-haiku-4-5-20251001"
	fable  = "claude-fable-5-1"
	sonnet = "claude-sonnet-5-5"
)

var start = time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)

var (
	session   = quota.Window{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC), Status: quota.StatusAllowed}
	week      = quota.Window{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC), Status: quota.StatusAllowedWarning}
	fableWeek = quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 0.05, ResetsAt: time.Date(2026, 10, 4, 1, 10, 0, 0, time.UTC), Status: quota.StatusAllowed}
)

var testPolicy = score.Policy{Shared: []string{"5h", "7d"}, Perishable: "7d", Tiebreak: "5h", Started: "5h", Pressure: "5h"}

// personal has no token.
var testConfigured = []config.Account{
	{ID: "work", Label: "Work"},
	{ID: "personal", Label: "Personal"},
	{ID: "side", Label: "Side"},
}

var testTokens = tokenstest.Files{"work": workToken, "side": sideToken}

var personalMissing = tokenstest.Missing("personal").Error()

func testAccounts() accounts {
	return resolve(testConfigured, testTokens.Read, unrecorded)
}

func newTestState(clock *testClock) *state {
	return newState(testAccounts(), unpooled(), testPolicy, claude.Provider{}.Family, clock.read, unkept, unkept)
}

func newTestFile(now func() time.Time, as accounts) *stateFile {
	changes := newChanges()
	usage := newState(as, unpooled(), testPolicy, claude.Provider{}.Family, now, changes.note, changes.routine)
	return newStateFile(now, changes, newSessions(now, changes.note, changes.routine), as, usage, newYearsTold(changes.note), heirs{accounts: as.configured()}, claude.Provider{}.RefusedReadIn)
}

// Not a whole reading, so it retires no window: most tests read part of an
// account's windows.
func (s *state) record(id string, windows []quota.Window, sent moment) []LimitLifted {
	return s.recordAnswer(id, windows, sent, false)
}

func stillHeld(string) tokenKept { return tokenKept{same: true, usable: true} }

func queueing(heard *[]readings.Reading) func([]readings.Reading) bool {
	return func(read []readings.Reading) bool {
		*heard = append(*heard, read...)
		return true
	}
}

func unkept() {}

func unheeded(Event) {}

type changeCount int

func (c *changeCount) hear() {
	*c++
}

func newTestRouter(t *testing.T, now func() time.Time, prober Prober) *Router {
	t.Helper()
	return newTestRouterReading(t, now, prober, testTokens.Read)
}

func newTestRouterReading(t *testing.T, now func() time.Time, prober Prober, read func(id string) (tokens.Token, error)) *Router {
	t.Helper()
	return newTestRouterOf(t, testConfig(now, prober, read))
}

func testConfig(now func() time.Time, prober Prober, read func(id string) (tokens.Token, error)) Config {
	return Config{
		Accounts: testConfigured,
		Token:    read,
		Upstream: "http://127.0.0.1:1",
		Provider: claude.Provider{},
		Prober:   prober,
		Policy:   testPolicy,
		Now:      now,
	}
}

func newTestRouterOf(t testing.TB, cfg Config) *Router {
	t.Helper()
	r, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return r
}

func choose(ctx context.Context, r *Router, req Request) Choice {
	return r.proxy.chooser.Choose(ctx, req)
}

func assign(s *sessions, k key, pin string, d decision, at time.Time) {
	assignFor(s, Request{Session: k.session, Pool: k.pool, Model: k.model, Pin: pin}, d, at)
}

func assignFor(s *sessions, req Request, d decision, at time.Time) {
	s.remember(req, s.lookup(req.key()).current, d, at)
}

func at(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

// t.TempDir's path can be too long for a unix socket on macOS.
func shortDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

type testClock struct {
	now time.Time
}

func (c *testClock) read() time.Time {
	return c.now
}

// With a gate, each probe waits for it to close, or for its context to end.
type stubProber struct {
	readings map[string]quota.Probe
	errs     map[string]error
	gate     chan struct{}

	mu     sync.Mutex
	probes map[string]int
}

func (p *stubProber) Probe(ctx context.Context, token string, _ http.RoundTripper) (quota.Probe, error) {
	p.mu.Lock()
	if p.probes == nil {
		p.probes = make(map[string]int)
	}
	p.probes[token]++
	p.mu.Unlock()
	if p.gate != nil {
		select {
		case <-p.gate:
		case <-ctx.Done():
			return quota.Probe{}, ctx.Err()
		}
	}
	return p.readings[token], p.errs[token]
}

func (p *stubProber) counts() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.probes)
}

func probed(models map[string][]string, windows ...quota.Window) quota.Probe {
	return quota.Probe{Windows: windows, Models: models}
}

func beforePools() poolRead {
	return poolRead{pools: unpooled().current()}
}

func (r *Router) readOf(pool string) poolRead {
	return r.state.poolReadOf(r.state.pools.current(), pool)
}

// The answer doesn't say when each window resets.
func (s *state) limit(id string, windows []string, until time.Time, sent moment) (LimitReached, bool) {
	return s.reachLimit(id, quota.Outcome{Verdict: quota.LimitReached, Rejected: windows, LimitedUntil: until}, sent)
}

func pinnedIn(t *testing.T, r *Router, pool string, pin status.Pin) {
	t.Helper()
	if err := r.pinTo(r.readOf(pool), pin, false, ByCLI); err != nil {
		t.Fatalf("pinTo(%s, %+v) = %v", pool, pin, err)
	}
}

func (r *Router) poolPin(pool string) status.Pin {
	return r.sessions.pinsNow()[pool]
}
