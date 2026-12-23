package views_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// A drawing package must read a sum from views, not add it up again. Only facts summed are held,
// not arithmetic such as widths. It judges an operand, so a sum over a range of a function's
// results isn't caught.

var summedInViews = map[string]string{
	"views.AccountTotals.MovedOn":       "views.AccountTotals.Moves",
	"views.AccountTotals.MovedOff":      "views.AccountTotals.Moves",
	"views.SessionsOn":                  "views.PoolSessions",
	"status.AccountNow.Sessions":        "views.PoolSessions",
	"dashboard.accountRouting.sessions": "views.PoolSessions",
	"views.Trace.Rate":                  "views.Traces.Pool",
}

func summedSays(name, owner string) string {
	return "adds up " + name + "; read " + owner + ", the sum's one owner"
}

const summedGoneFix = "name what took its place in summedInViews in internal/views/sumguard_test.go"

func summedGoneSays(name string) string {
	return name + ": summedInViews names it, but the module declares no such field or function; " + summedGoneFix
}

func TestDrawingAddsUpNothingViewsSums(t *testing.T) {
	t.Parallel()
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, sumsBreaches(t, root, sourcecheck.ModulePath(t, root), drawingPackages, summedInViews))
}

func TestTheSumsGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, sumsFixture)
	got := sumsBreaches(t, root, "example.com/fixture", []string{"internal/dashboard"}, map[string]string{
		"views.Totals.MovedOn": "views.Totals.Moves", "views.Trace.Rate": "views.PoolRate", "dashboard.routed.sessions": "views.PoolSessions",
	})
	want := []string{
		"internal/dashboard/dashboard.go:13: " + summedSays("views.Totals.MovedOn", "views.Totals.Moves"),
		"internal/dashboard/dashboard.go:17: " + summedSays("views.Totals.MovedOn", "views.Totals.Moves"),
		"internal/dashboard/dashboard.go:23: " + summedSays("views.Trace.Rate", "views.PoolRate"),
		"internal/dashboard/dashboard.go:28: " + summedSays("views.Totals.MovedOn", "views.Totals.Moves"),
		"internal/dashboard/dashboard.go:30: " + summedSays("views.Totals.MovedOn", "views.Totals.Moves"),
		"internal/dashboard/dashboard.go:32: " + summedSays("views.Trace.Rate", "views.PoolRate"),
		"internal/dashboard/dashboard.go:37: " + summedSays("dashboard.routed.sessions", "views.PoolSessions"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	got = sumsBreaches(t, root, "example.com/fixture", []string{"internal/dashboard"}, map[string]string{
		"views.Totals.MovedOn": "views.Totals.Gone", "views.Totals.Moved": "views.Totals.Moves", "dashboard.gone.sessions": "views.PoolSessions",
	})
	want = []string{
		"internal/dashboard/dashboard.go:13: " + summedSays("views.Totals.MovedOn", "views.Totals.Gone"),
		"internal/dashboard/dashboard.go:17: " + summedSays("views.Totals.MovedOn", "views.Totals.Gone"),
		"internal/dashboard/dashboard.go:28: " + summedSays("views.Totals.MovedOn", "views.Totals.Gone"),
		"internal/dashboard/dashboard.go:30: " + summedSays("views.Totals.MovedOn", "views.Totals.Gone"),
		summedGoneSays("dashboard.gone.sessions"),
		summedGoneSays("views.Totals.Gone"),
		summedGoneSays("views.Totals.Moved"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func sumsBreaches(t *testing.T, root, module string, dirs []string, summed map[string]string) []string {
	t.Helper()
	names := sourcecheck.NamesIn(module)
	addsUp := func(info *types.Info, operands ...ast.Expr) string {
		for _, e := range operands {
			if name := summedNamed(e, info, names); summed[name] != "" {
				return summedSays(name, summed[name])
			}
		}
		return ""
	}
	rule := sourcecheck.Rule{Names: names, Node: func(n ast.Node, info *types.Info) string {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.ADD {
				return addsUp(info, n.X, n.Y)
			}
		case *ast.AssignStmt:
			if n.Tok == token.ADD_ASSIGN {
				return addsUp(info, n.Rhs...)
			}
		}
		return ""
	}}
	return append(sourcecheck.Check(t, root, module, rule, dirs, sourcecheck.Allowance{}), summedGone(t, root, module, summed)...)
}

func summedGone(t *testing.T, root, module string, summed map[string]string) []string {
	t.Helper()
	named := make(map[string]bool)
	for name, owner := range summed {
		named[name], named[owner] = true, true
	}
	var gone []string
	for _, name := range slices.Sorted(maps.Keys(named)) {
		pkg, _, _ := strings.Cut(name, ".")
		switch obj := lookup(imported(t, root, module, pkg), name).(type) {
		case *types.Func:
			continue
		case *types.Var:
			if obj.IsField() {
				continue
			}
		}
		gone = append(gone, summedGoneSays(name))
	}
	return gone
}

func summedNamed(e ast.Expr, info *types.Info, names sourcecheck.Names) string {
	if call, ok := ast.Unparen(e).(*ast.CallExpr); ok {
		if info.Types[call.Fun].IsType() && len(call.Args) == 1 {
			return summedNamed(call.Args[0], info, names)
		}
		e = call.Fun
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.SelectorExpr:
		if s, ok := info.Selections[e]; ok && s.Kind() == types.FieldVal {
			return fieldDeclared(s, names)
		}
		if fn, ok := info.Uses[e.Sel].(*types.Func); ok {
			return names.Func(fn)
		}
	case *ast.Ident:
		if fn, ok := info.Uses[e].(*types.Func); ok {
			return names.Func(fn)
		}
	}
	return ""
}

func fieldDeclared(sel *types.Selection, names sourcecheck.Names) string {
	t, path := sel.Recv(), sel.Index()
	for _, index := range path[:len(path)-1] {
		_, s := sourcecheck.StructOf(t)
		if s == nil {
			return ""
		}
		t = s.Field(index).Type()
	}
	named, _ := sourcecheck.StructOf(t)
	if name := names.Type(named); name != "" {
		return name + "." + sel.Obj().Name()
	}
	return ""
}

var sumsFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/views/views.go": `package views

type Totals struct{ MovedOn, MovedOff int }

func (t Totals) Moves() int { return t.MovedOn + t.MovedOff }

type Trace struct{ Sent int }

func (t Trace) Rate() int { return t.Sent }

func PoolRate(traces []Trace) int { return 0 }

func PoolSessions() int { return 0 }
`,
	"internal/dashboard/dashboard.go": `package dashboard

import (
	"strconv"

	"example.com/fixture/internal/views"
)

type row struct{ views.Totals }

type routed struct{ sessions int }

func moves(t views.Totals) int { return t.MovedOn + t.MovedOff }

func promoted(r row) int {
	n := 0
	n += r.MovedOn
	return n
}

func rate(traces []views.Trace) (n int) {
	for _, t := range traces {
		n += t.Rate()
	}
	return n
}

func three(t views.Totals) int { return 1 + 2 + (t.MovedOn) }

func converted(t views.Totals) int { return 1 + int(t.MovedOn) }

func rated(tr views.Trace) float64 { return 1 + float64(tr.Rate()) }

func sessions(routing []routed) int {
	n := 0
	for _, r := range routing {
		n += r.sessions
	}
	return n
}

func kept(t views.Totals, traces []views.Trace) int {
	type own struct{ MovedOn int }
	width := 2 + len(strconv.Itoa(t.MovedOn))
	return t.Moves() + views.PoolRate(traces) + width + own{}.MovedOn
}
`,
}
