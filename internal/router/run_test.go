package router_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

func TestRun(t *testing.T) {
	log := logstest.Capture(t)
	up := newUpstream(t, answerOK)
	cfg := runConfig(t, up.URL)
	fableDown := quota.Failure{Label: "Fable", Window: "7d_oi", Error: "HTTP 529 · Overloaded"}
	prober := &fakeProber{readings: map[string]probeResult{
		workToken: {usage: quota.Usage{Windows: []quota.Window{session, week}, Failures: []quota.Failure{fableDown}}},
		sideToken: {err: claudetest.ErrTokenRefused},
	}}
	cfg.Prober = prober
	// The router must make it private.
	if err := os.Mkdir(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stop := runRouter(t, cfg)
	socket := router.SocketPath(cfg.StateDir)

	for path, want := range map[string]fs.FileMode{cfg.StateDir: fs.ModeDir | 0o700, socket: fs.ModeSocket | 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%s has mode %v, want %v", path, info.Mode(), want)
		}
	}
	resp := send(t, http.MethodPost, "http://"+cfg.Listen+"/v1/messages", claudeCode(workToken), strings.NewReader(messages))
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a request through the proxy answered %d, want 200", resp.StatusCode)
	}
	probed := waitForStatus(t, socket, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return len(work.Windows) > 0 && side.Error != ""
	})
	want := []status.Account{
		{ID: "work", Label: "Work", TokenSet: true, FetchedAt: now, Windows: []quota.Window{session, week}, Failures: []quota.Failure{fableDown}, Sessions: 1},
		{ID: "personal", Label: "Personal", Error: personalMissing},
		{ID: "side", Label: "Side", TokenSet: true, Error: "HTTP 401 · Invalid bearer token", RefusedRead: quota.TokenRefused},
	}
	for i := range probed.Accounts {
		probed.Accounts[i].Windows = asRead(probed.Accounts[i].Windows)
	}
	if !reflect.DeepEqual(probed.Accounts, want) {
		t.Errorf("once probed, the accounts read\n%+v\nwant\n%+v", probed.Accounts, want)
	}
	if got := prober.probed(); !reflect.DeepEqual(got, []string{sideToken, workToken}) {
		t.Errorf("probed tokens %q, want each account's with one, once", got)
	}

	if err := stop(); err != nil {
		t.Errorf("Run() = %v once its context ended, want nil", err)
	}
	if _, err := os.Stat(socket); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("control socket after stopping: %v, want it gone", err)
	}
	for _, want := range [][]string{
		{"level=WARN", `msg="account has no usable token; nothing will go out on it"`, "account=personal", `error="` + personalMissing + `"`},
		{"level=INFO", "msg=listening", "address=" + cfg.Listen, "control=" + socket, "upstream=" + up.URL, "token_set.work=true token_set.personal=false token_set.side=true"},
		{"level=DEBUG", `msg="probed account"`, "account=work", "windows=2"},
		{"level=WARN", `msg="window unread"`, "account=work", "window=7d_oi"},
		{"level=WARN", `msg="probe failed"`, "account=side", `error="HTTP 401 · Invalid bearer token"`},
		{"level=INFO", "msg=stopping"},
		{"level=INFO", "msg=stopped"},
	} {
		if !log.Has(want...) {
			t.Errorf("log reads\n%s\nwant a line with %q", log, want)
		}
	}
}

// The upstream's credentials, query and fragment can each carry a key.
func TestTheRouterShowsNoSecretOfItsUpstream(t *testing.T) {
	leaked := func(text string) bool {
		return strings.Contains(text, "user:") || strings.Contains(text, ":pw") || strings.Contains(text, "key=k") || strings.Contains(text, "#f")
	}
	t.Run("as it starts", func(t *testing.T) {
		log := logstest.Capture(t)
		stop := runRouter(t, runConfig(t, "https://user:pw@gw.example.com/v1?key=k#f"))
		if err := stop(); err != nil {
			t.Fatalf("Run() = %v", err)
		}
		if !log.Has("msg=listening", "upstream=https://[redacted]@gw.example.com/v1?[redacted]") || leaked(log.String()) {
			t.Errorf("log reads\n%s\nwant the upstream shown with its secrets hidden", log)
		}
	})
	t.Run("as it fails to parse", func(t *testing.T) {
		_, err := router.New(testConfig("https://user:pw@gw example.com/v1?key=k#f"))
		if want := `upstream: parse "https://[redacted]@gw example.com/v1?[redacted]": invalid character " " in host name`; err == nil || err.Error() != want {
			t.Errorf("New() = %v, want %q", err, want)
		}
	})
	t.Run("as a request to it fails", func(t *testing.T) {
		log := logstest.Capture(t)
		gone := httptest.NewServer(http.NotFoundHandler())
		gone.Close()
		upstream := strings.Replace(gone.URL, "://", "://user:pw@", 1) + "/v1?key=k#f"
		proxy := serveProxy(t, newRouter(t, upstream))

		resp := send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(workToken), strings.NewReader(messages))
		if body := readAll(t, resp); resp.StatusCode != http.StatusBadGateway || leaked(body) {
			t.Errorf("answered %d, %s, want a 502 that says nothing of the upstream's secrets", resp.StatusCode, body)
		}
		waitForLine(t, log, "level=ERROR", `msg="upstream request failed"`)
		if leaked(log.String()) {
			t.Errorf("log reads\n%s\nwant nothing of the upstream's secrets", log)
		}
	})
}

func TestARouterStartsWithoutAUsableTokenAndTakesOneUpAsItComes(t *testing.T) {
	log := logstest.Capture(t)
	up := newUpstream(t, answerOK)
	store, files := withTokenFiles(t)
	cfg := runConfig(t, up.URL)
	files(&cfg)
	cfg.WatchEvery = watchEvery
	for _, id := range []string{"work", "side"} {
		if _, err := store.Remove(id); err != nil {
			t.Fatal(err)
		}
	}
	runRouter(t, cfg)
	proxy := "http://" + cfg.Listen

	waitForLine(t, log, "level=WARN", `msg="no account has a usable token yet; nothing will be routed until one has"`)
	readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(workToken), strings.NewReader(messages)))
	waitForLine(t, log, "level=DEBUG", `msg="passed through"`, "path=/v1/messages", "status=200")
	if log.Has("msg=routed") {
		t.Errorf("log reads\n%s\nwant the request passed through: no account has a token to route it on", log)
	}

	writeToken(t, store, "work", workToken)
	waitForLine(t, log, "level=INFO", `msg="account has a usable token; requests can go out on it"`, "account=work")
	readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(workToken), strings.NewReader(messages)))
	waitForLine(t, log, "msg=routed", "account=work", "status=200")
	checkNoTokenIn(t, log, workToken, sideToken)
}

func TestRunSaysWhereItListens(t *testing.T) {
	up := newUpstream(t, answerOK)
	cfg := runConfig(t, up.URL)
	cfg.Listen = "127.0.0.1:0"
	runRouter(t, cfg)

	h, err := router.NewClient(router.SocketPath(cfg.StateDir)).Health(t.Context())
	if err != nil {
		t.Fatalf("Health() error = %v", err)
	}
	if host, port, err := net.SplitHostPort(h.Listen); err != nil || host != "127.0.0.1" || port == "0" {
		t.Fatalf("Health() says the proxy listens on %q, want the address it took for 127.0.0.1:0", h.Listen)
	}
	if got := post("http://" + h.Listen + "/v1/messages"); !strings.HasPrefix(got, "200 ") {
		t.Errorf("a request where the router says it listens answered %s, want 200", got)
	}
}

func TestRunLetsRequestsInFlightFinish(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-release:
		case <-time.After(5 * time.Second):
			t.Error("the request was never released")
		}
		answerOK(w, r)
	})
	cfg := runConfig(t, up.URL)
	stop := runRouter(t, cfg)
	answered := make(chan string, 1)
	go func() { answered <- post("http://" + cfg.Listen + "/v1/messages") }()
	<-arrived

	stopped := make(chan error, 1)
	go func() { stopped <- stop() }()
	waitUntil(t, "the proxy stops taking requests", func() bool {
		conn, err := net.Dial("tcp", cfg.Listen)
		if err == nil {
			_ = conn.Close()
		}
		return err != nil
	})
	select {
	case err := <-stopped:
		t.Fatalf("Run() = %v with a request still in flight", err)
	default:
	}
	close(release)
	if got := <-answered; got != `200 {"type":"message"}` {
		t.Errorf("the request in flight was answered %q, want 200 and its body", got)
	}
	if err := <-stopped; err != nil {
		t.Errorf("Run() = %v, want nil", err)
	}
}

func TestARestartedRouterKeepsSessionsWhereTheyWere(t *testing.T) {
	up := newAccountsAPI(t)
	cfg := runConfig(t, up.URL)
	prober := &fakeProber{}
	cfg.Prober = prober
	prober.answer(workToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, weekOf(0.5, 24*time.Hour)}}})
	prober.answer(sideToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, weekOf(0.5, 5*24*time.Hour)}}})
	stop := runRouter(t, cfg)
	proxy := "http://" + cfg.Listen
	readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(workToken), strings.NewReader(messages)))
	if _, err := router.NewClient(router.SocketPath(cfg.StateDir)).Pin(t.Context(), router.PinRequest{Accounts: []string{"side"}}); err != nil {
		t.Fatalf("Pin() error = %v", err)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	statePath := filepath.Join(cfg.StateDir, "state.json")
	if info, err := os.Stat(statePath); err != nil || info.Mode() != 0o600 {
		t.Fatalf("state file: %v, %v, want it saved on the way out, readable by its owner alone", info, err)
	}

	// side's quota now needs using first, but the session's cache is on work.
	prober.answer(workToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, weekOf(0.5, 5*24*time.Hour)}}})
	prober.answer(sideToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, weekOf(0, 24*time.Hour)}}})
	log := logstest.Capture(t)
	runRouter(t, cfg)
	readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(sideToken), strings.NewReader(messages)))
	if got := up.lastAccount(); got != "work" {
		t.Errorf("after the restart, the session's request went out on %s, want work", got)
	}
	waitForLine(t, log, "msg=routed", "session=0b5c6f2e", "account=work", "reason=sticky")
	doc := waitForStatus(t, router.SocketPath(cfg.StateDir), func(status.Document) bool { return true })
	if !reflect.DeepEqual(doc.Pin.Accounts, []string{"side"}) {
		t.Errorf("after the restart, the pin is %+v, want side's, as it was", doc.Pin)
	}
	if !log.Has("level=INFO", `msg="loaded state"`, "path="+statePath, "assignments=1", "pin=side") {
		t.Errorf("log reads\n%s\nwant the state loaded", log)
	}
}

func TestARestartedRouterProbesOnlyTheAccountsItHasNoReadingOf(t *testing.T) {
	clock := newFakeClock(now)
	cfg := runConfig(t, "http://127.0.0.1:1")
	cfg.Now = clock.read
	// work's session runs past the restart, and side's resets before it.
	sideSession := session
	sideSession.ResetsAt = now.Add(3 * time.Minute)
	first := &fakeProber{}
	first.answer(workToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, week}}})
	first.answer(sideToken, probeResult{usage: quota.Usage{Windows: []quota.Window{sideSession, week}}})
	cfg.Prober = first
	stop := runRouter(t, cfg)
	socket := router.SocketPath(cfg.StateDir)
	waitForStatus(t, socket, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return len(work.Windows) > 0 && len(side.Windows) > 0
	})
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	// Too soon for the rounds to probe work and side again.
	clock.advance(4 * time.Minute)
	withPersonalToken(&cfg)
	second := readingEvery(session, week)
	cfg.Prober = second
	runRouter(t, cfg)
	doc := waitForStatus(t, socket, func(doc status.Document) bool {
		personal, _ := doc.Account("personal")
		return len(personal.Windows) > 0
	})
	if got := second.probed(); !reflect.DeepEqual(got, []string{personalToken}) {
		t.Errorf("after the restart, probed %q, want personal's alone: the router has readings of work and side", got)
	}
	want := []status.Account{
		{ID: "work", Label: "Work", TokenSet: true, FetchedAt: now, Windows: []quota.Window{session, week}},
		{ID: "personal", Label: "Personal", TokenSet: true, FetchedAt: clock.read(), Windows: []quota.Window{session, week}},
		{ID: "side", Label: "Side", TokenSet: true, FetchedAt: now, Windows: []quota.Window{{Key: "5h", Label: "Session"}, week}, Lapsed: []string{"5h"}},
	}
	// The test is of what was read, not the rates.
	for i := range doc.Accounts {
		doc.Accounts[i].Pressure, doc.Accounts[i].Rates = status.Pressure{}, nil
		doc.Accounts[i].Windows = asRead(doc.Accounts[i].Windows)
	}
	if !reflect.DeepEqual(doc.Accounts, want) {
		t.Errorf("after the restart, the accounts read\n%+v\nwant\n%+v: side's session lapsed, its week as read", doc.Accounts, want)
	}
}

func TestARestartedRouterProbesOnItsRoundsTheAccountsNothingHasReadInFiveMinutes(t *testing.T) {
	clock := newFakeClock(now)
	cfg := runConfig(t, "http://127.0.0.1:1")
	cfg.Now = clock.read
	// work's session runs past the restart, and side's resets before it.
	sideSession := session
	sideSession.ResetsAt = now.Add(2 * time.Minute)
	first := &fakeProber{}
	first.answer(workToken, probeResult{usage: quota.Usage{Windows: []quota.Window{session, week}}})
	first.answer(sideToken, probeResult{usage: quota.Usage{Windows: []quota.Window{sideSession, week}}})
	cfg.Prober = first
	stop := runRouter(t, cfg)
	socket := router.SocketPath(cfg.StateDir)
	waitForStatus(t, socket, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return len(work.Windows) > 0 && len(side.Windows) > 0
	})
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	// Without priming, side's lapsed session doesn't stop the rounds.
	clock.advance(5 * time.Minute)
	second := readingEvery(session, week)
	cfg.Prober = second
	runRouter(t, cfg)
	waitForStatus(t, socket, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return work.FetchedAt.Equal(clock.read()) && side.FetchedAt.Equal(clock.read())
	})
	if got, want := second.probed(), []string{sideToken, workToken}; !reflect.DeepEqual(got, want) {
		t.Errorf("after the restart, probed %q, want %q, once each, on the router's rounds", got, want)
	}
}

func TestTheRouterKeepsItsReadingsHistoryInItsStateDirectory(t *testing.T) {
	log := logstest.Capture(t)
	clock := newFakeClock(now)
	cfg := runConfig(t, "http://127.0.0.1:1")
	cfg.Now = clock.read
	cfg.Prober = readingEvery(session, week)
	stop := runRouter(t, cfg)
	socket := router.SocketPath(cfg.StateDir)
	waitForStatus(t, socket, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return len(work.Windows) > 0 && len(side.Windows) > 0
	})
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	dir := filepath.Join(cfg.StateDir, "history")
	file := filepath.Join(dir, "readings-"+now.Local().Format("2006-01-02")+".jsonl")
	for path, want := range map[string]fs.FileMode{dir: fs.ModeDir | 0o700, file: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Fatalf("%s is %v, want %v", path, info.Mode(), want)
		}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	history := string(data)
	for _, want := range []string{`"account":"work","window":"5h"`, `"account":"side","window":"7d"`, `"source":"probe"`} {
		if !strings.Contains(history, want) {
			t.Errorf("the history holds\n%s\nwant %s", history, want)
		}
	}
	for _, secret := range []string{workToken, sideToken, "Work", "Side"} {
		if strings.Contains(history, secret) {
			t.Errorf("the history holds\n%s\nwant nothing of an account but its id", history)
		}
	}

	runRouter(t, cfg)
	waitForStatus(t, socket, func(status.Document) bool { return true })
	if !log.Has("level=INFO", `msg="took up the readings history"`, "readings=4") {
		t.Errorf("log reads\n%s\nwant the readings of the router before taken up", log)
	}
}

func TestTheRouterSummarisesItsLedgersDaysWithItsReadingsHistory(t *testing.T) {
	log := logstest.Capture(t)
	cfg := runConfig(t, "http://127.0.0.1:1")
	// At noon, yesterday ended long enough ago to be summarised.
	y, m, d := now.Local().Date()
	today := time.Date(y, m, d, 12, 0, 0, 0, time.Local)
	cfg.Now = func() time.Time { return today }
	// So its cap is 40%.
	cfg.Accounts[0].Reserve = 0.6
	// It put work at its cap until the session reset.
	noon := today.AddDate(0, 0, -1)
	date := noon.Format(time.DateOnly)
	lines := filepath.Join("ledger", "requests-"+date+".jsonl")
	kept := map[string]string{
		lines: `{"at":"` + noon.UTC().Format(time.RFC3339) + `","request":"3f2a91c4","kind":"message",` +
			`"session":"` + sessionID + `","model":"` + opus + `","account":"work","reason":"sticky","status":200,"attempts":1,"total_ms":1000,` +
			`"usage":{"input_tokens":10,"output_tokens":20,"service_tier":"standard"}}` + "\n",
		filepath.Join("history", "readings-"+date+".jsonl"): `{"at":"` + noon.UTC().Format(time.RFC3339) + `","account":"work","window":"5h",` +
			`"utilization":0.4,"resets_at":"` + noon.Add(5*time.Hour).UTC().Format(time.RFC3339) + `","status":"allowed","source":"answer"}` + "\n",
	}
	for name, lines := range kept {
		path := filepath.Join(cfg.StateDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	summary := filepath.Join(cfg.StateDir, "ledger", "day-"+date+".json")

	runRouter(t, cfg)
	// That's only once the summary is written.
	waitUntil(t, "the router notes it summarised yesterday", func() bool {
		return log.Has("level=INFO", `msg="summarised a day of the request ledger"`, "component=router", "day="+date, "lines=1")
	})
	data, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	atNoon := `[` + strings.Repeat("0,", 12) + "1" + strings.Repeat(",0", 11) + `]`
	want := `{"version":8,"day":"` + date + `","lines":1,"bytes":{"plain":` + strconv.Itoa(len(kept[lines])) + `,"compressed":0},` +
		`"accounts":[{"account":"work","models":[{"model":"claude-opus-5-5","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,` +
		`"hours":` + atNoon + `,"sessions":1,"session_ids":["` + sessionID + `"],"usage":{"input_tokens":10,"output_tokens":20}}],` +
		`"sessions":1,"session_ids":["` + sessionID + `"],` +
		`"moved_on":0,"moved_off":0,"highest":{"5h":0.4},"rise":{"5h":0.4},` +
		`"resets":[{"window":"5h","at":"` + noon.Add(5*time.Hour).UTC().Format(time.RFC3339) + `","before":0.4}],` +
		`"minutes_at_cap":300,"minutes_at_limit":0}]}` + "\n"
	if string(data) != want {
		t.Errorf("yesterday's summary is\n%s\nwant its request, and its window's use from the readings history, its time at its cap by its "+
			"reserve as configured, marked with its file's size\n%s", data, want)
	}
}

func TestTheRouterTakesUpWhatItsPoolsUsedAsItStarts(t *testing.T) {
	cfg := runConfig(t, "http://127.0.0.1:1")
	asked := now.Add(-30 * time.Minute)
	file := filepath.Join(cfg.StateDir, "ledger", "requests-"+asked.Local().Format(time.DateOnly)+".jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"at":"` + asked.UTC().Format(time.RFC3339) + `","request":"3f2a91c4","kind":"message","session":"` + sessionID + `","model":"` + opus +
		`","account":"work","reason":"sticky","status":200,"attempts":1,"total_ms":1000,"usage":{"output_tokens":100000}}` + "\n"
	if err := os.WriteFile(file, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))
	var got status.Pace
	waitUntil(t, "the router judges its pool's pace", func() bool {
		var err error
		got, err = client.Pace(t.Context())
		return err == nil && got.Unknown != status.PaceStarting
	})
	if len(got.Sessions) != 1 || got.Sessions[0].ID != sessionID || got.Sessions[0].Worth != 2 {
		t.Errorf("the pool's sessions used %+v, want the one in the ledger, its request worth $2", got.Sessions)
	}
}

func TestARestartedRouterStillTakesAReplacedTokenForItsAccounts(t *testing.T) {
	const renewed = "test-token-work-renewed"
	up := newAccountsAPI(t)
	up.script(workToken, refuseWith(http.StatusUnauthorized, "Invalid bearer token"))
	store, files := withTokenFiles(t)
	cfg := runConfig(t, up.URL)
	files(&cfg)
	// Long enough that only a refused token has the file read again.
	cfg.WatchEvery = time.Hour
	proxy := "http://" + cfg.Listen
	stop := runRouter(t, cfg)
	writeToken(t, store, "work", renewed)
	readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(workToken), strings.NewReader(messages)))
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	state, err := os.ReadFile(filepath.Join(cfg.StateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{workToken, renewed, sideToken} {
		if strings.Contains(string(state), token) {
			t.Errorf("the state file holds\n%s\nwant no token in it", state)
		}
	}

	log := logstest.Capture(t)
	runRouter(t, cfg)
	readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", with(claudeCode(workToken), claude.SessionHeader, "before"), strings.NewReader(messages)))
	if got := up.bearers(); len(got) != 3 || got[2] != renewed {
		t.Errorf("after the restart, the requests went out with %q, want the last routed as work's, on its new token", got)
	}
	waitForLine(t, log, "msg=routed", "session=before", "account=work", "status=200")
}

func post(url string) string {
	return postAsking(url, messages, claudeCode(workToken))
}

func postAsking(url, asked string, header http.Header) string {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(asked))
	if err != nil {
		return err.Error()
	}
	req.Header = header
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err.Error()
	}
	return strconv.Itoa(resp.StatusCode) + " " + string(body)
}

func TestRunStopsProbesInFlight(t *testing.T) {
	log := logstest.Capture(t)
	cfg := runConfig(t, "http://127.0.0.1:1")
	prober := &hangingProber{started: make(chan struct{}, 2)}
	cfg.Prober = prober
	stop := runRouter(t, cfg)
	<-prober.started
	<-prober.started

	if err := stop(); err != nil {
		t.Errorf("Run() = %v, want nil", err)
	}
	if log.Has(`msg="probe failed"`) {
		t.Errorf("log reads\n%s\nwant no word of probes cut short by stopping", log)
	}
}

type hangingProber struct {
	started chan struct{}
}

func (p *hangingProber) Probe(ctx context.Context, _ string, _ http.RoundTripper) (quota.Probe, error) {
	p.started <- struct{}{}
	<-ctx.Done()
	return quota.Probe{}, ctx.Err()
}

func TestRunStoppedAsItStarts(t *testing.T) {
	log := logstest.Capture(t)
	cfg := runConfig(t, "http://127.0.0.1:1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := router.Run(ctx, cfg); err != nil {
		t.Errorf("Run() = %v, want nil", err)
	}
	if _, err := os.Stat(router.SocketPath(cfg.StateDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("control socket: %v, want it gone", err)
	}
	if !log.Has("msg=stopped") {
		t.Errorf("log reads\n%s\nwant the router stopped", log)
	}
}

func TestRunRefusesAControlSocketPathTooLong(t *testing.T) {
	cfg := runConfig(t, "http://127.0.0.1:1")
	cfg.StateDir = filepath.Join(shortTempDir(t), strings.Repeat("d", 100))

	err := router.Run(t.Context(), cfg)
	if err == nil || !strings.Contains(err.Error(), "control.sock") || !strings.Contains(err.Error(), "set XDG_STATE_HOME to a shorter directory") {
		t.Errorf("Run() = %v, want an error naming the socket and how to shorten its path", err)
	}
	if _, err := os.Stat(cfg.StateDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("state directory: %v, want none made", err)
	}
}

func TestStartableFailsWhereRunWouldBeforeItListens(t *testing.T) {
	tests := []struct {
		name    string
		change  func(cfg *router.Config)
		wantErr string
	}{
		{name: "a config it can start from", change: func(*router.Config) {}},
		{
			name: "a control socket's path too long",
			change: func(cfg *router.Config) {
				cfg.StateDir = filepath.Join(filepath.Dir(cfg.StateDir), strings.Repeat("d", 100))
			},
			wantErr: "set XDG_STATE_HOME to a shorter directory",
		},
		{
			name:    "an upstream that isn't a URL",
			change:  func(cfg *router.Config) { cfg.Upstream = "http://[::1" },
			wantErr: "upstream: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := runConfig(t, "http://127.0.0.1:1")
			tt.change(&cfg)

			err := router.Startable(cfg)
			if (tt.wantErr == "" && err != nil) || (tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr))) {
				t.Errorf("Startable() = %v, want an error with %q, or nil for none", err, tt.wantErr)
			}
			if _, err := os.Stat(cfg.StateDir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("state directory: %v, want none made: nothing started", err)
			}
			stopped, stop := context.WithCancel(t.Context())
			stop()
			if ran := router.Run(stopped, cfg); fmt.Sprint(ran) != fmt.Sprint(err) {
				t.Errorf("Run() = %v, and Startable() = %v, want them alike", ran, err)
			}
		})
	}
}

func runConfig(t testing.TB, upstream string) router.Config {
	t.Helper()
	cfg := testConfig(upstream)
	cfg.Listen = freeAddress(t)
	cfg.StateDir = filepath.Join(shortTempDir(t), "state")
	return cfg
}

func freeAddress(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func runRouter(t testing.TB, cfg router.Config) (stop func() error) {
	t.Helper()
	return runUntilStopped(t, cfg.StateDir, func(ctx context.Context) error { return router.Run(ctx, cfg) })
}

func runBuilt(t testing.TB, rt *router.Router, cfg router.Config) (stop func() error) {
	t.Helper()
	return runUntilStopped(t, cfg.StateDir, func(ctx context.Context) error { return router.RunRouter(ctx, rt) })
}

func runUntilStopped(t testing.TB, stateDir string, run func(ctx context.Context) error) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var err error
	finished := make(chan struct{})
	go func() {
		err = run(ctx)
		close(finished)
	}()
	stop = func() error {
		cancel()
		<-finished
		return err
	}
	t.Cleanup(func() { _ = stop() })
	client := router.NewClient(router.SocketPath(stateDir))
	waitUntil(t, "the router answers", func() bool {
		select {
		case <-finished:
			t.Fatalf("Run() = %v before it answered", err)
		default:
		}
		_, err := client.Health(ctx)
		return err == nil
	})
	return stop
}

func waitForStatus(t *testing.T, path string, done func(status.Document) bool) status.Document {
	t.Helper()
	var doc status.Document
	waitUntil(t, "the router reports the status wanted", func() bool {
		var err error
		doc, err = router.NewClient(path).Status(t.Context())
		return err == nil && done(doc)
	})
	return doc
}

func waitUntil(t testing.TB, what string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
