// Package childenv is the environment of the programs switchboard runs for
// itself: only what they need, so no token in its own reaches them.
package childenv

import (
	"path/filepath"
	"slices"
	"strings"
)

// TMPDIR is the user's own, rather than the /tmp everyone shares.
var kept = []string{"PATH", "HOME", "TMPDIR", "LANG"}

// Minimal is never nil, as a nil exec.Cmd Env hands on the whole environment.
func Minimal(getenv func(string) string) []string {
	env := make([]string, 0, len(kept))
	for _, name := range kept {
		if value := getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// Beside puts first on env's PATH the directories of the program at path and of
// what its links lead to: npm's claude finds node there, which a LaunchAgent's
// PATH lacks.
func Beside(env []string, path string) []string {
	dirs := []string{filepath.Dir(path)}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && filepath.Dir(resolved) != dirs[0] {
		dirs = append(dirs, filepath.Dir(resolved))
	}
	env = slices.Clone(env)
	for i, variable := range env {
		if value, ok := strings.CutPrefix(variable, "PATH="); ok {
			env[i] = pathOf(append(dirs, value))
			return env
		}
	}
	return append(env, pathOf(dirs))
}

func pathOf(dirs []string) string {
	return "PATH=" + strings.Join(dirs, string(filepath.ListSeparator))
}
