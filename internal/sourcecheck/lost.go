package sourcecheck

import (
	"cmp"
	"go/ast"
	"go/types"
	"slices"
	"strings"
)

// Lost is an identifier the type checker never resolved, as it came from a stubbed package's type
// or was worked out from one. A rule can't judge it, so it breaks the rule.
type Lost struct {
	Name *ast.Ident
	// Of is nil for a bare identifier.
	Of ast.Expr
}

func (l Lost) Says() string {
	if l.Of == nil {
		return LostSays(l.Name.Name, "its type")
	}
	of := types.ExprString(l.Of)
	return LostSays(of+"."+l.Name.Name, "the type of "+of)
}

// A name selected from a stubbed package itself isn't lost, as the package's path names it.
func (f File) LostIn(n ast.Node) []Lost {
	var lost []Lost
	selected := make(map[*ast.Ident]bool)
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if f.Info.Uses[n.Sel] == nil {
				selected[n.Sel] = true
				if !f.isPackage(n.X) {
					lost = append(lost, Lost{Name: n.Sel, Of: n.X})
				}
			}
		case *ast.Ident:
			if !selected[n] && !f.resolved(n) {
				lost = append(lost, Lost{Name: n})
			}
		}
		return true
	})
	slices.SortStableFunc(lost, func(a, b Lost) int { return cmp.Compare(a.Name.Pos(), b.Name.Pos()) })
	return lost
}

func (f File) isPackage(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	_, ok = f.Info.Uses[id].(*types.PkgName)
	return ok
}

func (f File) resolved(id *ast.Ident) bool {
	if _, ok := f.Info.Uses[id]; ok {
		return true
	}
	_, ok := f.Info.Defs[id]
	return ok
}

const lostFix = "give the guard a type it can see, as a variable declared with one"

func LostSays(what, of string) string {
	return what + " can't be judged, as " + of + " is lost to a package the loader stubs; " + lostFix
}

// A type defined as a lost one is lost too.
func typeSeen(e ast.Expr, info *types.Info) (types.TypeAndValue, bool) {
	tv, ok := info.Types[e]
	return tv, ok && tv.Type.Underlying() != types.Typ[types.Invalid]
}

type unseen struct {
	selected, bare map[string]bool
}

func (u unseen) bans(l Lost) bool {
	if l.Of == nil {
		return u.bare[l.Name.Name]
	}
	return u.selected[l.Name.Name]
}

func (u unseen) function(name string, method bool) {
	name = name[strings.LastIndex(name, ".")+1:]
	u.selected[name] = true
	if !method {
		u.bare[name] = true
	}
}

func (r Rule) unseenIn(pkg *types.Package, dir string) unseen {
	u := unseen{selected: make(map[string]bool), bare: make(map[string]bool)}
	for name, ban := range r.Used {
		if ban.holdsIn(dir) {
			u.function(name, namesMethod(name))
		}
	}
	for name, ban := range r.Calls {
		if ban.holdsIn(dir) && !ban.Seen {
			u.function(name, strings.HasPrefix(name, "("))
		}
	}
	pkgs := reachable(pkg)
	embedded := make(map[*types.Struct]bool)
	for _, name := range r.Fields {
		if obj := r.typeNamed(pkgs, name); obj != nil {
			fieldsOf(obj.Type(), pkg, u.selected, embedded)
		}
	}
	for _, owner := range r.Owners {
		if p := pkgs[r.internal+owner]; p != nil {
			r.taking(p, pkg, u)
		}
	}
	return u
}

// A method's name has two dots after the last slash: package, type, method.
func namesMethod(name string) bool {
	return strings.Count(name[strings.LastIndex(name, "/")+1:], ".") == 2
}

func reachable(pkg *types.Package) map[string]*types.Package {
	pkgs := make(map[string]*types.Package)
	var reach func(p *types.Package)
	reach = func(p *types.Package) {
		if pkgs[p.Path()] != nil {
			return
		}
		pkgs[p.Path()] = p
		for _, imported := range p.Imports() {
			reach(imported)
		}
	}
	reach(pkg)
	return pkgs
}

func (r Rule) typeNamed(pkgs map[string]*types.Package, name string) *types.TypeName {
	i := strings.LastIndex(name, ".")
	if i < 0 || pkgs[r.internal+name[:i]] == nil {
		return nil
	}
	obj, _ := pkgs[r.internal+name[:i]].Scope().Lookup(name[i+1:]).(*types.TypeName)
	return obj
}

func fieldsOf(t types.Type, pkg *types.Package, names map[string]bool, seen map[*types.Struct]bool) {
	_, s := StructOf(t)
	if s == nil || seen[s] {
		return
	}
	seen[s] = true
	for field := range s.Fields() {
		if field.Exported() || field.Pkg() == pkg {
			names[field.Name()] = true
		}
		if field.Embedded() {
			fieldsOf(field.Type(), pkg, names, seen)
		}
	}
}

func (r Rule) taking(p, pkg *types.Package, u unseen) {
	add := func(fn *types.Func, method bool) {
		if (fn.Exported() || fn.Pkg() == pkg) && !slices.Contains(r.Allowed, r.Func(fn)) && r.takes(fn) != "" {
			u.function(fn.Name(), method)
		}
	}
	for _, name := range p.Scope().Names() {
		switch obj := p.Scope().Lookup(name).(type) {
		case *types.Func:
			add(obj, false)
		case *types.TypeName:
			named, ok := obj.Type().(*types.Named)
			if !ok {
				continue
			}
			for m := range named.Methods() {
				add(m, true)
			}
			if iface, ok := named.Underlying().(*types.Interface); ok {
				for m := range iface.Methods() {
					add(m, true)
				}
			}
		}
	}
}
