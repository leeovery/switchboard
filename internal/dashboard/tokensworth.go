package dashboard

import (
	"slices"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	worthLead    = "worth  "
	worthApart   = " · "
	worthLineGap = 1
)

// Named only while they come to a percent, and only where they never take a row more.
const worthOptional = views.WorthOfWebSearches

func worthPlaced(width int) []views.WorthKind {
	kinds := views.WorthKinds()
	if len(worthFolded(kinds, width)) == 1 {
		return kinds
	}
	return slices.DeleteFunc(kinds, func(k views.WorthKind) bool { return k == worthOptional })
}

func (t tokensTable) worthRows(b tokensBlock) []line {
	if !b.total {
		return nil
	}
	return worthWentOn(b.period.ByKind, b.period.SoFar, t.width)
}

// It takes as many rows whichever kinds the period has, each folded with its share at its widest, so
// the rows below never move as the figures change. The kinds it has close up, any spare row last.
func worthWentOn(kinds []views.KindWorth, lit bool, width int) []line {
	placed := worthPlaced(width)
	var named []views.WorthKind
	said := make(map[views.WorthKind][]part)
	for _, k := range kinds {
		if k.Share == nil || !slices.Contains(placed, k.Kind) || k.Kind == worthOptional && !views.AtLeastAPercent(k.Share) {
			continue
		}
		named = append(named, k.Kind)
		said[k.Kind] = worthKindSaid(k, lit)
	}
	if len(named) == 0 {
		return nil
	}
	rows := make([]line, len(worthFolded(placed, width)))
	lead := span{worthLead, dimInk}
	for i, row := range worthFolded(named, width) {
		groups := make([][]part, len(row))
		for j, k := range row {
			groups[j] = said[k]
		}
		rows[i] = fitParts(width, append([]part{wordsPart(line{lead})}, joinedParts(span{worthApart, faintInk}, groups...)...)...)
		lead = spaces(ansi.StringWidth(worthLead))
	}
	return rows
}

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
