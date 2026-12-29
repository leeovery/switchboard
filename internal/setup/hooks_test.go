package setup_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/setup"
)

func TestHooksSay(t *testing.T) {
	const at = "<root>/claude/settings.json"
	const does = "Claude Code says when a session doesn't start through switchboard, and how the pool's pace stands · " + at
	const without = "setup carries on without them, so no session says it isn't through switchboard, or hears the pool's pace: "
	const noArrays = `{"hooks": {"SessionStart": {}, "UserPromptSubmit": {}, "PostToolUse": {}}}`
	tests := []struct {
		name string
		// lay changes a world that's done.
		lay  func(t *testing.T, w *world)
		want setup.Said
		// wantLeft is a file left as it was, though not as it should be.
		wantWritten, wantLeft bool
	}{
		{
			name: "not installed: installed",
			lay: func(t *testing.T, w *world) {
				if err := os.Remove(w.settings); err != nil {
					t.Fatal(err)
				}
			},
			want:        setup.Said{Mark: setup.Done, Label: "Hooks", Detail: does},
			wantWritten: true,
		},
		{
			name: "running another switchboard: put right",
			lay: func(t *testing.T, w *world) {
				if _, err := w.hookFiles().Install(w.goInstalled(t)); err != nil {
					t.Fatal(err)
				}
			},
			want:        setup.Said{Mark: setup.Done, Label: "Hooks", Detail: "put right: " + does},
			wantWritten: true,
		},
		{
			name: "in place: nothing written",
			want: setup.Said{Mark: setup.Done, Label: "Hooks", Detail: "in place: " + does},
		},
		{
			name:     "settings that aren't an object: left as they are, a warning, carrying on",
			lay:      func(t *testing.T, w *world) { writeFile(t, w.settings, "[]\n", 0o644) },
			want:     setup.Said{Mark: setup.Warning, Label: "Hooks", Detail: without + at + ": not a JSON object"},
			wantLeft: true,
		},
		{
			name:        "an event that isn't an array: left alone, the others installed, a warning saying so",
			lay:         func(t *testing.T, w *world) { writeFile(t, w.settings, `{"hooks": {"PostToolUse": {}}}`, 0o644) },
			want:        setup.Said{Mark: setup.Warning, Label: "Hooks", Detail: "in place but for PostToolUse, left alone: not a JSON array · " + at},
			wantWritten: true,
			wantLeft:    true,
		},
		{
			name:     "no event an array: left as they are, a warning, carrying on",
			lay:      func(t *testing.T, w *world) { writeFile(t, w.settings, noArrays, 0o644) },
			want:     setup.Said{Mark: setup.Warning, Label: "Hooks", Detail: without + at + ": hooks.SessionStart, hooks.UserPromptSubmit, hooks.PostToolUse: not a JSON array"},
			wantLeft: true,
		},
		{
			name: "switchboard run by another name: left as it is, a warning, carrying on",
			lay: func(t *testing.T, w *world) {
				version := filepath.Join(w.root, "Cellar", "switchboard", "1.2.3", "bin", "switchboard")
				w.switchboard = claudetest.Link(t, version, filepath.Join(w.home, "bin", "sb"))
			},
			want: setup.Said{
				Mark:   setup.Warning,
				Label:  "Hooks",
				Detail: without + "switchboard is running as sb here, so the hooks aren't installed: run setup as switchboard",
			},
			wantLeft: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.done(t)
			if tt.lay != nil {
				tt.lay(t, w)
			}
			before := w.snapshot(t)

			got := w.setup(t).Hooks()
			if said := w.rootedSaid([]setup.Said{got})[0]; said != tt.want {
				t.Errorf("Hooks() = %+v, want %+v", said, tt.want)
			}
			if tt.wantWritten {
				before[w.settings] = w.snapshot(t)[w.settings]
			}
			w.checkUnchanged(t, before)
			if tt.wantLeft {
				return
			}
			if got, err := w.hookFiles().Install(w.switchboard); err != nil || got != hooks.InPlace {
				t.Errorf("the hooks in %s: %v, %v; want them in place, running %s", w.settings, got, err, w.switchboard)
			}
		})
	}
}
