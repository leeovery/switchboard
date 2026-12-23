package sourcecheck

import (
	"cmp"
	"go/ast"
	"go/constant"
	"go/types"
	"slices"
)

// CallBan bans the calls of a function that Breaks judges to break the rule, or can't judge, and
// any use of it as a value.
type CallBan struct {
	Ban
	// "" means Says.
	AsValue string
	// Breaks gets arguments at their parameters' indexes, a method expression's receiver left off.
	// lost is an argument it can't judge. A nil Breaks bans every call.
	Breaks func(call *ast.CallExpr, info *types.Info) (breaks bool, lost ast.Expr)
	// Seen judges only calls the type checker resolved, or a ban on a name as common as String would
	// fail every value a stubbed package gives.
	Seen bool
}

func (b CallBan) judge(call *ast.CallExpr, info *types.Info) (bool, ast.Expr) {
	if b.Breaks == nil {
		return true, nil
	}
	return b.Breaks(call, info)
}

// ConstantOtherThan breaks a constant string argument not in allowed. One known only at run time
// isn't judged.
func ConstantOtherThan(arg int, allowed ...string) func(*ast.CallExpr, *types.Info) (bool, ast.Expr) {
	return func(call *ast.CallExpr, info *types.Info) (bool, ast.Expr) {
		if arg >= len(call.Args) {
			return false, nil
		}
		tv, seen := typeSeen(call.Args[arg], info)
		if !seen {
			return false, call.Args[arg]
		}
		v := tv.Value
		return v != nil && v.Kind() == constant.String && !slices.Contains(allowed, constant.StringVal(v)), nil
	}
}

// OperandOf breaks a call with an argument of a named type, or of that underlying type. Names are
// in full, as "time.Duration". An untyped constant has the type it's passed as.
func OperandOf(names ...string) func(*ast.CallExpr, *types.Info) (bool, ast.Expr) {
	return func(call *ast.CallExpr, info *types.Info) (bool, ast.Expr) {
		var lost ast.Expr
		for _, arg := range call.Args {
			tv, seen := typeSeen(arg, info)
			switch {
			case !seen:
				lost = cmp.Or(lost, arg)
			case slices.Contains(names, typeName(tv.Type)) || slices.Contains(names, typeName(tv.Type.Underlying())):
				return true, nil
			}
		}
		return false, lost
	}
}

func typeName(t types.Type) string {
	return types.TypeString(types.Unalias(t), nil)
}

// funcNamed names a generic method by its type parameters, not arguments, and a stubbed package's
// function by path and name.
func funcNamed(e ast.Expr, info *types.Info) (string, *ast.Ident) {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		if fn, ok := info.Uses[e].(*types.Func); ok {
			return fn.Origin().FullName(), e
		}
	case *ast.SelectorExpr:
		switch obj := info.Uses[e.Sel].(type) {
		case *types.Func:
			return obj.Origin().FullName(), e.Sel
		case nil:
			if x, ok := e.X.(*ast.Ident); ok {
				if pkg, ok := info.Uses[x].(*types.PkgName); ok {
					return pkg.Imported().Path() + "." + e.Sel.Name, e.Sel
				}
			}
		}
	}
	return "", nil
}

// Callee returns "" where call calls no function.
func Callee(call *ast.CallExpr, info *types.Info) (string, []ast.Expr) {
	name, _ := funcNamed(call.Fun, info)
	return name, argued(call, info).Args
}

func argued(call *ast.CallExpr, info *types.Info) *ast.CallExpr {
	sel, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if s := info.Selections[sel]; s == nil || s.Kind() != types.MethodExpr || len(call.Args) == 0 {
		return call
	}
	method := *call
	method.Args = call.Args[1:]
	return &method
}
