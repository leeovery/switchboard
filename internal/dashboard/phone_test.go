package dashboard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func TestPhoneAloneReadsTheWidthAFrameIsAPhonesUnder(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	files := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "Phone" {
				continue
			}
			for _, at := range reads(d, "phoneUnder") {
				t.Errorf("%s reads phoneUnder, want Phone(width), the rule's one owner", files.Position(at))
			}
		}
	}
}

func reads(node ast.Node, name string) []token.Pos {
	var at []token.Pos
	ast.Inspect(node, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			for _, v := range n.Values {
				at = append(at, reads(v, name)...)
			}
			return false
		case *ast.Ident:
			if n.Name == name {
				at = append(at, n.Pos())
			}
		}
		return true
	})
	return at
}
