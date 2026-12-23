package watch

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/theme"
)

// The tab kept may be one that only an older or a later switchboard has.
func opening(kept dashboard.View) dashboard.View {
	if slices.Contains(dashboard.Views(), kept) {
		return kept
	}
	return dashboard.Overview
}

// What acts on what's shown reads shownView, not view, which is the tab under a
// session's page.
func (m Model) shownView() dashboard.View {
	if m.session != nil {
		return dashboard.SessionPage
	}
	return m.view
}

func (m Model) turn(by int) (tea.Model, tea.Cmd) {
	tabs := dashboard.Views()
	i := slices.Index(tabs, m.view) + by
	return m.showTab(tabs[(i%len(tabs)+len(tabs))%len(tabs)]), nil
}

// A session's page is closed even if the tab is the one shown.
func (m Model) showTab(tab dashboard.View) Model {
	m = m.closeSession()
	if tab == m.view {
		return m
	}
	m.view, m.scroll = tab, 0
	return m.keepPrefs("the view shown", func(p *theme.Prefs) { p.Tab = string(tab) }, "view", tab)
}

func (m Model) toggle(section dashboard.Section) Model {
	m.sections = m.sections.Toggled(section)
	names := m.sections.Names()
	return m.keepPrefs("the sections shown", func(p *theme.Prefs) { p.Sections = names }, "sections", strings.Join(names, ","))
}

func (m Model) toggleGraphs(section dashboard.GraphsSection) Model {
	m.graphs = m.graphs.Toggled(section)
	names := m.graphs.Names()
	return m.keepPrefs("Trends' sections shown", func(p *theme.Prefs) { p.GraphsTab.Sections = names }, "sections", strings.Join(names, ","))
}

// Kept as the watch opens, as the tab the preferences named is gone.
func (m Model) keepGraphsShown() Model {
	names := m.graphs.Names()
	return m.keepPrefs("Trends and its sections shown", func(p *theme.Prefs) {
		p.Tab, p.GraphsTab.Sections = string(dashboard.Graphs), names
	}, "view", dashboard.Graphs, "sections", strings.Join(names, ","))
}

func (m Model) regroup() Model {
	if m.by == dashboard.ByAccount {
		m.by = dashboard.ByWindow
	} else {
		m.by = dashboard.ByAccount
	}
	layout := string(layoutOf(m.by))
	return m.keepPrefs("how the windows are grouped", func(p *theme.Prefs) { p.By = layout }, "by", layout)
}

func layoutOf(by dashboard.By) config.Layout {
	if by == dashboard.ByAccount {
		return config.ByAccount
	}
	return config.ByWindow
}
