package hooks_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/hooks"
)

func valueOf(settings string) string {
	return strings.TrimSuffix(strings.TrimPrefix(settings, "{\n  \"hooks\": "), "\n}\n")
}

func TestOnlyTheHooksAreRewritten(t *testing.T) {
	released := `{"SessionStart":[` + strings.Join(strings.Fields(asReleased(switchboard)), " ") + `]}`
	all := valueOf(onlyOurs)
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	tests := []struct {
		name string
		// The hooks go where the %s is.
		around string
		laid   func(string) string
	}{
		{name: "indented by tabs, with arrays on a line", around: "{\n\t\"allow\": [\"a\", \"b\"],\n\n\t\"hooks\":%s,\n\t\"env\" : { \"A\": \"1\" }\n}\n"},
		{name: "no newline at its end", around: "{\n  \"model\": \"opus\",\n  \"hooks\": %s\n}"},
		{name: "CRLF", around: "{\r\n  \"hooks\": %s,\r\n  \"model\": \"opus\"\r\n}\r\n", laid: crlf},
		{name: "first", around: "{\"hooks\": %s, \"model\":\"opus\"}"},
		{name: "in the middle, after letters of more than a byte", around: "{\"caf\u00e9\": \"\u00e9 <&>\",\"hooks\"  :  %s  ,\"model\":\"opus\"}\n\n"},
		{name: "last", around: "\n{ \"allow\":[ ],\n\n  \"n\": 1.50e3, \"hooks\": %s }"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := files(filepath.Join(t.TempDir(), "settings.json"))
			writeFile(t, f.Settings, strings.Replace(tt.around, "%s", released, 1), 0o600)

			if got, err := f.Refresh(); err != nil || got != hooks.PutRight {
				t.Fatalf("Refresh() = %v, %v, want %v", got, err, hooks.PutRight)
			}
			want := all
			if tt.laid != nil {
				want = tt.laid(want)
			}
			want = strings.Replace(tt.around, "%s", want, 1)
			if got := readFile(t, f.Settings); got != want {
				t.Errorf("Refresh() wrote\n%q\nwant\n%q", got, want)
			}
		})
	}
}

func TestTheHooksAreAddedAndTakenOutLeavingTheRest(t *testing.T) {
	added := "\n  \"hooks\": " + valueOf(onlyOurs)
	tests := []struct {
		name, before, installed, uninstalled string
	}{
		{name: "tabs", before: "{\n\t\"allow\": [\"a\", \"b\"]\n}", installed: "{\n\t\"allow\": [\"a\", \"b\"]," + added + "\n}"},
		{name: "all on a line", before: `{"model": "opus"}`, installed: `{"model": "opus",` + added + "}"},
		{
			name:      "CRLF",
			before:    "{\r\n  \"model\": \"opus\"\r\n}\r\n",
			installed: "{\r\n  \"model\": \"opus\"," + strings.ReplaceAll(added, "\n", "\r\n") + "\r\n}\r\n",
		},
		{name: "empty", before: "{}", installed: "{" + added + "\n}"},
		{name: "empty over two lines", before: "{\n}\n", installed: "{" + added + "\n}\n", uninstalled: "{}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := files(filepath.Join(t.TempDir(), "settings.json"))
			writeFile(t, f.Settings, tt.before, 0o600)

			if _, err := f.Install(switchboard); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, f.Settings); got != tt.installed {
				t.Errorf("Install() wrote\n%q\nwant\n%q", got, tt.installed)
			}
			if _, err := f.Uninstall(); err != nil {
				t.Fatal(err)
			}
			want := tt.before
			if tt.uninstalled != "" {
				want = tt.uninstalled
			}
			if got := readFile(t, f.Settings); got != want {
				t.Errorf("Uninstall() left\n%q\nwant\n%q", got, want)
			}
		})
	}
}

func TestUninstallTakesTheHooksFromBeforeOtherSettings(t *testing.T) {
	ours := valueOf(onlyOurs)
	tests := []struct {
		name, before, want string
	}{
		{name: "first", before: "{\n\t\"hooks\": " + ours + ",\n\n\t\"model\": \"opus\"\n}", want: "{\n\t\"model\": \"opus\"\n}"},
		{name: "in the middle", before: "{\"a\": 1,\n\t\"hooks\": " + ours + " ,\n\t\"b\": [2, 3]}", want: "{\"a\": 1 ,\n\t\"b\": [2, 3]}"},
		{
			name:   "an event given twice, ours alone in the last: the first kept from coming back",
			before: `{"hooks": {"SessionStart": [{"hooks": []}], "SessionStart": [{"hooks": [` + oursCompact + `]}]}}`,
			want:   "{\"hooks\": {\n    \"SessionStart\": [\n      {\n        \"hooks\": []\n      }\n    ],\n    \"SessionStart\": []\n  }}",
		},
		{name: "after hooks Claude Code doesn't read: those kept from coming back", before: `{"hooks": {"Stop": []}, "hooks": ` + ours + "}", want: `{"hooks": {"Stop": []}, "hooks": {}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := files(filepath.Join(t.TempDir(), "settings.json"))
			writeFile(t, f.Settings, tt.before, 0o600)

			if removed, err := f.Uninstall(); err != nil || !removed {
				t.Fatalf("Uninstall() = %v, %v, want the hooks removed", removed, err)
			}
			if got := readFile(t, f.Settings); got != tt.want {
				t.Errorf("Uninstall() left\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

func TestReadOnlySettingsAreLeftAloneByTheRouter(t *testing.T) {
	f := files(filepath.Join(t.TempDir(), "settings.json"))
	before := hooked(event("SessionStart", asReleased(switchboard)))
	writeFile(t, f.Settings, before, 0o444)

	if got, err := f.Refresh(); err == nil || !strings.HasSuffix(err.Error(), "settings.json: it's read-only, so it's left as it is") {
		t.Errorf("Refresh() = %v, %v, want it to say the file is read-only", got, err)
	}
	if got := readFile(t, f.Settings); got != before {
		t.Errorf("Refresh() left\n%s\nwant it as it was\n%s", got, before)
	}
	checkFile(t, f.Record, "", "", time.Time{})

	if got, err := f.Install(switchboard); err != nil || got != hooks.PutRight {
		t.Errorf("Install() = %v, %v, want %v", got, err, hooks.PutRight)
	}
	if got, err := f.Refresh(); err != nil || got != hooks.InPlace {
		t.Errorf("Refresh(), nothing to put right = %v, %v, want %v", got, err, hooks.InPlace)
	}
}

func TestAnEventThatIsntAnArrayIsLeftAndTheOthersPlaced(t *testing.T) {
	const theirs = "    \"PostToolUse\": {\n      \"mine\": true\n    }"
	placed := hooked(theirs, event("SessionStart", ourGroup(switchboard)), event("UserPromptSubmit", ourGroup(switchboard)))
	const record = `{"placed":["SessionStart","UserPromptSubmit"]}` + "\n"

	t.Run("by setup, which says so", func(t *testing.T) {
		f := files(filepath.Join(t.TempDir(), "settings.json"))
		writeFile(t, f.Settings, hooked(theirs), 0o600)
		_, err := f.Install(switchboard)
		if want := "in place but for PostToolUse, left alone: not a JSON array"; err == nil || err.Error() != want {
			t.Errorf("Install() error = %v, want %q", err, want)
		}
		checkFile(t, f.Settings, "", placed, time.Time{})
		checkFile(t, f.Record, "", record, time.Time{})
	})
	t.Run("by the router, which adds ours once it's an array", func(t *testing.T) {
		f := files(filepath.Join(t.TempDir(), "settings.json"))
		writeFile(t, f.Settings, hooked(theirs, event("SessionStart", asReleased(switchboard))), 0o600)
		if got, err := f.Refresh(); err != nil || got != hooks.PutRight {
			t.Errorf("Refresh() = %v, %v, want %v", got, err, hooks.PutRight)
		}
		checkFile(t, f.Settings, "", placed, time.Time{})
		checkFile(t, f.Record, "", record, time.Time{})

		writeFile(t, f.Settings, strings.Replace(placed, theirs, event("PostToolUse"), 1), 0o600)
		if got, err := f.Refresh(); err != nil || got != hooks.PutRight {
			t.Errorf("Refresh(), the event an array = %v, %v, want %v", got, err, hooks.PutRight)
		}
		checkFile(t, f.Record, "", allPlaced, time.Time{})
	})
	t.Run("by uninstall", func(t *testing.T) {
		f := files(filepath.Join(t.TempDir(), "settings.json"))
		writeFile(t, f.Settings, placed, 0o600)
		if removed, err := f.Uninstall(); err != nil || !removed {
			t.Errorf("Uninstall() = %v, %v, want the others removed", removed, err)
		}
		checkFile(t, f.Settings, "", hooked(theirs), time.Time{})
	})
}

func TestInstallSaysEveryEventThatIsntAnArray(t *testing.T) {
	f := files(filepath.Join(t.TempDir(), "settings.json"))
	writeFile(t, f.Settings, `{"hooks":{"SessionStart":{},"PostToolUse":null}}`, 0o600)
	_, err := f.Install(switchboard)
	if want := "in place but for SessionStart and PostToolUse, left alone: not a JSON array"; err == nil || err.Error() != want {
		t.Errorf("Install() error = %v, want %q", err, want)
	}
}
