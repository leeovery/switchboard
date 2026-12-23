package ledger_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// A sum with + wraps round past what Picodollars hold; Picodollars.Plus reports it.

// By path and function. The list only shrinks: each must still be there, and still add them.
var sumAllowed = []string{
	"internal/ledger/worth.go:Picodollars.Plus",
	// The sum is a constant, some thousands of dollars.
	"internal/views/pagesaid.go:worthSaidWidest",
}

const (
	sumSays       = "adds Picodollars with +, which wraps round past what they hold; sum them with Picodollars.Plus, a sum too large reading as unpriced, or name the function in sumAllowed in internal/ledger/sumguard_test.go, saying why it can't pass what they hold"
	sumAllowedFix = "remove it from sumAllowed in internal/ledger/sumguard_test.go"
)

func TestWorthIsSummedThroughPlusAlone(t *testing.T) {
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, sumBreaches(t, root, sourcecheck.ModulePath(t, root), sourcecheck.Packages(t, root), sumAllowed))
}

func TestTheSumGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, sumFixture)
	got := sumBreaches(t, root, "example.com/fixture", sourcecheck.Packages(t, root), []string{
		"internal/ledger/ledger.go:Picodollars.Plus",
		"internal/ledger/ledger.go:kept",
		"internal/ledger/ledger.go:gone",
	})
	want := []string{
		"internal/views/views.go:6: " + sumSays,
		"internal/views/views.go:11: " + sumSays,
		"internal/ledger/ledger.go:kept: sumAllowed allows it, but it keeps the rule; " + sumAllowedFix,
		"internal/ledger/ledger.go:gone: sumAllowed allows it, but it's gone; " + sumAllowedFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const picodollars = "ledger.Picodollars"

func sumBreaches(t *testing.T, root, module string, dirs, allowed []string) []string {
	t.Helper()
	names := sourcecheck.NamesIn(module)
	isPicodollars := func(e ast.Expr, info *types.Info) bool {
		named, _ := types.Unalias(info.TypeOf(e)).(*types.Named)
		return names.Type(named) == picodollars
	}
	rule := sourcecheck.Rule{Names: names, Node: func(n ast.Node, info *types.Info) string {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.ADD && isPicodollars(n, info) {
				return sumSays
			}
		case *ast.AssignStmt:
			if n.Tok == token.ADD_ASSIGN && isPicodollars(n.Lhs[0], info) {
				return sumSays
			}
		}
		return ""
	}}
	return sourcecheck.Check(t, root, module, rule, dirs, sourcecheck.Allowance{Entries: allowed, List: "sumAllowed", Fix: sumAllowedFix})
}

var sumFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/ledger/ledger.go": `package ledger

type Picodollars int64

func (p Picodollars) Plus(o Picodollars) (Picodollars, bool) { return p + o, true }

func kept(a, b int64) int64 { return a + b }
`,
	"internal/views/views.go": `package views

import "example.com/fixture/internal/ledger"

func total(a, b ledger.Picodollars) ledger.Picodollars {
	return a + b
}

func sum(all []ledger.Picodollars) (s ledger.Picodollars) {
	for _, p := range all {
		s += p
	}
	return s
}

func count(all []ledger.Picodollars) (n int) {
	for range all {
		n += 1
	}
	return n
}
`,
	"internal/views/views_test.go": `package views

import "example.com/fixture/internal/ledger"

func tested(a, b ledger.Picodollars) ledger.Picodollars { return a + b }
`,
}
