package dashboard_test

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// A size held under another name, as cells or phoneUnder, passes unseen.
var sizeWords = []string{"Width", "Height", "Rows", "Cols", "Room"}

func namesASize(name string) bool {
	return slices.ContainsFunc(sizeWords, func(word string) bool {
		return strings.EqualFold(name, word) || strings.HasSuffix(name, word)
	})
}

var comparisons = []token.Token{token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ}

var flipped = map[token.Token]token.Token{token.LSS: token.GTR, token.LEQ: token.GEQ, token.GTR: token.LSS, token.GEQ: token.LEQ}

// Calls of these measure what's drawn, not the frame, so they read no size. The list only shrinks:
// each must still pass over a comparison with a constant.
var contentMeasures = []string{
	// A token period's own rows.
	"dashboard.tokensHeight",
	// A glyph's own cells, one or two, which says nothing of where a layout breaks.
	"dashboard.grapheme.width",
}

type sizes struct {
	widths
	drawing    map[string]bool
	names      sourcecheck.Names
	measures   []string
	passedOver map[string]bool
}

func sizesOf(files []sourcecheck.File, w widths, names sourcecheck.Names, measures []string) sizes {
	s := sizes{widths: w, drawing: make(map[string]bool), names: names, measures: measures, passedOver: make(map[string]bool)}
	for _, f := range files {
		s.drawing[f.Pkg.Path()] = true
	}
	return s
}

func (s sizes) sized(n ast.Node, info *types.Info) string {
	switch n := n.(type) {
	case *ast.BinaryExpr:
		if slices.Contains(comparisons, n.Op) {
			return s.compared(n, info)
		}
	case *ast.SwitchStmt:
		if n.Tag != nil {
			return s.switched(n, info)
		}
	}
	return ""
}

func (s sizes) compared(b *ast.BinaryExpr, info *types.Info) string {
	for i, sides := range [][2]ast.Expr{{b.X, b.Y}, {b.Y, b.X}} {
		if says := s.against(sides[0], sides[1], b.Op, i == 0, types.ExprString(b), info); says != "" {
			return says
		}
	}
	return ""
}

func (s sizes) switched(sw *ast.SwitchStmt, info *types.Info) string {
	for _, stmt := range sw.Body.List {
		for _, c := range stmt.(*ast.CaseClause).List {
			compared := "switch " + types.ExprString(sw.Tag) + " case " + types.ExprString(c)
			if says := s.against(c, sw.Tag, token.EQL, false, compared, info); says != "" {
				return says
			}
		}
	}
	return ""
}

func (s sizes) against(c, size ast.Expr, op token.Token, first bool, compared string, info *types.Info) string {
	reads, measured := s.readsASize(size, info)
	v := s.constantOf(c, info)
	breaks := v != nil && !withNone(v, op, first)
	if !reads {
		for _, measure := range measured {
			s.passedOver[measure] = s.passedOver[measure] || breaks
		}
		return ""
	}
	value := s.valueOf(c, nil, info, false)
	switch {
	case breaks:
		return sizedSays(compared)
	case v != nil:
		return ""
	case value != nil && typeLost(value, info) && !namesAVariable(value, info):
		return sourcecheck.LostSays(compared, "the type of "+types.ExprString(value))
	}
	return ""
}

func withNone(c constant.Value, op token.Token, first bool) bool {
	if constant.Sign(c) == 0 {
		return true
	}
	if swapped, ordered := flipped[op]; first && ordered {
		op = swapped
	}
	return constant.Compare(c, token.EQL, constant.MakeInt64(1)) && (op == token.LSS || op == token.GEQ)
}

// It can't read a size through a method or function value held in a variable, or within min or max.
func (s sizes) readsASize(e ast.Expr, info *types.Info) (found bool, measured []string) {
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if info.Types[n.Fun].IsType() {
				return true
			}
			gives, measure := s.givesASize(n, info)
			found = found || gives
			if measure != "" {
				measured = append(measured, measure)
			}
			return false
		case *ast.SelectorExpr:
			if info.Selections[n] == nil && info.Uses[n.Sel] == nil {
				found = found || namesASize(n.Sel.Name)
				return false
			}
		case *ast.Ident:
			v, isVar := info.Uses[n].(*types.Var)
			found = found || isVar && namesASize(n.Name) && (isWhole(v.Type()) || isLost(v.Type()))
		}
		return !found
	})
	return found, measured
}

func (s sizes) givesASize(call *ast.CallExpr, info *types.Info) (gives bool, measure string) {
	fn, ok := info.Uses[calledIdent(call.Fun)].(*types.Func)
	if !ok || fn.Pkg() == nil || !s.drawing[fn.Pkg().Path()] || !namesASize(fn.Name()) || !isWhole(info.Types[call].Type) {
		return false, ""
	}
	if name := s.names.Func(fn); slices.Contains(s.measures, name) {
		return false, name
	}
	return true, ""
}

func (s sizes) idleMeasures(files []sourcecheck.File) []string {
	declared := make(map[string]bool)
	for _, f := range files {
		for _, decl := range f.AST.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok {
				if fn, ok := f.Info.Defs[fd.Name].(*types.Func); ok {
					declared[s.names.Func(fn)] = true
				}
			}
		}
	}
	var idle []string
	for _, measure := range s.measures {
		switch {
		case !declared[measure]:
			idle = append(idle, measure+": contentMeasures names it, but it's gone; "+measuresFix)
		case !s.passedOver[measure]:
			idle = append(idle, measure+": contentMeasures names it, but it passes over no comparison with a constant; "+measuresFix)
		}
	}
	return idle
}

func calledIdent(fun ast.Expr) *ast.Ident {
	switch fn := ast.Unparen(fun).(type) {
	case *ast.Ident:
		return fn
	case *ast.SelectorExpr:
		return fn.Sel
	case *ast.IndexExpr:
		return calledIdent(fn.X)
	case *ast.IndexListExpr:
		return calledIdent(fn.X)
	}
	return nil
}

func typeLost(e ast.Expr, info *types.Info) bool {
	tv, ok := info.Types[e]
	return !ok || isLost(tv.Type)
}

func isLost(t types.Type) bool {
	return t.Underlying() == types.Typ[types.Invalid]
}

func isWhole(t types.Type) bool {
	basic, ok := t.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsInteger != 0
}
