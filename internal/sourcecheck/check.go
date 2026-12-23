package sourcecheck

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type Allowance struct {
	// Entries are files by path from the module's root, or declarations, as
	// "internal/cli/requests.go:requestRow".
	Entries []string
	// The rest word the problems: List names the list of Entries, Calls that of the allowed calls,
	// and Callers who'd make them.
	List, Fix               string
	Calls, Callers, CallFix string
}

// Check reports each breach a doesn't allow, each entry that's gone or keeps the rule, and each
// allowed call that nothing makes.
func Check(t *testing.T, root, module string, r Rule, dirs []string, a Allowance) []string {
	t.Helper()
	return NewLoader(t, root, module, dirs).Check(r, dirs, a)
}

// Check judges the very objects a guard has already loaded with l.
func (l *Loader) Check(r Rule, dirs []string, a Allowance) []string {
	t, root := l.t, l.u.root
	t.Helper()
	var problems []string
	broken, declared, called := make(map[string]bool), make(map[string]bool), make(map[string]bool)
	for _, dir := range dirs {
		for _, f := range l.Load(dir) {
			for _, decl := range f.AST.Decls {
				for _, name := range DeclNames(decl) {
					declared[f.Path+":"+name] = true
				}
			}
			found, calls := r.Breaches(f)
			for _, b := range found {
				if entry, ok := a.entryOf(f.Path, b.In); ok {
					broken[entry] = true
					continue
				}
				problems = append(problems, f.At(b.At)+": "+b.Says)
			}
			for _, c := range calls {
				if _, ok := a.entryOf(f.Path, c.In); !ok {
					called[c.Name] = true
				}
			}
		}
	}
	for _, entry := range a.Entries {
		switch {
		case !exists(t, root, entry, declared):
			problems = append(problems, entry+": "+a.List+" allows it, but it's gone; "+a.Fix)
		case !broken[entry]:
			problems = append(problems, entry+": "+a.List+" allows it, but it keeps the rule; "+a.Fix)
		}
	}
	for _, call := range r.Allowed {
		if !called[call] {
			problems = append(problems, call+": "+a.Calls+" allows it, but no "+a.Callers+" calls it; "+a.CallFix)
		}
	}
	return problems
}

func (a Allowance) entryOf(path, in string) (string, bool) {
	if slices.Contains(a.Entries, path) {
		return path, true
	}
	if fn := path + ":" + in; in != "" && slices.Contains(a.Entries, fn) {
		return fn, true
	}
	return "", false
}

func exists(t *testing.T, root, entry string, declared map[string]bool) bool {
	t.Helper()
	if strings.Contains(entry, ":") {
		return declared[entry]
	}
	switch _, err := os.Stat(filepath.Join(root, filepath.FromSlash(entry))); {
	case errors.Is(err, os.ErrNotExist):
		return false
	case err != nil:
		t.Fatal(err)
	}
	return true
}
