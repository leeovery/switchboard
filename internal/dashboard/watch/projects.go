package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

type projectsTab struct {
	shown dashboard.ProjectsShown
	// The user has chosen a project. Till then the top row counts as chosen.
	chose     bool
	pageOf    periodBuiltOf
	projectOf projectOf
	// pages and projects count the builds of each page.
	pages    int
	projects int
	// Where the user was when the page was let go to await a read, nil if it
	// wasn't.
	left *projectsPlace
}

type projectsPlace struct {
	inSessions         bool
	listScroll, scroll int
}

type projectOf struct {
	page   int
	chosen string
}

func runningOf(list views.SessionList) []runningKey {
	return listingKeys(list, func(s views.ListedSession) bool { return s.Running })
}

// A request starting or ending builds nothing: projectsLive tells it on the page
// as it is.
func (m Model) projectsBuilt(msg tea.Msg) Model {
	if _, frame := msg.(frameMsg); frame || m.view != dashboard.Projects {
		return m
	}
	now := m.now()
	if !m.daysReady(now) {
		return m.projectsWaiting(now)
	}
	if !m.hoursReady(now) {
		return m.projectsAwaited()
	}
	list := m.held.List(m.listLive(now, m.traffic.stream(now)))
	built := m.projectsRebuilt(now, list)
	if built == nil {
		m = m.projectsLive(list)
	}
	return m.projectsShown(now, built)
}

type projectsBuild struct {
	page views.ProjectsPage
	of   periodBuiltOf
}

func (m Model) projectsRebuilt(now time.Time, list views.SessionList) *projectsBuild {
	of := m.daysBuiltOf(now, runningOf(list))
	if m.projects.shown.Page != nil && m.projects.pageOf.same(of) {
		return nil
	}
	return &projectsBuild{page: m.joinedDays().Projects(m.periodInput(now, list)), of: of}
}

// What was measured of the sessions ended stays good, as Live never changes their
// words.
func (m Model) projectsLive(list views.SessionList) Model {
	s := &m.projects.shown
	page, changed := s.Page.Live(list)
	if !changed {
		return m
	}
	s.Page = &page
	if s.Project != nil {
		project := page.ProjectLive(*s.Project)
		s.Project, s.Measured = &project, s.Measured.Of(&project)
	}
	return m
}

// Whether the selection was in view is asked before the new page is built, and
// it's scrolled back into view after.
func (m Model) projectsShown(now time.Time, built *projectsBuild) Model {
	t := m.projects
	if built == nil && t.projectOf == (projectOf{page: t.pages, chosen: t.chosenIn(*t.shown.Page)}) {
		return m
	}
	sighted := m.selectionShows(now)
	m, returned := m.projectsReturned()
	sighted = sighted || returned
	if built != nil {
		m.projects.shown.Page, m.projects.pageOf = &built.page, built.of
		m.projects.pages++
	}
	m = m.chosenBuilt(now)
	f := m.frame(now)
	m.scroll = min(m.scroll, f.Scrolling(m.doc, now).Most)
	if sighted && m.projects.shown.InSessions {
		f.Scroll = m.scroll
		m.scroll = f.ProjectsSessionsScroll(m.doc, now, m.projects.shown.Selection())
	}
	return m
}

func (m Model) projectsWaiting(now time.Time) Model {
	m, kept := m.daysWaited(now, m.projects.shown.Page != nil, m.projects.pageOf.period)
	if kept {
		return m.projectsShown(now, nil)
	}
	return m.projectsAwaited()
}

func (m Model) projectsAwaited() Model {
	s := &m.projects.shown
	if s.Page == nil {
		return m
	}
	m.projects.left = &projectsPlace{inSessions: s.InSessions, listScroll: s.ListScroll, scroll: m.scroll}
	s.Page, s.Project, s.InSessions, s.ListScroll = nil, nil, false, 0
	m.scroll = 0
	return m
}

func (m Model) projectsReturned() (Model, bool) {
	left := m.projects.left
	if left == nil {
		return m, false
	}
	m.projects.left = nil
	m.projects.shown.InSessions, m.projects.shown.ListScroll, m.scroll = left.inSessions, left.listScroll, left.scroll
	return m, left.inSessions
}

func (m Model) chosenBuilt(now time.Time) Model {
	t := m.projects
	if chosen := t.chosenIn(*t.shown.Page); chosen != t.shown.Chosen {
		t.chose, t.shown.Chosen, t.shown.InSessions, t.shown.Selected = false, chosen, false, ""
		m.scroll = 0
	}
	if chosen := (projectOf{page: t.pages, chosen: t.shown.Chosen}); t.projectOf != chosen {
		t.shown.Project, t.projectOf = nil, chosen
		if p, ok := t.shown.Page.Project(chosen.chosen); ok {
			t.shown.Project, t.shown.Measured = &p, dashboard.MeasureSessions(&p, m.moment(now), now, m.dial(now))
		}
		t.projects++
	}
	t.shown.InSessions = t.shown.InSessions && t.shown.Project != nil && len(t.shown.Project.Sessions) > 0
	m.projects = t
	return m
}

func (m Model) selectionShows(now time.Time) bool {
	s := m.projects.shown
	return s.InSessions && s.Project != nil && m.frame(now).ProjectsSessionsScroll(m.doc, now, s.Selection()) == m.scroll
}

func (t projectsTab) chosenIn(page views.ProjectsPage) string {
	if t.chose && slices.ContainsFunc(page.Rows, func(r views.ProjectRow) bool { return r.Path == t.shown.Chosen }) {
		return t.shown.Chosen
	}
	if len(page.Rows) == 0 {
		return ""
	}
	return page.Rows[0].Path
}

var projectsSteps = map[string]int{"left": -1, "right": 1, "up": -1, "down": 1}

func (m Model) projectsKey(key string) (Model, tea.Cmd, bool) {
	if m.shownView() != dashboard.Projects {
		return m, nil, false
	}
	if stepped, ok := m.periodStepped(key); ok {
		return stepped, nil, true
	}
	s, by := m.projects.shown, projectsSteps[key]
	var next dashboard.ProjectsShown
	var changed, chose bool
	switch key {
	case "up", "down":
		next, changed = s.Choosing(by)
		chose = true
	case "left", "right":
		next, changed = s.Moved(by)
	case "enter":
		if !s.Opens() {
			return m, nil, true
		}
		opened, cmd := m.openSession(s.Selection())
		return opened, cmd, true
	default:
		return m, nil, false
	}
	if changed {
		m = m.showProjects(next)
	}
	if chose && m.projects.shown.InSessions {
		now := m.now()
		// It scrolls even if the selection stood at an end and didn't move.
		m.scroll = m.frame(now).ProjectsSessionsStepScroll(m.doc, now, m.projects.shown.Selection())
	}
	return m, nil, true
}

func (m Model) showProjects(s dashboard.ProjectsShown) Model {
	if s.Chosen != m.projects.shown.Chosen {
		m.scroll = 0
	}
	m.projects.chose = true
	m.projects.shown = s
	m = m.projectsBuilt(nil)
	now := m.now()
	f := m.frame(now)
	m.projects.shown.ListScroll = f.ProjectsListScroll(m.doc, now)
	if m.projects.shown.InSessions {
		m.scroll = f.ProjectsSessionsScroll(m.doc, now, m.projects.shown.Selection())
	}
	return m
}

func (m Model) projectsWheeled(way int) Model {
	next, changed := m.projects.shown.Wheeled(way)
	if !changed {
		return m
	}
	return m.acting().showProjects(next)
}

func (m Model) projectsClick(t dashboard.Target) (tea.Model, tea.Cmd, bool) {
	if m.shownView() != dashboard.Projects {
		return m, nil, false
	}
	s := m.projects.shown
	switch t.On {
	case dashboard.OnProject:
		return m.acting().showProjects(s.ChosenOn(t.Project)), nil, true
	case dashboard.OnSession:
		if s.InSessions && t.Session == s.Selection() {
			opened, cmd := m.openSession(t.Session)
			return opened, cmd, true
		}
		return m.acting().showProjects(s.SelectedOn(t.Session)), nil, true
	}
	return m, nil, false
}

func (m Model) projectsListings(dial views.Dial) []keyListing {
	shown := m.shownView() == dashboard.Projects
	s := m.projects.shown
	list, sessions := shown && !s.InSessions, shown && s.InSessions
	return slices.Concat([]keyListing{
		{Key: dashboard.Key{Key: "↑↓", Does: "project"}, works: list, apart: true},
		{Key: dashboard.Key{Key: "→", Does: "its sessions"}, works: list && s.Project != nil && len(s.Project.Sessions) > 0, apart: true, phoneDoes: "sessions"},
		{Key: dashboard.Key{Key: "↑↓", Does: "session"}, works: sessions, apart: true},
		{Key: dashboard.Key{Key: "←", Does: "projects"}, works: sessions, apart: true},
		{Key: dashboard.Key{Key: "enter", Does: "its page", Off: !s.Opens()}, works: sessions, apart: true},
	}, dialListings(dial, shown))
}
