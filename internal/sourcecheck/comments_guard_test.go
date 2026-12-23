package sourcecheck_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// commentLimits hold comments to what the code can't say. They can't tell a
// constraint from narration: they only stop narration building up.
type commentLimits struct {
	block int
	// A share of a package's code lines, in lines a hundred.
	source, tests int
	// Packages with less code than this have no share: one comment would swing it.
	judged int
	// The longest comment in a file that needs more than block, such as for an
	// outside file format.
	longer map[string]int
}

var ownLimits = commentLimits{
	block: 6, source: 18, tests: 4, judged: 250,
	longer: map[string]int{
		"internal/claude/families.go":       7,
		"internal/claude/thinking.go":       7,
		"internal/forecast/forecast.go":     8,
		"internal/identity/change.go":       8,
		"internal/launch/process_darwin.go": 7,
		"internal/ledger/pools.go":          8,
		"internal/ledger/pricing.go":        17,
		"internal/ledger/summary.go":        9,
	},
}

func TestCommentsAreRareAndShort(t *testing.T) {
	sourcecheck.ReportEach(t, ownLimits.broken(t, sourcecheck.ModuleRoot(t)))
}

func TestTheCommentGuardFindsWhatItGuardsAgainst(t *testing.T) {
	limits := commentLimits{block: 2, source: 50, tests: 25, judged: 4, longer: map[string]int{"long/long.go": 3, "short/short.go": 3}}
	three := "// one\n// two\n// three\n"
	root := sourcecheck.WriteModule(t, map[string]string{
		"go.mod": "module example.com/fixture\n",
		// A directive, an example's output, a trailing comment and what a string
		// holds are no comments of the code's.
		"clean/clean.go":           "// Package clean is.\npackage clean\n\n//go:generate one\n//go:generate two\n//go:generate three\n\nconst s = `\n// one\n// two\n// three\n`\n\nvar a = 1 // one\n",
		"clean/clean_test.go":      "package clean\n\nfunc Example() {\n\tprintln()\n\t// Output:\n\t// one\n\t// two\n}\n",
		"block/block.go":           "package block\n\n" + three + "var a = 1\n",
		"long/long.go":             "package long\n\n" + three + "var a = 1\n",
		"short/short.go":           "package short\n\n// one\nvar a = 1\n",
		"many/many.go":             "package many\n\n// a\nvar a = 1\n\n// b\nvar b = 1\n\n// c\nvar c = 1\n",
		"many/many_test.go":        "package many\n\n// d\nvar d = 1\n\n// e\nvar e = 1\nvar f = 1\n",
		"package/package.go":       three + "package long\n",
		"block/testdata/passed.go": three + three,
	})
	got := limits.broken(t, root)
	want := []string{
		"block/block.go:3: a comment of 3 lines, past 2: say only what the code can't",
		"many: 75 comment lines for each 100 of source, past 50: cut what the code says",
		"many: 50 comment lines for each 100 of tests, past 25: cut what the code says",
		"package/package.go:1: a comment of 3 lines, past 2: say only what the code can't",
		"short/short.go: longer allows it 3 lines, and none of its comments needs them: take it off",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (l commentLimits) broken(t *testing.T, root string) []string {
	t.Helper()
	type share struct{ comments, code int }
	shares := map[string]*[2]share{}
	needed := map[string]bool{}
	var problems []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && p != root && sourcecheck.PassedOver(d.Name()):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(p, ".go"):
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		blocks, code, err := commentsIn(p)
		if err != nil {
			return err
		}
		of := shares[path.Dir(name)]
		if of == nil {
			of = new([2]share)
			shares[path.Dir(name)] = of
		}
		kind := &of[0]
		if strings.HasSuffix(name, "_test.go") {
			kind = &of[1]
		}
		kind.code += code
		for _, b := range blocks {
			if !b.pkg {
				kind.comments += b.lines
			}
			if b.lines <= l.block {
				continue
			}
			needed[name] = true
			if most := max(l.block, l.longer[name]); b.lines > most {
				problems = append(problems, fmt.Sprintf("%s:%d: a comment of %d lines, past %d: say only what the code can't", name, b.line, b.lines, most))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, of := range shares {
		for i, most := range []int{l.source, l.tests} {
			if of[i].code < l.judged {
				continue
			}
			if per := of[i].comments * 100 / of[i].code; per > most {
				problems = append(problems, fmt.Sprintf("%s: %d comment lines for each 100 of %s, past %d: cut what the code says", dir, per, []string{"source", "tests"}[i], most))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(l.longer)) {
		if !needed[name] {
			problems = append(problems, fmt.Sprintf("%s: longer allows it %d lines, and none of its comments needs them: take it off", name, l.longer[name]))
		}
	}
	return problems
}

type commentBlock struct {
	line, lines int
	pkg         bool
}

func commentsIn(file string) (blocks []commentBlock, code int, err error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, 0, err
	}
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, 0, err
	}
	text := strings.Split(string(src), "\n")
	for _, line := range text {
		if strings.TrimSpace(line) != "" {
			code++
		}
	}
	for _, group := range parsed.Comments {
		at := fset.Position(group.Pos())
		if strings.TrimSpace(text[at.Line-1][:at.Column-1]) != "" {
			continue
		}
		whole := fset.Position(group.End()).Line - at.Line + 1
		code -= whole
		if lines := whole - directivesIn(group); lines > 0 && !strings.HasPrefix(group.Text(), "Output:") {
			blocks = append(blocks, commentBlock{line: at.Line, lines: lines, pkg: group == parsed.Doc})
		}
	}
	return blocks, code, nil
}

func directivesIn(group *ast.CommentGroup) int {
	n := 0
	for _, c := range group.List {
		if strings.HasPrefix(c.Text, "//go:") || strings.HasPrefix(c.Text, "//nolint") {
			n++
		}
	}
	return n
}
