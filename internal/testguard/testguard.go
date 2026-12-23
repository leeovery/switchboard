// Package testguard keeps tests off the real system. It imports nothing of
// switchboard's, so any tests can use it, and only it may change the
// environment.
package testguard

import (
	"cmp"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Main runs m's tests isolated, and fails a run that reached past the isolation
// even if every test passed.
func Main(m *testing.M) int {
	g, err := install()
	if err != nil {
		fmt.Fprintf(os.Stderr, "testguard: %v\n", err)
		return 1
	}
	return g.finish(m.Run())
}

type guard struct {
	root  string
	stubs stubs
	dials *dialGuard
	real  watchers
}

// The real system is noted before isolating, while the environment still says
// where it is.
func install() (*guard, error) {
	home, _ := os.UserHomeDir()
	root, err := os.MkdirTemp("", "testguard-")
	if err != nil {
		return nil, fmt.Errorf("create a throwaway root: %w", err)
	}
	g := &guard{
		root:  root,
		dials: newDialGuard(os.TempDir(), stateDirs(home, os.Getenv)...),
		real:  watchReal(home, os.Getenv),
	}
	if err := g.isolate(); err != nil {
		_ = os.RemoveAll(root)
		return nil, err
	}
	return g, nil
}

func (g *guard) isolate() error {
	stubs, err := writeStubs(filepath.Join(g.root, "bin"), filepath.Join(g.root, "stub-runs"))
	if err != nil {
		return err
	}
	g.stubs = stubs
	home := filepath.Join(g.root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return fmt.Errorf("create the throwaway home: %w", err)
	}
	if err := isolateEnv(home, stubs.dir); err != nil {
		return err
	}
	return g.dials.install(http.DefaultTransport)
}

func (g *guard) finish(status int) int {
	escapes := slices.Concat(g.stubs.runs(), g.dials.escapes(), g.real.changes())
	if err := os.RemoveAll(g.root); err != nil {
		fmt.Fprintf(os.Stderr, "testguard: %v\n", err)
	}
	if len(escapes) == 0 {
		return status
	}
	fmt.Fprint(os.Stderr, report(escapes))
	return cmp.Or(status, 1)
}

func report(escapes []string) string {
	var b strings.Builder
	b.WriteString("testguard: the tests reached past their isolation, so the run fails even if every test passed:\n")
	for _, escape := range escapes {
		b.WriteString("  " + escape + "\n")
	}
	b.WriteString("Inject what a test needs instead: see Test isolation in CLAUDE.md.\n")
	return b.String()
}
