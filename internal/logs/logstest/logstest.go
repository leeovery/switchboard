// Package logstest captures what switchboard logs, for tests.
package logstest

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/logs"
)

type Log struct {
	t    testing.TB
	path string
}

// Logging is process-wide, so a test that captures it mustn't run in parallel with one that logs.
func Capture(t testing.TB) *Log {
	t.Helper()
	dir := t.TempDir()
	logs.Init(logs.Options{Dir: dir, Role: logs.RoleCLI, Level: slog.LevelDebug})
	t.Cleanup(func() { logs.Close(0) })
	return &Log{t: t, path: logs.RoleCLI.Path(dir)}
}

func (l *Log) String() string {
	l.t.Helper()
	data, err := os.ReadFile(l.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.t.Fatalf("read the log: %v", err)
	}
	return string(data)
}

func (l *Log) Lines() []string {
	l.t.Helper()
	logged := l.String()
	if logged == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(logged, "\n"), "\n")
}

// Has reports whether one line contains all of parts.
func (l *Log) Has(parts ...string) bool {
	l.t.Helper()
	for _, line := range l.Lines() {
		if containsAll(line, parts) {
			return true
		}
	}
	return false
}

func containsAll(line string, parts []string) bool {
	for _, part := range parts {
		if !strings.Contains(line, part) {
			return false
		}
	}
	return true
}
