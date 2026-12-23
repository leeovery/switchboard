package capture

import (
	"fmt"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// Enough more projects that Projects' list runs well past its rows.
const moreProjects = 29

func moreProjectsLines(now time.Time) []ledger.Line {
	var lines []ledger.Line
	for n := 1; n <= moreProjects; n++ {
		p := sessionPlan{
			id: fmt.Sprintf("%04xc0de-5e1f-4c2d-9a3b-%012x", n, n), dir: fmt.Sprintf("~/Code/repo-%02d", n),
			start: clockAt(now, 0, 8, n, 0), turns: turnsFrom([][2]int{{0, 10 + n}}, n), stays: []stay{{"work", 0}},
		}
		lines = append(lines, p.lines()...)
	}
	return lines
}

func (a accountWorlds) manyProjects() accountWorld {
	return a.kept("manyProjects", func() accountWorld {
		w := a.scene()
		w.lines = func(now time.Time) []ledger.Line {
			lines := slices.Concat(sessionsLines(now), moreProjectsLines(now))
			slices.SortStableFunc(lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) })
			return lines
		}
		return w
	})
}
