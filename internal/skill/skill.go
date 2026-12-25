// Package skill is the Claude Code skill switchboard carries and installs, and
// the guide it sends Claude to. It owns the installed copy, and replaces it with
// each new version, edits and all.
package skill

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

// Bump the version in SKILL.md whenever its text changes.
//
//go:embed SKILL.md
var text []byte

//go:embed guide.md
var guide string

// An HTML comment in the body, as Claude Code takes only the frontmatter keys
// it knows.
var versionLine = regexp.MustCompile(`(?m)^<!-- switchboard skill version: (\d+) -->$`)

func Guide() string {
	return guide
}

func Version() int {
	return versionOf(text)
}

func versionOf(skill []byte) int {
	match := versionLine.FindSubmatch(skill)
	if match == nil {
		return 0
	}
	version, err := strconv.Atoi(string(match[1]))
	if err != nil {
		return 0
	}
	return version
}

func ConfigDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	if dir := getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("locate Claude Code's config directory: %w", err)
	}
	return filepath.Join(home, ".claude"), nil
}

func Path(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	dir, err := ConfigDir(getenv, homeDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, skillFile), nil
}

var skillFile = filepath.Join("skills", "switchboard", "SKILL.md")

func ConfigDirOf(path string) string {
	return strings.TrimSuffix(filepath.Clean(path), string(filepath.Separator)+skillFile)
}

func Install(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create the skill's directory: %w", err)
	}
	if err := atomicfile.Write(path, text, 0o644); err != nil {
		return fmt.Errorf("write the skill: %w", err)
	}
	return nil
}

func Uninstall(path string) (bool, error) {
	err := os.Remove(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("remove the skill: %w", err)
	}
	if _, err := atomicfile.RemoveIfEmpty(filepath.Dir(path)); err != nil {
		return true, fmt.Errorf("remove the skill's directory: %w", err)
	}
	return true, nil
}

// Refreshed is what Refresh found installed, and what it did.
type Refreshed struct {
	Installed bool
	// 0 when it can't be read.
	Was       int
	Rewritten bool
}

// Refresh rewrites an older or unreadable copy. It never installs one that isn't
// there: setup didn't, or the user removed it.
func Refresh(path string) (Refreshed, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Refreshed{}, nil
	}
	// A copy that can't be read has nil data, so no version, and is rewritten.
	found := Refreshed{Installed: true, Was: versionOf(data)}
	if found.Was >= Version() {
		return found, nil
	}
	if err := Install(path); err != nil {
		return Refreshed{}, err
	}
	found.Rewritten = true
	return found, nil
}
