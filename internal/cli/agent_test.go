package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/skill"
)

func TestAgentPrintsTheGuideWithNoConfigOrRouter(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "skill", "guide.md"))
	if err != nil {
		t.Fatal(err)
	}

	got := run(t, testDeps(nil, t.TempDir()), "agent")
	if want := (result{stdout: string(guide)}); got != want {
		t.Errorf("switchboard agent = %+v, want guide.md alone, %+v", got, want)
	}
}

func TestTheSkillSendsClaudeToSwitchboardAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKILL.md")
	if err := skill.Install(path); err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	told := regexp.MustCompile("`switchboard ([^`]+)`").FindSubmatch(installed)
	if told == nil {
		t.Fatalf("the skill holds\n%s\nwant it to name a switchboard command to run", installed)
	}

	line := strings.Fields(string(told[1]))
	cmd, rest, err := cli.NewRootCommand(testDeps(nil, t.TempDir())).Find(line)
	if err != nil || len(rest) != 0 || cmd.CommandPath() != "switchboard agent" {
		t.Errorf("the skill has Claude run switchboard %s: found %q, %q left over (%v), want switchboard agent", told[1], cmd.CommandPath(), rest, err)
	}
}
