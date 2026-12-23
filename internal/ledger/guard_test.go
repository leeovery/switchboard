package ledger_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// The follower's lines hold no JSON, so code reading it from one would read nothing.

// By path and function. The list only shrinks: each must still be there, and still read it.
var jsonAllowed = []string{
	// It passes lines through as they were filed.
	"internal/cli/requests.go:writeLines",
}

const heldJSONField = "ledger.Held.JSON"

const (
	jsonSays       = heldJSONField + " is the JSON a Reader's line was written as, which the follower's lines don't hold; read what the line reads as, or name the function in jsonAllowed in internal/ledger/guard_test.go, saying why it writes lines as the ledger holds them"
	jsonAllowedFix = "remove it from jsonAllowed in internal/ledger/guard_test.go"
)

func TestALinesJSONIsReadByTheVerbThatWritesItAlone(t *testing.T) {
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, jsonBreaches(t, root, sourcecheck.ModulePath(t, root), sourcecheck.Packages(t, root), jsonAllowed))
}

func TestTheJSONGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, jsonFixture)
	got := jsonBreaches(t, root, "example.com/fixture", sourcecheck.Packages(t, root), []string{
		"internal/cli/requests.go:writeLines",
		"internal/cli/requests.go:kept",
		"internal/cli/requests.go:gone",
	})
	want := []string{
		"internal/ledger/ledger.go:12: " + jsonSays,
		"internal/views/views.go:7: " + jsonSays,
		"internal/views/views.go:15: " + jsonSays,
		"internal/cli/requests.go:kept: jsonAllowed allows it, but it keeps the rule; " + jsonAllowedFix,
		"internal/cli/requests.go:gone: jsonAllowed allows it, but it's gone; " + jsonAllowedFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func jsonBreaches(t *testing.T, root, module string, dirs, allowed []string) []string {
	t.Helper()
	rule := sourcecheck.Rule{
		Names: sourcecheck.NamesIn(module),
		Used:  map[string]sourcecheck.Ban{heldJSONField: {Says: jsonSays}},
	}
	return sourcecheck.Check(t, root, module, rule, dirs, sourcecheck.Allowance{Entries: allowed, List: "jsonAllowed", Fix: jsonAllowedFix})
}

// views reads it from a line and through a type it's embedded in. The CLI has one function allowed,
// one allowed that reads none, and a test file.
var jsonFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/ledger/ledger.go": `package ledger

type Line struct{ Session string }

type Held struct {
	Line
	JSON []byte
}

func heldIn(data []byte) Held { return Held{JSON: data} }

func sized(h Held) int { return len(h.JSON) }
`,
	"internal/views/views.go": `package views

import "example.com/fixture/internal/ledger"

func read(lines []ledger.Held) (n int) {
	for _, h := range lines {
		n += len(h.JSON)
	}
	return n
}

type told struct{ ledger.Held }

func (t told) raw() []byte {
	return t.JSON
}

func session(h ledger.Held) string { return h.Session }
`,
	"internal/cli/requests.go": `package cli

import "example.com/fixture/internal/ledger"

func writeLines(lines []ledger.Held) (out []byte) {
	for _, h := range lines {
		out = append(out, h.JSON...)
	}
	return out
}

func kept(h ledger.Held) string { return h.Session }
`,
	"internal/cli/requests_test.go": `package cli

import "example.com/fixture/internal/ledger"

func tested(h ledger.Held) []byte { return h.JSON }
`,
}
