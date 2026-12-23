package cli

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
)

func TestEveryPageKeysSaidOfIsOneTheHelpNames(t *testing.T) {
	var pages []string
	for _, p := range watch.EveryPagesKeys() {
		pages = append(pages, p.Page)
	}
	for page := range keysSaid {
		if !slices.Contains(pages, page) {
			t.Errorf("keys are said of %q, which isn't among the pages the help names, %q", page, pages)
		}
	}
}

func TestTheHelpsKeysFitTheirColumns(t *testing.T) {
	for l := range strings.SplitSeq(dashboardKeys(), "\n") {
		if n := utf8.RuneCountInString(l); n > keysColumns {
			t.Errorf("%q is %d columns, want %d at most", l, n, keysColumns)
		}
	}
}
