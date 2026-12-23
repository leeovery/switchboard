package capture

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// resumed has the router list f41a in 9c2e's place, so it lists six sessions,
// as the status line counts.
func (a accountWorlds) resumed() accountWorld {
	return a.kept("resumed", func() accountWorld { return resumedOf(a.auto()) })
}

func (a accountWorlds) resumedFable() accountWorld {
	return a.kept("resumedFable", func() accountWorld { return resumedOf(a.fable()) })
}

func resumedOf(w accountWorld) accountWorld {
	w.routed, w.lines = routedResumed, resumedLines
	return w
}

func resumedLines(now time.Time) []ledger.Line {
	lines := slices.Concat(sessionsLines(now), resumedPlan(now).lines())
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) })
	return lines
}
