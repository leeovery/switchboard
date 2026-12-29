package cli_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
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
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/routercopy"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/skill"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/views"
)

func TestServe(t *testing.T) {
	api := newClaudeAPI(t)
	srv := newServeSetup(t, api.URL, nil)
	token, err := tokens.Parse("test-token-work")
	if err != nil {
		t.Fatal(err)
	}
	if err := tokens.NewStore(stateDir(t, srv.deps), os.Getuid()).Write("work", token, testNow); err != nil {
		t.Fatal(err)
	}
	// The same state directory, so the same token files, which the document names.
	var probed status.Document
	probing := statusDepsOf(t, fakeClaudeAPI(t), threeInFirstPool, map[string]string{"XDG_STATE_HOME": filepath.Dir(srv.state)})
	if err := json.Unmarshal([]byte(run(t, probing, "status", "--json", "--probe").stdout), &probed); err != nil {
		t.Fatal(err)
	}

	stop := srv.start(t)
	doc := srv.waitForStatus(t, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return len(work.Windows) == 3 && side.Error != "" && len(doc.Events) > 0
	})
	if doc.Source != "router" || doc.Router != (status.Health{Healthy: true}) {
		t.Errorf("source = %q, router = %+v, want router, healthy, having routed nothing", doc.Source, doc.Router)
	}
	if work, _ := doc.Account("work"); !work.TokenTaken.Equal(testNow) {
		t.Errorf("the router gives work's token as taken at %v, want %v, as its record says", work.TokenTaken, testNow)
	}
	if doc.Demand == nil || probed.Demand != nil {
		t.Errorf("demand: the router gives %+v, the probe %+v, want the router's alone, as only it measures the pool's use", doc.Demand, probed.Demand)
	}
	forecast := probed
	forecast.Demand = doc.Demand
	if want := forecast.WorkedOut(claude.Policy()).ComingUp; !reflect.DeepEqual(doc.ComingUp, want) {
		t.Errorf("the router has coming up\n%+v\nwant the probe's readings', their weeks forecast by its demand %+v, as its pace since start doesn't go:\n%+v", doc.ComingUp, *doc.Demand, want)
	}
	if len(doc.Events) != 1 || doc.Events[0].Kind != status.EventHeld || doc.Events[0].Account != "side" || doc.Events[0].Status != http.StatusUnauthorized {
		t.Errorf("the router tells the events %+v, want side's hold alone, its read refused with a 401", doc.Events)
	}
	doc.Source, doc.Router, doc.Demand, doc.ComingUp = probed.Source, probed.Router, probed.Demand, probed.ComingUp
	doc.Events, doc.EventsKept = probed.Events, probed.EventsKept
	if !reflect.DeepEqual(doc, probed) {
		t.Errorf("once it has probed, the router reports\n%+v\nwant what status --json --probe does, but for its source, health, demand, what's coming up and the events it tells:\n%+v", doc, probed)
	}
	want := []string{
		"test-token-side claude-fable-5-2", "test-token-side claude-haiku-4-5-20251001",
		"test-token-work claude-fable-5-2", "test-token-work claude-haiku-4-5-20251001",
	}
	if got := api.questions(); !reflect.DeepEqual(got, want) {
		t.Errorf("at startup the API was asked\n%q\nwant a probe of each account with a token\n%q", got, want)
	}

	if got := stop(); got != (result{}) {
		t.Errorf("switchboard serve = %+v once stopped, want exit status 0 and no output", got)
	}
	if _, err := os.Stat(srv.socket()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("control socket once stopped: %v, want it gone", err)
	}
	log := srv.routerLog(t)
	for _, want := range [][]string{
		{"level=INFO", "msg=start component=process", "role=router", `command="switchboard serve"`},
		{"level=WARN", `msg="account has no usable token; nothing will go out on it" component=router`, "account=personal", `error="token missing: write it to ` + tokenPath(t, srv.deps, "personal") + `"`},
		{"level=INFO", "msg=listening component=router", "address=" + srv.listen, "upstream=" + api.URL, "token_set.work=true token_set.personal=false token_set.side=true"},
		{"level=WARN", `msg="probe failed" component=router`, "account=side", `error="HTTP 401 · Invalid bearer token"`},
		{"level=INFO", "msg=stopping component=router"},
		{"level=INFO", "msg=stopped component=router"},
		{"level=INFO", "msg=exit component=process", "status=0"},
	} {
		if !hasLine(log, want...) {
			t.Errorf("router.log reads\n%s\nwant a line with %q", log, want)
		}
	}
	for _, token := range []string{"test-token-work", "test-token-side"} {
		if strings.Contains(log, token) {
			t.Errorf("router.log shows a token:\n%s", log)
		}
	}
}

func TestServeRefusesASecondRouter(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	srv.start(t)

	got := run(t, srv.deps, "serve")
	want := result{stderr: "Error: switchboard is already running (pid " + strconv.Itoa(os.Getpid()) + ")\n", code: 1}
	if got != want {
		t.Errorf("a second switchboard serve = %+v, want %+v", got, want)
	}
	if _, err := router.NewClient(srv.socket()).Health(t.Context()); err != nil {
		t.Errorf("the first router's health: %v, want it still answering", err)
	}
}

func TestServeReplacesAStaleSocket(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	if err := os.MkdirAll(filepath.Dir(srv.socket()), 0o700); err != nil {
		t.Fatal(err)
	}
	stale, err := net.Listen("unix", srv.socket())
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = stale.Close()

	stop := srv.start(t)
	if got := stop(); got.code != 0 {
		t.Errorf("switchboard serve = %+v, want exit status 0", got)
	}
	if log := srv.routerLog(t); !hasLine(log, "level=INFO", `msg="removed a stale control socket"`, "path="+srv.socket()) {
		t.Errorf("router.log reads\n%s\nwant the stale socket's removal", log)
	}
}

func TestServeWhenItsAddressIsTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })
	addr := taken.Addr().String()
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	srv.listen = addr
	srv.writeConfig(t)

	got := run(t, srv.deps, "serve")
	wantErr := "Error: can't listen on " + addr + ", as another program already is: stop it, or set listen in the config to another address"
	if got.code != 1 || !strings.HasPrefix(got.stderr, wantErr) {
		t.Errorf("switchboard serve = %+v, want exit status 1 and an error starting %q", got, wantErr)
	}
	if _, err := os.Stat(srv.socket()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("control socket: %v, want none", err)
	}
}

func TestServeWithoutAnyToken(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	removeToken(t, srv.deps, "work")
	writeToken(t, srv.deps, "side", " ")

	stop := srv.start(t)
	if got := stop(); got != (result{}) {
		t.Errorf("switchboard serve = %+v once stopped, want exit status 0 and no output", got)
	}
	log := srv.routerLog(t)
	for _, want := range [][]string{
		{"level=WARN", `msg="account has no usable token; nothing will go out on it" component=router`, "account=work", `error="token missing: write it to ` + tokenPath(t, srv.deps, "work") + `"`},
		{"level=WARN", `msg="account has no usable token; nothing will go out on it" component=router`, "account=side", `error="token missing: write it to ` + tokenPath(t, srv.deps, "side") + `, which is empty"`},
		{"level=WARN", `msg="no account has a usable token yet; nothing will be routed until one has" component=router`},
	} {
		if !hasLine(log, want...) {
			t.Errorf("router.log reads\n%s\nwant a line with %q", log, want)
		}
	}
}

func TestServeLogLevel(t *testing.T) {
	const probedLine = `level=DEBUG msg="probed account" component=router`
	tests := []struct {
		name      string
		args      []string
		wantDebug bool
	}{
		{name: "SWITCHBOARD_LOG_LEVEL's unless given", wantDebug: false},
		{name: "the level given", args: []string{"--log-level", "DEBUG"}, wantDebug: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_LOG_LEVEL": "warn"})

			stop := srv.start(t, tt.args...)
			srv.waitForStatus(t, func(doc status.Document) bool {
				work, _ := doc.Account("work")
				side, _ := doc.Account("side")
				return len(work.Windows) > 0 && side.Error != ""
			})
			stop()
			log := srv.routerLog(t)
			if logged := strings.Contains(log, probedLine); logged != tt.wantDebug {
				t.Errorf("router.log reads\n%s\nwant debug records: %v", log, tt.wantDebug)
			}
			if !strings.Contains(log, `level=WARN msg="probe failed"`) {
				t.Errorf("router.log reads\n%s\nwant warnings at any level", log)
			}
		})
	}
}

func TestServePostsTheNotificationsTheConfigAsksFor(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get("Authorization"); token != "Bearer test-token-work" && token != "Bearer test-token-side" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Anthropic-Ratelimit-Unified-5h-Utilization", "0.2")
		w.Header().Set("Anthropic-Ratelimit-Unified-5h-Reset", "1790619000")
		w.Header().Set("Anthropic-Ratelimit-Unified-7d-Utilization", "0.5")
		w.Header().Set("Anthropic-Ratelimit-Unified-7d-Reset", "1790974800")
		_, _ = io.WriteString(w, `{"type":"message"}`)
	}))
	t.Cleanup(api.Close)
	srv := newServeSetup(t, api.URL, nil)
	srv.extra = "\n[notifications]\nmoves = true\n"
	srv.writeConfig(t)
	notifier := &recordingNotifier{}
	srv.deps.Notifier = notifier
	stop := srv.start(t)

	for _, pin := range []string{"work", "side"} {
		if status := askPinned(t, "http://"+srv.listen, pin); status != http.StatusOK {
			t.Fatalf("a request pinned to %s was answered %d, want 200", pin, status)
		}
	}
	want := []string{"session 0b5c6f2e moved from work · Work to side · Side (pinned)"}
	waitUntil(t, "the move is told of", func() bool { return slices.Equal(notifier.posted(), want) })
	if got := stop(); got.code != 0 {
		t.Errorf("switchboard serve = %+v, want exit status 0", got)
	}
}

func TestPrimingAsTheConfigSetsIt(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	srv.extra = "\n[prime]\nday = \"08:00-23:00\"\n"
	srv.writeConfig(t)
	// Personal has no token file, so isn't primed.
	schedule := "priming 08:00-23:00: Work at 04:10 and Side at 06:40\n"

	probed := run(t, srv.deps, "status", "--pretty")
	if want := schedule + "next reset: work · Work, Mon 18:10\n"; !strings.Contains(probed.stdout, want) {
		t.Errorf("switchboard status, probing, printed\n%s\nwant\n%s", probed.stdout, want)
	}

	srv.start(t)
	// Work's session runs till 18:10, so it's primed just after. Side's token is
	// refused, so it's primed again five minutes after its probe at start.
	doc := srv.waitForStatus(t, func(doc status.Document) bool {
		work, _ := doc.Account("work")
		side, _ := doc.Account("side")
		return len(work.Windows) == 3 && side.Error != ""
	})
	want := status.Prime{Day: "08:00-23:00", Window: "5h", Slots: []status.Slot{
		{Account: "work", At: "04:10", Next: time.Date(2026, 9, 28, 18, 10, 5, 0, time.UTC)},
		{Account: "side", At: "06:40", Next: testNow.Add(5 * time.Minute)},
	}}
	if !reflect.DeepEqual(doc.Prime, want) {
		t.Errorf("the router's schedule is\n%+v\nwant\n%+v", doc.Prime, want)
	}
	routed := run(t, srv.deps, "status", "--pretty")
	if want := schedule + "next reset: work · Work, Mon 18:10  ·  next prime: side · Side, Mon 13:17\n"; !strings.Contains(routed.stdout, want) {
		t.Errorf("switchboard status, reading the router, printed\n%s\nwant\n%s", routed.stdout, want)
	}
}

func TestServeKeepsTheHistoryAndTheLedgerAsLongAsTheConfigSays(t *testing.T) {
	tests := []struct {
		table, dir, prefix string
		line               func(at string) string
	}{
		{table: "history", dir: "history", prefix: "readings", line: func(at string) string {
			return `{"at":"` + at + `","account":"work","window":"5h","utilization":0.2,"source":"answer"}`
		}},
		{table: "ledger", dir: "ledger", prefix: "requests", line: func(at string) string {
			return `{"at":"` + at + `","request":"3f2a91c4","kind":"message","reason":"sticky","status":200,"attempts":1,"total_ms":800}`
		}},
	}
	for _, tt := range tests {
		t.Run(tt.table, func(t *testing.T) {
			srv := newServeSetup(t, fakeClaudeAPI(t), nil)
			srv.extra = "\n[" + tt.table + "]\nkeep = \"8d\"\n"
			srv.writeConfig(t)
			dir := filepath.Join(srv.state, tt.dir)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			plainFile := func(back int) string {
				return filepath.Join(dir, tt.prefix+"-"+testNow.Local().AddDate(0, 0, -back).Format(time.DateOnly)+".jsonl")
			}
			kept := map[int]bool{8: true, 9: false}
			for back := range kept {
				line := tt.line(testNow.AddDate(0, 0, -back).Format(time.RFC3339)) + "\n"
				if err := os.WriteFile(plainFile(back), []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if got := srv.start(t)(); got.code != 0 {
				t.Fatalf("switchboard serve = %+v, want exit status 0", got)
			}
			for back, keep := range kept {
				_, plain := os.Stat(plainFile(back))
				_, compressed := os.Stat(plainFile(back) + ".gz")
				if held := plain == nil || compressed == nil; held != keep {
					t.Errorf("the day %d days back is kept = %v, want %v: a day's files go 8 days after it ends", back, held, keep)
				}
			}
		})
	}
}

func TestServeDigestsTheLedgersEndedDaysAsTheViewsReadThem(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	dir := filepath.Join(srv.state, "ledger")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	day := testNow.AddDate(0, 0, -2)
	line := `{"at":"` + day.Format(time.RFC3339) + `","request":"3f2a91c4","kind":"message","session":"one","reason":"sticky","status":200,"attempts":1,"total_ms":800}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "requests-"+day.Local().Format(time.DateOnly)+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	stop := srv.start(t)
	waitUntil(t, "the ledger's reader finds session one resting on a digest", func() bool {
		follower := ledger.NewFollower(srv.state, func() time.Time { return testNow }, ledger.CapsOf(nil, nil), views.DigestVersion, slog.New(slog.DiscardHandler))
		return follower.SessionsOf(nil, []string{"one"}, nil, nil)["one"].Base != nil
	})
	if got := stop(); got.code != 0 {
		t.Errorf("switchboard serve = %+v, want exit status 0", got)
	}
}

func TestServeRestartsItselfWhenTheServiceRunsIt(t *testing.T) {
	tests := []struct {
		name       string
		change     func(t *testing.T, srv *serveSetup)
		wantReason string
	}{
		{
			name: "once its config file makes another valid config",
			change: func(t *testing.T, srv *serveSetup) {
				srv.extra = "\n[notifications]\nmoves = true\n"
				srv.writeConfig(t)
			},
			wantReason: `reason="config changed"`,
		},
		{
			name:       "once an upgrade moves its binary on",
			change:     func(t *testing.T, srv *serveSetup) { srv.upgrade(t) },
			wantReason: "reason=upgraded",
		},
		{
			name:       "once the Mac is taken to another time zone",
			change:     func(t *testing.T, srv *serveSetup) { srv.travel(t) },
			wantReason: `reason="time zone changed"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"XPC_SERVICE_NAME": service.Label})
			srv.watch(t)
			argv := []string{srv.binary, "serve"}
			made := srv.replaceable(t, argv...)
			stop := srv.start(t)

			tt.change(t, srv)
			replaced := waitForReplacement(t, made)
			if got := stop(); got != (result{}) {
				t.Errorf("switchboard serve = %+v as it replaced itself, want no output", got)
			}
			if replaced.path != srv.binary || !slices.Equal(replaced.argv, argv) {
				t.Errorf("serve replaced itself with %s run as %q, want its binary, by the link it was run as, %s, run as it was, %q", replaced.path, replaced.argv, srv.binary, argv)
			}
			env := environMap(replaced.env)
			if env["XPC_SERVICE_NAME"] != service.Label || env["SWITCHBOARD_CONFIG"] != srv.config || env[handover.Variable] == "" {
				t.Errorf("serve replaced itself in the environment %q, want the one it ran in, naming the listeners it handed over", replaced.env)
			}
			waitUntil(t, "the router serve became answers", func() bool {
				h, err := router.NewClient(srv.socket()).Health(t.Context())
				return err == nil && h.StartedAt.Equal(testNow.Add(time.Minute))
			})
			srv.route(t, sessionOne, "claude-haiku-4-5-20251001")
			if got := replaced.stop(); got.code != 0 {
				t.Errorf("the switchboard serve it became = %+v, want exit status 0", got)
			}
			log := srv.routerLog(t)
			for _, want := range [][]string{
				{"level=INFO", "msg=restarting component=router", tt.wantReason},
				{"level=INFO", `msg="replacing itself" component=router`, "path=" + srv.binary, tt.wantReason},
				{"level=INFO", `msg="took up the listener handed over" component=router`, "listener=proxy", "address=" + srv.listen},
				{"level=INFO", `msg="took up the listener handed over" component=router`, "listener=control", "address=" + srv.socket()},
			} {
				if !hasLine(log, want...) {
					t.Errorf("router.log reads\n%s\nwant a line with %q", log, want)
				}
			}
		})
	}
}

func TestServeRunAsTheServicesCopyCopiesAnUpgradeInAndReplacesItselfWithIt(t *testing.T) {
	tests := []struct {
		name    string
		upgrade func(t *testing.T, srv *serveSetup, args ...string) (stop func() result)
	}{
		{
			name: "an upgrade made while it runs",
			upgrade: func(t *testing.T, srv *serveSetup, args ...string) func() result {
				stop := srv.start(t, args...)
				srv.upgrade(t)
				return stop
			},
		},
		{
			name: "an upgrade made before it started, as launchd started it again",
			upgrade: func(t *testing.T, srv *serveSetup, args ...string) func() result {
				srv.upgrade(t)
				return srv.launch(t, args...)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"XPC_SERVICE_NAME": service.Label})
			srv.watch(t)
			own := srv.runOwnCopy(t)
			argv := []string{own, "serve", "--from", srv.binary}
			made := srv.replaceable(t, argv...)
			stop := tt.upgrade(t, srv, "--from", srv.binary)

			replaced := waitForReplacement(t, made)
			if got := stop(); got != (result{}) {
				t.Errorf("switchboard serve = %+v as it replaced itself, want no output", got)
			}
			if replaced.path != own || !slices.Equal(replaced.argv, argv) {
				t.Errorf("serve replaced itself with %s run as %q, want its copy, %s, run as it was, %q", replaced.path, replaced.argv, own, argv)
			}
			if held, err := os.ReadFile(own); err != nil || string(held) != "switchboard 1.1" {
				t.Errorf("the copy holds %q (%v), want the upgrade copied in", held, err)
			}
			// The copy it became matches the upgrade, so nothing more is due.
			client := router.NewClient(srv.socket())
			waitUntil(t, "the router serve became answers", func() bool {
				h, err := client.Health(t.Context())
				return err == nil && h.StartedAt.Equal(testNow.Add(time.Minute))
			})
			time.Sleep(20 * srv.deps.WatchEvery)
			if doc, err := client.Status(t.Context()); err != nil || doc.Restart != (status.Restart{}) {
				t.Errorf("the router serve became reports its restart due as %+v (%v), want none", doc.Restart, err)
			}
			if got := replaced.stop(); got.code != 0 {
				t.Errorf("the switchboard serve it became = %+v, want exit status 0", got)
			}
			if log := srv.routerLog(t); !hasLine(log, "level=INFO", `msg="replacing itself" component=router`, "path="+own, "reason=upgraded") {
				t.Errorf("router.log reads\n%s\nwant serve replacing itself with its copy, upgraded", log)
			}
		})
	}
}

// The next version is built an hour on, as releases are, so the copy tells the
// two apart.
func (s *serveSetup) runOwnCopy(t *testing.T) string {
	t.Helper()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(s.next, later, later); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "switchboard", "router", "switchboard")
	if err := routercopy.At(own).Make(s.binary); err != nil {
		t.Fatal(err)
	}
	s.deps.Executable = func() (string, error) { return own, nil }
	return own
}

func TestServeChecksWhatItWouldStartFromWhenAsked(t *testing.T) {
	tests := []struct {
		name   string
		config string
		args   []string
		want   func(path string) result
	}{
		{
			name:   "a valid config",
			config: "[[account]]\nid = \"work\"\n",
			args:   []string{"serve", "--check"},
			want:   func(string) result { return result{} },
		},
		{
			name:   "a config that isn't valid",
			config: "[[account]]\nid = \"work\"\ncolour = \"red\"\n",
			args:   []string{"serve", "--check"},
			want: func(path string) result {
				return result{stdout: "invalid config " + path + ":\nunknown key \"account.colour\"\n", code: handover.Refused}
			},
		},
		{
			name:   "a flag this version doesn't take, as one the router was started with",
			config: "[[account]]\nid = \"work\"\n",
			args:   []string{"serve", "--gone", "--check"},
			want:   func(string) result { return result{stdout: "unknown flag: --gone\n", code: handover.Refused} },
		},
		{
			name:   "naming the binary it upgrades from, as the service runs its copy",
			config: "[[account]]\nid = \"work\"\n",
			args:   []string{"serve", "--from", "/test/opt/bin/switchboard", "--check"},
			want:   func(string) result { return result{} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.config)
			state := shortTempDir(t)
			deps := testDeps(map[string]string{"SWITCHBOARD_CONFIG": path, "XDG_STATE_HOME": state}, t.TempDir())
			deps.Args = append([]string{"/test/bin/switchboard"}, tt.args...)

			if got := run(t, deps, tt.args...); got != tt.want(path) {
				t.Errorf("switchboard %s = %+v, want %+v", strings.Join(tt.args, " "), got, tt.want(path))
			}
			if _, err := os.Stat(router.SocketPath(filepath.Join(state, "switchboard"))); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the control socket: %v, want none: the check serves nothing", err)
			}
		})
	}
}

func TestServesCheckRefusesWhatTheRouterWouldRefuseBeforeItListens(t *testing.T) {
	state := filepath.Join(shortTempDir(t), strings.Repeat("d", 100))
	deps := testDeps(map[string]string{"SWITCHBOARD_CONFIG": writeConfig(t, "[[account]]\nid = \"work\"\n"), "XDG_STATE_HOME": state}, t.TempDir())
	deps.Args = []string{"/test/bin/switchboard", "serve", "--check"}

	got := run(t, deps, "serve", "--check")
	if got.code != handover.Refused || !strings.Contains(got.stdout, router.SocketPath(filepath.Join(state, "switchboard"))) ||
		!strings.HasSuffix(got.stdout, "set XDG_STATE_HOME to a shorter directory\n") {
		t.Errorf("switchboard serve --check = %+v, want the control socket's path refused, exiting %d", got, handover.Refused)
	}
}

func TestServesCheckIsLoggedAsACommandsNotTheRouters(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_LOG_LEVEL": "debug"})
	srv.deps.Args = []string{"/test/bin/switchboard", "serve", "--check"}

	if got := run(t, srv.deps, "serve", "--check"); got != (result{}) {
		t.Fatalf("switchboard serve --check = %+v, want exit status 0 and no output", got)
	}
	if _, err := os.Stat(filepath.Join(srv.state, "logs", "router.log")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("router.log: %v, want none written: the check isn't the router", err)
	}
	if log := srv.cliLog(t); !hasLine(log, "level=DEBUG", "msg=start component=process", "role=cli", `command="switchboard serve"`) {
		t.Errorf("cli.log reads\n%s\nwant the check's start noted as a command's", log)
	}
}

func TestServeWithoutTheCheckRefusesAFlagItDoesntTakeAsAnyCommandDoes(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	srv.deps.Args = []string{"/test/bin/switchboard", "serve", "--gone"}

	got := run(t, srv.deps, "serve", "--gone")
	if got.code != 1 || !strings.HasPrefix(got.stderr, "Error: unknown flag: --gone\n") {
		t.Errorf("switchboard serve --gone = %+v, want exit status 1, and the mistake on stderr", got)
	}
}

func TestServeHoldsARestartItsBinaryRefusesToStartFrom(t *testing.T) {
	const why = "invalid config: account work: its label is longer than 100 characters"
	srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"XPC_SERVICE_NAME": service.Label})
	srv.watch(t)
	argv := []string{srv.binary, "serve"}
	made := srv.replaceable(t, argv...)
	type asked struct {
		path      string
		argv, env []string
	}
	asks := make(chan asked, 1)
	srv.deps.Check = func(_ context.Context, path string, argv, env []string) ([]byte, error) {
		select {
		case asks <- asked{path: path, argv: argv, env: env}:
		default:
		}
		return []byte(why + "\n"), refusedExit{}
	}
	stop := srv.start(t)

	srv.upgrade(t)
	doc := srv.waitForStatus(t, func(doc status.Document) bool { return doc.Restart.Held != "" })
	if doc.Restart.Reason != "upgraded" || doc.Restart.Held != why {
		t.Errorf("the status document gives the restart due as %+v, want it upgraded, held, saying why", doc.Restart)
	}
	got := <-asks
	if got.path != srv.binary || !slices.Equal(got.argv, append(slices.Clone(argv), "--check")) {
		t.Errorf("asked %s run as %q, want its binary run as it was, %q, asked to check", got.path, got.argv, argv)
	}
	if env := environMap(got.env); env["XPC_SERVICE_NAME"] != service.Label || env["SWITCHBOARD_CONFIG"] != srv.config {
		t.Errorf("asked it in the environment %q, want the one serve ran in", got.env)
	}
	select {
	case r := <-made:
		t.Errorf("serve replaced itself with %s, want it kept running: its binary refuses to start", r.path)
	case <-time.After(20 * srv.deps.WatchEvery):
	}
	if got := stop(); got.code != 0 {
		t.Errorf("switchboard serve = %+v, want exit status 0", got)
	}
	warning := []string{"level=WARN", `msg="restart held, as its binary refuses to start; carrying on as it is" component=router`, "reason=upgraded", `refusal="` + why + `"`}
	if log := srv.routerLog(t); !hasLine(log, warning...) {
		t.Errorf("router.log reads\n%s\nwant a line with %q", log, warning)
	}
}

type refusedExit struct{}

func (refusedExit) Error() string {
	return "exit status " + strconv.Itoa(handover.Refused)
}

func (refusedExit) ExitCode() int {
	return handover.Refused
}

func TestServeExitsForLaunchdToStartItAgainWhenItCantReplaceItself(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"XPC_SERVICE_NAME": service.Label})
	srv.watch(t)
	stop := srv.start(t)

	srv.upgrade(t)
	select {
	case <-srv.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("gave up waiting for switchboard serve to restart")
	}
	if got := stop(); got != (result{}) {
		t.Errorf("switchboard serve = %+v as it restarted, want exit status 0 and no output, for launchd to start it again", got)
	}
	if _, err := os.Stat(srv.socket()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("control socket once exited: %v, want it gone", err)
	}
	log := srv.routerLog(t)
	for _, want := range [][]string{
		{"level=WARN", `msg="couldn't replace itself; exiting for launchd to start it again" component=router`, "path=" + srv.binary, `error="no test starts a program"`},
		{"level=INFO", "msg=exit component=process", "status=0"},
	} {
		if !hasLine(log, want...) {
			t.Errorf("router.log reads\n%s\nwant a line with %q", log, want)
		}
	}
}

func TestServeRestartsItselfForAChangeMadeAsItStarts(t *testing.T) {
	tests := []struct {
		name       string
		change     func(srv *serveSetup) error
		wantReason string
	}{
		{
			name: "its config file making another valid config",
			change: func(srv *serveSetup) error {
				srv.extra = "\n[notifications]\nmoves = true\n"
				return srv.putConfig()
			},
			wantReason: `reason="config changed"`,
		},
		{
			name:       "an upgrade moving its binary on",
			change:     (*serveSetup).moveOn,
			wantReason: "reason=upgraded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"XPC_SERVICE_NAME": service.Label})
			srv.watch(t)
			// Serve asks its launchd job once it has read its config, as the router is about
			// to start.
			var changed sync.Once
			var err error
			getenv := srv.deps.Getenv
			srv.deps.Getenv = func(key string) string {
				if key == "XPC_SERVICE_NAME" {
					changed.Do(func() { err = tt.change(srv) })
				}
				return getenv(key)
			}
			stop := srv.launch(t)

			select {
			case <-srv.exited:
			case <-time.After(5 * time.Second):
				t.Fatal("gave up waiting for switchboard serve to restart")
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := stop(); got != (result{}) {
				t.Errorf("switchboard serve = %+v as it restarted, want exit status 0 and no output, for launchd to start it again", got)
			}
			if log := srv.routerLog(t); !hasLine(log, "level=INFO", "msg=restarting component=router", tt.wantReason) {
				t.Errorf("router.log reads\n%s\nwant a line with %q", log, tt.wantReason)
			}
		})
	}
}

func TestServeRunByHandLogsThatARestartIsDue(t *testing.T) {
	tests := []struct {
		name string
		job  string
	}{
		{name: "at a terminal"},
		{name: "as another launchd job", job: "application.com.apple.Terminal.1234"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{}
			if tt.job != "" {
				env["XPC_SERVICE_NAME"] = tt.job
			}
			srv := newServeSetup(t, fakeClaudeAPI(t), env)
			srv.watch(t)
			stop := srv.start(t)

			srv.upgrade(t)
			waitUntil(t, "the router says a restart is due", func() bool {
				return hasLine(srv.routerLog(t), "level=INFO", `msg="restart due; run switchboard serve again to take it up"`, "reason=upgraded")
			})
			if _, err := router.NewClient(srv.socket()).Health(t.Context()); err != nil {
				t.Errorf("the router's health: %v, want it still answering", err)
			}
			if got := stop(); got.code != 0 {
				t.Errorf("switchboard serve = %+v, want exit status 0", got)
			}
			if log := srv.routerLog(t); hasLine(log, "msg=restarting") {
				t.Errorf("router.log reads\n%s\nwant no restart", log)
			}
		})
	}
}

func TestServesRouterReadiesItsNotificationsAndItsStopEndsTheReadying(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	notifier := &recordingNotifier{hold: make(chan struct{})}
	t.Cleanup(func() { close(notifier.hold) })
	srv.deps.Notifier = notifier

	stop := srv.start(t)
	waitUntil(t, "the notifications are readied", func() bool {
		prepared, _ := notifier.counts()
		return prepared == 1
	})
	if got := stop(); got.code != 0 {
		t.Errorf("switchboard serve, its notifications still readying, = %+v, want exit status 0", got)
	}
	if prepared, uninstalled := notifier.counts(); prepared != 1 || uninstalled != 0 {
		t.Errorf("the notifications were readied %d times and uninstalled %d, want once and never", prepared, uninstalled)
	}
	if !notifier.readyingCut() {
		t.Error("the router stopped with its notifications' readying still going, want its stop to have ended it")
	}
}

func TestServeMakesTheTokensDirectoryPrivate(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	dir := filepath.Dir(tokenPath(t, srv.deps, "work"))
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	srv.start(t)
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != fs.ModeDir|0o700 {
		t.Errorf("the tokens directory has mode %v, want %v", info.Mode(), fs.ModeDir|0o700)
	}
	if log := srv.routerLog(t); !hasLine(log, "level=INFO", `msg="made the tokens directory private"`, "path="+dir, "was=0755") {
		t.Errorf("router.log reads\n%s\nwant the tokens directory made private", log)
	}
}

func TestServeTrimsLaunchdsLogAsTheServiceStartsIt(t *testing.T) {
	// Some 11 MiB, past the 10 a log rolls over at.
	var before strings.Builder
	for n := 0; before.Len() <= 11<<20; n++ {
		fmt.Fprintf(&before, "line %07d of what an earlier router printed\n", n)
	}
	// The newest 5 MiB, from the first line to start in them.
	trimmed := before.String()[before.Len()-(5<<20):]
	trimmed = trimmed[strings.IndexByte(trimmed, '\n')+1:]
	tests := []struct {
		name string
		// Else its output is a terminal's.
		byService bool
		want      string
	}{
		{name: "run by the service", byService: true, want: trimmed},
		{name: "run by hand", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var env map[string]string
			if tt.byService {
				env = map[string]string{"XPC_SERVICE_NAME": service.Label}
			}
			srv := newServeSetup(t, fakeClaudeAPI(t), env)
			// The config won't load, so serve fails as it starts.
			srv.extra = "\n[notifications\n"
			srv.writeConfig(t)
			path := filepath.Join(srv.state, "logs", "launchd.log")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(before.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(t.TempDir(), "terminal")
			if tt.byService {
				output = path
			}
			held, err := os.OpenFile(output, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = held.Close() }()

			root := cli.NewRootCommand(srv.deps)
			root.SetArgs([]string{"serve"})
			root.SetOut(held)
			root.SetErr(held)
			if code := cli.Execute(root); code != 1 {
				t.Fatalf("switchboard serve exited %d, want 1, failing to start", code)
			}
			printed := fileText(t, output)
			kept, failure, found := strings.Cut(printed, "Error: ")
			if !found || !strings.HasPrefix(failure, "parse config "+srv.config+": toml: ") || strings.Count(failure, "\n") != 1 || !strings.HasSuffix(failure, "\n") {
				t.Fatalf("serve's output ends %q, want it to end with the error serve failed to start with", printed[max(0, len(printed)-300):])
			}
			if kept != tt.want {
				t.Errorf("serve's output holds %d bytes before the error, from %q, want %d, from %q", len(kept), kept[:min(len(kept), 50)], len(tt.want), tt.want[:min(len(tt.want), 50)])
			}
			if got := fileText(t, path); !tt.byService && got != before.String() {
				t.Errorf("launchd's log holds %d bytes, from %q, want it as it was", len(got), got[:min(len(got), 50)])
			}
		})
	}
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestServeBringsTheSkillUpToDate(t *testing.T) {
	version := strconv.Itoa(skill.Version())
	tests := []struct {
		name        string
		install     func(t *testing.T, path string)
		wantLog     []string
		wantCurrent bool
	}{
		{
			name: "an older copy",
			install: func(t *testing.T, path string) {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				older := "---\nname: switchboard\n---\n<!-- switchboard skill version: 0 -->\n"
				if err := os.WriteFile(path, []byte(older), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantLog:     []string{"level=INFO", `msg="brought the skill up to date"`, "was=0", "version=" + version},
			wantCurrent: true,
		},
		{
			name: "the copy this switchboard carries",
			install: func(t *testing.T, path string) {
				if err := skill.Install(path); err != nil {
					t.Fatal(err)
				}
			},
			wantLog:     []string{"level=INFO", `msg="the skill is up to date"`, "version=" + version},
			wantCurrent: true,
		},
		{
			name:    "no copy",
			wantLog: []string{"level=INFO", `msg="no skill installed to bring up to date; setup writes it"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claudeDir := t.TempDir()
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"CLAUDE_CONFIG_DIR": claudeDir})
			path := filepath.Join(claudeDir, "skills", "switchboard", "SKILL.md")
			if tt.install != nil {
				tt.install(t, path)
			}

			srv.start(t)
			if log := srv.routerLog(t); !hasLine(log, append(tt.wantLog, "path="+path)...) {
				t.Errorf("router.log reads\n%s\nwant a line with %q", log, tt.wantLog)
			}
			found, err := skill.Refresh(path)
			if err != nil {
				t.Fatal(err)
			}
			if current := found.Installed && !found.Rewritten; current != tt.wantCurrent {
				t.Errorf("once serve has started, the copy there is %+v, want this switchboard's: %v", found, tt.wantCurrent)
			}
		})
	}
}

func TestServeBringsTheHooksUpToDate(t *testing.T) {
	const asReleased = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "[ -x '/opt/homebrew/bin/switchboard' ] && '/opt/homebrew/bin/switchboard' hook session-start || true",
            "timeout": 5
          }
        ]
      }
    ]
  }
}
`
	tests := []struct {
		name string
		// Empty means no file.
		settings      string
		wantLog       []string
		wantInstalled bool
	}{
		{
			name:          "the hook an earlier version installed",
			settings:      asReleased,
			wantLog:       []string{"level=INFO", `msg="brought the hooks up to date"`},
			wantInstalled: true,
		},
		{
			name:    "none",
			wantLog: []string{"level=INFO", `msg="no hooks installed to bring up to date; setup installs them"`},
		},
		{
			name:     "settings that don't read: left as they are, and the router starts",
			settings: "not json",
			wantLog:  []string{"level=WARN", `msg="can't bring the hooks up to date"`, "line 1, column 2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claudeDir := t.TempDir()
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"CLAUDE_CONFIG_DIR": claudeDir})
			path := filepath.Join(claudeDir, "settings.json")
			if tt.settings != "" {
				writeAt(t, path, tt.settings)
			}

			stop := srv.start(t)
			if log := srv.routerLog(t); !hasLine(log, append(tt.wantLog, "path="+path)...) {
				t.Errorf("router.log reads\n%s\nwant a line with %q", log, tt.wantLog)
			}
			if !tt.wantInstalled {
				if got, err := os.ReadFile(path); string(got) != tt.settings || (tt.settings == "") != errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s holds %q (%v), want it as it was, %q", path, got, err, tt.settings)
				}
				return
			}
			stop()
			files := hooks.Files{Settings: path, Record: filepath.Join(srv.state, "hooks.json")}
			if got, err := files.Install("/opt/homebrew/bin/switchboard"); err != nil || got != hooks.InPlace {
				t.Errorf("Install() once serve has started = %v, %v, want every hook in place", got, err)
			}
			if _, err := os.Stat(files.Record); err != nil {
				t.Errorf("no record of the hooks placed: %v", err)
			}
		})
	}
}

func askPinned(t *testing.T, url, pin string) int {
	t.Helper()
	body := `{"model":"claude-opus-5-5","max_tokens":1,"messages":[{"role":"user","content":"hello"}]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/v1/messages", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-token-work")
	req.Header.Set("X-Claude-Code-Session-Id", "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e")
	req.Header.Set("X-Switchboard-Account", pin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

type serveSetup struct {
	deps     cli.Deps
	upstream string
	listen   string
	state    string
	config   string
	// "" for threeInFirstPool. extra ends the config file.
	accounts       string
	extra          string
	exited         <-chan struct{}
	binary, next   string
	zone, nextZone string
}

func (s *serveSetup) watch(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	s.binary, s.next = filepath.Join(dir, "bin", "switchboard"), filepath.Join(dir, "1.1", "switchboard")
	s.zone, s.nextZone = filepath.Join(dir, "localtime"), filepath.Join(dir, "zoneinfo", "Asia", "Tokyo")
	current, currentZone := filepath.Join(dir, "1.0", "switchboard"), filepath.Join(dir, "zoneinfo", "Europe", "London")
	files := map[string]string{current: "switchboard 1.0", s.next: "switchboard 1.1", currentZone: "TZif London", s.nextZone: "TZif Tokyo"}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(s.binary), 0o700); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{s.binary: current, s.zone: currentZone} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	s.deps.Executable = func() (string, error) { return s.binary, nil }
	s.deps.ZoneFile = s.zone
	s.deps.WatchEvery = 10 * time.Millisecond
}

func (s *serveSetup) upgrade(t *testing.T) {
	t.Helper()
	if err := s.moveOn(); err != nil {
		t.Fatal(err)
	}
}

func (s *serveSetup) moveOn() error {
	return relink(s.binary, s.next)
}

func (s *serveSetup) travel(t *testing.T) {
	t.Helper()
	if err := relink(s.zone, s.nextZone); err != nil {
		t.Fatal(err)
	}
}

func relink(path, target string) error {
	moved := path + ".new"
	if err := os.Symlink(target, moved); err != nil {
		return err
	}
	return os.Rename(moved, path)
}

func newServeSetup(t *testing.T, upstream string, env map[string]string) *serveSetup {
	t.Helper()
	stateHome := shortTempDir(t)
	s := &serveSetup{
		upstream: upstream,
		listen:   freeAddress(t),
		state:    filepath.Join(stateHome, "switchboard"),
		config:   filepath.Join(t.TempDir(), "config.toml"),
	}
	s.writeConfig(t)
	vars := map[string]string{"SWITCHBOARD_CONFIG": s.config, "XDG_STATE_HOME": stateHome}
	maps.Copy(vars, env)
	s.deps = testDeps(vars, t.TempDir())
	writeToken(t, s.deps, "work", "test-token-work")
	writeToken(t, s.deps, "side", "test-token-side")
	markDone(t, s.state, idsMark, poolsMark)
	return s
}

// t.TempDir's path can be too long for a control socket on macOS.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func (s *serveSetup) writeConfig(t *testing.T) {
	t.Helper()
	if err := s.putConfig(); err != nil {
		t.Fatal(err)
	}
}

func (s *serveSetup) putConfig() error {
	content := fmt.Sprintf("listen   = %q\nupstream = %q\n", s.listen, s.upstream) + cmp.Or(s.accounts, threeInFirstPool) + s.extra
	return os.WriteFile(s.config, []byte(content), 0o600)
}

const threeInFirstPool = `
[[account]]
id      = "work"
label   = "Work"
reserve = 0.05
pool    = "b2n8"

[[account]]
id    = "personal"
label = "Personal"
pool  = "b2n8"

[[account]]
id    = "side"
label = "Side"
pool  = "b2n8"

[[pool]]
id    = "b2n8"
label = "Default"
`

func (s *serveSetup) socket() string {
	return router.SocketPath(s.state)
}

func (s *serveSetup) routerLog(t *testing.T) string {
	t.Helper()
	return s.log(t, "router.log")
}

func (s *serveSetup) cliLog(t *testing.T) string {
	t.Helper()
	return s.log(t, "cli.log")
}

func (s *serveSetup) log(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.state, "logs", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (s *serveSetup) start(t *testing.T, args ...string) (stop func() result) {
	t.Helper()
	stop = s.launch(t, args...)
	client := router.NewClient(s.socket())
	waitUntil(t, "switchboard serve answers", func() bool {
		select {
		case <-s.exited:
			t.Fatalf("switchboard serve = %+v before it answered", stop())
		default:
		}
		_, err := client.Health(t.Context())
		return err == nil
	})
	return stop
}

// exited is set before serve runs, as serve replacing itself at once reads it.
func (s *serveSetup) launch(t *testing.T, args ...string) (stop func() result) {
	t.Helper()
	exited := make(chan struct{})
	s.exited = exited
	return launchWith(t, s.deps, append([]string{"serve"}, args...), exited)
}

func launchWith(t *testing.T, deps cli.Deps, args []string, finished chan struct{}) (stop func() result) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	root := cli.NewRootCommand(deps)
	root.SetContext(ctx)
	root.SetArgs(args)
	var stdout, stderr syncBuffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	var code int
	go func() {
		code = cli.Execute(root)
		close(finished)
	}()
	stop = func() result {
		cancel()
		<-finished
		return result{stdout: stdout.String(), stderr: stderr.String(), code: code}
	}
	t.Cleanup(func() { stop() })
	return stop
}

type replacement struct {
	path      string
	argv, env []string
	stop      func() result
}

// The replacement runs by a clock a minute on, which tells it from the serve it
// replaced.
func (s *serveSetup) replaceable(t *testing.T, argv ...string) <-chan replacement {
	t.Helper()
	made := make(chan replacement, 1)
	s.deps.Args = argv
	s.deps.Exec = func(path string, argv, env []string) error {
		next := s.deps
		vars := environMap(env)
		next.Getenv = func(key string) string { return vars[key] }
		next.Environ = func() []string { return env }
		next.Executable = func() (string, error) { return path, nil }
		next.Args = argv
		next.Now = func() time.Time { return testNow.Add(time.Minute) }
		next.Exec = func(string, []string, []string) error { return errors.New("no test starts a program") }
		replaced := s.exited
		go func() {
			<-replaced
			stop := launchWith(t, next, cli.Args(argv), make(chan struct{}))
			made <- replacement{path: path, argv: argv, env: env, stop: stop}
		}()
		return nil
	}
	return made
}

func waitForReplacement(t *testing.T, made <-chan replacement) replacement {
	t.Helper()
	select {
	case r := <-made:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("gave up waiting for switchboard serve to replace itself")
		return replacement{}
	}
}

func (s *serveSetup) waitForStatus(t *testing.T, done func(status.Document) bool) status.Document {
	t.Helper()
	var doc status.Document
	waitUntil(t, "the router reports the status wanted", func() bool {
		var err error
		doc, err = router.NewClient(s.socket()).Status(t.Context())
		return err == nil && done(doc)
	})
	return doc
}

func freeAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func waitUntil(t *testing.T, what string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
