package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/setup/screen"
	"github.com/leeovery/switchboard/internal/status"
)

func TestVersion(t *testing.T) {
	deps := testDeps(nil, t.TempDir())
	deps.Version = "1.2.3"

	want := result{stdout: "switchboard version 1.2.3\n", code: 0}
	for _, args := range [][]string{{"--version"}, {"version"}} {
		if got := run(t, deps, args...); got != want {
			t.Errorf("switchboard %s = %+v, want %+v", strings.Join(args, " "), got, want)
		}
	}
}

func TestNoCommandPrintsHelp(t *testing.T) {
	got := run(t, testDeps(nil, t.TempDir()))
	if got.code != 0 || !strings.Contains(got.stdout, "Usage:") || !strings.Contains(got.stdout, "accounts") {
		t.Errorf("switchboard = %+v, want help listing the commands", got)
	}
}

func TestThereIsNoShellIntegration(t *testing.T) {
	got := run(t, testDeps(nil, t.TempDir()), "init", "zsh")
	if want := `Error: unknown command "init" for "switchboard"`; got.code != 1 || got.stdout != "" || !strings.HasPrefix(got.stderr, want) {
		t.Errorf("switchboard init zsh = %+v, want exit status 1 and an error starting %q", got, want)
	}
}

func TestConfigFlagOverridesResolution(t *testing.T) {
	fromEnv := writeConfig(t, "[[account]]\nid = \"from-env\"\n")
	fromFlag := writeConfig(t, "[[account]]\nid = \"from-flag\"\n")
	deps := testDeps(map[string]string{"SWITCHBOARD_CONFIG": fromEnv}, t.TempDir())

	got := run(t, deps, "accounts", "--config", fromFlag)
	if got.code != 0 || !strings.Contains(got.stdout, "from-flag") || strings.Contains(got.stdout, "from-env") {
		t.Errorf("switchboard accounts --config = %+v, want the accounts from the --config file", got)
	}
}

func TestUsageOnlyFollowsCommandLineMistakes(t *testing.T) {
	invalid := writeConfig(t, "listen = \"0.0.0.0:4747\"\n")
	tests := []struct {
		name      string
		args      []string
		wantUsage bool
	}{
		{name: "unknown flag", args: []string{"accounts", "--bogus"}, wantUsage: true},
		{name: "unexpected argument", args: []string{"accounts", "extra"}, wantUsage: true},
		{name: "invalid config", args: []string{"accounts", "--config", invalid}, wantUsage: false},
		{name: "an account to add without its label", args: []string{"accounts", "add"}, wantUsage: true},
		{name: "two accounts to add", args: []string{"accounts", "add", "Work", "Side"}, wantUsage: true},
		{name: "an account to add, both new and returning", args: []string{"accounts", "add", "Work", "--new", "--returning", "old"}, wantUsage: true},
		{name: "an account to add, returning without an id", args: []string{"accounts", "add", "Work", "--returning"}, wantUsage: true},
		{name: "an account to add, returning as no id", args: []string{"accounts", "add", "Work", "--returning", ""}, wantUsage: true},
		{name: "an account to add to an invalid config", args: []string{"accounts", "add", "work", "--config", invalid}, wantUsage: false},
		{name: "a token without its account", args: []string{"accounts", "token"}, wantUsage: true},
		{name: "a token for an invalid config", args: []string{"accounts", "token", "work", "--config", invalid}, wantUsage: false},
		{name: "an account to remove without its id", args: []string{"accounts", "remove"}, wantUsage: true},
		{name: "an account to remove from an invalid config", args: []string{"accounts", "remove", "work", "--config", invalid}, wantUsage: false},
		{name: "unexpected setup argument", args: []string{"setup", "extra"}, wantUsage: true},
		{name: "setup without a terminal", args: []string{"setup"}, wantUsage: false},
		{name: "unexpected status argument", args: []string{"status", "extra"}, wantUsage: true},
		{name: "invalid config for status", args: []string{"status", "--json", "--config", invalid}, wantUsage: false},
		{name: "status as JSON and for a person", args: []string{"status", "--json", "--pretty"}, wantUsage: true},
		{name: "a session without an id", args: []string{"status", "--session", ""}, wantUsage: true},
		{name: "a session's status without the router", args: []string{"status", "--session", "0b5c6f2e"}, wantUsage: false},
		{name: "a session's status, probing", args: []string{"status", "--session", "0b5c6f2e", "--probe"}, wantUsage: true},
		{name: "a session's status, refreshing", args: []string{"status", "--session", "0b5c6f2e", "--refresh"}, wantUsage: true},
		{name: "pin without an account", args: []string{"pin"}, wantUsage: true},
		{name: "pin two accounts without the router", args: []string{"pin", "work", "side"}, wantUsage: false},
		{name: "pin auto among accounts", args: []string{"pin", "work", "auto"}, wantUsage: true},
		{name: "a session to pin to two accounts", args: []string{"pin", "work", "side", "--session", "0b5c"}, wantUsage: true},
		{name: "pin auto, moving sessions", args: []string{"pin", "auto", "--move"}, wantUsage: true},
		{name: "pin auto in another case, moving sessions", args: []string{"pin", "Auto", "--move"}, wantUsage: true},
		{name: "pin without the router", args: []string{"pin", "work"}, wantUsage: false},
		{name: "a session to pin without its id", args: []string{"pin", "work", "--session", ""}, wantUsage: true},
		{name: "a session to pin, moving sessions", args: []string{"pin", "work", "--session", "0b5c", "--move"}, wantUsage: true},
		{name: "a session to pin, clearing every session's pin", args: []string{"pin", "work", "--session", "0b5c", "--force"}, wantUsage: true},
		{name: "a session to unpin, clearing every session's pin", args: []string{"pin", "auto", "--session", "0b5c", "--force"}, wantUsage: true},
		{name: "pin auto, clearing every session's pin, without the router", args: []string{"pin", "auto", "--force"}, wantUsage: false},
		{name: "a session to pin without the router", args: []string{"pin", "work", "--session", "0b5c"}, wantUsage: false},
		{name: "unexpected usage argument", args: []string{"usage", "extra"}, wantUsage: true},
		{name: "invalid config for usage", args: []string{"usage", "--config", invalid}, wantUsage: false},
		{name: "an interval for usage", args: []string{"usage", "15m"}, wantUsage: true},
		{name: "usage watching, which the dashboard does", args: []string{"usage", "--watch"}, wantUsage: true},
		{name: "usage laid out as it can't be", args: []string{"usage", "--by", "matrix"}, wantUsage: true},
		{name: "a window for usage it doesn't know", args: []string{"usage", "--opus"}, wantUsage: true},
		{name: "invalid dashboard interval", args: []string{"dashboard", "soon"}, wantUsage: true},
		{name: "two dashboard intervals", args: []string{"dashboard", "15m", "1h"}, wantUsage: true},
		{name: "a dashboard refreshing", args: []string{"dashboard", "--refresh"}, wantUsage: true},
		{name: "a dashboard printing JSON", args: []string{"dashboard", "--json"}, wantUsage: true},
		{name: "invalid config for the dashboard", args: []string{"dashboard", "--config", invalid}, wantUsage: false},
		{name: "unexpected requests argument", args: []string{"requests", "extra"}, wantUsage: true},
		{name: "requests of a session without its id", args: []string{"requests", "--session", ""}, wantUsage: true},
		{name: "requests of an account without its id", args: []string{"requests", "--account", ""}, wantUsage: true},
		{name: "requests since a time that isn't one", args: []string{"requests", "--since", "soon"}, wantUsage: true},
		{name: "unexpected history argument", args: []string{"history", "extra"}, wantUsage: true},
		{name: "history since a time still to come", args: []string{"history", "--since", "2099-01-01"}, wantUsage: true},
		{name: "history as JSON and for a person", args: []string{"history", "--json", "--pretty"}, wantUsage: true},
		{name: "unexpected events argument", args: []string{"events", "extra"}, wantUsage: true},
		{name: "events since a time still to come", args: []string{"events", "--since", "2099-01-01"}, wantUsage: true},
		{name: "events since a time that isn't one", args: []string{"events", "--since", "soon"}, wantUsage: true},
		{name: "events as JSON and for a person", args: []string{"events", "--json", "--pretty"}, wantUsage: true},
		{name: "unknown log", args: []string{"logs", "extra"}, wantUsage: true},
		{name: "number of lines that isn't one", args: []string{"logs", "-n", "many"}, wantUsage: true},
		{name: "log that doesn't exist yet", args: []string{"logs", "router"}, wantUsage: false},
		{name: "unexpected serve argument", args: []string{"serve", "extra"}, wantUsage: true},
		{name: "unknown log level", args: []string{"serve", "--log-level", "loud"}, wantUsage: true},
		{name: "invalid config for serve", args: []string{"serve", "--config", invalid}, wantUsage: false},
		{name: "claude's flags without --", args: []string{"run", "--resume"}, wantUsage: true},
		{name: "claude's arguments before --", args: []string{"run", "a prompt", "--", "--print"}, wantUsage: true},
		{name: "an account without its id", args: []string{"run", "--account", ""}, wantUsage: true},
		{name: "an account on claude's own login", args: []string{"run", "--account", "work", "--direct"}, wantUsage: true},
		{name: "run when claude can't be found", args: []string{"run", "--direct"}, wantUsage: false},
		{name: "unknown service command", args: []string{"service", "start"}, wantUsage: true},
		{name: "unexpected service install argument", args: []string{"service", "install", "extra"}, wantUsage: true},
		{name: "unknown log level for the service", args: []string{"service", "install", "--log-level", "loud"}, wantUsage: true},
		{name: "service install without a config", args: []string{"service", "install", "--config", "missing.toml"}, wantUsage: false},
		{name: "service install without launchctl", args: []string{"service", "install"}, wantUsage: false},
		{name: "unexpected agent argument", args: []string{"agent", "extra"}, wantUsage: true},
		{name: "unexpected version argument", args: []string{"version", "extra"}, wantUsage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, testDeps(nil, t.TempDir()), tt.args...)
			if got.code != 1 {
				t.Errorf("exit status = %d, want 1", got.code)
			}
			if printed := strings.Contains(got.stdout+got.stderr, "Usage:"); printed != tt.wantUsage {
				t.Errorf("usage printed = %v, want %v; output:\n%s%s", printed, tt.wantUsage, got.stdout, got.stderr)
			}
		})
	}
}

func TestCommandsNeverEchoATokenGivenAsAnID(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	srv.start(t)
	srv.route(t, sessionThree, "claude-haiku-4-5-20251001")
	deps := srv.deps
	recordHandOffs(t, &deps)
	const unseen = "Error: the router hasn't seen session [redacted]"
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "the account whose token to replace",
			args: []string{"accounts", "token", tokenShaped},
			want: `Error: account "[redacted]" is not configured: switchboard accounts lists each account's id`,
		},
		{name: "the account to remove", args: []string{"accounts", "remove", tokenShaped}, want: `Error: account "[redacted]" is not configured`},
		{name: "the account to pin", args: []string{"pin", tokenShaped}, want: `Error: there's no account "[redacted]": pin work or side`},
		{name: "an account to pin among others", args: []string{"pin", "work", tokenShaped}, want: `Error: there's no account "[redacted]": pin work or side`},
		{name: "the account to pin a session to", args: []string{"pin", tokenShaped, "--session", "18bb"}, want: `Error: there's no account "[redacted]": pin work or side`},
		{name: "the session to pin", args: []string{"pin", "side", "--session", tokenShaped}, want: unseen},
		{name: "the session to unpin", args: []string{"pin", "auto", "--session", tokenShaped}, want: unseen},
		{name: "the session to show", args: []string{"status", "--session", tokenShaped}, want: unseen},
		{name: "the session whose page to show", args: []string{"sessions", tokenShaped}, want: "Error: no session [redacted] in the ledger, or among the router's sessions"},
		{name: "the account to launch on", args: []string{"run", "--account", tokenShaped}, want: `Error: there's no account "[redacted]": pin work or side`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runWithInput(t, deps, "test-token-work\n", tt.args...)
			if want := (result{stderr: tt.want + "\n", code: 1}); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestCommandsNeverEchoATokenGivenAsAnArgument(t *testing.T) {
	deps := testDeps(nil, t.TempDir())
	var lines [][]string
	for _, command := range commandLines(cli.NewRootCommand(deps)) {
		for _, given := range []string{tokenShaped, "--" + tokenShaped, "-" + tokenShaped} {
			lines = append(lines, append(slices.Clip(command), given))
		}
	}
	lines = append(lines,
		[]string{"requests", "--json=" + tokenShaped},
		[]string{"logs", "-n", tokenShaped},
		[]string{"serve", "--log-level", tokenShaped},
		[]string{"service", "install", "--log-level", tokenShaped},
		[]string{"usage", "--by", tokenShaped},
		[]string{"usage", "--by=" + tokenShaped},
		[]string{"dashboard", tokenShaped},
		[]string{"status", "--config", tokenShaped},
	)
	for _, line := range lines {
		got := run(t, deps, line...)
		if got.code != 1 || strings.Contains(got.stdout+got.stderr, "sk-ant-") {
			t.Errorf("switchboard %s = %+v, want it refused, the token hidden", strings.ReplaceAll(strings.Join(line, " "), tokenShaped, "<a token>"), got)
		}
	}
}

func commandLines(cmd *cobra.Command) [][]string {
	var lines [][]string
	for _, sub := range cmd.Commands() {
		lines = append(lines, strings.Fields(sub.CommandPath())[1:])
		lines = append(lines, commandLines(sub)...)
	}
	return lines
}

func TestCommandsLogOnlyToTheirLog(t *testing.T) {
	// Both runs share the token files, which the document names.
	state := t.TempDir()
	deps := statusDeps(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_LOG_LEVEL": "debug", "XDG_STATE_HOME": state})

	got := run(t, deps, "status", "--json")
	if got.code != 0 || got.stderr != "" || !json.Valid([]byte(got.stdout)) {
		t.Fatalf("switchboard status --json = %+v, want exit status 0, JSON alone on stdout and nothing on stderr", got)
	}
	if want := run(t, statusDeps(t, fakeClaudeAPI(t), map[string]string{"XDG_STATE_HOME": state}), "status", "--json").stdout; got.stdout != want {
		t.Errorf("logging at debug, status --json printed\n%s\nwant what it prints at info\n%s", got.stdout, want)
	}
	log := readLog(t, deps, "cli.log")
	for _, want := range [][]string{
		{"level=DEBUG", "msg=start component=process", "role=cli", `command="switchboard status"`},
		{"level=DEBUG", `msg="loaded config" component=cli`, "accounts=3"},
		{"level=DEBUG", `msg="probed account" component=status`, "account=work", "windows=3"},
		{"level=DEBUG", `msg="not probed: no usable token" component=status`, "account=personal", `error="token missing: write it to ` + tokenPath(t, deps, "personal") + `"`},
		{"level=WARN", `msg="probe failed" component=status`, "account=side", `error="HTTP 401 · Invalid bearer token"`},
		{"level=DEBUG", `msg="probed accounts" component=cli`, "accounts=3", "best=work", "claude_version=" + testClaudeVersion},
		{"level=DEBUG", "msg=exit component=process", "status=0", "duration="},
	} {
		if !hasLine(log, want...) {
			t.Errorf("cli.log reads\n%s\nwant a line with %q", log, want)
		}
	}
	for _, token := range []string{"test-token-work", "test-token-side"} {
		if strings.Contains(log, token) {
			t.Errorf("cli.log shows the token set for an account:\n%s", log)
		}
	}
}

func TestFailedCommandsAreLogged(t *testing.T) {
	path := writeConfig(t, invalidConfig)
	deps := testDeps(map[string]string{"SWITCHBOARD_CONFIG": path}, t.TempDir())

	if got := run(t, deps, "status"); got.code != 1 {
		t.Fatalf("switchboard status = %+v, want exit status 1", got)
	}
	log := readLog(t, deps, "cli.log")
	want := []string{"level=WARN", `msg="command failed" component=cli`, `command="switchboard status"`, `error="invalid config ` + path + `:\nunknown key \"account.token_env\"`}
	if !hasLine(log, want...) {
		t.Errorf("cli.log reads\n%s\nwant a line with %q", log, want)
	}
}

func TestAStatuslinesEverydayFailuresAreLoggedAtDebug(t *testing.T) {
	const session = "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e"
	tests := []struct {
		name      string
		running   bool
		args      []string
		wantErr   string
		wantLevel string
	}{
		{
			name:      "a session's status without the router",
			args:      []string{"status", "--session", session},
			wantErr:   "the router isn't running: start it with switchboard service install (or switchboard serve)",
			wantLevel: "DEBUG",
		},
		{
			name:      "a session's status the router hasn't seen",
			running:   true,
			args:      []string{"status", "--session", session, "--json"},
			wantErr:   "the router hasn't seen session " + session,
			wantLevel: "DEBUG",
		},
		{
			name:      "a pin without the router",
			args:      []string{"pin", "side"},
			wantErr:   "the router isn't running: start it with switchboard service install (or switchboard serve)",
			wantLevel: "WARN",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServeSetup(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_LOG_LEVEL": "debug"})
			if tt.running {
				srv.start(t)
			}

			got := run(t, srv.deps, tt.args...)
			if want := (result{stderr: "Error: " + tt.wantErr + "\n", code: 1}); got != want {
				t.Errorf("switchboard %s = %+v, want %+v", strings.Join(tt.args, " "), got, want)
			}
			log := srv.cliLog(t)
			want := []string{"level=" + tt.wantLevel, `msg="command failed"`, `command="switchboard ` + tt.args[0] + `"`, `error="` + tt.wantErr + `"`}
			if !hasLine(log, want...) {
				t.Errorf("cli.log reads\n%s\nwant a line with %q", log, want)
			}
			other := map[string]string{"DEBUG": "WARN", "WARN": "DEBUG"}[tt.wantLevel]
			if hasLine(log, "level="+other, `msg="command failed"`) {
				t.Errorf("cli.log reads\n%s\nwant the failure at %s alone", log, tt.wantLevel)
			}
		})
	}
}

func TestCommandsSucceedWhenTheyCantLog(t *testing.T) {
	t.Chdir(t.TempDir())
	deps := statusDeps(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_LOG_LEVEL": "debug"})
	want := run(t, deps, "status", "--json")
	// A file where the log directory should be.
	logs := logDir(t, deps)
	if err := os.RemoveAll(logs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logs, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if got := run(t, deps, "status", "--json"); got != want {
		t.Errorf("switchboard status --json = %+v, want what it gives when it can log, %+v", got, want)
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) > 0 {
		t.Errorf("working directory holds %v (%v), want no log there", entries, err)
	}
}

func TestCommandsSucceedWithoutAStateDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	deps := statusDeps(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_LOG_LEVEL": "debug"})
	deps.HomeDir = func() (string, error) { return "", errors.New("no home directory") }

	got := run(t, deps, "status", "--json")
	var doc status.Document
	if got.code != 0 || got.stderr != "" || json.Unmarshal([]byte(got.stdout), &doc) != nil {
		t.Fatalf("switchboard status --json = %+v, want exit status 0 and a document", got)
	}
	for _, account := range doc.Accounts {
		if want := "locate state directory: no home directory"; account.TokenSet || account.Error != want {
			t.Errorf("%s reads %q, want %q: its token file is in the state directory", account.ID, account.Error, want)
		}
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) > 0 {
		t.Errorf("working directory holds %v (%v), want no log there", entries, err)
	}
}

func TestLogsUnderXDGStateHome(t *testing.T) {
	state := t.TempDir()
	path := writeConfig(t, "[[account]]\nid = \"work\"\n")
	deps := testDeps(map[string]string{"XDG_STATE_HOME": state, "SWITCHBOARD_CONFIG": path, "SWITCHBOARD_LOG_LEVEL": "debug"}, t.TempDir())
	run(t, deps, "accounts")

	data, err := os.ReadFile(filepath.Join(state, "switchboard", "logs", "cli.log"))
	if err != nil || !strings.Contains(string(data), `command="switchboard accounts"`) {
		t.Errorf("$XDG_STATE_HOME/switchboard/logs/cli.log holds %q (%v), want the command's start", data, err)
	}
}

func TestACommandCanLogAsTheRouter(t *testing.T) {
	deps := testDeps(nil, t.TempDir())
	root := cli.NewRootCommand(deps)
	root.AddCommand(&cobra.Command{
		Use:         "as-router",
		Annotations: map[string]string{cli.RoleAnnotation: "router"},
		RunE:        func(*cobra.Command, []string) error { return nil },
	})
	root.SetArgs([]string{"as-router"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	if code := cli.Execute(root); code != 0 {
		t.Fatalf("switchboard as-router exited %d, want 0", code)
	}
	log := readLog(t, deps, "router.log")
	for _, want := range [][]string{
		{"level=INFO", "msg=start component=process", "role=router", `command="switchboard as-router"`},
		{"level=INFO", "msg=exit component=process", "status=0"},
	} {
		if !hasLine(log, want...) {
			t.Errorf("router.log reads\n%s\nwant a line with %q", log, want)
		}
	}
	if _, err := os.Stat(filepath.Join(logDir(t, deps), "cli.log")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("cli.log: %v, want no such file", err)
	}
}

type result struct {
	stdout, stderr string
	code           int
}

func run(t *testing.T, deps cli.Deps, args ...string) result {
	t.Helper()
	return runWithInput(t, deps, "", args...)
}

func runWithInput(t *testing.T, deps cli.Deps, input string, args ...string) result {
	t.Helper()
	if args == nil {
		args = []string{} // cobra parses os.Args when given nil
	}
	root := cli.NewRootCommand(deps)
	var stdout, stderr bytes.Buffer
	root.SetArgs(args)
	root.SetIn(strings.NewReader(input))
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	code := cli.Execute(root)
	return result{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

var testNow = time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)

const testClaudeVersion = "2.1.300"

const testPID = 5150

// A router that isn't running is asked after once, so no test waits for it to
// come back. The switchboard binary isn't found, and starting a program or
// launchctl fails, unless a test says otherwise. Watch, Hidden, Terminal and
// Background are real: a test's streams are never a terminal.
func testDeps(env map[string]string, home string) cli.Deps {
	return cli.Deps{
		Getenv: func(key string) string { return env[key] },
		Environ: func() []string {
			var environ []string
			for key, value := range env {
				environ = append(environ, key+"="+value)
			}
			return environ
		},
		HomeDir:       func() (string, error) { return home, nil },
		Getwd:         func() (string, error) { return filepath.Join(home, "Code", "project"), nil },
		Executable:    func() (string, error) { return "", errors.New("no test knows its switchboard binary") },
		Now:           func() time.Time { return testNow },
		ClaudeVersion: func() string { return testClaudeVersion },
		Watch:         watch.Run,
		SetupScreen:   screen.Run,
		Notifier:      &recordingNotifier{},
		Exec:          func(string, []string, []string) error { return errors.New("no test starts a program") },
		Check: func(context.Context, string, []string, []string) ([]byte, error) {
			return nil, errors.New("no test starts a program")
		},
		Launchctl: func(context.Context, ...string) ([]byte, error) {
			return nil, errors.New("no test runs launchctl")
		},
		LoginShell: func(context.Context, string, []string, []string) ([]byte, error) {
			return nil, errors.New("no test runs a login shell")
		},
		Hidden:        cli.HiddenInput,
		Terminal:      cli.IsTerminal,
		TerminalInput: cli.IsTerminalInput,
		Background:    cli.TerminalBackground,
		GOOS:          "darwin",
		UID:           os.Getuid(),
		PID:           testPID,
		Pause:         func(time.Duration) {},
		Patience:      launch.Patience{Answer: launch.AskTimeout},
	}
}

// It parses, but no command can use it: it's from before the token files.
const invalidConfig = "[[account]]\nid = \"work\"\ntoken_env = \"CLAUDE_TOKEN_WORK\"\n"

func writeToken(t *testing.T, deps cli.Deps, id, secret string) {
	t.Helper()
	path := tokenPath(t, deps, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeToken(t *testing.T, deps cli.Deps, id string) {
	t.Helper()
	if err := os.Remove(tokenPath(t, deps, id)); err != nil {
		t.Fatal(err)
	}
}

func tokenPath(t *testing.T, deps cli.Deps, id string) string {
	t.Helper()
	return filepath.Join(stateDir(t, deps), "tokens", id)
}

// Prepare waits for hold to close, where it's set, or for its context to end.
type recordingNotifier struct {
	mu                    sync.Mutex
	messages              []string
	prepared, uninstalled int
	cut                   bool
	hold                  chan struct{}
	failUninstall         error
}

func (n *recordingNotifier) Notify(_ context.Context, message string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.messages = append(n.messages, message)
	return nil
}

func (n *recordingNotifier) Prepare(ctx context.Context) {
	n.mu.Lock()
	n.prepared++
	hold := n.hold
	n.mu.Unlock()
	if hold == nil {
		return
	}
	select {
	case <-hold:
	case <-ctx.Done():
		n.mu.Lock()
		n.cut = true
		n.mu.Unlock()
	}
}

func (n *recordingNotifier) Uninstall(context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.uninstalled++
	return n.failUninstall
}

func (n *recordingNotifier) counts() (prepared, uninstalled int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.prepared, n.uninstalled
}

func (n *recordingNotifier) readyingCut() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cut
}

func (n *recordingNotifier) posted() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.messages)
}

func logDir(t *testing.T, deps cli.Deps) string {
	t.Helper()
	return filepath.Join(stateDir(t, deps), "logs")
}

func stateDir(t *testing.T, deps cli.Deps) string {
	t.Helper()
	dir, err := config.StateDir(deps.Getenv, deps.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func readLog(t *testing.T, deps cli.Deps, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(logDir(t, deps), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func hasLine(log string, parts ...string) bool {
	for line := range strings.Lines(log) {
		if !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(line, part) }) {
			return true
		}
	}
	return false
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
