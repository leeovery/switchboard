package idmove_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

// gone is an account only the history names, removed before ids were made.
const (
	work     = "work"
	personal = "personal"
	gone     = "old"

	workToken     = "test-token-work"
	personalToken = "test-token-personal"

	workOrganization     = "test-org-work"
	personalOrganization = "test-org-personal"

	// The ids the two organizations derive, as identity's tests pin them.
	workID     = "b6s7"
	personalID = "qgr2"
)

const (
	longAgo   = "2026-11-03"
	yesterday = "2026-11-07"
	today     = "2026-11-08"
)

var fixtureCaps = ledger.Caps{Shared: []string{"five_hour"}}

var now = time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)

func clock() time.Time { return now }

const fixtureConfig = `[[account]]
id      = "work"
label   = "Work"
primary = true

[[account]]
id = "personal"
`

type fixture struct {
	config, state string
	tokens        tokens.Store
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	f := fixture{config: filepath.Join(t.TempDir(), "config.toml"), state: t.TempDir()}
	f.tokens = tokens.NewStore(f.state, os.Getuid())
	writeFile(t, f.config, fixtureConfig)
	f.token(t, work, workToken)
	f.token(t, personal, personalToken)
	f.history(t)
	return f
}

func (f fixture) token(t *testing.T, id, token string) {
	t.Helper()
	parsed, err := tokens.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.tokens.Write(id, parsed, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) history(t *testing.T) {
	t.Helper()
	read := readingsFiles(f.state)
	putDay(t, read, longAgo, true, reading(longAgo, work, 0.2), reading(longAgo, gone, 0.4), reading(longAgo, personal, 0.1))
	putDay(t, read, yesterday, false, reading(yesterday, work, 0.5), reading(yesterday, personal, 0.3))
	putDay(t, read, today, false, reading(today, work, 0.6), reading(today, personal, 0.35))

	lines := ledger.Files(ledger.Dir(f.state), logs.For("test"))
	putDay(t, lines, longAgo, true,
		line(longAgo, "r1", work, status.PassingOver(status.ReasonNew, personal), "", nil),
		line(longAgo, "r2", gone, "new", "", nil),
		line(longAgo, "r3", personal, status.PassingOver(status.ReasonMovedOff+work+" "+status.WhyLimit, gone), work, []ledger.Tried{{Account: work, Why: status.WhyLimit}}),
	)
	putDay(t, lines, yesterday, false,
		line(yesterday, "r4", personal, status.ReasonSticky, "", nil),
		line(yesterday, "r5", work, status.ReasonPinYields+personal+" "+status.WhyReserve, "", nil),
	)
	putDay(t, lines, today, false,
		line(today, "r6", work, status.Compacted(work, 0.35), personal, nil),
		line(today, "r7", "", status.ReasonNoRoom, "", nil),
	)
	ledger.Open(ledger.Dir(f.state), dayfile.Forever, clock, ledger.HistoryIn(read), fixtureCaps, logs.For("test")).SummariseEnded(now)
	writeFile(t, filepath.Join(ledger.Dir(f.state), "digest-"+longAgo+".json.gz"), "built of the old ids")

	evts := events.Files(ledger.Dir(f.state), logs.For("test"))
	putDay(t, evts, longAgo, true,
		event(longAgo, 1, status.Event{Kind: status.EventLimit, Account: work}),
		event(longAgo, 2, status.Event{Kind: status.EventMoved, From: work, To: personal, Reason: status.ReasonMovedOff + work + " " + status.WhyLimit}),
	)
	putDay(t, evts, today, false, event(today, 1, status.Event{Kind: status.EventPin, Account: work, Accounts: []string{work, personal}}))

	writeFile(t, filepath.Join(f.state, "state.json"), `{
  "version": 1,
  "pin": {"accounts": ["work"], "since": "2026-11-08T09:00:00Z", "move": false},
  "sessions": [{"session": "s1", "model": "claude-opus-5-5", "account": "personal", "pin": "work", "reason": "moved: work hit its limit", "assigned_at": "2026-11-08T09:00:00Z", "last_seen": "2026-11-08T11:00:00Z"}],
  "session_pins": {"s1": {"account": "work", "since": "2026-11-08T09:00:00Z"}},
  "tokens": {"work": {"sha256": "aa", "former": [{"sha256": "cc", "replaced_at": "2026-11-07T09:00:00Z", "from": "old"}]}, "personal": {"sha256": "bb"}},
  "readings": {"work": {"read_at": "2026-11-08T11:00:00Z"}, "old": {"read_at": "2026-11-03T11:00:00Z"}},
  "token_years": {"work": {"sha256": "aa", "within": 30}}
}
`)
}

func readingsFiles(state string) *dayfile.Files {
	return readings.Files(readings.Dir(state), logs.For("test"))
}

func at(date string) time.Time {
	start, _, _ := dayfile.Day(date)
	return start.Add(12 * time.Hour)
}

func reading(date, account string, use float64) string {
	return jsonOf(readings.Reading{At: at(date), Account: account, Key: "five_hour", Utilization: use, Source: readings.FromAnswer})
}

func line(date, request, account, reason, from string, tried []ledger.Tried) string {
	status, usage := 200, json.RawMessage(`{"input_tokens":10,"output_tokens":20}`)
	if account == "" {
		status, usage = 529, nil
	}
	return jsonOf(ledger.Line{At: at(date), Request: request, Kind: ledger.KindMessage, Session: "s-" + request, Model: "claude-opus-5-5",
		Account: account, Reason: reason, From: from, Tried: tried, Status: status, Attempts: 1, Usage: usage})
}

func event(date string, id int, e status.Event) string {
	e.ID, e.At = id, at(date)
	data, err := events.Marshal(events.Line{Event: e, Run: at(date)})
	if err != nil {
		panic(err)
	}
	return string(data)
}

func jsonOf(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func putDay(t *testing.T, files *dayfile.Files, date string, compressed bool, lines ...string) {
	t.Helper()
	text := strings.Join(lines, "\n") + "\n"
	if !compressed {
		writeFile(t, filepath.Join(files.Dir, files.Prefix+"-"+date+".jsonl"), text)
		return
	}
	var data bytes.Buffer
	w := gzip.NewWriter(&data)
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, files.CompressedPath(date), data.String())
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// unanswered and refused count the calls to fail, whatever the token, and silent holds tokens
// never answered. A token it has no organization for is answered naming none.
type organizations struct {
	mu         sync.Mutex
	of         map[string]string
	unanswered int
	silent     map[string]bool
	refused    map[string]int
	failing    map[string]error
	asked      int
	askedFor   map[string]int
}

const always = 1 << 30

func answering() *organizations {
	return &organizations{of: map[string]string{workToken: workOrganization, personalToken: personalOrganization}}
}

func (o *organizations) Organization(ctx context.Context, token tokens.Token) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.asked++
	if o.askedFor == nil {
		o.askedFor = make(map[string]int)
	}
	o.askedFor[token.Reveal()]++
	switch {
	case o.unanswered > 0:
		o.unanswered--
		return "", errors.New("timed out after 5s")
	case o.silent[token.Reveal()]:
		return "", errors.New("timed out after 5s")
	case o.refused[token.Reveal()] > 0:
		o.refused[token.Reveal()]--
		return "", refusedError{}
	case o.failing[token.Reveal()] != nil:
		return "", o.failing[token.Reveal()]
	}
	return o.of[token.Reveal()], nil
}

type refusedError struct{}

func (refusedError) Error() string  { return "401: invalid token" }
func (refusedError) APIStatus() int { return http.StatusUnauthorized }

type answeredError struct {
	status int
}

func (e answeredError) Error() string  { return fmt.Sprintf("HTTP %d: no window read", e.status) }
func (e answeredError) APIStatus() int { return e.status }

// Its clock ticks past Lasts at every read, so two looks that agree count. Lasts is twice
// Retry, so the waits to ask again never grow.
func (f fixture) mover(o idmove.Organizations) *idmove.Mover {
	m := &idmove.Mover{ConfigPath: f.config, StateDir: f.state, Tokens: f.tokens, Organizations: o,
		Now: clock, Random: rand.NewChaCha8([32]byte{7}), Retry: time.Millisecond, Again: time.Millisecond, Lasts: 2 * time.Millisecond}
	m.ClockedBy(ticking())
	return m
}

func ticking() func() time.Time {
	at := now
	return func() time.Time {
		at = at.Add(time.Second)
		return at
	}
}

func (f fixture) moved(t *testing.T, o idmove.Organizations) {
	t.Helper()
	if err := f.mover(o).Run(t.Context()); err != nil {
		t.Fatalf("Run() = %v", err)
	}
}

func (f fixture) record(t *testing.T) identity.Record {
	t.Helper()
	r, err := identity.NewFile(f.state).Read()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f fixture) renamer(t *testing.T) func(string) string {
	t.Helper()
	record := f.record(t)
	return func(id string) string {
		if e, ok := record.ByWas(id); ok {
			return e.ID
		}
		return id
	}
}

func (f fixture) snapshot(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{"config": readFile(t, f.config)}
	err := filepath.WalkDir(f.state, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "accounts.lock" {
			return err
		}
		rel, _ := filepath.Rel(f.state, path)
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			files[rel] = "-> " + target
			return err
		}
		files[rel] = readFile(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, ".gz") {
		return string(data)
	}
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return string(data)
	}
	text, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}
