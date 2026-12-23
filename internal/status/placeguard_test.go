package status_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// These tests read the module's source, so only status can set an AccountNow's
// Place. They can't see a view that orders accounts by a loop's index, which
// the tests of the order drawn hold. An unkeyed AccountNow literal is left to
// go vet's composites check.

const (
	placedType  = "status.AccountNow"
	placedField = "Place"
)

// statustest is held to it too, as a fixture's places come from a moment as a
// view's do.
const placeOwner = "internal/status"

const placeFix = "read the place the moment gives it, as Moment.Account or Moment.Configured has it"

func TestOnlyStatusPlacesAnAccount(t *testing.T) {
	root := sourcecheck.ModuleRoot(t)
	others := slices.DeleteFunc(sourcecheck.Packages(t, root), func(dir string) bool { return dir == placeOwner })
	sourcecheck.ReportEach(t, placesSet(t, root, sourcecheck.ModulePath(t, root), others))
}

func TestThePlaceGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, placeFixture)
	got := placesSet(t, root, "example.com/fixture", []string{"internal/view"})
	set := "sets an account's place, " + placedType + "." + placedField + "; " + placeFix
	var want []string
	for _, line := range []string{"14", "18", "19", "20", "21", "25", "26", "27", "29", "31"} {
		want = append(want, "internal/view/view.go:"+line+": "+set)
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Finds an assignment, a literal's key, a range or step, and an address taken,
// as that's a write by pointer.
func placesSet(t *testing.T, root, module string, dirs []string) []string {
	t.Helper()
	names := sourcecheck.NamesIn(module)
	return sourcecheck.Check(t, root, module, sourcecheck.Rule{Names: names, Node: placeSetBy(names)}, dirs, sourcecheck.Allowance{})
}

func placeSetBy(names sourcecheck.Names) func(ast.Node, *types.Info) string {
	says := "sets an account's place, " + placedType + "." + placedField + "; " + placeFix
	return func(n ast.Node, info *types.Info) string {
		var set bool
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			key, ok := n.Key.(*ast.Ident)
			set = ok && isPlace(info.Uses[key], names)
		case *ast.AssignStmt:
			set = slices.ContainsFunc(n.Lhs, func(e ast.Expr) bool { return placeAt(e, info, names) })
		case *ast.RangeStmt:
			set = n.Tok == token.ASSIGN && (placeAt(n.Key, info, names) || placeAt(n.Value, info, names))
		case *ast.IncDecStmt:
			set = placeAt(n.X, info, names)
		case *ast.UnaryExpr:
			set = n.Op == token.AND && placeAt(n.X, info, names)
		}
		if set {
			return says
		}
		return ""
	}
}

func placeAt(e ast.Expr, info *types.Info, names sourcecheck.Names) bool {
	if e == nil {
		return false
	}
	sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
	return ok && isPlace(info.Uses[sel.Sel], names)
}

func isPlace(obj types.Object, names sourcecheck.Names) bool {
	field, ok := obj.(*types.Var)
	if !ok || !field.IsField() || field.Name() != placedField || field.Pkg() == nil {
		return false
	}
	owner, ok := field.Pkg().Scope().Lookup(strings.TrimPrefix(placedType, "status.")).(*types.TypeName)
	if !ok || names.Declared(owner) != placedType {
		return false
	}
	s, ok := owner.Type().Underlying().(*types.Struct)
	return ok && slices.Contains(slices.Collect(s.Fields()), field)
}

// Has each way the guard finds, also through a struct embedding the type, and
// beside them what it lets be.
var placeFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/status/status.go": `package status

type AccountNow struct {
	ID    string
	Place int
}
`,
	"internal/view/view.go": `package view

import "example.com/fixture/internal/status"

type seat struct{ Place int }

type held struct {
	status.AccountNow
	Seen bool
}

func set(i int) []status.AccountNow {
	accounts := []status.AccountNow{
		{ID: "work", Place: i + 1},
		{ID: "side"},
	}
	a := &accounts[1]
	a.Place = 2
	accounts[0].Place, a.ID = 3, "side"
	a.Place++
	_ = &status.AccountNow{Place: 4}
	s := seat{Place: 5}
	s.Place, _ = accounts[0].Place, &s.Place
	h := held{AccountNow: accounts[0]}
	h.Place = 6
	p := &h.Place
	*(&a.Place) = 7
	*p = h.Place
	for _, a.Place = range []int{8} {
	}
	for a.Place = range 9 {
	}
	for s.Place = range 3 {
	}
	return accounts
}
`,
}
