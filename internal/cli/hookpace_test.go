package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	turnStarting = `{"session_id":"0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e","hook_event_name":"UserPromptSubmit","prompt":"hello"}`
	toolRan      = `{"session_id":"0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e","hook_event_name":"PostToolUse","tool_name":"Bash"}`
	bySubagent   = `{"session_id":"0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e","agent_id":"a51f","hook_event_name":"PostToolUse","tool_name":"Bash"}`
)

// Its log is at debug, so any record would make its file. Its config can't be
// read.
func pacedDeps(t *testing.T, startedBySwitchboard bool) cli.Deps {
	t.Helper()
	env := map[string]string{"SWITCHBOARD_CONFIG": writeConfig(t, "not toml"), "SWITCHBOARD_LOG_LEVEL": "debug"}
	if startedBySwitchboard {
		env["SWITCHBOARD_STARTED"] = "5150:1790000000:/opt/claude/bin/claude"
	}
	return testDeps(env, shortTempDir(t))
}

func answersPace(asked *atomic.Int64, answer http.HandlerFunc) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{"POST /pace/told": func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		answer(w, r)
	}}
}

func tellsToEase(w http.ResponseWriter, _ *http.Request) {
	_ = json.NewEncoder(w).Encode(status.PaceTold{Advice: pace.AdviceEase, PoolUsed: 0.027, CanTake: 0.022, Used: 0.0095, ComeTo: 0.0078})
}

func TestTheHookTellsASessionItsPaceOnEitherEvent(t *testing.T) {
	for event, input := range map[string]string{"UserPromptSubmit": turnStarting, "PostToolUse": toolRan} {
		t.Run(event, func(t *testing.T) {
			deps := pacedDeps(t, true)
			var askedOf string
			serveRouter(t, router.SocketPath(stateDir(t, deps)), new(atomic.Int64), answersPace(new(atomic.Int64), func(w http.ResponseWriter, r *http.Request) {
				askedOf = r.URL.Query().Get("session")
				tellsToEase(w, r)
			}))

			want := result{stdout: `{"hookSpecificOutput":{"hookEventName":"` + event + `","additionalContext":"Switchboard: the pool is being used at 2.70% of an account an hour, and can take 2.20%. ` +
				"This session used 0.95 in the last hour: ease to about 0.78. What to do: `switchboard agent`.\"}}\n"}
			if got := runWithInput(t, deps, input, "hook", "claude-code"); got != want {
				t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
			}
			if askedOf != "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e" {
				t.Errorf("the router was asked of session %q, want the hook's", askedOf)
			}
			checkUnlogged(t, deps)
		})
	}
}

func TestTheHookSaysNothingOfThePace(t *testing.T) {
	untold := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	unread := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not json")) }
	stuck := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
			tellsToEase(w, r)
		}
	}
	tests := []struct {
		name    string
		input   string
		started bool
		// Without one, no router runs.
		router map[string]http.HandlerFunc
		answer http.HandlerFunc
		asks   int64
	}{
		{name: "to a session that isn't to be told now", input: toolRan, started: true, answer: untold, asks: 1},
		{name: "to a subagent, without asking", input: bySubagent, started: true, answer: tellsToEase},
		{name: "to a session switchboard didn't start, without asking", input: toolRan, answer: tellsToEase},
		{name: "with no router", input: toolRan, started: true},
		{name: "with a router too slow to wait for", input: toolRan, started: true, answer: stuck, asks: 1},
		{name: "with a router from before it told of one", input: toolRan, started: true, router: map[string]http.HandlerFunc{}},
		{name: "with an answer that can't be read", input: toolRan, started: true, answer: unread, asks: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := pacedDeps(t, tt.started)
			asked := new(atomic.Int64)
			if tt.answer != nil {
				tt.router = answersPace(asked, tt.answer)
			}
			if tt.router != nil {
				serveRouter(t, router.SocketPath(stateDir(t, deps)), new(atomic.Int64), tt.router)
			}

			began := time.Now()
			if got, want := runWithInput(t, deps, tt.input, "hook", "claude-code"), (result{}); got != want {
				t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
			}
			if took := time.Since(began); took > 5*time.Second {
				t.Errorf("the hook took %v, want it not to wait on the router", took)
			}
			if got := asked.Load(); got != tt.asks {
				t.Errorf("the router was asked %d times, want %d", got, tt.asks)
			}
			checkUnlogged(t, deps)
		})
	}
}

func TestTheHookSaysNothingOfAPaceWithNoStateDirectoryOrOutput(t *testing.T) {
	homeless := pacedDeps(t, true)
	homeless.HomeDir = func() (string, error) { return "", errors.New("no home") }
	if got, want := runWithInput(t, homeless, toolRan, "hook", "claude-code"), (result{}); got != want {
		t.Errorf("without a home, switchboard hook claude-code = %+v, want %+v", got, want)
	}

	deps := pacedDeps(t, true)
	serveRouter(t, router.SocketPath(stateDir(t, deps)), new(atomic.Int64), answersPace(new(atomic.Int64), tellsToEase))
	if got, want := execute(t, deps, bytes.NewBufferString(toolRan), failingWriter{}, "hook", "claude-code"), (result{}); got != want {
		t.Errorf("its output gone, switchboard hook claude-code = %+v, want %+v", got, want)
	}
	checkUnlogged(t, deps)
}

func checkUnlogged(t *testing.T, deps cli.Deps) {
	t.Helper()
	if _, err := os.Stat(logDir(t, deps)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the hook opened its log (%v), want nothing opened at every tool call", err)
	}
}
