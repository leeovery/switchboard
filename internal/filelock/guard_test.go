package filelock_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// Test files may lock, as another process would, so only others are read.
const lockOwner = "internal/filelock"

var lockCalls = []string{
	"syscall.Flock",
	"syscall.FcntlFlock",
	"golang.org/x/sys/unix.Flock",
	"golang.org/x/sys/unix.FcntlFlock",
}

const lockFix = "take the lock through internal/filelock, adding what it lacks there"

func TestOnlyFilelockTakesAFileLock(t *testing.T) {
	root := sourcecheck.ModuleRoot(t)
	others := slices.DeleteFunc(sourcecheck.Packages(t, root), func(dir string) bool { return dir == lockOwner })
	sourcecheck.ReportEach(t, locksTaken(t, root, sourcecheck.ModulePath(t, root), others))
}

func TestTheLockGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, lockFixture)
	got := locksTaken(t, root, "example.com/fixture", []string{"internal/store"})
	want := []string{
		"internal/store/store.go:10: " + lockSays("syscall.Flock"),
		"internal/store/store.go:11: " + lockSays("syscall.FcntlFlock"),
		"internal/store/store.go:12: " + lockSays("golang.org/x/sys/unix.Flock"),
		"internal/store/store.go:13: " + lockSays("golang.org/x/sys/unix.FcntlFlock"),
		"internal/store/store.go:16: " + lockSays("syscall.Flock"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func locksTaken(t *testing.T, root, module string, dirs []string) []string {
	t.Helper()
	calls := make(map[string]sourcecheck.CallBan, len(lockCalls))
	for _, name := range lockCalls {
		calls[name] = sourcecheck.CallBan{Says: lockSays(name)}
	}
	return sourcecheck.Check(t, root, module, sourcecheck.Rule{Names: sourcecheck.NamesIn(module), Calls: calls}, dirs, sourcecheck.Allowance{})
}

func lockSays(name string) string {
	return name + " takes a file lock outside " + lockOwner + "; " + lockFix
}

var lockFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/filelock/filelock.go": `package filelock

import "syscall"

func Lock(fd int) error { return syscall.Flock(fd, syscall.LOCK_EX) }
`,
	"internal/store/store.go": `package store

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func locks(fd int) error {
	_ = syscall.Flock(fd, syscall.LOCK_EX)
	_ = syscall.FcntlFlock(uintptr(fd), syscall.F_SETLK, nil)
	_ = unix.Flock(fd, 2)
	return unix.FcntlFlock(uintptr(fd), 8, nil)
}

var handedOn = syscall.Flock
`,
	"internal/store/store_test.go": `package store

import (
	"syscall"
	"testing"
)

func TestHeld(t *testing.T) { _ = syscall.Flock(0, syscall.LOCK_EX) }
`,
}
