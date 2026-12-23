package dashboard_test

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

type widthAt struct {
	arg    int
	fields string
}

func (w widthAt) path() []string {
	if w.fields == "" {
		return nil
	}
	return strings.Split(w.fields, ".")
}

type widths struct {
	first   map[*types.Var]ast.Expr
	written map[*types.Var]bool
}

func widthsOf(files []sourcecheck.File) widths {
	w := widths{first: make(map[*types.Var]ast.Expr), written: make(map[*types.Var]bool)}
	for _, f := range files {
		ast.Inspect(f.AST, func(n ast.Node) bool {
			w.note(n, f.Info)
			return true
		})
	}
	for v := range w.written {
		delete(w.first, v)
	}
	return w
}

func (w widths) note(n ast.Node, info *types.Info) {
	switch n := n.(type) {
	case *ast.ValueSpec:
		w.declared(n.Names, n.Values, info)
	case *ast.AssignStmt:
		w.assigned(n, info)
	case *ast.IncDecStmt:
		w.write(n.X, info)
	case *ast.UnaryExpr:
		if n.Op == token.AND {
			w.write(n.X, info)
		}
	case *ast.RangeStmt:
		if n.Tok == token.ASSIGN {
			w.write(n.Key, info)
			w.write(n.Value, info)
		}
	case *ast.SelectorExpr:
		if s := info.Selections[n]; s != nil && s.Kind() == types.MethodVal && pointerReceiver(s) {
			w.write(n.X, info)
		}
	}
}

func (w widths) declared(names []*ast.Ident, values []ast.Expr, info *types.Info) {
	for i, name := range names {
		if v, ok := info.Defs[name].(*types.Var); ok && len(values) == len(names) {
			w.first[v] = values[i]
		}
	}
}

func (w widths) assigned(a *ast.AssignStmt, info *types.Info) {
	if a.Tok != token.DEFINE {
		for _, lhs := range a.Lhs {
			w.write(lhs, info)
		}
		return
	}
	for i, lhs := range a.Lhs {
		id, _ := lhs.(*ast.Ident)
		switch v, defined := info.Defs[id].(*types.Var); {
		case defined && len(a.Rhs) == len(a.Lhs):
			w.first[v] = a.Rhs[i]
		case !defined:
			w.write(lhs, info)
		}
	}
}

func (w widths) write(e ast.Expr, info *types.Info) {
	if v := rootOf(e, info); v != nil {
		w.written[v] = true
	}
}

func rootOf(e ast.Expr, info *types.Info) *types.Var {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		v, _ := info.Uses[e].(*types.Var)
		return v
	case *ast.SelectorExpr:
		return rootOf(e.X, info)
	case *ast.IndexExpr:
		return rootOf(e.X, info)
	case *ast.StarExpr:
		return rootOf(e.X, info)
	}
	return nil
}

func pointerReceiver(s *types.Selection) bool {
	_, ptr := s.Obj().Type().(*types.Signature).Recv().Type().(*types.Pointer)
	return ptr
}

func (w widths) valueOf(e ast.Expr, fields []string, info *types.Info, followed bool) ast.Expr {
	switch e := ast.Unparen(e).(type) {
	case *ast.SelectorExpr:
		if s := info.Selections[e]; s != nil && s.Kind() == types.FieldVal {
			return w.valueOf(e.X, append([]string{e.Sel.Name}, fields...), info, followed)
		}
	case *ast.Ident:
		if v, ok := info.Uses[e].(*types.Var); ok && !followed && w.first[v] != nil {
			return w.valueOf(w.first[v], fields, info, true)
		}
	case *ast.CompositeLit:
		if len(fields) > 0 {
			if el := elementOf(e, fields[0], info); el != nil {
				return w.valueOf(el, fields[1:], info, followed)
			}
			return nil
		}
	}
	if len(fields) > 0 {
		return nil
	}
	return e
}

func elementOf(lit *ast.CompositeLit, field string, info *types.Info) ast.Expr {
	_, s := sourcecheck.StructOf(info.Types[lit].Type)
	if s == nil {
		return nil
	}
	for i, el := range lit.Elts {
		kv, keyed := el.(*ast.KeyValueExpr)
		switch {
		case keyed:
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == field {
				return kv.Value
			}
		case i < s.NumFields() && s.Field(i).Name() == field:
			return el
		}
	}
	return nil
}

func (w widths) constantOf(e ast.Expr, info *types.Info) constant.Value {
	value := w.valueOf(e, nil, info, false)
	if value == nil {
		return nil
	}
	switch c := info.Types[value].Value; {
	case c == nil, c.Kind() != constant.Int && c.Kind() != constant.Float:
		return nil
	default:
		return c
	}
}

func (w widths) constantWidth(at []widthAt) func(*ast.CallExpr, *types.Info) (bool, ast.Expr) {
	return func(call *ast.CallExpr, info *types.Info) (bool, ast.Expr) {
		var lost ast.Expr
		for _, a := range at {
			if a.arg >= len(call.Args) {
				continue
			}
			width := w.valueOf(call.Args[a.arg], a.path(), info, false)
			if width == nil {
				continue
			}
			switch tv, seen := info.Types[width]; {
			case seen && tv.Type.Underlying() != types.Typ[types.Invalid]:
				if tv.Value != nil && !constant.Compare(tv.Value, token.EQL, whole) {
					return true, nil
				}
			case !namesAVariable(width, info):
				lost = width
			}
		}
		return false, lost
	}
}

func namesAVariable(e ast.Expr, info *types.Info) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && measures(call, info) {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			_, isVar := info.Uses[id].(*types.Var)
			found = found || isVar
		}
		return !found
	})
	return found
}

func measures(call *ast.CallExpr, info *types.Info) bool {
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		b, ok := info.Uses[fn].(*types.Builtin)
		return ok && (b.Name() == "len" || b.Name() == "cap")
	case *ast.SelectorExpr:
		_, ok := info.Uses[fn.Sel].(*types.Builtin)
		return ok
	}
	return false
}

func (w widths) wrapped(files []sourcecheck.File, cutters map[string][]widthAt) map[string][]widthAt {
	all := maps.Clone(cutters)
	for added := true; added; {
		added = false
		for _, f := range files {
			for _, decl := range f.AST.Decls {
				if fd, ok := decl.(*ast.FuncDecl); ok && fd.Body != nil {
					added = w.wraps(fd, f.Info, all) || added
				}
			}
		}
	}
	return all
}

func (w widths) wraps(fd *ast.FuncDecl, info *types.Info, cutters map[string][]widthAt) bool {
	params := paramsOf(fd, info)
	name := info.Defs[fd.Name].(*types.Func).FullName()
	added := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		callee, args := sourcecheck.Callee(call, info)
		for _, at := range cutters[callee] {
			if at.arg >= len(args) {
				continue
			}
			p, fields := paramPath(args[at.arg], info)
			i := slices.Index(params, p)
			if p == nil || i < 0 || w.written[p] {
				continue
			}
			path := append(fields, at.path()...)
			if recurs(p.Type(), path) {
				continue
			}
			mine := widthAt{arg: i, fields: strings.Join(path, ".")}
			if !slices.Contains(cutters[name], mine) {
				cutters[name] = append(cutters[name], mine)
				added = true
			}
		}
		return true
	})
	return added
}

// A path through a struct already passed, as a list's next.w, would grow without end, so it's
// refused.
func recurs(t types.Type, path []string) bool {
	seen := make(map[*types.Struct]bool)
	for _, name := range path {
		_, s := sourcecheck.StructOf(t)
		if s == nil {
			return false
		}
		if seen[s] {
			return true
		}
		seen[s] = true
		field := fieldNamed(s, name)
		if field == nil {
			return false
		}
		t = field.Type()
	}
	return false
}

func fieldNamed(s *types.Struct, name string) *types.Var {
	for f := range s.Fields() {
		if f.Name() == name {
			return f
		}
	}
	return nil
}

func paramsOf(fd *ast.FuncDecl, info *types.Info) []*types.Var {
	var params []*types.Var
	for _, field := range fd.Type.Params.List {
		for _, name := range field.Names {
			v, _ := info.Defs[name].(*types.Var)
			params = append(params, v)
		}
		if len(field.Names) == 0 {
			params = append(params, nil)
		}
	}
	return params
}

func paramPath(e ast.Expr, info *types.Info) (*types.Var, []string) {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		v, _ := info.Uses[e].(*types.Var)
		return v, nil
	case *ast.SelectorExpr:
		if s := info.Selections[e]; s != nil && s.Kind() == types.FieldVal {
			v, fields := paramPath(e.X, info)
			return v, append(fields, e.Sel.Name)
		}
	}
	return nil, nil
}
