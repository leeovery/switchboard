package dashboard

import (
	"slices"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	worthLead  = "worth  "
	worthApart = " · "
	// The blank row over what the worth went on.
	worthOver = 1
)

// Each keeps its place even while the period has none of it, so the rows below never move.
var worthAlways = []views.WorthKind{views.WorthOfCacheReads, views.WorthOfCacheWrites, views.WorthOfOutput, views.WorthOfInput}

// Web searches come and go with their share, so they're named only where they never take a row more.
func worthPlaced(width int) []views.WorthKind {
	every := append(slices.Clone(worthAlways), views.WorthOfWebSearches)
	if len(worthFolded(every, width)) == 1 {
		return every
	}
	return worthAlways
}

func (t tokensTable) worthRows(b tokensBlock) []line {
	if !b.total {
		return nil
	}
	return worthWentOn(b.period.ByKind, b.period.SoFar, t.width)
}

func worthWentOn(kinds []views.KindWorth, lit bool, width int) []line {
	placed := worthPlaced(width)
	named := slices.DeleteFunc(slices.Clone(kinds), func(k views.KindWorth) bool {
		return k.Share == nil || !slices.Contains(placed, k.Kind) || k.Kind == views.WorthOfWebSearches && prose.WholePercent(*k.Share) < 1
	})
	if len(named) == 0 {
		return nil
	}
	var rows []line
	lead := span{worthLead, dimInk}
	for _, row := range worthFolded(placed, width) {
		var said [][]part
		for _, k := range named {
			if slices.Contains(row, k.Kind) {
				said = append(said, worthKindSaid(k, lit))
			}
		}
		parts := joinedParts(span{worthApart, faintInk}, said...)
		rows = append(rows, fitParts(width, append([]part{wordsPart(line{lead})}, parts...)...))
		lead = spaces(ansi.StringWidth(worthLead))
	}
	return rows
}

// Folded with every share at its widest, so where it folds is the width's to say, never the shares'.
func worthFolded(kinds []views.WorthKind, width int) [][]views.WorthKind {
	var rows [][]views.WorthKind
	room := 0
	for _, k := range kinds {
		cells := ansi.StringWidth(worthKindNamed(k)+" ") + widestShare
		if apart := ansi.StringWidth(worthApart) + cells; len(rows) > 0 && apart <= room {
			rows[len(rows)-1] = append(rows[len(rows)-1], k)
			room -= apart
			continue
		}
		rows = append(rows, []views.WorthKind{k})
		room = width - ansi.StringWidth(worthLead) - cells
	}
	return rows
}

func worthKindSaid(k views.KindWorth, lit bool) []part {
	said := shareParts(k.Share, secondaryInk)
	if lit {
		for i := range said {
			said[i].number = Number{Kind: NumberPeriod, Of: "tokens worth of " + string(k.Kind)}
		}
	}
	return append([]part{wordsIn(worthKindNamed(k.Kind)+" ", mutedInk)}, said...)
}

func worthKindNamed(k views.WorthKind) string {
	return prose.WorthKind(string(k))
}
