package router_test

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

func TestClientHealth(t *testing.T) {
	client := router.NewClient(serveControl(t, newRouter(t, "http://127.0.0.1:1")))

	got, err := client.Health(t.Context())
	if err != nil {
		t.Fatalf("Health() error = %v", err)
	}
	if want := (router.Health{OK: true, Version: "1.2.3", PID: os.Getpid(), StartedAt: now, StripsOwnHeaders: true, ReportsPools: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("Health() = %+v, want %+v", got, want)
	}
}

func TestHealthSaysTheRouterStripsItsOwnHeaders(t *testing.T) {
	rt := newRouter(t, "http://127.0.0.1:1")
	rec := httptest.NewRecorder()

	rt.Control().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/health", nil))
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, `"strips_own_headers":true`) {
		t.Errorf("GET /health answered %d %s, want 200, saying the router takes every X-Switchboard- header off what it sends upstream", rec.Code, body)
	}
}

func TestClientHealthOfARouterFromBeforeItStrippedItsOwnHeaders(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "control.sock")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ok": true, "listen": "127.0.0.1:4747", "version": "0.1.0", "pid": 4242, "started_at": "2026-10-03T09:00:00Z"}`)
	})
	serveOn(t, path, mux)

	got, err := router.NewClient(path).Health(t.Context())
	if err != nil || !got.OK || got.StripsOwnHeaders {
		t.Errorf("Health() = %+v, %v, want it healthy, and not taking every X-Switchboard- header off", got, err)
	}
}

// Through JSON, without the weeks the forecast played, which a document doesn't
// give.
func asGiven(t *testing.T, doc status.Document) status.Document {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var given status.Document
	if err := json.Unmarshal(data, &given); err != nil {
		t.Fatal(err)
	}
	return given
}

func TestClientStatus(t *testing.T) {
	up := newUpstream(t, answerWith(http.StatusOK, session, week))
	rt := newRouter(t, up.URL)
	client := router.NewClient(serveControl(t, rt))
	readAll(t, send(t, http.MethodPost, serveProxy(t, rt)+"/v1/messages", claudeCode(workToken), strings.NewReader(messages)))
	waitUntil(t, "the request is done", func() bool { return rt.Status().Router.Requests == 1 })

	got, err := client.Status(t.Context())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	want := status.Document{
		GeneratedAt: now,
		Source:      "router",
		Best:        "work",
		Router:      status.Health{Healthy: true, Requests: 1},
		Sessions:    1,
		Events:      []status.Event{{ID: 1, At: now, Kind: status.EventStarted, Account: "work", Session: sessionID, Model: opus, Reason: "no account has room"}},
		Demand:      &status.Demand{Hold: router.DefaultHold, Learning: true},
		Accounts: []status.Account{
			{ID: "work", Label: "Work", TokenSet: true, FetchedAt: now, Windows: []quota.Window{session, week}, Sessions: 1},
			{ID: "personal", Label: "Personal", Error: personalMissing},
			{ID: "side", Label: "Side", TokenSet: true},
		},
	}.WorkedOut(claude.Policy())
	if want := asGiven(t, want); !reflect.DeepEqual(got, want) {
		t.Errorf("Status() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestClientPin(t *testing.T) {
	tests := []struct {
		name string
		pin  router.PinRequest
		want status.Pin
	}{
		{
			name: "one account, moving running sessions",
			pin:  router.PinRequest{Accounts: []string{"side"}, Move: true},
			want: status.Pin{Accounts: []string{"side"}, Since: now, Move: true},
		},
		{
			name: "several, once each, in the order configured",
			pin:  router.PinRequest{Accounts: []string{"side", "work", "side"}},
			want: status.Pin{Accounts: []string{"work", "side"}, Since: now},
		},
		{
			name: "one, as a switchboard from before pins named several asks",
			pin:  router.PinRequest{Account: "side"},
			want: status.Pin{Accounts: []string{"side"}, Since: now},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := newRouter(t, "http://127.0.0.1:1")
			client := router.NewClient(serveControl(t, rt))

			doc, err := client.Pin(t.Context(), tt.pin)
			if err != nil || !reflect.DeepEqual(doc.Pin, tt.want) || len(doc.Accounts) != 3 {
				t.Errorf("Pin() = %+v, %v, want the status document, pinned %+v", doc, err, tt.want)
			}
			if got := rt.Status().Pin; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("once pinned, the router's pin = %+v, want %+v", got, tt.want)
			}
			doc, err = client.Unpin(t.Context(), false, "")
			if err != nil || !doc.Pin.IsZero() || len(doc.Accounts) != 3 {
				t.Errorf("Unpin() = %+v, %v, want the status document, without a pin", doc, err)
			}
			if _, err := client.Unpin(t.Context(), false, ""); err != nil {
				t.Errorf("Unpin() without a pin: %v, want nil", err)
			}
		})
	}
}

func TestClientPinNamesOneAccountAsARouterFromBeforePinsNamedSeveralReadsIt(t *testing.T) {
	tests := []struct {
		name     string
		accounts []string
		want     map[string]any
	}{
		{name: "one account", accounts: []string{"side"}, want: map[string]any{"accounts": []any{"side"}, "account": "side", "move": false, "force": false}},
		{name: "several", accounts: []string{"work", "side"}, want: map[string]any{"accounts": []any{"work", "side"}, "move": false, "force": false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodies := make(chan map[string]any, 1)
			path := filepath.Join(shortTempDir(t), "control.sock")
			serveOn(t, path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode the pin: %v", err)
				}
				bodies <- body
				_, _ = io.WriteString(w, "{}")
			}))

			if _, err := router.NewClient(path).Pin(t.Context(), router.PinRequest{Accounts: tt.accounts}); err != nil {
				t.Fatalf("Pin() error = %v", err)
			}
			if got := <-bodies; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("POST /pin was sent %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPinningTakesAccountBesideAccounts(t *testing.T) {
	tests := []struct {
		body string
		want []string
	}{
		{body: `{"accounts": ["work"], "account": "work"}`, want: []string{"work"}},
		{body: `{"accounts": ["side"], "account": "work"}`, want: []string{"work", "side"}},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			rt := newRouter(t, "http://127.0.0.1:1")
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/pin", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()

			rt.Control().ServeHTTP(rec, req)
			if got := rt.Status().Pin.Accounts; rec.Code != http.StatusOK || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("POST /pin %s answered %d, pinning %q, want 200, pinning %q, each once in the order configured", tt.body, rec.Code, got, tt.want)
			}
		})
	}
}

func TestPinningReplacesThePin(t *testing.T) {
	rt := newRouter(t, "http://127.0.0.1:1")
	client := router.NewClient(serveControl(t, rt))
	if _, err := client.Pin(t.Context(), router.PinRequest{Accounts: []string{"work", "side"}, Move: true}); err != nil {
		t.Fatalf("Pin() error = %v", err)
	}

	doc, err := client.Pin(t.Context(), router.PinRequest{Accounts: []string{"side"}})
	if want := (status.Pin{Accounts: []string{"side"}, Since: now}); err != nil || !reflect.DeepEqual(doc.Pin, want) {
		t.Errorf("Pin() = pin %+v, %v, want %+v alone", doc.Pin, err, want)
	}
}

func TestClientPinRefusesAnAccountNothingCanGoOutOn(t *testing.T) {
	tests := []struct {
		name string
		// The accounts' token files: work's and side's if nil.
		tokens   tokenstest.Files
		accounts []string
		wantErr  string
	}{
		{
			name:     "an account there's none of",
			accounts: []string{"nope"},
			wantErr:  `there's no account "nope": pin work or side`,
		},
		{
			name:     "an account there's none of, among those there are",
			accounts: []string{"work", "nope", "side"},
			wantErr:  `there's no account "nope": pin work or side`,
		},
		{
			name:     "an account there's none of, with no account to pin",
			tokens:   tokenstest.Files{},
			accounts: []string{"nope"},
			wantErr:  `there's no account "nope", and no account has a usable token to pin`,
		},
		{
			name:     "an account without a usable token",
			accounts: []string{"personal"},
			wantErr:  "account personal has no usable token, so nothing can go out on it: " + personalMissing,
		},
		{
			name:     "an account without a usable token, among those with one",
			accounts: []string{"side", "personal"},
			wantErr:  "account personal has no usable token, so nothing can go out on it: " + personalMissing,
		},
		{
			name:     "an account without a usable token, with no account to pin",
			tokens:   tokenstest.Files{},
			accounts: []string{"work"},
			wantErr:  "account work has no usable token, so nothing can go out on it: " + tokenstest.Missing("work").Error(),
		},
		{
			name:    "no account",
			wantErr: `give the accounts to pin, such as {"accounts": ["work"]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig("http://127.0.0.1:1")
			if tt.tokens != nil {
				cfg.Token = tt.tokens.Read
			}
			rt := newRouterFrom(t, cfg)
			client := router.NewClient(serveControl(t, rt))

			if _, err := client.Pin(t.Context(), router.PinRequest{Accounts: tt.accounts}); err == nil || err.Error() != tt.wantErr {
				t.Errorf("Pin() error = %v, want %q", err, tt.wantErr)
			}
			if got := rt.Status(); !got.Pin.IsZero() || len(got.Events) > 0 {
				t.Errorf("the router's pin = %+v, and its events %+v, want none, and nothing told", got.Pin, got.Events)
			}
		})
	}
}

func TestPinningTakesWhatItAsksFor(t *testing.T) {
	tests := []struct {
		method, path, body string
		wantErr            string
	}{
		{
			method:  http.MethodPost,
			path:    "/pin",
			body:    "side",
			wantErr: `give the accounts to pin as JSON, such as {"accounts": ["work"], "move": false, "force": false}`,
		},
		{
			method:  http.MethodPost,
			path:    "/sessions/" + sessionID + "/pin",
			body:    "side",
			wantErr: `give the account to pin the session to as JSON, such as {"account": "b6s7"}`,
		},
		{
			method:  http.MethodDelete,
			path:    "/pin?force=soon",
			wantErr: `force is true or false, not "soon"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rt := newRouter(t, "http://127.0.0.1:1")
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, strings.NewReader(tt.body))
			rec := httptest.NewRecorder()

			rt.Control().ServeHTTP(rec, req)
			want, _ := json.Marshal(map[string]string{"error": tt.wantErr})
			if got := rec.Body.String(); rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/json" || got != string(want)+"\n" {
				t.Errorf("%s %s answered %d (%s) %s, want 400 (application/json) %s", tt.method, tt.path, rec.Code, rec.Header().Get("Content-Type"), got, want)
			}
		})
	}
}

func TestClientRefresh(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:1")
	prober := readingEvery(session, week)
	cfg.Prober = prober
	client := router.NewClient(serveControl(t, newRouterFrom(t, cfg)))

	got, err := client.Refresh(t.Context(), status.Read{Refresh: 30 * time.Minute})
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	want := status.Document{
		GeneratedAt: now,
		Source:      "router",
		Best:        "work",
		Router:      status.Health{Healthy: true},
		Demand:      &status.Demand{Hold: router.DefaultHold, Learning: true},
		Accounts: []status.Account{
			{ID: "work", Label: "Work", TokenSet: true, FetchedAt: now, Windows: []quota.Window{session, week}},
			{ID: "personal", Label: "Personal", Error: personalMissing},
			{ID: "side", Label: "Side", TokenSet: true, FetchedAt: now, Windows: []quota.Window{session, week}},
		},
	}.WorkedOut(claude.Policy())
	if want := asGiven(t, want); !reflect.DeepEqual(got, want) {
		t.Errorf("Refresh() =\n%+v\nwant the document with what the probes read\n%+v", got, want)
	}
	if probed, want := prober.probed(), []string{sideToken, workToken}; !reflect.DeepEqual(probed, want) {
		t.Errorf("probed %q, want %q", probed, want)
	}
}

func TestClientRefreshAsksASpacedRefreshOnlyForTheLookAfterAReset(t *testing.T) {
	tests := []struct {
		name string
		read status.Read
		want string
	}{
		{name: "R's", read: status.Fresh(), want: `{"max_age":"1m0s"}`},
		{name: "the look's after a reset", read: status.AfterReset(), want: `{"max_age":"1m0s","spaced":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(shortTempDir(t), "control.sock")
			bodies := make(chan string, 1)
			serveOn(t, path, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, _ := io.ReadAll(req.Body)
				bodies <- strings.TrimSpace(string(body))
				_, _ = io.WriteString(w, `{}`)
			}))

			if _, err := router.NewClient(path).Refresh(t.Context(), tt.read); err != nil {
				t.Fatalf("Refresh() error = %v", err)
			}
			if got := <-bodies; got != tt.want {
				t.Errorf("Refresh(%+v) asked %s, want %s", tt.read, got, tt.want)
			}
		})
	}
}

func TestRefreshTakesHowOldUsageCanBe(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "not JSON", body: "30m", wantErr: `give how old usage can be as JSON, such as {"max_age": "30m"}`},
		{name: "a number", body: `{"max_age": 30}`, wantErr: `give how old usage can be as JSON, such as {"max_age": "30m"}`},
		{name: "without it", body: `{}`, wantErr: `give how old usage can be, such as {"max_age": "30m"}`},
		{name: "not a duration", body: `{"max_age": "soon"}`, wantErr: `max_age "soon" isn't a duration, such as 30m`},
		{name: "less than nothing", body: `{"max_age": "-5m"}`, wantErr: "max_age -5m is less than nothing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig("http://127.0.0.1:1")
			prober := &fakeProber{}
			cfg.Prober = prober
			rt := newRouterFrom(t, cfg)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/refresh", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()

			rt.Control().ServeHTTP(rec, req)
			want, _ := json.Marshal(map[string]string{"error": tt.wantErr})
			if got := rec.Body.String(); rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/json" || got != string(want)+"\n" {
				t.Errorf("POST /refresh %s answered %d (%s) %s, want 400 (application/json) %s", tt.body, rec.Code, rec.Header().Get("Content-Type"), got, want)
			}
			if probed := prober.probed(); len(probed) > 0 {
				t.Errorf("probed %q, want nothing", probed)
			}
		})
	}
}

func TestTheRoutersDocumentIsWorkedOutOnceItsPinIsSet(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:1")
	cfg.Prober = readingEvery(session, week)
	client := router.NewClient(serveControl(t, newRouterFrom(t, cfg)))
	if _, err := client.Refresh(t.Context(), status.Read{Refresh: time.Minute}); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}

	doc, err := client.Pin(t.Context(), router.PinRequest{Accounts: []string{"side"}})
	if err != nil {
		t.Fatalf("Pin() error = %v", err)
	}
	if want := []string{"side"}; !slices.Equal(doc.Pool.Accounts, want) || !doc.Pool.Pinned || len(doc.Pool.Windows) != 2 {
		t.Errorf("Pin() gave the pool %+v, want side's alone, pinned, with its two windows", doc.Pool)
	}
	if want := (status.Upcoming{At: session.ResetsAt, Account: "work", Kind: status.UpcomingReset, Window: "5h"}); !slices.Contains(doc.ComingUp, want) {
		t.Errorf("Pin() gave what's coming up as %+v, want work's session resetting among it, %+v", doc.ComingUp, want)
	}
	if work, _ := doc.Account("work"); work.Windows[0].Pace == nil || work.Windows[0].Allowance == (quota.Allowance{}) {
		t.Errorf("Pin() gave work's windows as %+v, want each with its even pace and allowance", work.Windows)
	}
	bare := doc
	bare.Pool, bare.ComingUp, bare.Accounts = status.Pool{}, nil, slices.Clone(doc.Accounts)
	for i := range bare.Accounts {
		bare.Accounts[i].Windows = asRead(bare.Accounts[i].Windows)
	}
	if again := asGiven(t, bare.WorkedOut(claude.Policy())); !reflect.DeepEqual(again, doc) {
		t.Errorf("Pin() gave\n%+v\nwant what its own fields work out to\n%+v", doc, again)
	}
}

func TestClientSession(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, week)
	r.readsAs(sideToken, session, week)
	client := router.NewClient(serveControl(t, r.rt))
	r.ask(t, sessionID, haiku, "side")
	r.clock.advance(time.Minute)
	r.ask(t, sessionID, opus, "work")

	got, err := client.Session(t.Context(), sessionID)
	if err != nil {
		t.Fatalf("Session() error = %v", err)
	}
	later := now.Add(time.Minute)
	want := status.Session{
		ID:  sessionID,
		Pin: "work",
		Assignments: []status.Assignment{
			{Model: opus, Family: "opus", Account: "work", Auto: "work", Pinned: true, Reason: "pinned", AssignedAt: later, LastSeen: later},
			{Model: haiku, Family: "haiku", Account: "side", Auto: "side", Pinned: true, Reason: "pinned", AssignedAt: now, LastSeen: now},
		},
		Account: status.Account{ID: "work", Label: "Work", TokenSet: true, FetchedAt: later, Windows: []quota.Window{session, week}, Sessions: 1},
	}
	if work, _ := r.rt.Status().Account("work"); !reflect.DeepEqual(got.Account, work) || work.Windows[0].Pace == nil {
		t.Errorf("Session() gave the account\n%+v\nwant it as the status document has it, its windows' even pace and allowance among it,\n%+v", got.Account, work)
	}
	got.Account.Windows = asRead(got.Account.Windows)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Session() =\n%+v\nwant, the pin its last request carried, and the account of the model used last,\n%+v", got, want)
	}
}

func TestClientSessionOfASessionNeverSeen(t *testing.T) {
	client := router.NewClient(serveControl(t, newRouter(t, "http://127.0.0.1:1")))

	_, err := client.Session(t.Context(), "0b5c6f2e/../nope")
	if want := "the router hasn't seen session 0b5c6f2e/../nope"; !errors.Is(err, router.ErrUnknownSession) || err.Error() != want {
		t.Errorf("Session() error = %v, want ErrUnknownSession, reading %q", err, want)
	}
}

func TestClientSessionOfASocketThatIsntARouters(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "other.sock")
	serveOn(t, path, http.NotFoundHandler())

	_, err := router.NewClient(path).Session(t.Context(), "nope")
	if want := "the router answered GET /sessions/nope with 404 Not Found"; err == nil || err.Error() != want || errors.Is(err, router.ErrUnknownSession) {
		t.Errorf("Session() error = %v, want %q, and not ErrUnknownSession: something else answers", err, want)
	}
}

func TestClientSessions(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, week)
	r.readsAs(sideToken, session, week)
	client := router.NewClient(serveControl(t, r.rt))
	if got, err := client.Sessions(t.Context()); err != nil || got == nil || len(got) > 0 {
		t.Errorf("Sessions() with none routed = %#v, %v, want an empty list", got, err)
	}
	r.ask(t, "idle", opus, "")
	r.clock.advance(30 * time.Minute)
	r.ask(t, "earlier", opus, "")
	r.clock.advance(31 * time.Minute)
	r.ask(t, "latest", haiku, "side")

	got, err := client.Sessions(t.Context())
	if err != nil {
		t.Fatalf("Sessions() error = %v", err)
	}
	ids := make([]string, len(got))
	for i, s := range got {
		ids[i] = s.ID
	}
	if want := []string{"latest", "earlier"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("Sessions() lists %q, want %q: those routed in the last hour, the one seen last first", ids, want)
	}
	latest := r.clock.read()
	want := status.Session{
		ID:          "latest",
		Pin:         "side",
		Assignments: []status.Assignment{{Model: haiku, Family: "haiku", Account: "side", Auto: "side", Pinned: true, Reason: "pinned", AssignedAt: latest, LastSeen: latest}},
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("Sessions() lists\n%+v\nwant it as Session() gives it, but for its account\n%+v", got[0], want)
	}

	rec := httptest.NewRecorder()
	r.rt.Control().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/sessions", nil))
	var listed []map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 2 {
		t.Fatalf("GET /sessions answered %s (%v), want two sessions", rec.Body, err)
	}
	for _, s := range listed {
		if account, ok := s["account"]; ok {
			t.Errorf("GET /sessions lists a session with account %s, want none", account)
		}
	}
}

func TestClientPinSession(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, week)
	r.readsAs(sideToken, session, week)
	client := router.NewClient(serveControl(t, r.rt))
	r.ask(t, sessionID, opus, "work")

	got, err := client.PinSession(t.Context(), sessionID, "side", "")
	want := status.Session{
		ID:          sessionID,
		Pin:         "side",
		Assignments: []status.Assignment{{Model: opus, Family: "opus", Account: "work", Auto: "work", Pinned: true, PinnedAt: now, Reason: "pinned", AssignedAt: now, LastSeen: now}},
		Account:     status.Account{ID: "work", Label: "Work", TokenSet: true, FetchedAt: now, Windows: []quota.Window{session, week}, Sessions: 1},
	}
	got.Account.Windows = asRead(got.Account.Windows)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("PinSession() =\n%+v, %v\nwant the session as it stands, pinned to side, its next request yet to move it\n%+v", got, err, want)
	}

	got, err = client.UnpinSession(t.Context(), sessionID, "")
	want.Pin, want.Assignments[0].PinnedAt = "", time.Time{}
	got.Account.Windows = asRead(got.Account.Windows)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("UnpinSession() =\n%+v, %v\nwant the session as it stands, with no pin of its own\n%+v", got, err, want)
	}
}

func TestClientPinSessionRefuses(t *testing.T) {
	tests := []struct {
		name        string
		pin         func(ctx context.Context, c *router.Client) error
		wantErr     string
		wantUnknown bool
	}{
		{
			name: "a session never seen, pinned",
			pin: func(ctx context.Context, c *router.Client) error {
				_, err := c.PinSession(ctx, "nope", "side", "")
				return err
			},
			wantErr:     "the router hasn't seen session nope",
			wantUnknown: true,
		},
		{
			name: "a session never seen, unpinned",
			pin: func(ctx context.Context, c *router.Client) error {
				_, err := c.UnpinSession(ctx, "nope", "")
				return err
			},
			wantErr:     "the router hasn't seen session nope",
			wantUnknown: true,
		},
		{
			name: "an account there's none of",
			pin: func(ctx context.Context, c *router.Client) error {
				_, err := c.PinSession(ctx, sessionID, "nope", "")
				return err
			},
			wantErr: `there's no account "nope": pin work or side`,
		},
		{
			name: "an account without a usable token",
			pin: func(ctx context.Context, c *router.Client) error {
				_, err := c.PinSession(ctx, sessionID, "personal", "")
				return err
			},
			wantErr: "account personal has no usable token, so nothing can go out on it: " + personalMissing,
		},
		{
			name: "no account",
			pin: func(ctx context.Context, c *router.Client) error {
				_, err := c.PinSession(ctx, sessionID, "", "")
				return err
			},
			wantErr: `give the account to pin, such as {"account": "b6s7"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouted(t)
			r.readsAs(workToken, session, week)
			r.readsAs(sideToken, session, week)
			client := router.NewClient(serveControl(t, r.rt))
			r.ask(t, sessionID, opus, "")

			err := tt.pin(t.Context(), client)
			if err == nil || err.Error() != tt.wantErr || errors.Is(err, router.ErrUnknownSession) != tt.wantUnknown {
				t.Errorf("error = %v, want %q, ErrUnknownSession %v", err, tt.wantErr, tt.wantUnknown)
			}
			if got, err := client.Session(t.Context(), sessionID); err != nil || got.Pin != "" {
				t.Errorf("the session is %+v (%v), want it without a pin, as it was", got, err)
			}
			if events := r.rt.Status().Events; len(events) != 1 || events[0].Kind != status.EventStarted {
				t.Errorf("the router's events are %+v, want the session started alone: nothing told", events)
			}
		})
	}
}

func TestPinningIsToldAsAnEventSayingWhoAsked(t *testing.T) {
	requests := []struct {
		name         string
		pinned       bool
		method, path string
		body         map[string]any
		want         status.Event
	}{
		{
			name:   "the pool's pin set",
			method: http.MethodPost,
			path:   "/pin",
			body:   map[string]any{"accounts": []string{"side", "work"}, "move": true, "force": true},
			want:   status.Event{Kind: status.EventPin, Account: "work", Accounts: []string{"work", "side"}, Move: true, Force: true},
		},
		{
			name:   "the pool's pin set to one account, as a switchboard from before asks",
			method: http.MethodPost,
			path:   "/pin",
			body:   map[string]any{"account": "side"},
			want:   status.Event{Kind: status.EventPin, Account: "side", Accounts: []string{"side"}},
		},
		{
			name:   "the pool's pin cleared",
			pinned: true,
			method: http.MethodDelete,
			path:   "/pin",
			want:   status.Event{Kind: status.EventAuto, Accounts: []string{"work", "side"}},
		},
		{
			name:   "the pool's pin cleared, with every session's own",
			pinned: true,
			method: http.MethodDelete,
			path:   "/pin?force=true",
			want:   status.Event{Kind: status.EventAuto, Accounts: []string{"work", "side"}, Force: true},
		},
		{
			name:   "a session's own pin set",
			method: http.MethodPost,
			path:   "/sessions/" + sessionID + "/pin",
			body:   map[string]any{"account": "side"},
			want:   status.Event{Kind: status.EventPin, Account: "side", Session: sessionID},
		},
		{
			name:   "a session's own pin cleared",
			method: http.MethodDelete,
			path:   "/sessions/" + sessionID + "/pin",
			want:   status.Event{Kind: status.EventAuto, Account: "work", Session: sessionID},
		},
	}
	for _, rq := range requests {
		for _, by := range []string{"", "cli", "dashboard"} {
			t.Run(rq.name+", by "+cmp.Or(by, "no one"), func(t *testing.T) {
				r := newRouted(t)
				r.readsAs(workToken, session, week)
				r.readsAs(sideToken, session, week)
				r.ask(t, sessionID, opus, "work")
				if rq.pinned {
					askControl(t, r.rt, http.MethodPost, "/pin", map[string]any{"accounts": []string{"work", "side"}})
				}
				path, body := rq.path, rq.body
				switch {
				case by != "" && body != nil:
					body = maps.Clone(body)
					body["by"] = by
				case by != "":
					path = askedBy(path, by)
				}

				if rec := askControl(t, r.rt, rq.method, path, body); rec.Code != http.StatusOK {
					t.Fatalf("%s %s answered %d %s, want 200", rq.method, path, rec.Code, rec.Body)
				}
				want := rq.want
				want.At, want.By = now, by
				got := r.rt.Status().Events[0]
				got.ID = 0
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s %s %v is told as\n%+v\nwant\n%+v", rq.method, path, body, got, want)
				}
			})
		}
	}
}

func TestPinningIsHeardAsTheRoutersEvents(t *testing.T) {
	r := newRouted(t)
	r.readsAs(workToken, session, week)
	r.readsAs(sideToken, session, week)
	client := router.NewClient(serveControl(t, r.rt))
	r.ask(t, sessionID, opus, "")

	if _, err := client.Pin(t.Context(), router.PinRequest{Accounts: []string{"side", "work"}, Move: true, Force: true, By: router.ByCLI}); err != nil {
		t.Fatalf("Pin() error = %v", err)
	}
	if _, err := client.PinSession(t.Context(), sessionID, "side", router.ByDashboard); err != nil {
		t.Fatalf("PinSession() error = %v", err)
	}
	if _, err := client.UnpinSession(t.Context(), sessionID, router.ByDashboard); err != nil {
		t.Fatalf("UnpinSession() error = %v", err)
	}
	if _, err := client.Unpin(t.Context(), true, router.ByCLI); err != nil {
		t.Fatalf("Unpin() error = %v", err)
	}
	want := []router.Event{
		router.Pinned{Accounts: []string{"work", "side"}, Account: "work", Move: true, Force: true, By: router.ByCLI},
		router.Pinned{Account: "side", Session: sessionID, By: router.ByDashboard},
		router.Unpinned{Account: "side", Session: sessionID, By: router.ByDashboard},
		router.Unpinned{Accounts: []string{"work", "side"}, Force: true, By: router.ByCLI},
	}
	if got := slices.DeleteFunc(r.events.heard(), isStart); !reflect.DeepEqual(got, want) {
		t.Errorf("the router's events heard are\n%+v\nwant\n%+v: each pin set and cleared, saying who asked, as the client says", got, want)
	}
}

func TestPinningByAnyoneElseIsRefused(t *testing.T) {
	requests := []struct {
		method, path string
		body         map[string]any
	}{
		{method: http.MethodPost, path: "/pin", body: map[string]any{"accounts": []string{"work"}, "by": "someone"}},
		{method: http.MethodDelete, path: "/pin?by=someone"},
		{method: http.MethodDelete, path: "/pin?force=true&by=someone"},
		{method: http.MethodPost, path: "/sessions/" + sessionID + "/pin", body: map[string]any{"account": "side", "by": "someone"}},
		{method: http.MethodDelete, path: "/sessions/" + sessionID + "/pin?by=someone"},
	}
	for _, rq := range requests {
		t.Run(rq.method+" "+rq.path, func(t *testing.T) {
			r := newRouted(t)
			r.readsAs(workToken, session, week)
			r.readsAs(sideToken, session, week)
			r.ask(t, sessionID, opus, "work")
			askControl(t, r.rt, http.MethodPost, "/pin", map[string]any{"accounts": []string{"side"}})
			before := r.rt.Status()

			rec := askControl(t, r.rt, rq.method, rq.path, rq.body)
			want, _ := json.Marshal(map[string]string{"error": `by is cli or dashboard, not "someone"`})
			if got := rec.Body.String(); rec.Code != http.StatusBadRequest || got != string(want)+"\n" {
				t.Errorf("%s %s %v answered %d %s, want 400 %s", rq.method, rq.path, rq.body, rec.Code, got, want)
			}
			after := r.rt.Status()
			if !reflect.DeepEqual(after.Pin, before.Pin) || !reflect.DeepEqual(after.Events, before.Events) {
				t.Errorf("once refused, the router's pin is %+v and its events\n%+v\nwant them as they were, %+v and\n%+v", after.Pin, after.Events, before.Pin, before.Events)
			}
			if got, err := router.NewClient(serveControl(t, r.rt)).Session(t.Context(), sessionID); err != nil || got.Pin != "work" {
				t.Errorf("once refused, the session is %+v (%v), want it pinned to work, as it was", got, err)
			}
		})
	}
}

func TestClearingAPinIsToldOnlyWhereItClearsOne(t *testing.T) {
	tests := []struct {
		name string
		// "" if it was launched without a pin.
		launched string
		path     string
		want     []status.Event
	}{
		{name: "the pool's pin, without one", path: "/pin"},
		{name: "the pool's pin, with every session's own, without any", path: "/pin?force=true"},
		{name: "a session's own pin, without one", path: "/sessions/" + sessionID + "/pin"},
		{
			name:     "the pool's pin, without one, with every session's own, one among them",
			launched: "work",
			path:     "/pin?force=true",
			want:     []status.Event{{ID: 2, At: now, Kind: status.EventAuto, Force: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouted(t)
			r.readsAs(workToken, session, week)
			r.ask(t, sessionID, opus, tt.launched)

			if rec := askControl(t, r.rt, http.MethodDelete, tt.path, nil); rec.Code != http.StatusOK {
				t.Fatalf("DELETE %s answered %d %s, want 200", tt.path, rec.Code, rec.Body)
			}
			events := r.rt.Status().Events
			if got := events[:len(events)-1]; len(got) != len(tt.want) || (len(got) > 0 && !reflect.DeepEqual(got, tt.want)) {
				t.Errorf("DELETE %s is told as %+v, want %+v", tt.path, got, tt.want)
			}
		})
	}
}

func askedBy(path, by string) string {
	if strings.Contains(path, "?") {
		return path + "&by=" + by
	}
	return path + "?by=" + by
}

func askControl(t *testing.T, rt *router.Router, method, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	var content io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		content = bytes.NewReader(data)
	}
	rec := httptest.NewRecorder()
	rt.Control().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, content))
	return rec
}

func TestClientHistory(t *testing.T) {
	up := newUpstream(t, answerWith(http.StatusOK, session, week))
	rt := newRouter(t, up.URL)
	client := router.NewClient(serveControl(t, rt))
	readAll(t, send(t, http.MethodPost, serveProxy(t, rt)+"/v1/messages", claudeCode(workToken), strings.NewReader(messages)))
	waitUntil(t, "the request is done", func() bool { return rt.Status().Router.Requests == 1 })

	got, err := client.History(t.Context(), "5h", time.Minute)
	if err != nil {
		t.Fatalf("History() error = %v", err)
	}
	// Built without Run, the router has no history files, so it gives only the
	// reading it took now, two minutes into the window.
	want := router.History{Window: "5h", Step: "1m0s", Accounts: []router.AccountHistory{
		{ID: "work", Start: session.ResetsAt.Add(-5 * time.Hour), Points: []router.HistoryPoint{{At: now, Utilization: session.Utilization}}},
		{ID: "personal"},
		{ID: "side"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("History() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestClientHistoryRefused(t *testing.T) {
	client := router.NewClient(serveControl(t, newRouter(t, "http://127.0.0.1:1")))

	_, err := client.History(t.Context(), "week", 5*time.Minute)
	if want := `window "week" has no length to read: give one such as 5h or 7d`; err == nil || err.Error() != want || errors.Is(err, router.ErrNoHistory) {
		t.Errorf("History() error = %v, want the router's reason, %q", err, want)
	}
}

func TestClientHistoryOfARouterFromBeforeItGaveOne(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "control.sock")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"ok": true}`) })
	serveOn(t, path, mux)

	if _, err := router.NewClient(path).History(t.Context(), "5h", 5*time.Minute); !errors.Is(err, router.ErrNoHistory) {
		t.Errorf("History() error = %v, want ErrNoHistory", err)
	}
}

func TestClientPace(t *testing.T) {
	rt := newRouter(t, "http://127.0.0.1:1")
	client := router.NewClient(serveControl(t, rt))

	got, err := client.Pace(t.Context())
	if err != nil {
		t.Fatalf("Pace() error = %v", err)
	}
	// Built without Run, the router judges no pace.
	if got.Unknown != status.PaceStarting || got.Sessions == nil {
		t.Errorf("Pace() = %+v, want none known, as nothing's judged", got)
	}
	if told, tell, err := client.PaceTold(t.Context(), sessionID); tell || err != nil {
		t.Errorf("PaceTold() = %+v, %t, %v, want nothing to tell", told, tell, err)
	}
}

func TestClientPaceOfARouterFromBeforeItGaveOne(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "control.sock")
	serveOn(t, path, http.NewServeMux())
	client := router.NewClient(path)

	if _, err := client.Pace(t.Context()); !errors.Is(err, router.ErrNoPace) {
		t.Errorf("Pace() error = %v, want ErrNoPace", err)
	}
	if _, tell, err := client.PaceTold(t.Context(), sessionID); tell || !errors.Is(err, router.ErrNoPace) {
		t.Errorf("PaceTold() = %t, error %v, want ErrNoPace", tell, err)
	}
}

func TestClientPaceToldWaitsNoLongerThanASessionCanSpare(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "control.sock")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /pace/told", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	serveOn(t, path, mux)

	began := time.Now()
	_, tell, err := router.NewClient(path).PaceTold(t.Context(), sessionID)
	if took := time.Since(began); tell || !errors.Is(err, context.DeadlineExceeded) || took > 5*time.Second {
		t.Errorf("PaceTold() = %t, error %v after %v, want it given up on in a quarter of a second", tell, err, took)
	}
}

func TestClientWithoutARouter(t *testing.T) {
	dir := shortTempDir(t)
	stale := filepath.Join(dir, "stale.sock")
	ln, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	tests := []struct {
		name string
		path string
	}{
		{name: "no socket", path: filepath.Join(dir, "none.sock")},
		{name: "a socket nothing listens on", path: stale},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := router.NewClient(tt.path)
			if _, err := client.Health(t.Context()); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Health() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Status(t.Context()); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Status() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Session(t.Context(), sessionID); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Session() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Sessions(t.Context()); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Sessions() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.PinSession(t.Context(), sessionID, "side", ""); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("PinSession() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.UnpinSession(t.Context(), sessionID, ""); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("UnpinSession() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Pin(t.Context(), router.PinRequest{Accounts: []string{"side"}}); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Pin() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Unpin(t.Context(), false, ""); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Unpin() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Refresh(t.Context(), status.Read{Refresh: time.Minute}); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Refresh() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.History(t.Context(), "5h", 5*time.Minute); !errors.Is(err, router.ErrNotRunning) || errors.Is(err, router.ErrNoHistory) {
				t.Errorf("History() error = %v, want ErrNotRunning, and not ErrNoHistory", err)
			}
			if _, err := client.Pace(t.Context()); !errors.Is(err, router.ErrNotRunning) || errors.Is(err, router.ErrNoPace) {
				t.Errorf("Pace() error = %v, want ErrNotRunning, and not ErrNoPace", err)
			}
			if _, _, err := client.PaceTold(t.Context(), sessionID); !errors.Is(err, router.ErrNotRunning) {
				t.Errorf("PaceTold() error = %v, want ErrNotRunning", err)
			}
			if _, err := client.Stream(t.Context()); !errors.Is(err, router.ErrNotRunning) || errors.Is(err, router.ErrNoStream) {
				t.Errorf("Stream() error = %v, want ErrNotRunning, and not ErrNoStream", err)
			}
		})
	}
}

func TestClientOfASocketThatIsntARouters(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "other.sock")
	serveOn(t, path, http.NotFoundHandler())

	_, err := router.NewClient(path).Health(t.Context())
	if err == nil || errors.Is(err, router.ErrNotRunning) || !strings.Contains(err.Error(), "404") {
		t.Errorf("Health() error = %v, want one saying what answered, and not ErrNotRunning", err)
	}
}

func TestClientOfARouterClosingTheConnection(t *testing.T) {
	tests := []struct {
		name           string
		answer         string
		wantUnanswered bool
	}{
		{name: "before it begins to answer, as one stopping does", wantUnanswered: true},
		{name: "once it has begun to answer", answer: "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n{\"ok\": tr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(shortTempDir(t), "control.sock")
			closeOn(t, path, tt.answer)

			_, err := router.NewClient(path).Health(t.Context())
			if err == nil || errors.Is(err, router.ErrUnanswered) != tt.wantUnanswered || errors.Is(err, router.ErrNotRunning) {
				t.Errorf("Health() error = %v, want one that's ErrUnanswered: %v, and never ErrNotRunning", err, tt.wantUnanswered)
			}
		})
	}
}

func closeOn(t *testing.T, path, answer string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = http.ReadRequest(bufio.NewReader(conn))
			_, _ = io.WriteString(conn, answer)
			_ = conn.Close()
		}
	}()
}

func serveControl(t *testing.T, rt *router.Router) string {
	t.Helper()
	path := filepath.Join(shortTempDir(t), "control.sock")
	serveOn(t, path, rt.Control())
	return path
}

func serveOn(t *testing.T, path string, h http.Handler) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

func TestAnUnknownAccountNamesThoseToPinByTheirLabelsAndIDs(t *testing.T) {
	pinnable := config.Accounts{{ID: "b6s7", Label: "Work"}, {ID: "side", Label: "side"}, {ID: "q4tx", Label: "Spare"}}
	tests := []struct {
		id       string
		pinnable config.Accounts
		want     string
	}{
		{id: "work", pinnable: pinnable, want: `there's no account "work": pin Work (b6s7), side or Spare (q4tx)`},
		{id: "work", want: `there's no account "work", and no account has a usable token to pin`},
	}
	for _, tt := range tests {
		if got := router.UnknownAccount(tt.id, tt.pinnable).Error(); got != tt.want {
			t.Errorf("UnknownAccount(%s, %d pinnable) = %q, want %q", tt.id, len(tt.pinnable), got, tt.want)
		}
	}
}
