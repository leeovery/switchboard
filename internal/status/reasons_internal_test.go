package status

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// Stand for what varies, as the reference writes them.
const (
	placedID     = "<id>"
	placedWhy    = "<why>"
	placedIdle   = "<idle>"
	placedShare  = "<n>%"
	placedReason = "<reason>"
)

func reasonForms() []string {
	return []string{
		ReasonNew, ReasonPinned, ReasonPoolPin, ReasonGlobalPin, ReasonMovedByPin, ReasonSticky, ReasonBound,
		ReasonUnsessioned, ReasonNoRoom, ReasonClient, ReasonBack, ReasonTokenLeftPool,
		ReasonMovedOff + placedID + " " + placedWhy,
		ReasonPinYields + placedID + " " + placedWhy,
		ReasonRescored + placedIdle + rescoredIdle,
		ReasonCompacted + placedID + compactedResets + placedShare + compactedLeft,
		PassingOver(placedReason, placedID),
	}
}

var whys = []string{WhyLimit, WhyRefused, WhyNewToken, WhyTokenless, WhyLeftPool, WhyReserve, WhyReadRefused, WhySubscriptionEnded, WhyReadTokenRefused, WhyNoRoom}

// Reasons are stored for years and read back, so one reworded in the code or
// the reference fails here.
func TestTheReasonsAreTheOnesTheReferenceFixes(t *testing.T) {
	reference := readReference(t)
	tests := []struct {
		heading string
		want    []string
	}{
		{heading: "## The reasons", want: reasonForms()},
		{heading: "## The whys", want: whys},
	}
	for _, tt := range tests {
		t.Run(tt.heading, func(t *testing.T) {
			listed := firstCells(t, reference, tt.heading)
			if !sameSet(listed, tt.want) {
				t.Errorf("docs/reference/reasons.md's %q lists\n%q\nwant the code's\n%q", tt.heading, listed, tt.want)
			}
		})
	}
}

func TestTheIdleSpansTheReferenceGivesAreTheOnesIdledFiles(t *testing.T) {
	reference := readReference(t)
	rescored := ReasonRescored + placedIdle + rescoredIdle
	for _, span := range []string{idled(132 * time.Hour), idled(144 * time.Hour), idled(4*time.Hour + 57*time.Minute), idled(7 * time.Minute), idled(0)} {
		if !strings.Contains(rowOf(reference, rescored), "`"+span+"`") {
			t.Errorf("docs/reference/reasons.md's row of %q doesn't give %q as an <idle>", rescored, span)
		}
	}
}

func TestEveryReasonAndWhyStatusDeclaresIsOneTheReferenceFixes(t *testing.T) {
	reference := readReference(t)
	reasons, whysListed := firstCells(t, reference, "## The reasons"), firstCells(t, reference, "## The whys")
	l, _ := reasonsLoader(t)
	for name, value := range declaredFrozen(t, l) {
		switch {
		case strings.HasPrefix(name, whyPrefix) && !slices.Contains(whysListed, value):
			t.Errorf("status declares %s, %q, which docs/reference/reasons.md's whys don't list", name, value)
		case strings.HasPrefix(name, reasonPrefix) && !slices.ContainsFunc(reasons, startedBy(value)):
			t.Errorf("status declares %s, %q, which docs/reference/reasons.md's reasons don't list", name, value)
		}
	}
}

// Words of the router's own would escape the reference and its guard.
func TestTheRouterGivesNoReasonNorWhyButStatussOwn(t *testing.T) {
	l, module := reasonsLoader(t)
	frozen := slices.Collect(maps.Values(declaredFrozen(t, l)))
	rule := sourcecheck.Rule{Names: sourcecheck.NamesIn(module), Node: func(n ast.Node, _ *types.Info) string {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return ""
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil || !slices.ContainsFunc(frozen, opens(text)) {
			return ""
		}
		return fmt.Sprintf("%q is a reason or a why of status's own: give it through its constant", text)
	}}
	sourcecheck.ReportEach(t, l.Check(rule, []string{routerDir}, sourcecheck.Allowance{
		Entries: routerPhrasesAllowed, List: "routerPhrasesAllowed",
		Fix: "remove it from the list, as the router's words no longer say any reason or why",
	}))
}

// The log's "pinned" is a reason's word without being one.
var routerPhrasesAllowed = []string{"internal/router/control.go:Router.pinTo"}

const (
	statusDir    = "internal/status"
	routerDir    = "internal/router"
	reasonPrefix = "Reason"
	whyPrefix    = "Why"
)

func reasonsLoader(t *testing.T) (l *sourcecheck.Loader, module string) {
	t.Helper()
	root := sourcecheck.ModuleRoot(t)
	module = sourcecheck.ModulePath(t, root)
	return sourcecheck.NewLoader(t, root, module, []string{statusDir, routerDir}), module
}

func declaredFrozen(t *testing.T, l *sourcecheck.Loader) map[string]string {
	t.Helper()
	scope := l.Load(statusDir)[0].Pkg.Scope()
	frozen := make(map[string]string)
	for _, name := range scope.Names() {
		c, ok := scope.Lookup(name).(*types.Const)
		if ok && (strings.HasPrefix(name, reasonPrefix) || strings.HasPrefix(name, whyPrefix)) && c.Val().Kind() == constant.String {
			frozen[name] = constant.StringVal(c.Val())
		}
	}
	return frozen
}

// A reason ending in a space opens one with a tail, so it only has to start the
// form.
func startedBy(reason string) func(form string) bool {
	opener := strings.HasSuffix(reason, " ")
	return func(form string) bool {
		return form == reason || opener && strings.HasPrefix(form, reason)
	}
}

func opens(text string) func(frozen string) bool {
	return func(frozen string) bool {
		return text == frozen || strings.HasSuffix(frozen, " ") && strings.HasPrefix(text, frozen)
	}
}

func readReference(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(sourcecheck.ModuleRoot(t), "docs", "reference", "reasons.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func firstCells(t *testing.T, doc, heading string) []string {
	t.Helper()
	_, under, ok := strings.Cut(doc, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("docs/reference/reasons.md has no heading %q", heading)
	}
	var cells []string
	for line := range strings.Lines(under) {
		if strings.HasPrefix(line, "#") {
			break
		}
		if code, ok := strings.CutPrefix(line, "| `"); ok {
			cell, _, _ := strings.Cut(code, "` |")
			cells = append(cells, cell)
		}
	}
	return cells
}

func rowOf(doc, code string) string {
	for line := range strings.Lines(doc) {
		if strings.HasPrefix(line, "| `"+code+"` |") {
			return line
		}
	}
	return ""
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}
