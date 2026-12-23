package dashboard

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/views"
)

// ProjectsShown is Projects' state as the watch gives it. Selected "" is the
// first session, and Page and Project are nil till the days are read.
type ProjectsShown struct {
	Chosen     string
	ListScroll int
	InSessions bool
	Selected   string
	Page       *views.ProjectsPage
	Project    *views.ProjectPage
	Measured   SessionsMeasured
}

func (s ProjectsShown) heading(dial views.Dial) heading {
	return heading{name: strings.ToUpper(Projects.Title()), period: periodDial(dial)}
}

func (s ProjectsShown) rows() []views.ProjectRow {
	if s.Page == nil {
		return nil
	}
	return s.Page.Rows
}

func (s ProjectsShown) chosenAt() int {
	return slices.IndexFunc(s.rows(), func(r views.ProjectRow) bool { return r.Path == s.Chosen })
}

func (s ProjectsShown) sessions() []views.PeriodSession {
	if s.Project == nil {
		return nil
	}
	return s.Project.Sessions
}

// Selection is Selected where the chosen project has it, else its first
// session, else "".
func (s ProjectsShown) Selection() string {
	sessions := s.sessions()
	if i := slices.IndexFunc(sessions, func(p views.PeriodSession) bool { return p.Session == s.Selected }); i >= 0 {
		return s.Selected
	}
	if len(sessions) == 0 {
		return ""
	}
	return sessions[0].Session
}

func (s ProjectsShown) Opens() bool {
	return s.InSessions && s.Selection() != ""
}

// Choosing is ↑ or ↓ pressed, by -1 or 1. It reports false at an end.
func (s ProjectsShown) Choosing(by int) (ProjectsShown, bool) {
	if s.InSessions {
		sessions := s.sessions()
		at := slices.IndexFunc(sessions, func(p views.PeriodSession) bool { return p.Session == s.Selection() })
		if next := at + by; at >= 0 && next >= 0 && next < len(sessions) {
			s.Selected = sessions[next].Session
			return s, true
		}
		return s, false
	}
	rows := s.rows()
	if next := s.chosenAt() + by; next >= 0 && next < len(rows) {
		s.Chosen, s.Selected = rows[next].Path, ""
		return s, true
	}
	return s, false
}

// Moved is → or ← pressed, by 1 or -1, between the list and SESSIONS.
func (s ProjectsShown) Moved(by int) (ProjectsShown, bool) {
	into := by > 0
	if into == s.InSessions || into && len(s.sessions()) == 0 {
		return s, false
	}
	s.InSessions = into
	return s, true
}

// Wheeled is the wheel over the list, by -1 or 1. It takes ↑ and ↓ back to
// the list even at an end.
func (s ProjectsShown) Wheeled(by int) (ProjectsShown, bool) {
	listed := s
	listed.InSessions = false
	if next, ok := listed.Choosing(by); ok {
		return next, true
	}
	return listed, s.InSessions
}

func (s ProjectsShown) ChosenOn(path string) ProjectsShown {
	if path != s.Chosen {
		s.Chosen, s.Selected = path, ""
	}
	s.InSessions = false
	return s
}

func (s ProjectsShown) SelectedOn(id string) ProjectsShown {
	s.Selected, s.InSessions = id, true
	return s
}
