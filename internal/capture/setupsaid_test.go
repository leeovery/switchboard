package capture

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/shell"
)

type saidHome struct {
	home   string
	answer shell.Answer
	setup  *setup.Setup
}

func newSaidHome(t *testing.T) *saidHome {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &saidHome{home: filepath.Join(root, "home")}
	tmp := filepath.Join(root, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	getenv := func(key string) string {
		switch key {
		case "TMPDIR":
			return tmp
		case "SHELL":
			return "/bin/zsh"
		}
		return ""
	}
	switchboard := claudetest.Program(t, filepath.Join(root, "brew", "bin", "switchboard"))
	claudeCode := claudetest.Program(t, filepath.Join(h.home, ".local", "bin", "claude"))
	h.answer = shell.Answer{Kind: shell.Other, Claude: claudeCode, ConfigDir: h.home}
	svc, err := service.New(service.Config{GOOS: "darwin", Home: h.home, Getenv: getenv})
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(h.home, ".local", "share", "switchboard", "bin")
	h.setup = &setup.Setup{
		LaunchAgent: svc,
		Install:     service.InstallOptions{Executable: switchboard},
		Path:        filepath.Dir(claudeCode),
		Bin:         bin,
		Home:        h.home,
		Shells: shell.Files{Dir: filepath.Join(h.home, ".local", "share", "switchboard", "shell"), Bin: bin, Completion: func(sh shell.Shell) ([]byte, error) {
			return []byte("# switchboard's completions for " + string(sh) + "\n"), nil
		}},
		Login:     h,
		Getenv:    getenv,
		Interrupt: func(ctx context.Context) (context.Context, context.CancelFunc) { return context.WithCancel(ctx) },
		SkillFile: filepath.Join(h.home, ".claude", "skills", "switchboard", "SKILL.md"),
		HookFiles: hooks.Files{Settings: filepath.Join(h.home, ".claude", "settings.json"), Record: filepath.Join(h.home, "state", "hooks.json")},
	}
	return h
}

func (h *saidHome) Which(context.Context, string) shell.Answer {
	return h.answer
}

func checkSaid(t *testing.T, row string, fixture, said setup.Said) {
	t.Helper()
	if fixture != said {
		t.Errorf("the fixtures' %s reads %+v, want it as setup says it, %+v", row, fixture, said)
	}
}

func TestSetupsFixturesSayWhatSetupsStepsSay(t *testing.T) {
	now := setupMoment()
	left, through, passed := linkLeft(now), linkThrough(now), everyStepPassed(now)
	h := newSaidHome(t)

	found, err := h.setup.Link(t.Context())
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if len(found.Said) != 1 || found.Shell.Situation != left.link.Shell.Situation {
		t.Fatalf("Link() = %+v, want the link made, and the line offered, as the fixtures have it", found)
	}
	checkSaid(t, "claude link", left.link.Said[0], found.Said[0])
	checkSaid(t, "shell running Claude Code's own claude", left.link.Shell.Said, found.Shell.Said)

	h.answer = shell.Answer{Kind: shell.Link}
	again, err := h.setup.AskAgain(t.Context(), found)
	if err != nil {
		t.Fatalf("AskAgain() error = %v", err)
	}
	checkSaid(t, "shell running switchboard's claude", through.link.Shell.Said, again.Shell.Said)

	checkSaid(t, "hooks", left.hook, h.setup.Hooks())

	installed, err := h.setup.Skill()
	if err != nil {
		t.Fatalf("Skill() error = %v", err)
	}
	checkSaid(t, "skill installed", passed.skill, installed)
	upToDate, err := h.setup.Skill()
	if err != nil {
		t.Fatalf("Skill() again error = %v", err)
	}
	checkSaid(t, "skill up to date", left.skill, upToDate)
}
