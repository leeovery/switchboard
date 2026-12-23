package views_test

import (
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// The files that draw Sessions must not build again what the watch builds once a look, nor the
// dashboard work out who sits where.

// A pattern no file matches fails, so a renamed file can't slip past.
var sessionsFiles = []string{"internal/dashboard/sessions*.go", "internal/dashboard/switchboard*.go"}

// Each must be declared by views, or a ban on a name that's gone would pass anything.
var builtForSessions = []string{"views.CallsOf", "views.ListSessions", "views.Patch", "views.RunningOf", "views.StubsOf"}

// What the dashboard once worked out that the watch now keeps, each with its owner.
var sessionsAbsorbed = map[string]string{
	"dashboard.Order":              "views.Patch",
	"dashboard.Frame.OrderOf":      "views.Patch",
	"dashboard.Traffic.repatching": "views.Patch",
}

const (
	sessionsFilesFix    = "name the files that draw Sessions in sessionsFiles in internal/views/sessionsguard_test.go"
	builtForSessionsFix = "remove it from builtForSessions in internal/views/sessionsguard_test.go"
)

func builtForSessionsSays(name string) string {
	return name + " is built in the watch once a look; draw what SessionsShown holds"
}

func TestSessionsDrawWhatTheWatchBuilt(t *testing.T) {
	t.Parallel()
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, sessionsBreaches(t, root, sourcecheck.ModulePath(t, root), sessionsFiles, builtForSessions, sessionsAbsorbed))
}

func TestTheSessionsGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, sessionsFixture)
	got := sessionsBreaches(t, root, "example.com/fixture",
		[]string{"internal/dashboard/sessions*.go", "internal/dashboard/switchboard*.go", "internal/dashboard/lanes*.go"},
		[]string{"views.RunningOf", "views.Patch", "views.ListSessions", "views.Gone", "views.Patched.Gone"},
		map[string]string{
			"dashboard.Order": "views.Patch", "dashboard.Frame.OrderOf": "views.Patch",
			"dashboard.Traffic.repatching": "views.Patch", "dashboard.Frame.kept": "views.Patch",
		})
	want := []string{
		"internal/dashboard/sessions.go:9: " + builtForSessionsSays("views.RunningOf"),
		"internal/dashboard/sessions.go:9: " + builtForSessionsSays("views.Patch"),
		"internal/dashboard/switchboard.go:5: " + builtForSessionsSays("views.ListSessions"),
		"internal/dashboard/lanes*.go: sessionsFiles names it, but no file matches it; " + sessionsFilesFix,
		"internal/dashboard: " + absorbedSays("dashboard.Frame.OrderOf", "views.Patch"),
		"internal/dashboard: " + absorbedSays("dashboard.Order", "views.Patch"),
		"internal/dashboard: " + absorbedSays("dashboard.Traffic.repatching", "views.Patch"),
		"views.Gone: builtForSessions bans it, but views declares no such function; " + builtForSessionsFix,
		"views.Patched.Gone: builtForSessions bans it, but views declares no such function; " + builtForSessionsFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var sessionsFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/views/views.go": `package views

type Running struct{ Session string }

type Patched struct{}

func RunningOf() []Running    { return nil }
func Patch(p Patched) Patched { return p }
func ListSessions() []string  { return nil }
`,
	"internal/dashboard/sessions.go": `package dashboard

import "example.com/fixture/internal/views"

type Frame struct{ patched views.Patched }

func (f Frame) sessions() int {
	return len(
		views.RunningOf()) + len(views.Patch(f.patched).String())
}

func (f Frame) String() string { return "" }
`,
	"internal/dashboard/switchboard.go": `package dashboard

import "example.com/fixture/internal/views"

var listed = views.ListSessions
`,
	"internal/dashboard/sessions_test.go": `package dashboard

import "example.com/fixture/internal/views"

var tested = views.RunningOf
`,
	"internal/dashboard/overview.go": `package dashboard

import "example.com/fixture/internal/views"

type Order []string

type Traffic struct{}

func (t Traffic) repatching() {}

func (f Frame) OrderOf() Order { return nil }

var running = views.RunningOf
`,
}

func sessionsBreaches(t *testing.T, root, module string, files, built []string, absorbed map[string]string) []string {
	t.Helper()
	used := make(map[string]sourcecheck.Ban, len(built))
	for _, name := range built {
		used[name] = sourcecheck.Ban{Says: builtForSessionsSays(name)}
	}
	r := sourcecheck.Rule{Names: sourcecheck.NamesIn(module), Used: used}
	dirs := slices.Compact(slices.Sorted(func(yield func(string) bool) {
		for _, p := range files {
			if !yield(path.Dir(p)) {
				return
			}
		}
	}))
	l := sourcecheck.NewLoader(t, root, module, dirs)
	var problems []string
	matched := make(map[string]bool)
	for _, dir := range dirs {
		for _, f := range l.Load(dir) {
			i := slices.IndexFunc(files, func(p string) bool { ok, _ := path.Match(p, f.Path); return ok })
			if i < 0 {
				continue
			}
			matched[files[i]] = true
			found, _ := r.Breaches(f)
			for _, b := range found {
				problems = append(problems, f.At(b.At)+": "+b.Says)
			}
		}
	}
	for _, p := range files {
		if !matched[p] {
			problems = append(problems, p+": sessionsFiles names it, but no file matches it; "+sessionsFilesFix)
		}
	}
	dashboard := imported(t, root, module, "dashboard")
	for _, name := range slices.Sorted(maps.Keys(absorbed)) {
		if lookup(dashboard, name) != nil {
			problems = append(problems, "internal/dashboard: "+absorbedSays(name, absorbed[name]))
		}
	}
	return append(problems, builtGone(t, root, module, built, "builtForSessions", builtForSessionsFix)...)
}
