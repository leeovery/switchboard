package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
)

const wheelRows = dashboard.WheelRows

type scrollStep struct {
	rows, pages int
}

func scrollKey(key string) (scrollStep, bool) {
	rows, pages, ok := dashboard.ScrollKey(key)
	return scrollStep{rows: rows, pages: pages}, ok
}

func wheelTurn(button tea.MouseButton) (int, bool) {
	switch button {
	case tea.MouseWheelDown:
		return 1, true
	case tea.MouseWheelUp:
		return -1, true
	}
	return 0, false
}

func (by scrollStep) from(at int, s dashboard.Scrolling) int {
	return s.ScrolledTo(at, by.rows, by.pages)
}

// The wheel moves a choice, not content, only over Projects' list and in the themes. macOS
// already has content follow the fingers, so only those turns read which way the Mac
// scrolls.
func (m Model) wheeled(msg tea.MouseWheelMsg) Model {
	way, ok := wheelTurn(msg.Button)
	if !ok {
		return m
	}
	switch m.open {
	case helpOpen:
		m.help.scroll = m.wheeledCard(m.help.scroll, way, msg)
	case logCardOpen:
		m.log.card.scroll = m.wheeledCard(m.log.card.scroll, way, msg)
	case turnCardOpen:
		return m.turnCardScrolled(m.wheeledCard(m.session.card.scroll, way, msg))
	case themesOpen:
		return m.wheeledThemes(way)
	case nothingOpen:
		f, at := m.onScreen()
		switch f.Under(m.doc, at, msg.X, msg.Y) {
		case dashboard.UnderView:
			return m.scrollView(notch(f, m.doc, at, way))
		case dashboard.UnderProjectsList:
			return m.projectsWheeled(m.cfg.Scrolling.Fingers(way))
		}
	}
	return m
}

func (m Model) wheeledCard(scroll, way int, msg tea.MouseWheelMsg) int {
	if f, doc, at := m.screen(m.now()); f.Under(doc, at, msg.X, msg.Y) == dashboard.UnderCard {
		return scrollStep{rows: way * wheelRows}.from(scroll, f.CardScrolling())
	}
	return scroll
}

// notch is a thing at a time if the view scrolls by things, such as Runway's accounts.
func notch(f dashboard.Frame, doc status.Document, at time.Time, way int) scrollStep {
	if f.ScrollsRows(doc, at) {
		return scrollStep{rows: way * wheelRows}
	}
	return scrollStep{rows: way}
}

// A scroll that moves nothing keeps the Overview's layout. It still brings an offset
// past the end back to the end, so it doesn't return once the view can go further.
func (m Model) scrollView(by scrollStep) Model {
	switch m.shownView() {
	case dashboard.SessionPage:
		return m.scrollSession(by)
	case dashboard.Log:
		return m.scrollLog(by)
	}
	s := m.scrolling()
	to := by.from(m.scroll, s)
	if to == min(m.scroll, s.Most) {
		m.scroll = to
		return m
	}
	m = m.acting()
	m.scroll = to
	return m
}

func (m Model) scrolling() dashboard.Scrolling {
	f, at := m.onScreen()
	return f.Scrolling(m.doc, at)
}

// Update's page, so its sections aren't built again. It has no key line, and isn't
// there on a blank screen.
func (m Model) onScreen() (dashboard.Frame, time.Time) {
	if m.shown.page != nil {
		return *m.shown.page, m.shown.at
	}
	now := m.now()
	return m.frame(now), now
}
