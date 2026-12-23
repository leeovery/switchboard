package views_test

import (
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// A drawing package or command must not tell a view read through a day's digest
// from one read raw, or it might show them differently.

// digestsWired are the CLI's readers and the router's wiring, which have to
// name the digests. The list only shrinks.
var digestsWired = []string{
	"internal/cli/readers.go:app.followerIn",
	"internal/cli/serve.go:app.startingFrom",
}

var digestsOwners = []string{"ledger", "views"}

// Each must be a name the ledger declares, as a ban on a name that's gone
// passes whatever uses it.
var sessionsAsOf = []string{
	"ledger.SessionBase", "ledger.SessionFrom", "ledger.SessionPart", "ledger.SessionsWhole",
	"ledger.Rest", "ledger.RestOnPage", "ledger.RestOnState", "ledger.RestToFold", "ledger.RestWhole",
}

const (
	digestFix       = "read the view, which reads alike through a digest or raw"
	wiredFix        = "remove it from digestsWired in internal/views/drawingdigests_test.go"
	sessionsAsOfFix = "remove it from sessionsAsOf in internal/views/drawingdigests_test.go"
)

func TestDrawingCantTellADigestFromRaw(t *testing.T) {
	t.Parallel()
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, digestBreaches(t, root, sourcecheck.ModulePath(t, root), drawingPackages, digestsWired, sessionsAsOf))
}

func TestTheDigestGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, digestsFixture)
	got := digestBreaches(t, root, "example.com/fixture", []string{"internal/cli", "internal/dashboard"}, []string{
		"internal/cli/readers.go:wired",
		"internal/cli/readers.go:kept",
		"internal/cli/readers.go:gone",
	}, []string{"ledger.SessionFrom", "ledger.SessionBase", "ledger.SessionGone"})
	want := []string{
		"internal/cli/named.go:9: ledger.SessionFrom is a digest's; " + digestFix,
		"internal/cli/named.go:12: ledger.DigestHead is a digest's; " + digestFix,
		"internal/cli/named.go:14: views.DigestVersion is a digest's; " + digestFix,
		"internal/cli/named.go:17: ledger.Ledger.DigestEnded is a digest's; " + digestFix,
		"internal/cli/named.go:19: ledger.SessionFrom.Base reads a digest's fields; " + digestFix,
		"internal/cli/named.go:19: ledger.SessionBase.Date reads a digest's fields; " + digestFix,
		"internal/dashboard/dashboard.go:8: views.Digests is a digest's; " + digestFix,
		"internal/dashboard/dashboard.go:10: views.DigestEvery is a digest's; " + digestFix,
		"internal/dashboard/dashboard.go:12: ledger.DigestHead is a digest's; " + digestFix,
		"internal/dashboard/dashboard.go:12: ledger.SessionBase is a digest's; " + digestFix,
		"internal/dashboard/dashboard.go:12: ledger.DigestHead.Day reads a digest's fields; " + digestFix,
		"internal/dashboard/dashboard.go:12: ledger.SessionBase.Date reads a digest's fields; " + digestFix,
		"internal/cli/readers.go:kept: digestsWired allows it, but it keeps the rule; " + wiredFix,
		"internal/cli/readers.go:gone: digestsWired allows it, but it's gone; " + wiredFix,
		"ledger.SessionGone: sessionsAsOf bans it, but ledger declares no such name; " + sessionsAsOfFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var digestsFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/ledger/ledger.go": `package ledger

import "time"

type DigestHead struct{ Day string }

type SessionBase struct{ Date string }

type SessionFrom struct{ Base *SessionBase }

type Ledger struct{}

type Follower struct{}

func (l *Ledger) DigestEnded(now time.Time) {}

func (f *Follower) Sessions(ids []string) map[string]SessionFrom { return nil }
`,
	"internal/views/views.go": `package views

const DigestVersion = 1

var DigestEvery = 2

type Digests struct{}
`,
	"internal/cli/named.go": `package cli

import (
	"example.com/fixture/internal/ledger"
	"example.com/fixture/internal/views"
)

type held struct {
	from ledger.SessionFrom
}

var head ledger.DigestHead

const version = views.DigestVersion

func named(l *ledger.Ledger, f *ledger.Follower) string {
	digest := l.DigestEnded
	_ = digest
	return f.Sessions(nil)["s"].Base.Date
}
`,
	"internal/cli/readers.go": `package cli

import "example.com/fixture/internal/views"

func wired() int { return views.DigestVersion }

func kept() int { return 0 }
`,
	"internal/cli/cli_test.go": `package cli

import "example.com/fixture/internal/ledger"

var tested ledger.SessionFrom
`,
	"internal/kit/kit.go": `package kit

import "example.com/fixture/internal/ledger"

type Head = ledger.DigestHead

type Base ledger.SessionBase
`,
	"internal/dashboard/dashboard.go": `package dashboard

import (
	"example.com/fixture/internal/kit"
	"example.com/fixture/internal/views"
)

var digests = views.Digests{}

var every = views.DigestEvery

func routes(h kit.Head, b kit.Base) string { return h.Day + b.Date }
`,
}

func digestBreaches(t *testing.T, root, module string, dirs, allowed, asOf []string) []string {
	t.Helper()
	loader := sourcecheck.NewLoader(t, root, module, nil)
	owners := make(map[string]*types.Package, len(digestsOwners))
	for _, owner := range digestsOwners {
		pkg, err := loader.Import(module + "/internal/" + owner)
		if err != nil {
			t.Fatal(err)
		}
		owners[owner] = pkg
	}
	var names, gone []string
	for _, name := range asOf {
		if lookup(owners["ledger"], name) == nil {
			gone = append(gone, name+": sessionsAsOf bans it, but ledger declares no such name; "+sessionsAsOfFix)
			continue
		}
		names = append(names, name)
	}
	for _, owner := range digestsOwners {
		names = append(names, digestsOf(owners[owner])...)
	}
	problems := sourcecheck.Check(t, root, module, digestRule(module, names, structsOf(owners, names)), dirs, sourcecheck.Allowance{
		Entries: allowed, List: "digestsWired", Fix: wiredFix,
	})
	return append(problems, gone...)
}

func digestsOf(pkg *types.Package) []string {
	var names []string
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		if strings.HasPrefix(name, "Digest") {
			names = append(names, pkg.Name()+"."+name)
		}
		if typ, ok := obj.(*types.TypeName); ok {
			names = append(names, methodsOf(pkg, typ)...)
		}
	}
	return names
}

func methodsOf(pkg *types.Package, typ *types.TypeName) []string {
	named, ok := typ.Type().(*types.Named)
	if !ok {
		return nil
	}
	var names []string
	for method := range named.Methods() {
		if method.Exported() && strings.HasPrefix(method.Name(), "Digest") {
			names = append(names, pkg.Name()+"."+typ.Name()+"."+method.Name())
		}
	}
	return names
}

func structsOf(owners map[string]*types.Package, names []string) []string {
	var structs []string
	for _, name := range names {
		pkg, _, _ := strings.Cut(name, ".")
		if typ, ok := lookup(owners[pkg], name).(*types.TypeName); ok {
			if _, isStruct := typ.Type().Underlying().(*types.Struct); isStruct {
				structs = append(structs, name)
			}
		}
	}
	return structs
}

func digestRule(module string, names, structs []string) sourcecheck.Rule {
	used := make(map[string]sourcecheck.Ban, len(names))
	for _, name := range names {
		used[name] = sourcecheck.Ban{Says: name + " is a digest's; " + digestFix}
	}
	return sourcecheck.Rule{
		Names:  sourcecheck.NamesIn(module),
		Fields: structs,
		Read:   func(field string) string { return field + " reads a digest's fields; " + digestFix },
		Used:   used,
	}
}
