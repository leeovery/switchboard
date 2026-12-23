package watch

import (
	"github.com/leeovery/switchboard/internal/ledger"
)

// The traces have no mark of their own, so they count the lines of every read of the
// tail, whoever it was for. They count a request once, so lines given again change
// nothing.
func (m Model) traced(lines []ledger.Held) Model {
	m.traces = m.traces.Read(lines, m.now())
	return m
}
