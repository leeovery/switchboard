package sourcecheck

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"iter"
	"maps"
	"path"
	"slices"
	"strings"
)

// Names names declarations by their package's path under internal/, such as "status" or
// "dashboard/watch".
type Names struct {
	internal string
}

func NamesIn(module string) Names {
	return Names{internal: module + "/internal/"}
}

// Func gives "status.Document.RoutingOf", or "" outside the internal directory.
func (n Names) Func(fn *types.Func) string {
	if fn.Pkg() == nil || !strings.HasPrefix(fn.Pkg().Path(), n.internal) {
		return ""
	}
	name := strings.TrimPrefix(fn.Pkg().Path(), n.internal) + "."
	if recv := fn.Signature().Recv(); recv != nil {
		named, _ := StructOf(recv.Type())
		if named == nil {
			return ""
		}
		name += named.Obj().Name() + "."
	}
	return name + fn.Name()
}

func (n Names) Type(named *types.Named) string {
	if named == nil {
		return ""
	}
	obj := named.Obj()
	if obj.Pkg() == nil || !strings.HasPrefix(obj.Pkg().Path(), n.internal) {
		return ""
	}
	return strings.TrimPrefix(obj.Pkg().Path(), n.internal) + "." + obj.Name()
}

// Declared names a package-level object, "" for any other.
func (n Names) Declared(obj types.Object) string {
	pkg := obj.Pkg()
	if pkg == nil || obj.Parent() != pkg.Scope() || !strings.HasPrefix(pkg.Path(), n.internal) {
		return ""
	}
	return strings.TrimPrefix(pkg.Path(), n.internal) + "." + obj.Name()
}

// StructOf sees through a pointer. The named type is nil for an unnamed struct, and the struct nil
// for what isn't one.
func StructOf(t types.Type) (*types.Named, *types.Struct) {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	named, _ := types.Unalias(t).(*types.Named)
	s, _ := t.Underlying().(*types.Struct)
	return named, s
}

type Rule struct {
	Names
	// Fields are types, as "status.Account", none of whose fields may be read.
	Fields []string
	Read   func(field string) string
	// Used are functions, types, constants, variables and fields ("status.Account.ID") not to be
	// used or named. A type of Fields or Used is caught through an alias, or a type defined as it.
	Used map[string]Ban
	// Calls are keyed by full name as (*types.Func).FullName has it, such as "(time.Time).Format".
	// A stubbed package's function is its path and name.
	Calls map[string]CallBan
	// Functions of the Owners packages that take one of Fields may be called only if Allowed names
	// them.
	Owners  []string
	Takes   func(fn, field string) string
	Allowed []string
	// Node, if set, says how a node breaks the rule, "" where it doesn't.
	Node func(n ast.Node, info *types.Info) string
}

// Ban's In are directories from the module's root. None means every package.
type Ban struct {
	Says string
	In   []string
}

func (b Ban) holdsIn(dir string) bool {
	return len(b.In) == 0 || slices.Contains(b.In, dir)
}

type Breach struct {
	At   token.Pos
	In   string
	Says string
}

type Use struct {
	At   token.Pos
	In   string
	Name string
}

// Breaches counts what the rule can't judge, its type lost to a stub, as a breach too.
func (r Rule) Breaches(f File) (found []Breach, allowed []Use) {
	dir := path.Dir(f.Path)
	unseen := r.unseenIn(f.Pkg, dir)
	banned := r.structsBanned(reachable(f.Pkg))
	for _, decl := range f.AST.Decls {
		w := &walk{r: r, info: f.Info, dir: dir, decl: decl, banned: banned, judged: make(map[*ast.Ident]bool)}
		ast.Inspect(decl, w.visit)
		for _, lost := range f.LostIn(decl) {
			if unseen.bans(lost) {
				w.breach(lost.Name.Pos(), lost.Says())
			}
		}
		slices.SortStableFunc(w.found, func(x, y Breach) int { return cmp.Compare(x.At, y.At) })
		found = append(found, w.found...)
		allowed = append(allowed, w.allowed...)
	}
	return found, allowed
}

type walk struct {
	r       Rule
	info    *types.Info
	dir     string
	decl    ast.Decl
	banned  map[*types.Struct]string
	found   []Breach
	allowed []Use
	// judged holds the callees already judged, so they aren't judged again as values.
	judged map[*ast.Ident]bool
}

func (w *walk) visit(n ast.Node) bool {
	if n != nil && w.r.Node != nil {
		if says := w.r.Node(n, w.info); says != "" {
			w.breach(n.Pos(), says)
		}
	}
	switch n := n.(type) {
	case *ast.CallExpr:
		w.call(n)
	case *ast.SelectorExpr:
		w.field(n)
		w.value(n)
	case *ast.Ident:
		w.used(n)
		w.value(n)
	}
	return true
}

func (w *walk) breach(at token.Pos, says string) {
	w.found = append(w.found, Breach{At: at, In: NameAt(w.decl, at), Says: says})
}

func (w *walk) field(sel *ast.SelectorExpr) {
	s, ok := w.info.Selections[sel]
	if !ok || s.Kind() != types.FieldVal {
		return
	}
	if field := w.fieldRead(s); field != "" {
		w.breach(sel.Sel.Pos(), w.r.Read(field))
	}
	if ban, ok := w.r.Used[w.fieldNamed(s)]; ok && ban.holdsIn(w.dir) {
		w.breach(sel.Sel.Pos(), ban.Says)
	}
}

func (w *walk) used(id *ast.Ident) {
	switch obj := w.info.Uses[id].(type) {
	case *types.Func:
		w.usedFunc(id, obj)
	case *types.TypeName:
		named, _ := types.Unalias(obj.Type()).(*types.Named)
		w.usedNamed(id, w.r.Declared(obj), w.typeOf(named))
	case *types.Const, *types.Var:
		w.usedNamed(id, w.r.Declared(obj))
	}
}

func (w *walk) usedNamed(id *ast.Ident, names ...string) {
	for _, name := range names {
		if ban, ok := w.r.Used[name]; ok && ban.holdsIn(w.dir) {
			w.breach(id.Pos(), ban.Says)
			return
		}
	}
}

func (w *walk) usedFunc(id *ast.Ident, fn *types.Func) {
	switch name, says := w.r.called(fn, w.dir); {
	case says != "":
		w.breach(id.Pos(), says)
	case slices.Contains(w.r.Allowed, name):
		w.allowed = append(w.allowed, Use{At: id.Pos(), In: NameAt(w.decl, id.Pos()), Name: name})
	}
}

func (w *walk) call(call *ast.CallExpr) {
	name, id, ban, ok := w.callBan(call.Fun)
	if !ok {
		return
	}
	w.judged[id] = true
	switch breaks, lost := ban.judge(argued(call, w.info), w.info); {
	case breaks:
		w.breach(id.Pos(), ban.Says)
	case lost != nil:
		w.breach(id.Pos(), LostSays(name, "the type of its argument "+types.ExprString(lost)))
	}
}

func (w *walk) value(e ast.Expr) {
	_, id, ban, ok := w.callBan(e)
	if !ok || w.judged[id] {
		return
	}
	w.judged[id] = true
	w.breach(id.Pos(), cmp.Or(ban.AsValue, ban.Says))
}

func (w *walk) callBan(e ast.Expr) (string, *ast.Ident, CallBan, bool) {
	name, id := funcNamed(e, w.info)
	ban, ok := w.r.Calls[name]
	return name, id, ban, ok && ban.holdsIn(w.dir)
}

func (r Rule) called(fn *types.Func, dir string) (name, says string) {
	name = r.Func(fn)
	pkg, _, _ := strings.Cut(name, ".")
	switch ban, ok := r.Used[name]; {
	case ok && ban.holdsIn(dir):
		return name, ban.Says
	case !slices.Contains(r.Owners, pkg) || slices.Contains(r.Allowed, name):
		return name, ""
	}
	if field := r.takes(fn); field != "" {
		return name, r.Takes(name, field)
	}
	return name, ""
}

func (r Rule) takes(fn *types.Func) string {
	sig := fn.Signature()
	h := holding{r: r, seen: make(map[string]bool)}
	if recv := sig.Recv(); recv != nil {
		if held := h.held(recv.Type()); held != "" {
			return held
		}
	}
	return h.heldIn(typesOf(sig.Params()))
}

type holding struct {
	r    Rule
	seen map[string]bool
}

// held looks through anything that holds a type. A named type not declared beside one of Fields
// is judged by its name and type arguments alone.
func (h holding) held(t types.Type) string {
	switch t := types.Unalias(t).(type) {
	case *types.Pointer:
		return h.held(t.Elem())
	case *types.Slice:
		return h.held(t.Elem())
	case *types.Array:
		return h.held(t.Elem())
	case *types.Chan:
		return h.held(t.Elem())
	case *types.Map:
		return cmp.Or(h.held(t.Key()), h.held(t.Elem()))
	case *types.Signature:
		return cmp.Or(h.heldIn(typesOf(t.Params())), h.heldIn(typesOf(t.Results())))
	case *types.Named:
		return h.named(t)
	}
	return ""
}

func (h holding) named(t *types.Named) string {
	if name := h.r.Type(t); slices.Contains(h.r.Fields, name) {
		return name
	}
	if held := h.heldIn(t.TypeArgs().Types()); held != "" {
		return held
	}
	name := types.TypeString(t, nil)
	if h.seen[name] || !h.r.declaresFields(t) {
		return ""
	}
	h.seen[name] = true
	return h.held(t.Underlying())
}

func (h holding) heldIn(ts iter.Seq[types.Type]) string {
	for t := range ts {
		if held := h.held(t); held != "" {
			return held
		}
	}
	return ""
}

func (r Rule) declaresFields(named *types.Named) bool {
	pkg := named.Obj().Pkg()
	if pkg == nil || !strings.HasPrefix(pkg.Path(), r.internal) {
		return false
	}
	declared := strings.TrimPrefix(pkg.Path(), r.internal) + "."
	return slices.ContainsFunc(r.Fields, func(field string) bool { return strings.HasPrefix(field, declared) })
}

func typesOf(tuple *types.Tuple) iter.Seq[types.Type] {
	return func(yield func(types.Type) bool) {
		for v := range tuple.Variables() {
			if !yield(v.Type()) {
				return
			}
		}
	}
}

func (w *walk) fieldRead(sel *types.Selection) string {
	t := sel.Recv()
	for _, index := range sel.Index() {
		named, s := StructOf(t)
		if s == nil {
			return ""
		}
		if name := w.typeOf(named); slices.Contains(w.r.Fields, name) {
			return name + "." + sel.Obj().Name()
		}
		t = s.Field(index).Type()
	}
	return ""
}

func (w *walk) fieldNamed(sel *types.Selection) string {
	t, path := sel.Recv(), sel.Index()
	for _, index := range path[:len(path)-1] {
		_, s := StructOf(t)
		if s == nil {
			return ""
		}
		t = s.Field(index).Type()
	}
	named, _ := StructOf(t)
	if name := w.typeOf(named); name != "" {
		return name + "." + sel.Obj().Name()
	}
	return ""
}

func (w *walk) typeOf(t *types.Named) string {
	if t != nil {
		if s, ok := t.Underlying().(*types.Struct); ok && w.banned[s] != "" {
			return w.banned[s]
		}
	}
	return w.r.Type(t)
}

// A type defined as another shares its *types.Struct, which is how it's caught.
func (r Rule) structsBanned(pkgs map[string]*types.Package) map[*types.Struct]string {
	banned := make(map[*types.Struct]string)
	for _, name := range slices.Concat(r.Fields, slices.Sorted(maps.Keys(r.Used))) {
		obj := r.typeNamed(pkgs, name)
		if obj == nil {
			continue
		}
		if s, ok := obj.Type().Underlying().(*types.Struct); ok && banned[s] == "" {
			banned[s] = name
		}
	}
	return banned
}

// DeclName is "row", or "eventsText.row" for a method, and "" for what's no function.
func DeclName(decl ast.Decl) string {
	fd, ok := decl.(*ast.FuncDecl)
	if !ok {
		return ""
	}
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	return receiverName(fd.Recv.List[0].Type) + "." + fd.Name.Name
}

func NameAt(decl ast.Decl, at token.Pos) string {
	gen, ok := decl.(*ast.GenDecl)
	if !ok {
		return DeclName(decl)
	}
	for _, spec := range gen.Specs {
		v, ok := spec.(*ast.ValueSpec)
		if !ok || at < v.Pos() || at >= v.End() {
			continue
		}
		if len(v.Names) == 1 {
			return v.Names[0].Name
		}
		for i, value := range v.Values {
			if len(v.Values) == len(v.Names) && at >= value.Pos() && at < value.End() {
				return v.Names[i].Name
			}
		}
	}
	return ""
}

func DeclNames(decl ast.Decl) []string {
	gen, ok := decl.(*ast.GenDecl)
	if !ok {
		return []string{DeclName(decl)}
	}
	var names []string
	for _, spec := range gen.Specs {
		if v, ok := spec.(*ast.ValueSpec); ok {
			for _, name := range v.Names {
				names = append(names, name.Name)
			}
		}
	}
	return names
}

func receiverName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return receiverName(e.X)
	case *ast.IndexExpr:
		return receiverName(e.X)
	case *ast.IndexListExpr:
		return receiverName(e.X)
	case *ast.ParenExpr:
		return receiverName(e.X)
	case *ast.Ident:
		return e.Name
	}
	return ""
}
