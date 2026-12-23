package capture

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/status"
)

var boardWidths = []int{52, 73, 100, 108, 138, 160, 230}

func boardHeights() []int {
	var heights []int
	for h := 8; h <= 60; h++ {
		if h <= 30 || h%2 == 0 {
			heights = append(heights, h)
		}
	}
	return heights
}

var boardWorlds = []string{
	"sessions-switchboard-160", "sessions-switchboard-long-names-108x44", "sessions-ten-accounts-160",
	"sessions-moved-160", "sessions-pinned-160", "sessions-refused-160", "sessions-one-account-160",
	"sessions-switchboard-mixed-160", "page-sessions-short",
}

func TestWhatTheSwitchboardShowsNeverFallsAsTheTerminalGrows(t *testing.T) {
	for _, name := range boardWorlds {
		f := fixture(t, name)
		t.Run(f.Name, func(t *testing.T) {
			t.Parallel()
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			if view := viewOf(t, m, f.Size); view != "Sessions Switchboard" {
				t.Fatalf("draws %s, want the Switchboard", view)
			}
			names, ids := accountNames(f), shownIDs(f)
			for _, width := range boardWidths {
				t.Run(strconv.Itoa(width), func(t *testing.T) {
					t.Parallel()
					was := boardSaid{}
					for _, height := range boardHeights() {
						size := watch.Size{Width: width, Height: height}
						is := boardSaidIn(fluidAt(m, size).body(), names, ids)
						if is.fewer(was) {
							t.Errorf("at %s, the Switchboard shows %+v, fewer than the %+v shorter", sizeName(size), is, was)
						}
						was = is
					}
				})
			}
		})
	}
}

type boardSaid struct {
	accounts, sessions, rows int
}

func (s boardSaid) fewer(was boardSaid) bool {
	return s.accounts < was.accounts || s.sessions < was.sessions || s.rows < was.rows
}

func shownIDs(f Fixture) []string {
	ids := make([]string, len(f.router.sessions))
	for i, s := range f.router.sessions {
		ids[i] = status.ShownID(s.ID)
	}
	return ids
}

var accountNamed = regexp.MustCompile(`(?:^|[○◉] )`)

func boardSaidIn(rows, names, ids []string) boardSaid {
	var said boardSaid
	for _, row := range rows {
		if strings.TrimSpace(row) != "" && !outLine.MatchString(row) {
			said.rows++
		}
	}
	for _, name := range names {
		if slices.ContainsFunc(rows, func(row string) bool { return namesAccount(row, name) }) {
			said.accounts++
		}
	}
	for _, id := range ids {
		if slices.ContainsFunc(rows, func(row string) bool { return slices.Contains(strings.Fields(row), id) }) {
			said.sessions++
		}
	}
	return said
}

func namesAccount(row, name string) bool {
	for _, at := range accountNamed.FindAllStringIndex(row, -1) {
		if leadsWith(row[at[1]:], name) {
			return true
		}
	}
	return false
}
