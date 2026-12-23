package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

// A read that lands sooner never draws that it's loading, so nothing flashes.
const LoadingAfter = 150 * time.Millisecond

type waiting struct {
	view dashboard.View
	// Zero while the tab waits on nothing.
	since time.Time
}

// Carries nothing: it wakes the watch so the heading can say it's loading.
type loadingMsg struct{}

type pageLoadingMsg struct {
	asked int
	id    string
}

// A tab waits while it has nothing to draw, not while a read runs, so a read a
// step of the dial overtook doesn't count. The Log and the List wait from when
// they first show, as their first read may have to wait for another to land.
// Graphs waits on Runway's live tail, never on a span Runway stepped back to.
func (m Model) awaiting() bool {
	switch m.shownView() {
	case dashboard.Overview:
		return m.sections.Has(dashboard.SectionSessions) && m.listAwaited()
	case dashboard.Accounts:
		return m.cfg.Ledger != nil && m.accounts.page == nil || m.pastLatelyAwaited() || m.detailShown() && len(m.accounts.running) > 0 && m.listAwaited()
	case dashboard.Projects:
		return m.cfg.Ledger != nil && m.projects.shown.Page == nil || m.listAwaited()
	case dashboard.Sessions:
		return m.listAwaited() || m.listShown() && m.cfg.Ledger != nil && m.sessionsTab.shown.Log == nil
	case dashboard.Runway:
		return m.runwayTab.reading
	case dashboard.Graphs:
		return m.graphsReadsHistory() && m.runwayTab.reading && m.runwayTab.readingLive ||
			m.trendsDaysWanted() && m.past.reading
	case dashboard.Log:
		return m.log.reading || m.cfg.Ledger != nil && !m.log.opened
	}
	return false
}

func (m Model) listAwaited() bool {
	return m.cfg.Ledger != nil && !m.sessionsTab.listed
}

func (m Model) waited(now time.Time) (Model, tea.Cmd) {
	shown := m.shownView()
	switch {
	case !m.awaiting():
		m.waiting = waiting{}
	case m.waiting.since.IsZero() || m.waiting.view != shown:
		m.waiting = waiting{view: shown, since: now}
		return m, m.after(LoadingAfter, loadingMsg{})
	}
	return m, nil
}

func (m Model) loading(now time.Time) bool {
	return !m.waiting.since.IsZero() && m.waiting.view == m.shownView() && !now.Before(m.waiting.since.Add(LoadingAfter))
}

// Nothing if the read has landed, the page was dropped, or another was asked for
// since.
func (m Model) pageLoading(msg pageLoadingMsg) Model {
	if msg.asked != m.opening || m.arrived >= msg.asked {
		return m
	}
	m.session = &sessionShown{id: msg.id, shown: dashboard.SessionShown{Page: views.AskedPage(msg.id, m.sessions, m.cfg.Projects), Home: m.cfg.Home, Loading: true}}
	return m
}
