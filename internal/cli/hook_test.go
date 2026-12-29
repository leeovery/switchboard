package cli_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/hooks"
)

var notice = string(hooks.Notice(hooks.Input{Event: hooks.SessionStart}, false))

func TestHook(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		speaks bool
	}{
		{name: "starting", input: `{"session_id":"abc","hook_event_name":"SessionStart","source":"startup"}`, speaks: true},
		{name: "resumed", input: `{"source":"resume"}`, speaks: true},
		{name: "cleared", input: `{"source":"clear"}`},
		{name: "compacted", input: `{"source":"compact"}`},
		{name: "without an event or a source", input: `{"session_id":"abc"}`},
		{name: "a turn starting", input: `{"session_id":"abc","hook_event_name":"UserPromptSubmit","prompt":"hello"}`},
		{name: "a tool done, its response 5 MB", input: `{"hook_event_name":"PostToolUse","tool_response":"` + strings.Repeat("x", 5<<20) + `"}`},
		{name: "without input", input: ""},
		{name: "junk", input: "not json\n"},
		{name: "cut short", input: `{"hook_event_name":"SessionStart","source":"startup`},
		{name: "longer than is read", input: `{"source":"startup"}` + strings.Repeat(" ", 64<<20)},
	}
	for _, tt := range tests {
		for _, marked := range []bool{false, true} {
			name := tt.name + ", unmarked"
			env := map[string]string{}
			if marked {
				name = tt.name + ", started by switchboard"
				env["SWITCHBOARD_STARTED"] = "5150:1790000000:/opt/claude/bin/claude"
			}
			t.Run(name, func(t *testing.T) {
				// The hook never reads it.
				env["SWITCHBOARD_CONFIG"] = writeConfig(t, "not toml")
				deps := testDeps(env, t.TempDir())

				want := result{}
				if tt.speaks && !marked {
					want.stdout = notice
				}
				if got := runWithInput(t, deps, tt.input, "hook", "claude-code"); got != want {
					t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
				}
			})
		}
	}
}

func TestHookLogsWhatItCantRead(t *testing.T) {
	deps := testDeps(nil, t.TempDir())

	got := runWithInput(t, deps, "not json", "hook", "claude-code")
	if want := (result{}); got != want {
		t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
	}
	if log := readLog(t, deps, "cli.log"); !hasLine(log, "level=WARN", `msg="can't read the hook's input"`) {
		t.Errorf("cli.log reads\n%s\nwant the input that couldn't be read noted", log)
	}
}

func TestHookReadsNothingFromATerminal(t *testing.T) {
	deps := testDeps(nil, t.TempDir())
	deps.TerminalInput = func(io.Reader) bool { return true }

	got := execute(t, deps, unreadable{t}, &bytes.Buffer{}, "hook", "claude-code")
	if want := (result{stdout: notice}); got != want {
		t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
	}
}

func TestHookSucceedsWhateverFails(t *testing.T) {
	t.Run("its log can't be written", func(t *testing.T) {
		home := t.TempDir()
		blocked := filepath.Join(home, "a-file")
		if err := os.WriteFile(blocked, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		deps := testDeps(map[string]string{"XDG_STATE_HOME": filepath.Join(blocked, "state")}, home)

		got := runWithInput(t, deps, `{"source":"startup"}`, "hook", "claude-code")
		if want := (result{stdout: notice}); got != want {
			t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
		}
	})
	t.Run("there's no home, so no log", func(t *testing.T) {
		deps := testDeps(nil, "")
		deps.HomeDir = func() (string, error) { return "", errors.New("no home") }

		got := runWithInput(t, deps, `{"source":"startup"}`, "hook", "claude-code")
		if want := (result{stdout: notice}); got != want {
			t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
		}
	})
	t.Run("its output can't be written", func(t *testing.T) {
		deps := testDeps(nil, t.TempDir())

		got := execute(t, deps, strings.NewReader(`{"source":"startup"}`), failingWriter{}, "hook", "claude-code")
		if want := (result{}); got != want {
			t.Errorf("switchboard hook claude-code = %+v, want %+v", got, want)
		}
		if log := readLog(t, deps, "cli.log"); !hasLine(log, "level=WARN", `msg="can't tell the session it isn't going through switchboard"`) {
			t.Errorf("cli.log reads\n%s\nwant the failed write noted", log)
		}
	})
}

func TestHookRefusesASubcommandItDoesntHave(t *testing.T) {
	got := runWithInput(t, testDeps(nil, t.TempDir()), `{"source":"startup"}`, "hook", "session-start")
	if got.code == 0 || !strings.Contains(got.stderr, `unknown command "session-start"`) {
		t.Errorf("switchboard hook session-start = %+v, want it refused", got)
	}
}

func TestTheHookCommandIsHidden(t *testing.T) {
	got := run(t, testDeps(nil, t.TempDir()), "--help")
	if got.code != 0 || strings.Contains(got.stdout, "hook") {
		t.Errorf("switchboard --help = %+v, want the hook command left out", got)
	}
}

func execute(t *testing.T, deps cli.Deps, stdin io.Reader, stdout io.Writer, args ...string) result {
	t.Helper()
	root := cli.NewRootCommand(deps)
	var stderr bytes.Buffer
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(&stderr)
	code := cli.Execute(root)
	got := result{stderr: stderr.String(), code: code}
	if b, ok := stdout.(*bytes.Buffer); ok {
		got.stdout = b.String()
	}
	return got
}

type unreadable struct{ t *testing.T }

func (u unreadable) Read([]byte) (int, error) {
	u.t.Error("the hook read from a terminal")
	return 0, io.EOF
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
