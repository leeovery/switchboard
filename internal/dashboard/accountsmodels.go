package dashboard

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

const versionsApart = "  "

func versionHues(versions []ledger.Version) []hue {
	hues := make([]hue, len(versions))
	for i, v := range versions {
		hues[i] = versionHue(v)
	}
	return hues
}

func shareAmounts(row views.AccountsRow, versions []ledger.Version) []ledger.Picodollars {
	amounts := make([]ledger.Picodollars, len(versions))
	for i, v := range versions {
		if s, ok := shareOf(row, v); ok {
			amounts[i] = amountOf(s.Worth)
		}
	}
	return amounts
}

// share is nil where it isn't known, and of is "" for all accounts.
type versionUsed struct {
	version ledger.Version
	share   *float64
	of      string
}

func versionsUsed(row views.AccountsRow, versions []ledger.Version) []versionUsed {
	var used []versionUsed
	for _, v := range versions {
		if s, ok := shareOf(row, v); ok {
			used = append(used, versionUsed{version: v, share: s.Share, of: row.Totals.Account})
		}
	}
	return used
}

func versionShares(used []versionUsed, width int) line {
	smallest := make([]int, len(used))
	for i := range smallest {
		smallest[i] = i
	}
	slices.SortStableFunc(smallest, func(a, b int) int { return cmp.Compare(shareSize(used[a].share), shareSize(used[b].share)) })
	for out := range len(used) + 1 {
		var kept []versionUsed
		for i, u := range used {
			if !slices.Contains(smallest[:out], i) {
				kept = append(kept, u)
			}
		}
		if parts := versionsNamed(kept, out); partsWidth(parts) <= width {
			return fitParts(width, parts...)
		}
	}
	return nil
}

func shareSize(share *float64) float64 {
	if share == nil {
		return -1
	}
	return *share
}

func versionsNamed(used []versionUsed, more int) []part {
	var parts []part
	for _, u := range used {
		if parts != nil {
			parts = append(parts, wordsIn(versionsApart, ink{}))
		}
		parts = append(parts, versionNamed(u, prose.Clean(u.version.Name))...)
	}
	if more > 0 {
		if parts != nil {
			parts = append(parts, wordsIn(versionsApart, ink{}))
		}
		parts = append(parts, wordsIn("+"+strconv.Itoa(more)+" more", dimInk))
	}
	return parts
}

// shown may be the name cut short, but the share's number is keyed by the
// version's own.
func versionNamed(u versionUsed, shown string) []part {
	named := line{{"●", versionHue(u.version).ink()}, {" " + shown + " ", secondaryInk}}
	return append([]part{wordsPart(named)}, periodNumbered(shareParts(u.share, secondaryInk), u.of, shareNamed(u.version))...)
}
