package router_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

const (
	workToken     = "test-token-work"
	sideToken     = "test-token-side"
	personalToken = "test-token-personal"
	sessionID     = "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e"
	opus          = "claude-opus-5-5"
	messages      = `{"model":"claude-opus-5-5","max_tokens":32000,"messages":[{"role":"user","content":"hello"}],"stream":true}`
)

var now = time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)

var (
	session   = quota.Window{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC), Status: quota.StatusAllowed}
	week      = quota.Window{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC), Status: quota.StatusAllowedWarning}
	fableWeek = quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 0.05, ResetsAt: time.Date(2026, 10, 4, 1, 10, 0, 0, time.UTC), Status: quota.StatusAllowed}
)

// personal has no token.
func testConfig(upstream string) router.Config {
	return router.Config{
		Accounts: []config.Account{
			{ID: "work", Label: "Work"},
			{ID: "personal", Label: "Personal"},
			{ID: "side", Label: "Side"},
		},
		Token:    tokenstest.Files{"work": workToken, "side": sideToken}.Read,
		Upstream: upstream,
		Provider: claude.Provider{},
		Prober:   &fakeProber{},
		Policy: score.Policy{
			Shared:     claude.SharedWindows(),
			Perishable: claude.PerishableWindow,
			Tiebreak:   claude.TiebreakWindow,
			Started:    claude.StartedWindow,
			Pressure:   claude.PressureWindow,
		},
		Now:     func() time.Time { return now },
		Version: "1.2.3",
	}
}

var personalMissing = tokenstest.Missing("personal").Error()

// Leaves out the pace and allowance the status document works out.
func asRead(windows []quota.Window) []quota.Window {
	read := slices.Clone(windows)
	for i := range read {
		read[i].Pace, read[i].Allowance = nil, quota.Allowance{}
	}
	return read
}

// Tokens for all three accounts, so requests can go out on personal too.
func withPersonalToken(cfg *router.Config) {
	read := cfg.Token
	cfg.Token = func(id string) (tokens.Token, error) {
		if id == "personal" {
			return tokens.Parse(personalToken)
		}
		return read(id)
	}
}

func withTokenFiles(t *testing.T) (tokens.Store, func(*router.Config)) {
	t.Helper()
	store := tokens.NewStore(t.TempDir(), os.Getuid())
	writeToken(t, store, "work", workToken)
	writeToken(t, store, "side", sideToken)
	return store, func(cfg *router.Config) { cfg.Token, cfg.Taken = store.Read, store.Taken }
}

func writeToken(t *testing.T, store tokens.Store, id, secret string) {
	t.Helper()
	writeTokenTaken(t, store, id, secret, now)
}

func writeTokenTaken(t *testing.T, store tokens.Store, id, secret string, taken time.Time) {
	t.Helper()
	token, err := tokens.Parse(secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(id, token, taken); err != nil {
		t.Fatal(err)
	}
}

func newRouter(t *testing.T, upstream string) *router.Router {
	t.Helper()
	return newRouterFrom(t, testConfig(upstream))
}

func newRouterFrom(t *testing.T, cfg router.Config) *router.Router {
	t.Helper()
	rt, err := router.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return rt
}

func serveProxy(t *testing.T, rt *router.Router) string {
	t.Helper()
	srv := httptest.NewServer(rt.Proxy())
	t.Cleanup(srv.Close)
	return srv.URL
}

type received struct {
	method, path, query string
	header              http.Header
	body                []byte
}

type upstream struct {
	*httptest.Server

	mu       sync.Mutex
	requests []received
}

func newUpstream(t *testing.T, answer http.HandlerFunc) *upstream {
	t.Helper()
	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("upstream: read request body: %v", err)
		}
		u.mu.Lock()
		u.requests = append(u.requests, received{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), body: body})
		u.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		answer(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func answerOK(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, `{"type":"message"}`)
}

func answerWith(status int, windows ...quota.Window) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		reportWindows(w.Header(), windows)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"type":"message"}`)
	}
}

func reportWindows(h http.Header, windows []quota.Window) {
	for _, win := range windows {
		prefix := "anthropic-ratelimit-unified-" + win.Key + "-"
		h.Set(prefix+"utilization", strconv.FormatFloat(win.Utilization, 'f', -1, 64))
		if !win.ResetsAt.IsZero() {
			h.Set(prefix+"reset", strconv.FormatInt(win.ResetsAt.Unix(), 10))
		}
		h.Set(prefix+"status", string(win.Status))
	}
}

func (u *upstream) only(t *testing.T) received {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.requests) != 1 {
		t.Fatalf("upstream received %d requests, want 1", len(u.requests))
	}
	return u.requests[0]
}

func (u *upstream) all() []received {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.requests)
}

func (u *upstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.requests)
}

func (u *upstream) accounts() []string {
	bearers := u.bearers()
	ids := make([]string, len(bearers))
	for i, token := range bearers {
		ids[i] = accountOf(token)
	}
	return ids
}

func (u *upstream) bearers() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	tokens := make([]string, len(u.requests))
	for i, r := range u.requests {
		tokens[i] = bearerOf(&http.Request{Header: r.header})
	}
	return tokens
}

func (u *upstream) bodies() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	bodies := make([]string, len(u.requests))
	for i, r := range u.requests {
		bodies[i] = string(r.body)
	}
	return bodies
}

func claudeCode(token string) http.Header {
	return http.Header{
		"Authorization":            {"Bearer " + token},
		"Anthropic-Version":        {"2023-06-01"},
		"Anthropic-Beta":           {"oauth-2025-04-20"},
		"Accept-Encoding":          {"gzip, br"},
		"Content-Type":             {"application/json"},
		"User-Agent":               {"claude-cli/2.1.300 (external, cli)"},
		"X-Claude-Code-Session-Id": {sessionID},
	}
}

// Asks only for the encodings Claude Code offers that the router can count an
// answer in.
func routedOn(token string) http.Header {
	return with(with(claudeCode(workToken), "Authorization", "Bearer "+token), "Accept-Encoding", "gzip")
}

func with(h http.Header, name, value string) http.Header {
	h = h.Clone()
	if value == "" {
		h.Del(name)
	} else {
		h.Set(name, value)
	}
	return h
}

// Its transport adds no Accept-Encoding, so header is all the proxy is sent.
func send(t *testing.T, method, url string, header http.Header, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(req.Header, header)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	t.Cleanup(transport.CloseIdleConnections)
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return string(body)
}

func checkHeader(t *testing.T, got received, want http.Header) {
	t.Helper()
	got.header.Del("Content-Length")
	if !reflect.DeepEqual(got.header, want) {
		t.Errorf("upstream got header\n%v\nwant\n%v", sorted(got.header), sorted(want))
	}
}

func sorted(h http.Header) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(h)) {
		fmt.Fprintf(&b, "%s: %s\n", name, strings.Join(h[name], ", "))
	}
	return b.String()
}

type fakeProber struct {
	mu       sync.Mutex
	readings map[string]probeResult
	tokens   []string
}

type probeResult struct {
	usage    quota.Usage
	models   map[string][]string
	admitted bool
	err      error
}

func (p *fakeProber) Probe(_ context.Context, token string, _ http.RoundTripper) (quota.Probe, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens = append(p.tokens, token)
	r := p.readings[token]
	return quota.Probe{Usage: r.usage, Models: r.models, Admitted: r.admitted}, r.err
}

func (p *fakeProber) answer(token string, r probeResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readings == nil {
		p.readings = make(map[string]probeResult)
	}
	p.readings[token] = r
}

func (p *fakeProber) probed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(slices.Values(p.tokens))
}

func (p *fakeProber) probes(token string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(p.tokens), func(t string) bool { return t != token }))
}

func readingEvery(windows ...quota.Window) *fakeProber {
	p := &fakeProber{}
	for _, token := range []string{workToken, sideToken, personalToken} {
		p.answer(token, probeResult{usage: quota.Usage{Windows: windows}})
	}
	return p
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Reports the Fable week only on Fable requests, as the real API does.
type accountsAPI struct {
	*upstream

	mu      sync.Mutex
	windows map[string][]quota.Window
	scripts map[string][]http.HandlerFunc
}

func newAccountsAPI(t *testing.T) *accountsAPI {
	t.Helper()
	api := &accountsAPI{windows: make(map[string][]quota.Window), scripts: make(map[string][]http.HandlerFunc)}
	api.upstream = newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if answer, ok := api.scripted(bearerOf(r)); ok {
			answer(w, r)
			return
		}
		windows := api.of(bearerOf(r))
		if (claude.Provider{}).Family(modelOf(t, r)) != "fable" {
			windows = slices.DeleteFunc(windows, func(w quota.Window) bool { return w.Key == "7d_oi" })
		}
		answerWith(http.StatusOK, windows...)(w, r)
	})
	return api
}

func (a *accountsAPI) script(token string, answers ...http.HandlerFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.scripts[token] = append(a.scripts[token], answers...)
}

func (a *accountsAPI) scripted(token string) (http.HandlerFunc, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	answers := a.scripts[token]
	if len(answers) == 0 {
		return nil, false
	}
	a.scripts[token] = answers[1:]
	return answers[0], true
}

func modelOf(t *testing.T, r *http.Request) string {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("upstream: read request body: %v", err)
	}
	model, _, _ := (claude.Provider{}).Asks(body)
	return model
}

func (a *accountsAPI) set(token string, windows ...quota.Window) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.windows[token] = windows
}

func (a *accountsAPI) of(token string) []quota.Window {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.windows[token])
}

func (u *upstream) lastAccount() string {
	accounts := u.accounts()
	return accounts[len(accounts)-1]
}

func accountOf(token string) string {
	return map[string]string{workToken: "work", sideToken: "side", personalToken: "personal"}[token]
}

func bearerOf(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func limitReached(message string, windows ...quota.Window) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		reportWindows(w.Header(), windows)
		w.Header().Set("Anthropic-Ratelimit-Unified-Status", "rejected")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"rate_limit_error","message":%q}}`, message)
	}
}

type eventLog struct {
	mu     sync.Mutex
	events []router.Event
}

func (l *eventLog) hear(e router.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

func (l *eventLog) heard() []router.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events)
}

// Every new session brings one, so a test of other events looks past them.
func isStart(e router.Event) bool {
	_, started := e.(router.SessionStarted)
	return started
}

// Request ids count up from a random start.
func unnamed(events []router.Event) []router.Event {
	events = slices.Clone(events)
	for i, e := range events {
		switch e := e.(type) {
		case router.Refused:
			e.Request = ""
			events[i] = e
		case router.RefusalLifted:
			e.Request = ""
			events[i] = e
		}
	}
	return events
}

// t.TempDir's path can be too long for a unix socket on macOS.
func shortTempDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
