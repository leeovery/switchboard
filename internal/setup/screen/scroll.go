package screen

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
)

func (m Model) wheeled(msg tea.MouseWheelMsg) Model {
	if m.carded() {
		return m
	}
	switch msg.Button {
	case tea.MouseWheelDown:
		return m.scrolled(dashboard.WheelRows, 0)
	case tea.MouseWheelUp:
		return m.scrolled(-dashboard.WheelRows, 0)
	}
	return m
}

// With no rows shown, as below setup's least size, scroll is kept for a larger terminal.
func (m Model) scrolled(rows, pages int) Model {
	s := m.page().Scrolling(m.size.Width, m.size.Height)
	if s.Page == 0 {
		return m
	}
	m.scroll = s.ScrolledTo(m.scroll, rows, pages)
	return m
}
