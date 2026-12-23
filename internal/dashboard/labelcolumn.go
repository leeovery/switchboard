package dashboard

import (
	"cmp"
	"slices"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// Every view takes its columns of names from here. A name's marks and the column's gap are counted
// beside its label, never in it.
const (
	labelLeast = 8
	labelMost  = 24
)

const marksApart = 1

// So every column's marks end marksApart before what follows, wherever its names start.
func markedCells(column, from int) int {
	return column - from - marksApart
}

func labelsLeast(natural int) int {
	return min(labelLeast, natural)
}

func nameLeast() int {
	return labelLeast
}

func labelColumn(widest int) flex.Part {
	return namesColumn(0, columnName{label: widest})
}

type columnName struct {
	label, beside int
}

func namesColumn(gap int, names ...columnName) flex.Part {
	p := flex.Part{Least: gap, Natural: gap, Most: gap}
	for _, n := range names {
		p.Least = max(p.Least, gap+n.beside+labelsLeast(n.label))
		p.Natural = max(p.Natural, gap+n.beside+min(n.label, labelMost))
		p.Most = max(p.Most, gap+n.beside+labelMost)
	}
	return p
}

func accountsColumn(gap int, names []accountName) flex.Part {
	column := make([]columnName, len(names))
	for i, n := range names {
		column[i] = columnName{label: ansi.StringWidth(n.label), beside: n.cells(0)}
	}
	return namesColumn(gap, column...)
}

// A record may name an account no longer configured, so never fewer than labelLeast.
func recordedNatural(natural int) int {
	return max(natural, labelLeast)
}

// No Most, unlike recordedAccounts: the natural may be a move's two names and the arrow between.
func recordedNames(natural int) flex.Part {
	natural = recordedNatural(natural)
	return flex.Part{Least: labelsLeast(natural), Natural: natural}
}

func recordedAccounts(gap int, names []accountName) flex.Part {
	column := make([]columnName, len(names))
	for i, n := range names {
		column[i] = columnName{label: recordedNatural(ansi.StringWidth(n.label)), beside: n.cells(0)}
	}
	return namesColumn(gap, column...)
}

func labelCut(fits func(cut int) bool) int {
	for cut := labelMost; cut > labelLeast; cut-- {
		if fits(cut) {
			return cut
		}
	}
	return labelLeast
}

func widestNamed(names []string) int {
	widest := 0
	for _, n := range names {
		widest = max(widest, labelColumnCells(n))
	}
	return widest
}

func accountNames(accounts []status.AccountNow) []string {
	names := make([]string, len(accounts))
	for i, a := range accounts {
		names[i] = name(a)
	}
	return names
}

func labelColumnCells(name string) int {
	return min(ansi.StringWidth(name), labelMost)
}

func asLabelled(name string) string {
	return prose.Cut(name, labelColumnCells(name))
}

// Never past labelMost, however many cells it's given, so it's cut as the rest of its column is.
func labelledIn(name string, cells int) string {
	return prose.Cut(name, min(cells, labelColumnCells(name)))
}

func labelsCells(m status.Moment) []int {
	names := accountNames(m.Accounts)
	cells := make([]int, len(names))
	for i, n := range names {
		cells[i] = labelColumnCells(n)
	}
	return slices.SortedFunc(slices.Values(cells), func(a, b int) int { return cmp.Compare(b, a) })
}

func widestLabel(m status.Moment) int {
	return widestNamed(accountNames(m.Accounts))
}
