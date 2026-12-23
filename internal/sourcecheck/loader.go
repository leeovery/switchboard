// Package sourcecheck reads the module's source, type-checked, for the guards that hold packages
// to a rule. Only tests import it, and its own tests keep it out of every binary.
package sourcecheck

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

type File struct {
	// Path is from the module's root, with slashes.
	Path string
	Fset *token.FileSet
	AST  *ast.File
	Info *types.Info
	Pkg  *types.Package
}

func (f File) At(pos token.Pos) string {
	return fmt.Sprintf("%s:%d", f.Path, f.Fset.Position(pos).Line)
}

// Loader type-checks packages from source without the go command, which no test may run. A module
// the module requires is stubbed as an empty package: nothing a guard reads the fields of comes
// through one. Each package is read once a test binary.
type Loader struct {
	t    *testing.T
	u    *universe
	read []string
}

type platform struct {
	goos, goarch, tag string
}

// platforms are tried in order for a file this one doesn't build. The last is a release's build,
// with the notifications' app embedded.
var platforms = []platform{
	{"linux", "amd64", ""}, {"darwin", "arm64", ""}, {"windows", "amd64", ""}, {"freebsd", "amd64", ""},
	{"openbsd", "amd64", ""}, {"plan9", "amd64", ""}, {"js", "wasm", ""}, {"wasip1", "wasm", ""},
	{"darwin", "arm64", "notifyapp"},
}

var here = platform{build.Default.GOOS, build.Default.GOARCH, ""}

func contextOf(p platform) build.Context {
	ctx := build.Default
	ctx.CgoEnabled = false
	ctx.GOOS, ctx.GOARCH = p.goos, p.goarch
	if p.tag != "" {
		ctx.BuildTags = append(slices.Clone(ctx.BuildTags), p.tag)
	}
	return ctx
}

// A universe is the packages of the module, or of the standard library where root and module are
// "", as one platform builds them. Every loader shares it, parallel guards' included.
type universe struct {
	root, module string
	p            platform
	ctx          build.Context
	mu           sync.Mutex
	reads        map[string]*read
}

type read struct {
	once sync.Once
	pkg  *types.Package
	err  error
	// elsewhere names the files this platform doesn't build.
	files     []File
	elsewhere []string
}

type universeKey struct {
	root, module string
	p            platform
}

var (
	// One FileSet, so a position from any universe is found in it.
	fset        = token.NewFileSet()
	universesMu sync.Mutex
	universes   = make(map[universeKey]*universe)
)

func universeOf(root, module string, p platform) *universe {
	universesMu.Lock()
	defer universesMu.Unlock()
	k := universeKey{root, module, p}
	if universes[k] == nil {
		universes[k] = &universe{root: root, module: module, p: p, ctx: contextOf(p), reads: make(map[string]*read)}
	}
	return universes[k]
}

func NewLoader(t *testing.T, root, module string, read []string) *Loader {
	t.Helper()
	if build.Default.GOROOT == "" {
		t.Fatal("no GOROOT, whose source the standard library's types are read from")
	}
	return &Loader{t: t, u: universeOf(root, module, here), read: read}
}

// Load gives the non-test files in dir, those this platform doesn't build included, so none goes
// unjudged.
func (l *Loader) Load(dir string) []File {
	l.t.Helper()
	if !slices.Contains(l.read, dir) {
		l.t.Fatalf("%s isn't among the directories the loader reads", dir)
	}
	r := l.u.pkgIn(dir)
	if r.err != nil {
		l.t.Fatal(r.err)
	}
	files := slices.Clone(r.files)
	for _, name := range r.elsewhere {
		files = append(files, l.builtElsewhere(dir, name))
	}
	if len(files) == 0 {
		l.t.Fatalf("%s has no Go files to read: the guard reads nothing of it", dir)
	}
	return files
}

func (l *Loader) builtElsewhere(dir, name string) File {
	l.t.Helper()
	p := l.builtBy(dir, name)
	r := universeOf(l.u.root, l.u.module, p).pkgIn(dir)
	if r.err != nil {
		l.t.Fatal(r.err)
	}
	at := path.Join(dir, name)
	i := slices.IndexFunc(r.files, func(f File) bool { return f.Path == at })
	if i < 0 {
		l.t.Fatalf("%s is built for %s/%s, but wasn't read as built for it", at, p.goos, p.goarch)
	}
	return r.files[i]
}

func (l *Loader) builtBy(dir, name string) platform {
	l.t.Helper()
	for _, p := range platforms {
		ctx := contextOf(p)
		if built, err := ctx.MatchFile(filepath.Join(l.u.root, dir), name); err == nil && built {
			return p
		}
	}
	l.t.Fatalf("%s is built for no platform the guard reads: it can't judge it", path.Join(dir, name))
	return platform{}
}

func (l *Loader) Import(importPath string) (*types.Package, error) {
	return l.u.ImportFrom(importPath, l.u.root, 0)
}

func (u *universe) pkgIn(dir string) *read {
	importPath := path.Join(u.module, dir)
	return u.readOf(importPath, func(r *read) { u.check(r, importPath, filepath.Join(u.root, filepath.FromSlash(dir))) })
}

func (u *universe) readOf(importPath string, fill func(*read)) *read {
	u.mu.Lock()
	r := u.reads[importPath]
	if r == nil {
		r = &read{}
		u.reads[importPath] = r
	}
	u.mu.Unlock()
	r.once.Do(func() { fill(r) })
	return r
}

func (u *universe) Import(importPath string) (*types.Package, error) {
	return u.ImportFrom(importPath, u.root, 0)
}

func (u *universe) ImportFrom(importPath, dir string, _ types.ImportMode) (*types.Package, error) {
	if importPath == "unsafe" {
		return types.Unsafe, nil
	}
	if rel, ok := strings.CutPrefix(importPath, u.module); u.module != "" && ok && (rel == "" || rel[0] == '/') {
		r := u.pkgIn(strings.TrimPrefix(rel, "/"))
		return r.pkg, r.err
	}
	std := universeOf("", "", u.p)
	if src, ok := std.dirOf(importPath, dir); ok {
		r := std.readOf(importPath, func(r *read) { std.check(r, importPath, src) })
		return r.pkg, r.err
	}
	return u.readOf(importPath, func(r *read) {
		r.pkg = types.NewPackage(importPath, stubName(importPath))
		r.pkg.MarkComplete()
	}).pkg, nil
}

func (u *universe) dirOf(importPath, dir string) (string, bool) {
	goSrc := filepath.Join(u.ctx.GOROOT, "src")
	var candidates []string
	if within(dir, goSrc) {
		candidates = append(candidates, filepath.Join(goSrc, "vendor", filepath.FromSlash(importPath)))
	}
	if first, _, _ := strings.Cut(importPath, "/"); !strings.Contains(first, ".") {
		candidates = append(candidates, filepath.Join(goSrc, filepath.FromSlash(importPath)))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			return c, true
		}
	}
	return "", false
}

func within(dir, base string) bool {
	rel, err := filepath.Rel(base, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func stubName(importPath string) string {
	parts := strings.Split(importPath, "/")
	name := parts[len(parts)-1]
	if len(parts) > 1 && majorVersion.MatchString(name) {
		name = parts[len(parts)-2]
	}
	return strings.ReplaceAll(name, "-", "")
}

var majorVersion = regexp.MustCompile(`^v[0-9]+$`)

func (u *universe) check(r *read, importPath, dir string) {
	if err := u.typeCheck(r, importPath, dir); err != nil {
		r.pkg, r.err = nil, fmt.Errorf("reading %s: %w", importPath, err)
	}
}

// A module's package type-checks past errors, as what it takes from a stub is unknown, which
// Rule.Breaches counts against it. The standard library's must be clean, or it's being misread.
func (u *universe) typeCheck(r *read, importPath, dir string) error {
	bp, err := u.ctx.ImportDir(dir, 0)
	if err != nil {
		return err
	}
	files := make([]*ast.File, len(bp.GoFiles))
	for i, name := range bp.GoFiles {
		if files[i], err = parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution); err != nil {
			return err
		}
	}
	whole := u.module != ""
	var typeErrs []error
	conf := types.Config{
		Importer:         u,
		IgnoreFuncBodies: !whole,
		Error:            func(err error) { typeErrs = append(typeErrs, err) },
	}
	var info *types.Info
	if whole {
		info = &types.Info{
			Types:      make(map[ast.Expr]types.TypeAndValue),
			Selections: make(map[*ast.SelectorExpr]*types.Selection),
			Uses:       make(map[*ast.Ident]types.Object),
			Defs:       make(map[*ast.Ident]types.Object),
		}
	}
	r.pkg, _ = conf.Check(importPath, fset, files, info)
	if !whole {
		if len(typeErrs) > 0 {
			return typeErrs[0]
		}
		return nil
	}
	rel, _ := filepath.Rel(u.root, dir)
	rel = filepath.ToSlash(rel)
	r.elsewhere = slices.DeleteFunc(slices.Clone(bp.IgnoredGoFiles), func(name string) bool { return strings.HasSuffix(name, "_test.go") })
	for i, name := range bp.GoFiles {
		r.files = append(r.files, File{Path: path.Join(rel, name), Fset: fset, AST: files[i], Info: info, Pkg: r.pkg})
	}
	return nil
}
