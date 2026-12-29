// Package hooks is the hooks switchboard puts in Claude Code's settings, and
// what each says to the session that runs it.
package hooks

import (
	"path/filepath"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/skill"
)

const (
	SessionStart     = "SessionStart"
	UserPromptSubmit = "UserPromptSubmit"
	PostToolUse      = "PostToolUse"
)

// events are those switchboard installs a hook in.
var events = []string{SessionStart, UserPromptSubmit, PostToolUse}

var logger = logs.For("hooks")

type Files struct {
	// Settings is Claude Code's settings file.
	Settings string
	// Record keeps the events switchboard has placed a hook in, which tells one
	// the user took out from one new to this version.
	Record string
}

func In(getenv func(string) string, homeDir func() (string, error)) (Files, error) {
	claudeDir, err := skill.ConfigDir(getenv, homeDir)
	if err != nil {
		return Files{}, err
	}
	stateDir, err := config.StateDir(getenv, homeDir)
	if err != nil {
		return Files{}, err
	}
	return Files{
		Settings: filepath.Join(claudeDir, "settings.json"),
		Record:   filepath.Join(stateDir, "hooks.json"),
	}, nil
}
