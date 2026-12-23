package dashboard

import (
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
)

// A blank row, the heading, the heads and three lines.
const sessionsLeast = 1 + 1 + 1 + 3

const (
	listBeforeLeaving = 5
	listLeast         = 2
)

type projectsLaid struct {
	f        Frame
	top      int
	list     projectsList
	project  *projectDrawn
	numbers  []line
	sessions projectSessions
	most     pageMost
}

// pageMost is the most rows any project of the page takes. Projects gives way
// against it, so nothing moves as the choice does.
type pageMost struct{ numbers, versions, accounts int }

type projectsGiving struct{ list, kept, chart int }

func (f Frame) projectsLaying(doc status.Document, now time.Time) projectsLaid {
	l := projectsLaid{f: f, top: f.top()}
	lit := !f.Projects.InSessions
	p := f.Projects.Project
	if p == nil {
		l.list = projectsListOf(f, l.listFitting(l.listThird(), 0), lit, now)
		return l
	}
	m := f.Moment(doc, now)
	d := projectDrawnOf(f, m, now, *p)
	l.project, l.numbers = &d, projectNumbers(p.ProjectRow, f.Width)
	l.most = l.mostOf()
	g := l.given()
	l.list = projectsListOf(f, g.list, lit, now)
	l.project.kept, l.project.chart = g.kept, g.chart
	l.sessions = projectSessionsOf(sessionWords{m: m, now: now, glyphs: nerdFont(f.NerdFont)}, p, f.Dial, f.Projects.Measured, f.Width)
	at := l.sessionsAt()
	l.sessions = l.sessions.within(at, l.top+f.viewRows()-at)
	l.sessions.scroll = f.Scroll
	if f.Projects.InSessions {
		l.sessions.lit = f.Projects.Selection()
	}
	return l
}

func (l projectsLaid) listThird() int {
	n := len(l.f.Projects.rows())
	return max(min(n, l.f.viewRows()/3), min(n, listLeast))
}

func (l projectsLaid) listFitting(rows, under int) int {
	spans, _ := flex.Lay(l.f.viewRows(),
		flex.Part{Least: min(len(l.f.Projects.rows()), listLeast), Natural: rows},
		flex.Part{Least: listTaken(0) + under, Natural: listTaken(0) + under},
	)
	return spans[0].Size
}

func (l projectsLaid) mostOf() pageMost {
	most := pageMost{numbers: len(l.numbers), versions: len(l.project.page.ByModel), accounts: len(l.project.page.OnAccounts)}
	if page := l.f.Projects.Page; page != nil {
		most.versions, most.accounts = max(most.versions, page.Most.Versions), max(most.accounts, page.Most.Accounts)
	}
	for _, r := range l.f.Projects.rows() {
		most.numbers = max(most.numbers, len(projectNumbers(r, l.f.Width)))
	}
	return most
}

// given falls back, every section gone, to a list that gives way to two rows
// so that SESSIONS keeps its least.
func (l projectsLaid) given() projectsGiving {
	third := l.listThird()
	for _, g := range projectsGivingWay(third, min(third, listBeforeLeaving)) {
		if l.fits(g) {
			return l.roomiest(g)
		}
	}
	return projectsGiving{list: l.listFitting(third, 1+1+l.most.numbers+sessionsLeast), chart: worthRowsLeast}
}

func projectsGivingWay(third, least int) []projectsGiving {
	var way []projectsGiving
	for chart := worthRows; chart >= worthRowsLeast; chart-- {
		way = append(way, projectsGiving{list: third, kept: projectSections, chart: chart})
	}
	for list := third - 1; list >= least; list-- {
		way = append(way, projectsGiving{list: list, kept: projectSections, chart: worthRowsLeast})
	}
	for kept := projectSections - 1; kept > 0; kept-- {
		way = append(way, projectsGiving{list: least, kept: kept, chart: worthRowsLeast})
	}
	return way
}

func (l projectsLaid) fits(g projectsGiving) bool {
	_, fits := flex.Lay(l.f.viewRows(),
		flex.Part{Least: l.aboveOf(g.list, l.most.numbers)}, flex.Part{Least: l.mostHeight(g), Gap: 1}, flex.Part{Least: sessionsLeast})
	return fits
}

func (l projectsLaid) mostHeight(g projectsGiving) int {
	d := l.project.squeezed(g.chart)
	return d.lain(d.heightsOf(l.most.versions, l.most.accounts), g.kept)
}

func (l projectsLaid) roomiest(g projectsGiving) projectsGiving {
	h := l.mostHeight(g)
	for g.chart < worthRows && l.mostHeight(projectsGiving{list: g.list, kept: g.kept, chart: g.chart + 1}) == h {
		g.chart++
	}
	return g
}

func (l projectsLaid) above() int {
	return l.aboveOf(l.list.linesShown(), len(l.numbers))
}

func (l projectsLaid) aboveOf(lines, numbers int) int {
	return listTaken(lines) + 1 + 1 + numbers
}

func (l projectsLaid) sessionsAt() int {
	at := l.top + l.above()
	if l.project.kept > 0 {
		at += 1 + l.project.height(l.project.kept)
	}
	return at + 1
}

func (l projectsLaid) draw(c *canvas) {
	y := l.list.draw(c, l.top)
	if l.project == nil {
		return
	}
	y++
	l.project.head(c, y)
	for i, n := range l.numbers {
		c.line(0, y+1+i, n)
	}
	if l.project.kept > 0 {
		l.project.sections(c, y+1+len(l.numbers)+1)
	}
	l.sessions.draw(c)
}

func (l projectsLaid) scrolling(offset int) Scrolling {
	if l.project == nil {
		return Scrolling{}
	}
	return l.sessions.paged().scrolling(offset)
}

func (l projectsLaid) scrolls() (x, y, width, rows int) {
	if l.project == nil {
		return 0, l.top, l.f.Width, l.f.viewRows()
	}
	return 0, l.sessions.top + 2, l.f.Width, l.sessions.rows - 2
}

func (l projectsLaid) chooses() (x, y, width, rows int) {
	return 0, l.top + 1, l.f.Width, l.list.linesShown()
}

func (l projectsLaid) targets() []Target {
	targets := l.list.targets(l.top, l.f.Width)
	if l.project != nil {
		targets = append(targets, l.sessions.targets()...)
	}
	return targets
}

func (f Frame) projects(c *canvas, doc status.Document, now time.Time) {
	if f.Projects.Page != nil {
		f.projectsLaying(doc, now).draw(c)
	}
}

func (f Frame) ProjectsListScroll(doc status.Document, now time.Time) int {
	return f.projectsLaying(doc, now).list.first
}

func (f Frame) ProjectsSessionsScroll(doc status.Document, now time.Time, id string) int {
	l := f.projectsLaying(doc, now)
	if l.project == nil {
		return f.Scroll
	}
	return l.sessions.paged().revealing(f.Scroll, l.sessions.lineOf(id))
}

// Only a step scrolls by stepRevealing: a scroll or a click keeps SESSIONS
// where it was.
func (f Frame) ProjectsSessionsStepScroll(doc status.Document, now time.Time, id string) int {
	l := f.projectsLaying(doc, now)
	if l.project == nil {
		return f.Scroll
	}
	return l.sessions.stepRevealing(l.sessions.paged(), f.Scroll, l.sessions.lineOf(id))
}
