package swipe

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const standInTimeout = time.Minute

func TestTheSettingsOutputIsntWaitedForPastWhatItLeavesRunning(t *testing.T) {
	dir := t.TempDir()
	// The program it leaves holds its output open for a minute.
	defaults, pidFile, exiting := filepath.Join(dir, "defaults"), filepath.Join(dir, "left.pid"), filepath.Join(dir, "exiting")
	script := "#!/bin/sh\n/bin/sleep 60 &\necho $! > '" + pidFile + "'\necho 0\n: > '" + exiting + "'\n"
	if err := os.WriteFile(defaults, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if data, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	type answer struct {
		out []byte
		err error
		at  time.Time
	}
	answered := make(chan answer, 1)
	go func() {
		out, err := readSetting(t.Context(), defaults)
		answered <- answer{out: out, err: err, at: time.Now()}
	}()

	exited := made(t, exiting)
	got := <-answered
	if got.err != nil || string(got.out) != "0\n" {
		t.Errorf("readSetting() = %q, %v; want the 0 it printed", got.out, got.err)
	}
	// Timed from its exit, so a slow start doesn't count.
	if waited, within := got.at.Sub(exited), waitDelay+2*time.Second; waited >= within {
		t.Errorf("waited %v for the output once defaults exited, want less than %v", waited, within)
	}
}

func made(t *testing.T, path string) time.Time {
	t.Helper()
	deadline := time.Now().Add(standInTimeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return time.Now()
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s after %v", path, standInTimeout)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
