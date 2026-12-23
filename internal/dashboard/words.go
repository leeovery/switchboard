package dashboard

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

const noSessionsRunning = "no sessions running"

const nothingRecorded = "nothing recorded yet"

func name(a status.AccountNow) string {
	return labelled(a.Label, a.ID)
}

func labelled(label, id string) string {
	return prose.Clean(prose.LabelOr(label, id))
}

func modelNamed(id string) string {
	return ledger.ShortModelID(id)
}

func named(m status.Moment, id string) string {
	return prose.Clean(m.Named(id).Label)
}

func namedSaid(w status.Words, m status.Moment) string {
	var b strings.Builder
	for _, p := range w {
		if p.Kind == status.PartAccount {
			b.WriteString(asLabelled(named(m, p.Text)))
			continue
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

func names(m status.Moment, ids []string) string {
	listed := make([]string, len(ids))
	for i, id := range ids {
		listed[i] = named(m, id)
	}
	return prose.List(listed)
}

func place(m status.Moment, id string) int {
	a, _ := m.Account(id)
	return a.Place
}

func either(names []string, k, between ink) line {
	var l line
	for i, n := range names {
		if joiner := prose.Joiner(i, len(names), prose.Or); joiner != "" {
			l = append(l, span{joiner, between})
		}
		l = append(l, span{n, k})
	}
	return l
}

func because(what, why string) string {
	if why = prose.Clean(why); why == "" {
		return what
	}
	return what + ": " + why
}

const (
	moveArrow      = " → "
	moveArrowTight = "→"
)

func moveNames(from, to string, cells int, k ink) line {
	if cells < ansi.StringWidth(prose.Ellipsis+moveArrow+prose.Ellipsis) {
		return line{{strings.TrimSpace(moveArrow), mutedInk}, {labelledIn(to, cells-1), k}}.fit(cells)
	}
	f, t := movedCells(labelColumnCells(from), labelColumnCells(to), cells-ansi.StringWidth(moveArrow))
	return line{{labelledIn(from, f), k}, {moveArrow, mutedInk}, {labelledIn(to, t), k}}
}

func movedCells(from, to, room int) (int, int) {
	switch {
	case from+to <= room:
		return from, to
	case from > to && room-to >= to:
		return room - to, to
	case to > from && room-from >= from:
		return from, room - from
	}
	return room / 2, room - room/2
}
