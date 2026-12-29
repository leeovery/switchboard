package hooks_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/hooks"
)

const wantNotice = `{"systemMessage":"This session isn't going through switchboard, as the claude that started it isn't switchboard's: ` +
	`from a terminal, switchboard setup puts that right; an app that runs its own Claude Code isn't routed."}` + "\n"

func TestNotice(t *testing.T) {
	tests := []struct {
		name   string
		in     hooks.Input
		speaks bool
	}{
		{name: "starting", in: hooks.Input{Event: "SessionStart", Session: "abc", Source: "startup"}, speaks: true},
		{name: "resumed", in: hooks.Input{Event: "SessionStart", Source: "resume"}, speaks: true},
		{name: "cleared", in: hooks.Input{Event: "SessionStart", Source: "clear"}},
		{name: "compacted", in: hooks.Input{Event: "SessionStart", Source: "compact"}},
		{name: "a source Claude Code doesn't give yet", in: hooks.Input{Event: "SessionStart", Source: "handoff"}},
		{name: "no source", in: hooks.Input{Event: "SessionStart"}, speaks: true},
		{name: "a turn starting", in: hooks.Input{Event: "UserPromptSubmit"}},
		{name: "a tool done", in: hooks.Input{Event: "PostToolUse"}},
		{name: "a source on another event", in: hooks.Input{Event: "PostToolUse", Source: "startup"}},
		{name: "no event", in: hooks.Input{Session: "abc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hooks.Notice(tt.in, true); got != nil {
				t.Errorf("Notice(%+v, started) = %q, want nothing", tt.in, got)
			}
			want := ""
			if tt.speaks {
				want = wantNotice
			}
			if got := string(hooks.Notice(tt.in, false)); got != want {
				t.Errorf("Notice(%+v, unmarked) = %q, want %q", tt.in, got, want)
			}
		})
	}
}

func TestReadInput(t *testing.T) {
	const longest = 64 << 20
	toolDone := func(response string) string {
		return `{"session_id":"abc","agent_id":"a1","tool_response":{"source":"clear","stdout":"` + response + `"},"hook_event_name":"PostToolUse"}`
	}
	tests := []struct {
		name    string
		input   string
		want    hooks.Input
		wantErr bool
	}{
		{
			name:  "a session starting",
			input: `{"session_id":"abc","transcript_path":"/x","hook_event_name":"SessionStart","source":"startup"}`,
			want:  hooks.Input{Event: "SessionStart", Session: "abc", Source: "startup"},
		},
		{
			name:  "a tool done, its response 5 MB",
			input: toolDone(strings.Repeat("x", 5<<20)),
			want:  hooks.Input{Event: "PostToolUse", Session: "abc", Agent: "a1"},
		},
		{name: "a source but no event", input: `{"source":"resume"}`, want: hooks.Input{Event: "SessionStart", Source: "resume"}},
		{name: "neither", input: `{"session_id":"abc"}`, want: hooks.Input{Session: "abc"}},
		{name: "a null source", input: `{"source":null}`},
		{name: "as long as is read", input: "{}" + strings.Repeat(" ", longest-2)},
		{name: "longer than is read", input: "{}" + strings.Repeat(" ", longest-1), want: hooks.Input{Event: "SessionStart"}, wantErr: true},
		{name: "a source that isn't a string", input: `{"source":5}`, want: hooks.Input{Event: "SessionStart"}, wantErr: true},
		{
			name:    "an event, but a field that isn't a string",
			input:   `{"agent_id":5,"hook_event_name":"PostToolUse"}`,
			want:    hooks.Input{Event: "PostToolUse"},
			wantErr: true,
		},
		{name: "no input", want: hooks.Input{Event: "SessionStart"}, wantErr: true},
		{name: "junk", input: "not json", want: hooks.Input{Event: "SessionStart"}, wantErr: true},
		{name: "JSON that isn't an object", input: `["startup"]`, want: hooks.Input{Event: "SessionStart"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hooks.ReadInput(strings.NewReader(tt.input))
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("ReadInput() = %+v, %v; want %+v, an error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}

	failing := errors.New("broken pipe")
	if got, err := hooks.ReadInput(errReader{failing}); !errors.Is(err, failing) || got.Event != "SessionStart" {
		t.Errorf("ReadInput(a failing reader) = %+v, %v; want a session starting, and %v", got, err, failing)
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestIn(t *testing.T) {
	noHome := func() (string, error) { return "", errors.New("no home") }
	home := func() (string, error) { return "/home/test", nil }
	tests := []struct {
		name    string
		env     map[string]string
		homeDir func() (string, error)
		want    hooks.Files
		wantErr bool
	}{
		{
			name:    "both moved by the environment",
			env:     map[string]string{"CLAUDE_CONFIG_DIR": "/claude", "XDG_STATE_HOME": "/state"},
			homeDir: noHome,
			want:    hooks.Files{Settings: "/claude/settings.json", Record: "/state/switchboard/hooks.json"},
		},
		{
			name:    "both in the home",
			homeDir: home,
			want:    hooks.Files{Settings: "/home/test/.claude/settings.json", Record: "/home/test/.local/state/switchboard/hooks.json"},
		},
		{name: "no home", homeDir: noHome, wantErr: true},
		{name: "no home for the state directory", env: map[string]string{"CLAUDE_CONFIG_DIR": "/claude"}, homeDir: noHome, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hooks.In(func(key string) string { return tt.env[key] }, tt.homeDir)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("In() = %+v, %v; want %+v, an error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
