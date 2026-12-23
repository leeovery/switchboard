package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func (m Model) openLogPanel() (Model, tea.Cmd) {
	m.log.panel, m.log.built.panel = m.log.page.Panel(), nil
	return m.cover(logPanelOpen), nil
}

func (m Model) logPanelKey(key string) (tea.Model, tea.Cmd) {
	p := m.log.panel
	switch key {
	case "left":
		p = p.Sided(-1)
	case "right":
		p = p.Sided(1)
	case "up":
		p = p.Moved(-1)
	case "down":
		p = p.Moved(1)
	case "space":
		p = p.Ticked()
	case "enter":
		return m.appliedLogPanel()
	case "esc":
		return m.uncover()
	case "/":
		closed, cmd := m.uncover()
		found, find := closed.openLogFind()
		return found, tea.Batch(cmd, find)
	}
	m.log.panel = p
	return m, nil
}

func (m Model) clickedLogPanel(x, y int) Model {
	f, _, _ := m.screen(m.now())
	if p, ok := m.log.panel.Clicked(f, x, y); ok {
		m.log.panel = p
	}
	return m
}

// Only the columns are kept for the next watch, not the filters, so the Log always
// opens on everything.
func (m Model) appliedLogPanel() (Model, tea.Cmd) {
	was := m.log.page.Columns
	m.log.page = m.log.page.Applied(m.log.panel)
	if kept := m.log.page.Columns; kept != was {
		m = m.keepPrefs("the Log's columns", func(prefs *theme.Prefs) { prefs.Log = kept.Kept() }, "columns", kept.Count())
	}
	return m.uncover()
}

func (m Model) builtLogPanel(mo status.Moment) Model {
	if m.open != logPanelOpen {
		return m
	}
	now, p := mo.Now, m.log.panel
	if basis := m.panelBasis(p, now); !m.log.built.panel.same(basis) {
		p, m.log.built.panel = m.panelFigures(p, now), &basis
	}
	p.Moment = mo
	m.log.panel = p
	return m
}

func (m Model) panelFigures(p dashboard.LogPanel, now time.Time) dashboard.LogPanel {
	src := views.LogSessionSources{
		Read: m.log.read, Held: m.held, Ticked: p.TickedSessions(), Found: m.foundSessions(), Running: m.sessions, Unlisted: !m.answering(), Stream: m.logStream(now),
		Projects: m.cfg.Projects, Now: now,
	}
	if p.Of == dashboard.LogEvents {
		p.Events = views.LogEvents(m.logEventSources(p.Shows, nil, now)).Today
		src.Events = p.Events.Sessions
	} else {
		p.Lines = m.requestsThrough(p.Filter, now).Count(views.Today(now).Date)
		src.Lines = p.Lines.Sessions
	}
	p.Sessions, p.Now = views.LogSessions(src), now
	return p
}

// Tabling today's lines alone is exact even while other days are being read again,
// as today is always held whole.
func (m Model) requestsThrough(filter views.LogFilter, now time.Time) views.LogTable {
	if filter.Equal(m.log.lines.Filter()) {
		return m.log.page.Requests
	}
	src := m.logSources(filter, now)
	src.From = views.Today(now).Start
	return views.LogRows(src)
}

func (m Model) logPanel(time.Time) dashboard.Opened {
	return m.log.panel
}
