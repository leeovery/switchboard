package hooks_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/hooks"
)

func asReleased(path string) string {
	return strings.ReplaceAll(ourGroup(path), " hook claude-code || true", " hook session-start || true")
}

func hooked(events ...string) string {
	return "{\n  \"hooks\": {\n" + strings.Join(events, ",\n") + "\n  }\n}\n"
}

const allPlaced = `{"placed":["SessionStart","UserPromptSubmit","PostToolUse"]}` + "\n"

func TestRefresh(t *testing.T) {
	old := ourGroup(oldSwitchboard)
	tests := []struct {
		name string
		// Empty means no file.
		before, record, want, wantRecord string
		wantOutcome                      hooks.Outcome
	}{
		{
			name:        "the entry version 1.7 installed, and no record: rewritten, the others added, running what it names",
			before:      hooked(event("SessionStart", asReleased(oldSwitchboard))),
			want:        hooked(event("SessionStart", old), event("UserPromptSubmit", old), event("PostToolUse", old)),
			wantRecord:  allPlaced,
			wantOutcome: hooks.PutRight,
		},
		{
			name:        "version 1.7's among a user's own hooks: theirs as they were",
			before:      othersHead + ",\n" + asReleased(switchboard) + othersTail + "\n    ]" + othersEnd,
			want:        othersAfter,
			wantRecord:  allPlaced,
			wantOutcome: hooks.PutRight,
		},
		{
			name:        "all in place, and no record: only the record written",
			before:      onlyOurs,
			want:        onlyOurs,
			wantRecord:  allPlaced,
			wantOutcome: hooks.InPlace,
		},
		{
			name:        "one placed before and since taken out: left out",
			before:      hooked(event("SessionStart", old), event("PostToolUse", old)),
			record:      allPlaced,
			want:        hooked(event("SessionStart", old), event("PostToolUse", old)),
			wantRecord:  allPlaced,
			wantOutcome: hooks.InPlace,
		},
		{
			name:        "one taken out and one new: only the new added",
			before:      hooked(event("PostToolUse", old)),
			record:      `{"placed":["SessionStart","PostToolUse"]}`,
			want:        hooked(event("PostToolUse", old), event("UserPromptSubmit", old)),
			wantRecord:  `{"placed":["SessionStart","PostToolUse","UserPromptSubmit"]}` + "\n",
			wantOutcome: hooks.PutRight,
		},
		{
			name:        "a later version's event in the record: kept there",
			before:      hooked(event("SessionStart", old)),
			record:      `{"placed":["Stop"]}`,
			want:        hooked(event("SessionStart", old), event("UserPromptSubmit", old), event("PostToolUse", old)),
			wantRecord:  `{"placed":["Stop","SessionStart","UserPromptSubmit","PostToolUse"]}` + "\n",
			wantOutcome: hooks.PutRight,
		},
		{
			name:        "each naming a path of its own: each kept",
			before:      hooked(event("SessionStart", asReleased(oldSwitchboard)), event("UserPromptSubmit", asReleased(switchboard))),
			record:      allPlaced,
			want:        hooked(event("SessionStart", old), event("UserPromptSubmit", ourGroup(switchboard))),
			wantRecord:  allPlaced,
			wantOutcome: hooks.PutRight,
		},
		{
			name:        "a matcher and a timeout of the user's: put right, by the path it names",
			before:      hooked(event("PostToolUse", strings.Replace(matched(`"Bash"`, ours("          ", oldSwitchboard)), `"timeout": 5`, `"timeout": 60`, 1))),
			record:      allPlaced,
			want:        hooked(event("PostToolUse", old)),
			wantRecord:  allPlaced,
			wantOutcome: hooks.PutRight,
		},
		{
			name:        "two, the first under a matcher: the path of the one run every time kept, for those added too",
			before:      hooked(event("SessionStart", matched(`"resume"`, ours("          ", switchboard)), asReleased(oldSwitchboard))),
			want:        hooked(event("SessionStart", old), event("UserPromptSubmit", old), event("PostToolUse", old)),
			wantRecord:  allPlaced,
			wantOutcome: hooks.PutRight,
		},
		{name: "none of ours: nothing written", before: othersBefore, want: othersBefore, wantOutcome: hooks.Absent},
		{name: "none of ours, all placed before: nothing written", before: othersBefore, record: allPlaced, want: othersBefore, wantRecord: allPlaced, wantOutcome: hooks.Absent},
		{name: "no settings: nothing written", wantOutcome: hooks.Absent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := files(filepath.Join(t.TempDir(), "settings.json"))
			long := time.Now().Add(-time.Hour).Truncate(time.Second)
			lay(t, f.Settings, tt.before, long)
			lay(t, f.Record, tt.record, long)

			got, err := f.Refresh()
			if err != nil || got != tt.wantOutcome {
				t.Fatalf("Refresh() = %v, %v, want %v", got, err, tt.wantOutcome)
			}
			checkFile(t, f.Settings, tt.before, tt.want, long)
			checkFile(t, f.Record, tt.record, tt.wantRecord, long)

			again, err := f.Refresh()
			wantAgain := hooks.InPlace
			if tt.wantOutcome == hooks.Absent {
				wantAgain = hooks.Absent
			}
			if err != nil || again != wantAgain {
				t.Errorf("Refresh(), again = %v, %v, want %v", again, err, wantAgain)
			}
			checkFile(t, f.Settings, tt.before, tt.want, long)
			checkFile(t, f.Record, tt.record, tt.wantRecord, long)
		})
	}
}

func lay(t *testing.T, path, content string, modified time.Time) {
	t.Helper()
	if content == "" {
		return
	}
	writeFile(t, path, content, 0o600)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

func checkFile(t *testing.T, path, before, want string, laid time.Time) {
	t.Helper()
	info, err := os.Stat(path)
	if want == "" {
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v, want none made", path, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != want {
		t.Errorf("%s holds\n%s\nwant\n%s", path, got, want)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("%s has mode %v, want 0600", path, info.Mode().Perm())
	}
	if before == want && !info.ModTime().Equal(laid) {
		t.Errorf("%s was written, want it left alone", path)
	}
}

func TestAHookTakenOutStaysOutTillSetupIsRun(t *testing.T) {
	f := files(filepath.Join(t.TempDir(), "settings.json"))
	if got, err := f.Install(switchboard); err != nil || got != hooks.Installed {
		t.Fatalf("Install() = %v, %v, want %v", got, err, hooks.Installed)
	}
	without := hooked(event("SessionStart", ourGroup(switchboard)), event("PostToolUse", ourGroup(switchboard)))
	writeFile(t, f.Settings, without, 0o600)

	for range 2 {
		if got, err := f.Refresh(); err != nil || got != hooks.InPlace {
			t.Errorf("Refresh() = %v, %v, want %v", got, err, hooks.InPlace)
		}
		if got := readFile(t, f.Settings); got != without {
			t.Fatalf("Refresh() left\n%s\nwant the hook left out, as\n%s", got, without)
		}
	}

	if got, err := f.Install(switchboard); err != nil || got != hooks.PutRight {
		t.Errorf("Install(), again = %v, %v, want %v", got, err, hooks.PutRight)
	}
	want := hooked(event("SessionStart", ourGroup(switchboard)), event("PostToolUse", ourGroup(switchboard)), event("UserPromptSubmit", ourGroup(switchboard)))
	if got := readFile(t, f.Settings); got != want {
		t.Errorf("Install(), again left\n%s\nwant the hook back, as\n%s", got, want)
	}
}

func TestRefreshLeavesWhatItCantReadAlone(t *testing.T) {
	tests := []struct {
		name, settings, record, wantErr string
	}{
		{name: "settings that aren't JSON", settings: strings.TrimSuffix(onlyOurs, "}\n"), wantErr: "it ends before its JSON does"},
		{name: "a record that isn't JSON", settings: hooked(event("SessionStart", asReleased(switchboard))), record: "not json", wantErr: "read which hooks switchboard has placed: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := files(filepath.Join(t.TempDir(), "settings.json"))
			long := time.Now().Add(-time.Hour).Truncate(time.Second)
			lay(t, f.Settings, tt.settings, long)
			lay(t, f.Record, tt.record, long)

			if got, err := f.Refresh(); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Refresh() = %v, %v, want an error saying %q", got, err, tt.wantErr)
			}
			checkFile(t, f.Settings, tt.settings, tt.settings, long)
			checkFile(t, f.Record, tt.record, tt.record, long)
		})
	}
}

func TestInstallWritesARecordThatDoesntReadAfresh(t *testing.T) {
	f := files(filepath.Join(t.TempDir(), "settings.json"))
	writeFile(t, f.Record, "not json", 0o600)

	if got, err := f.Install(switchboard); err != nil || got != hooks.Installed {
		t.Fatalf("Install() = %v, %v, want %v", got, err, hooks.Installed)
	}
	if got := readFile(t, f.Record); got != allPlaced {
		t.Errorf("the record holds %q, want %q", got, allPlaced)
	}
}

func TestRefreshWritesThroughALink(t *testing.T) {
	dir := t.TempDir()
	dotfiles := filepath.Join(dir, "dotfiles", "claude-settings.json")
	writeFile(t, dotfiles, hooked(event("SessionStart", asReleased(switchboard))), 0o600)
	f := files(filepath.Join(dir, "settings.json"))
	if err := os.Symlink(dotfiles, f.Settings); err != nil {
		t.Fatal(err)
	}

	if got, err := f.Refresh(); err != nil || got != hooks.PutRight {
		t.Fatalf("Refresh() = %v, %v, want %v", got, err, hooks.PutRight)
	}
	if target, err := os.Readlink(f.Settings); err != nil || target != dotfiles {
		t.Errorf("%s leads to %q (%v), want the link left as it was", f.Settings, target, err)
	}
	if got := readFile(t, dotfiles); got != onlyOurs {
		t.Errorf("the linked file holds\n%s\nwant\n%s", got, onlyOurs)
	}
}

func TestRefreshStartsAgainFromAHookTakenOutMeanwhile(t *testing.T) {
	f := files(filepath.Join(t.TempDir(), "settings.json"))
	writeFile(t, f.Settings, hooked(event("SessionStart", asReleased(switchboard))), 0o600)
	reads := 0
	hooks.SetReadFile(t, func(name string) ([]byte, error) {
		reads++
		if reads == 2 {
			writeFile(t, f.Settings, "{}\n", 0o600)
		}
		return os.ReadFile(name)
	})

	if got, err := f.Refresh(); err != nil || got != hooks.Absent {
		t.Errorf("Refresh() = %v, %v, want %v", got, err, hooks.Absent)
	}
	if got := readFile(t, f.Settings); got != "{}\n" {
		t.Errorf("the settings hold\n%s\nwant the last change, nothing of Refresh's", got)
	}
	checkFile(t, f.Record, "", "", time.Time{})
}

func TestUninstallRemovesTheRecord(t *testing.T) {
	f := files(filepath.Join(t.TempDir(), "settings.json"))
	if _, err := f.Install(switchboard); err != nil {
		t.Fatal(err)
	}
	if removed, err := f.Uninstall(); err != nil || !removed {
		t.Fatalf("Uninstall() = %v, %v, want the hooks removed", removed, err)
	}
	if _, err := os.Stat(f.Record); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v, want it gone", f.Record, err)
	}
}
