package prose_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// These tests fail a package that words a plain value itself. A printer is judged by its operands'
// static types, so a value boxed in an any or spread as args... passes unseen, as does String on a
// value lost to a stubbed package.

var tellingPackages = []string{
	"internal/accounts",
	"internal/cli",
	"internal/dashboard",
	"internal/dashboard/watch",
	"internal/notify",
	"internal/router",
	"internal/setup",
	"internal/setup/screen",
	"internal/status",
	"internal/views",
}

const prosePackage = "internal/prose"

var wordingAllowed = []string{
	// Cells cut, not words: drawn rows the picker and the capture harness lay over.
	"internal/capture/live.go:live.keycaps",
	"internal/dashboard/picker.go:Picker.Over",
	// An error's text quotes the config's price as it gives it.
	"internal/config/prices.go:checkPrice",
	// A name, not a span: a window is called "5-hour".
	"internal/status/moment.go:NameOfWindow",
	// The wire's: the router parses each with time.ParseDuration.
	"internal/router/client.go:Client.History",
	"internal/router/client.go:Client.Refresh",
}

var (
	// A date is how days are filed and keyed, and RFC 3339 stamps the wire.
	keys       = []string{time.DateOnly, time.RFC3339}
	plainTypes = []string{"time.Duration", "float32", "float64"}
	// Errorf's text is an error's, so it isn't one.
	printers = []string{
		"fmt.Append", "fmt.Appendf", "fmt.Appendln",
		"fmt.Fprint", "fmt.Fprintf", "fmt.Fprintln",
		"fmt.Print", "fmt.Printf", "fmt.Println",
		"fmt.Sprint", "fmt.Sprintf", "fmt.Sprintln",
	}
	floatWorders = []string{"strconv.AppendFloat", "strconv.FormatFloat"}
	cutters      = []string{"github.com/charmbracelet/x/ansi.Truncate", "github.com/charmbracelet/x/ansi.TruncateLeft"}
	goWorders    = []string{"(time.Duration).String", "(time.Time).String"}
)

const money = "/internal/ledger.Picodollars"

const (
	layoutFix  = "word it with prose's times, adding the form there where prose has none"
	operandFix = "word it with prose's spans or figures, or with Picodollars' own methods"
	floatFix   = "word it with prose's figures"
	cutFix     = "cut it with prose.Cut, CutShort or CutFront"
	goFix      = "word it with prose's spans or times"
	allowedFix = "remove it from wordingAllowed in internal/prose/guard_test.go"
)

func layoutSays(name string) string {
	return name + " words a time by a layout of its own; " + layoutFix
}

func operandSays(name string) string {
	return name + " is given a span, a float or money to word; " + operandFix
}

func floatSays(name string) string {
	return name + " words a float; " + floatFix
}

func cutSays(name string) string {
	return name + " cuts text short; " + cutFix
}

func goSays(name string) string {
	return name + " words a span or a time as Go does; " + goFix
}

func TestPlainValuesAreWordedByProseAlone(t *testing.T) {
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, wordingBreaches(t, root, sourcecheck.ModulePath(t, root), wordingAllowed))
}

func wordingBreaches(t *testing.T, root, module string, allowed []string) []string {
	t.Helper()
	dirs := slices.DeleteFunc(sourcecheck.Packages(t, root), func(dir string) bool { return dir == prosePackage })
	return sourcecheck.Check(t, root, module, wordingRule(module), dirs, sourcecheck.Allowance{
		Entries: allowed, List: "wordingAllowed", Fix: allowedFix,
	})
}

func wordingRule(module string) sourcecheck.Rule {
	calls := map[string]sourcecheck.CallBan{
		"(time.Time).Format":       layoutBan("(time.Time).Format", 0),
		"(time.Time).AppendFormat": layoutBan("(time.Time).AppendFormat", 1),
	}
	operand := sourcecheck.OperandOf(append(slices.Clone(plainTypes), module+money)...)
	for _, name := range printers {
		calls[name] = sourcecheck.CallBan{Says: operandSays(name), In: tellingPackages, Breaks: operand}
	}
	for _, name := range floatWorders {
		calls[name] = sourcecheck.CallBan{Says: floatSays(name)}
	}
	for _, name := range cutters {
		calls[name] = sourcecheck.CallBan{Says: cutSays(name)}
	}
	for _, name := range goWorders {
		calls[name] = sourcecheck.CallBan{Says: goSays(name), In: tellingPackages, Seen: true}
	}
	return sourcecheck.Rule{Names: sourcecheck.NamesIn(module), Calls: calls}
}

func layoutBan(name string, arg int) sourcecheck.CallBan {
	return sourcecheck.CallBan{Says: layoutSays(name), In: tellingPackages, Breaks: sourcecheck.ConstantOtherThan(arg, keys...)}
}

func TestTheWordingGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, wordingFixture)
	got := wordingBreaches(t, root, "example.com/fixture", []string{
		"internal/dashboard/allowed.go:fit",
		"internal/dashboard/allowed.go:kept",
	})
	want := []string{
		"internal/config/config.go:10: " + floatSays("strconv.FormatFloat"),
		"internal/dashboard/times.go:7: " + layoutSays("(time.Time).Format"),
		"internal/dashboard/times.go:8: " + layoutSays("(time.Time).AppendFormat"),
		"internal/dashboard/times.go:12: " + goSays("(time.Time).String"),
		"internal/dashboard/values.go:14: " + operandSays("fmt.Fprintf"),
		"internal/dashboard/values.go:16: " + operandSays("fmt.Sprintf"),
		"internal/dashboard/values.go:17: " + operandSays("fmt.Sprint"),
		"internal/dashboard/values.go:18: " + operandSays("fmt.Appendf"),
		"internal/dashboard/values.go:21: " + floatSays("strconv.FormatFloat"),
		"internal/dashboard/values.go:22: " + floatSays("strconv.AppendFloat"),
		"internal/dashboard/values.go:23: " + cutSays("github.com/charmbracelet/x/ansi.Truncate"),
		"internal/dashboard/values.go:24: " + cutSays("github.com/charmbracelet/x/ansi.TruncateLeft"),
		"internal/dashboard/values.go:25: " + operandSays("fmt.Sprint"),
		"internal/dashboard/values.go:26: " + goSays("(time.Duration).String"),
		"internal/dashboard/allowed.go:kept: wordingAllowed allows it, but it keeps the rule; " + allowedFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var wordingFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/ledger/ledger.go": `package ledger

type Picodollars int64

func (p Picodollars) Dollars() string { return "" }
`,
	"internal/prose/prose.go": `package prose

import (
	"strconv"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func Words(now time.Time, f float64, text string) string {
	return now.Format("15:04") + strconv.FormatFloat(f, 'f', 1, 64) + ansi.Truncate(text, 4, "")
}
`,
	"internal/dashboard/times.go": `package dashboard

import "time"

func times(now time.Time, layout string) []any {
	return []any{
		now.Format("15:04"),
		now.AppendFormat(nil, "Mon 2 Jan"),
		now.Format(time.DateOnly),
		now.Format(time.RFC3339),
		now.Format(layout),
		now.String(),
	}
}
`,
	"internal/dashboard/values.go": `package dashboard

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/charmbracelet/x/ansi"
	"example.com/fixture/internal/ledger"
)

func values(w io.Writer, took time.Duration, share float32, rate float64, worth ledger.Picodollars, n int) []any {
	fmt.Fprintf(w, "%.0f%%", share)
	return []any{
		fmt.Sprintf("took %v", took),
		fmt.Sprint(rate),
		fmt.Appendf(nil, "%d", worth),
		fmt.Sprintf("%d for %s", n, worth.Dollars()),
		fmt.Errorf("took %v", took),
		strconv.FormatFloat(rate, 'f', 1, 64),
		strconv.AppendFloat(nil, rate, 'f', 1, 64),
		ansi.Truncate("text", 2, ""),
		ansi.TruncateLeft("text", 2, ""),
		fmt.Sprint,
		took.String(),
	}
}
`,
	"internal/dashboard/allowed.go": `package dashboard

import "github.com/charmbracelet/x/ansi"

func fit(text string) string { return ansi.Truncate(text, 4, "") }

func kept(text string) string { return text }
`,
	"internal/dashboard/dashboard_test.go": `package dashboard

import "fmt"

func tested(rate float64) string { return fmt.Sprint(rate) }
`,
	"internal/config/config.go": `package config

import (
	"fmt"
	"strconv"
	"time"
)

func said(now time.Time, took time.Duration, price float64) []any {
	return []any{now.Format("15:04"), fmt.Sprint(took), strconv.FormatFloat(price, 'g', -1, 64), took.String(), now.String()}
}
`,
}
