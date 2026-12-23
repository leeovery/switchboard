package capture

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
)

const (
	byWindow  = "by window"
	byAccount = "by account"
)

var usageWidths = []int{52, 73, 108, 138, 160, 216}

func TestTheAccountsUSAGEShowsNeverFallAsTheTerminalGrows(t *testing.T) {
	for _, f := range sweptFixtures(t) {
		t.Run(f.Name, func(t *testing.T) {
			t.Parallel()
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			if viewOf(t, m, f.Size) != "Overview" {
				t.Skip("not the Overview")
			}
			names := accountNames(f)
			for _, turned := range []bool{false, true} {
				g, by := m, groupedBy(f, turned)
				if turned {
					g = deliver(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
				}
				for _, width := range usageWidths {
					var was []string
					for height := 10; height <= 60; height++ {
						is := usageRows(plainRows(g, width, height)[:height])
						if n, shown := usageShown(is, names), usageShown(was, names); n < shown {
							t.Errorf("%s at %s, USAGE shows %d accounts, fewer than the %d a row shorter", by, sizeName(watch.Size{Width: width, Height: height}), n, shown)
						}
						was = is
					}
				}
			}
		})
	}
}

func groupedBy(f Fixture, turned bool) string {
	presses := 0
	for _, k := range f.keys {
		if k.Text == "b" {
			presses++
		}
	}
	if (presses%2 == 1) != turned {
		return byAccount
	}
	return byWindow
}

var sectionHeading = regexp.MustCompile(`^(ROUTING|SESSIONS|COMING UP|LATELY)( |$)`)

func usageRows(rows []string) []string {
	at := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, "USAGE ") })
	if at < 0 {
		return nil
	}
	rows = rows[at+1:]
	if end := slices.IndexFunc(rows, sectionHeading.MatchString); end >= 0 {
		rows = rows[:end]
	}
	return rows
}

func usageShown(rows, names []string) int {
	var shown []string
	for _, row := range rows {
		m := named.FindStringSubmatch(row)
		if m == nil {
			continue
		}
		if i := slices.IndexFunc(names, func(name string) bool { return leadsWith(m[1], name) }); i >= 0 && !slices.Contains(shown, names[i]) {
			shown = append(shown, names[i])
		}
	}
	return len(shown)
}

var scrolledPast = regexp.MustCompile(`^\s*[▲▼] \d+ more`)

func TestTheRowsUSAGEShowsStayShownAsTheTerminalGrows(t *testing.T) {
	for _, name := range []string{"overview-default-160", "overview-sessions-216", "overview-by-account-160", "overview-ten-accounts-160"} {
		f := fixture(t, name)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			for _, turned := range []bool{false, true} {
				g, by := m, groupedBy(f, turned)
				if turned {
					g = deliver(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
				}
				for _, width := range []int{73, 86, 108, 138, 160} {
					var was []string
					for height := 12; height <= 40; height++ {
						is := usageShowing(usageRows(plainRows(g, width, height)[:height]))
						for _, row := range missing(was, is) {
							t.Errorf("%s at %s, USAGE no longer shows %q, shown a row shorter", by, sizeName(watch.Size{Width: width, Height: height}), row)
						}
						was = is
					}
				}
			}
		})
	}
}

func usageShowing(rows []string) []string {
	var shown []string
	for _, row := range rows {
		if row = strings.TrimRight(row, " "); row != "" && !scrolledPast.MatchString(row) {
			shown = append(shown, row)
		}
	}
	return shown
}

func missing(was, is []string) []string {
	left := slices.Clone(is)
	var gone []string
	for _, row := range was {
		if i := slices.Index(left, row); i >= 0 {
			left = slices.Delete(left, i, i+1)
		} else {
			gone = append(gone, row)
		}
	}
	return gone
}
