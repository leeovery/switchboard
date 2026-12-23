package capture

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/views"
)

var compareCutsWorlds = []string{"accounts-compare-month-160", "accounts-compare-plan-unknown-160", "accounts-compare-ten-160"}

func TestCompareDrawnWideCutsNoFigure(t *testing.T) {
	t.Parallel()
	for _, name := range compareCutsWorlds {
		for period := range comparePeriods {
			t.Run(fmt.Sprintf("%s, period %d", name, period), func(t *testing.T) {
				t.Parallel()
				m := compareOver(t, name, period)
				for width := 40; width <= 220; width++ {
					rows := plainRows(m, width, tallest)
					if !slices.ContainsFunc(rows, headsAllAccounts) {
						continue
					}
					groups := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "ACTIVITY") })
					if groups < 0 {
						t.Fatalf("period %d at %d columns: no ACTIVITY in\n%s", period, width, strings.Join(rows, "\n"))
					}
					for _, row := range rows[groups:] {
						if strings.Contains(row, "…") {
							t.Errorf("period %d at %d columns, a figure is cut:\n%s", period, width, row)
						}
					}
				}
			})
		}
	}
}

var comparePeriods = len(views.Lengths())

func compareOver(t *testing.T, name string, period int) watch.Model {
	t.Helper()
	f := fixture(t, name)
	m := withNothingOver(t, f.settle(f.Size), f.Size)
	for range comparePeriods - 1 {
		m = deliver(m, keysOf("-")[0])
	}
	for range period {
		m = deliver(m, keysOf("+")[0])
	}
	return m
}

var turnedCutsWorlds = []string{
	"accounts-phone-compare-52", "accounts-compare-160", "accounts-compare-month-160",
	"accounts-compare-plan-unknown-160", "accounts-compare-ten-160", "accounts-compare-bad-hour-160",
	"accounts-compare-token-160",
}

var turnedShare = regexp.MustCompile(`…( \d+%)$`)

// This week's peak reads as "34%…", so far, which is no cut.
var turnedSoFar = regexp.MustCompile(`(\d+%)…`)

// Every row of turned Compare shows at this height.
const turnedTall = 260

func TestCompareTurnedCutsNoFigure(t *testing.T) {
	t.Parallel()
	for _, name := range turnedCutsWorlds {
		for period := range comparePeriods {
			t.Run(fmt.Sprintf("%s, period %d", name, period), func(t *testing.T) {
				t.Parallel()
				m := compareOver(t, name, period)
				width := 40
				for ; ; width++ {
					rows := plainRows(m, width, turnedTall)
					if slices.ContainsFunc(rows, headsAllAccounts) {
						break
					}
					for _, cut := range turnedCuts(t, rows) {
						t.Errorf("period %d at %d columns, a figure is cut:\n%s", period, width, cut)
					}
				}
				if width == 40 {
					t.Fatalf("period %d: Compare is wide at 40 columns, never turned", period)
				}
			})
		}
	}
}

func turnedCuts(t *testing.T, rows []string) []string {
	t.Helper()
	index := func(prefix string) int {
		i := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, prefix) })
		if i < 0 {
			t.Fatalf("no %s in\n%s", prefix, strings.Join(rows, "\n"))
		}
		return i
	}
	week, byModel, activity, value := index("WEEK USED"), index("BY MODEL"), index("ACTIVITY"), index("VALUE")
	accounts := slices.IndexFunc(rows[activity:], func(row string) bool { return strings.TrimSpace(row) == "" }) - 1
	at := strings.Index(rows[activity], "reqs")
	var cut []string
	for y := week; y <= value+accounts; y++ {
		past := strings.TrimRight(ansi.Cut(rows[y], at, ansi.StringWidth(rows[y])), " ")
		if y > byModel && y < activity {
			past = turnedSoFar.ReplaceAllString(turnedShare.ReplaceAllString(past, "$1"), "$1")
		}
		if strings.Contains(past, "…") {
			cut = append(cut, rows[y])
		}
	}
	return cut
}

func headsAllAccounts(row string) bool {
	return strings.HasSuffix(strings.TrimRight(row, " "), "all accounts")
}
