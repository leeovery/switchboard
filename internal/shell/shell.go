// Package shell is switchboard in the user's shell: its own file for each shell,
// the line in the startup file that sources it, and asking the login shell which
// claude it runs.
package shell

import (
	"path/filepath"
	"slices"
)

type Shell string

const (
	Zsh  Shell = "zsh"
	Bash Shell = "bash"
	Fish Shell = "fish"
)

var Shells = []Shell{Zsh, Bash, Fish}

// Of returns the shell at path, as $SHELL gives it, if switchboard knows it.
func Of(path string) (Shell, bool) {
	if path == "" {
		return "", false
	}
	sh := Shell(filepath.Base(path))
	return sh, slices.Contains(Shells, sh)
}

func InitFile(dir string, sh Shell) string {
	return filepath.Join(dir, "init."+string(sh))
}

func CompletionFile(dir string) string {
	return filepath.Join(dir, "completion.bash")
}
