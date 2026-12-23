//go:build unix

package launch

import "syscall"

// Exec replaces this process with the program at path, keeping its id, terminal
// and signals. It returns only if it fails.
func Exec(path string, argv, env []string) error {
	return syscall.Exec(path, argv, env)
}
