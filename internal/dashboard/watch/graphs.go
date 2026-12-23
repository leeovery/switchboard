package watch

import (
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

func (m Model) graphsHoursWanted() bool {
	return m.shownView() == dashboard.Graphs && m.graphs.Has(dashboard.GraphsWhen)
}

// Taken from the last 12 months, never the days read back further. It's moved to
// now, so its four weeks move on at midnight before the new day is read. nil if
// Graphs doesn't want it or the days aren't read yet.
func (m Model) graphsHours() *views.HoursPage {
	if !m.graphsHoursWanted() || !m.past.last.held() {
		return nil
	}
	return new(m.past.last.past.Since(nil, m.now()).Hours())
}

func (m Model) graphsShown() dashboard.GraphsShown {
	t, p := m.graphsTab, m.trends
	return dashboard.GraphsShown{
		Sections: m.graphs, Accounts: m.cfg.Accounts, Lanes: t.shown, Hours: t.hours, Pool: t.pool, Spans: t.spans,
		Split: p.split, Year: p.year, Days: p.days, Read: m.past.last.held(),
	}
}
