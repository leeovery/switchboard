// Package claudetest makes test stand-ins for Claude Code, switchboard's own
// builds and links, the Messages API's answers and refused probes.
package claudetest

import (
	"os"
	"path/filepath"
	"testing"
)

// The program fails if ever run.
func Program(t testing.TB, path string) string {
	t.Helper()
	makeDir(t, path)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// Copies the test's own program, so its Go build info matches os.Executable's as
// another build of switchboard would.
func Build(t testing.TB, path string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	makeDir(t, path)
	if err := os.WriteFile(path, program, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func Link(t testing.TB, target, path string) string {
	t.Helper()
	makeDir(t, path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func makeDir(t testing.TB, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
}
