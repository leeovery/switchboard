package dashboard

import (
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

type projectsPart int

const (
	listedName projectsPart = iota
	listedLive
	listedSessions
	listedWorth
	listedBar
	listedRequests
	listedLast
)

const (
	projectNameLeast = 10
	projectBarLeast  = 8
)

const (
	requestsLeave = iota + 1
	lastLeaves
	nameNarrows
)

var (
	projectHeads = map[projectsPart]string{
		listedName: "project", listedLive: "live", listedSessions: "sessions", listedWorth: "worth", listedRequests: "requests", listedLast: "last",
	}
	noDirectory      = "no directory"
	temporaryFolders = "temporary folders"
	allProjects      = "all projects"
	projectsOut      = []outForm{{noun: "project", gap: " · ", inks: keyedOut}, {gap: " · ", inks: keyedOut}}
)

type projectColumn struct {
	part     projectsPart
	x, width int
}

type projectsList struct {
	rows    []views.ProjectRow
	chosen  int
	all     views.ProjectTotals
	columns []projectColumn
	lit     bool
	shown   int
	first   int
	width   int
	look    Look
	now     time.Time
	dial    views.Dial
	unkept  views.UnkeptDays
}

type listedProject struct {
	named  line
	totals views.ProjectTotals
	row    *views.ProjectRow
}

func projectsListOf(f Frame, rows int, lit bool, now time.Time) projectsList {
	s := f.Projects
	l := projectsList{rows: s.rows(), chosen: s.chosenAt(), lit: lit, width: f.Width, look: f.Look, now: now, dial: f.Dial}
	if s.Page != nil {
		l.all, l.unkept = s.Page.All, s.Page.Unkept
	}
	l.columns = l.columnsOf(f.Width)
	scrolling := projectsScrolling(len(l.rows), rows)
	l.shown, l.first = scrolling.Page, scrolling.revealing(s.ListScroll, l.chosen)
	return l
}

func (l projectsList) listed() []listedProject {
	listed := make([]listedProject, len(l.rows))
	for i := range l.rows {
		listed[i] = listedProject{named: projectNamed(l.rows[i]), totals: l.rows[i].ProjectTotals, row: &l.rows[i]}
	}
	return listed
}

func (l projectsList) every() listedProject {
	return listedProject{named: line{{allProjects, strongInk}}, totals: l.all}
}

func projectsScrolling(n, rows int) Scrolling {
	page := min(rows, n)
	if page < n {
		page = max(page-1, 1)
	}
	return Scrolling{Most: n - page, Page: page}
}

// No width comes from the rows in view, so the columns hold still as the list
// scrolls.
func (l projectsList) columnsOf(width int) []projectColumn {
	listed := append(l.listed(), l.every())
	widest := func(p projectsPart) int {
		cells := ansi.StringWidth(projectHeads[p])
		for _, lp := range listed {
			cells = max(cells, l.says(p, lp).width())
		}
		return cells
	}
	kinds := l.parts()
	parts := make([]flex.Part, len(kinds))
	for i, p := range kinds {
		w := widest(p)
		parts[i] = flex.Part{Least: w, Natural: w, Gap: listGap}
		switch p {
		case listedName:
			parts[i] = flex.Part{Least: projectNameLeast, Natural: w, Narrows: nameNarrows}
		case listedBar:
			parts[i] = flex.Part{Least: projectBarLeast, Grows: true, Gap: listGap}
		case listedRequests:
			parts[i].Leaves = requestsLeave
		case listedLast:
			parts[i].Leaves = lastLeaves
		}
	}
	spans, _ := flex.Lay(width-listFrom, parts...)
	return spannedColumns(spans, kinds, func(p projectsPart, x, width int) projectColumn { return projectColumn{part: p, x: x, width: width} })
}

func (l projectsList) parts() []projectsPart {
	if l.dial.Gone() {
		return []projectsPart{listedName, listedSessions, listedWorth, listedBar, listedRequests, listedLast}
	}
	return []projectsPart{listedName, listedLive, listedSessions, listedWorth, listedBar, listedRequests, listedLast}
}

func (l projectsList) end() int {
	last := l.columns[len(l.columns)-1]
	return last.x + last.width
}

// The heads, the lines, the rule and every project's row, as draw draws them.
func listTaken(lines int) int {
	return 1 + lines + 2
}

func (l projectsList) linesShown() int {
	if l.shown < len(l.rows) {
		return l.shown + 1
	}
	return l.shown
}

func (l projectsList) draw(c *canvas, y int) int {
	if len(l.rows) == 0 {
		for _, said := range listLines(nil, l.unkept, l.dial, l.now) {
			c.line(listFrom, y, said.said.fit(l.width-listFrom))
			y++
		}
		return y
	}
	for _, col := range l.columns {
		if head := projectHeads[col.part]; head != "" {
			l.cell(c, y, col, line{{head, dimInk}})
		}
	}
	listed := l.listed()
	for i := range l.shown {
		at := l.first + i
		l.row(c, y+1+i, listed[at], at == l.chosen)
	}
	y += 1 + l.shown
	if more := outOfView(l.first, len(l.rows)-l.first-l.shown, l.end()-listFrom, projectsOut...); more != nil {
		c.line(listFrom, y, more)
		y++
	}
	c.line(listFrom, y, line{{rule(l.end() - listFrom), borderInk}})
	every := l.every()
	for _, col := range l.columns {
		l.cell(c, y+1, col, l.says(col.part, every).fit(col.width))
	}
	return y + 2
}

func (l projectsList) row(c *canvas, y int, lp listedProject, chosen bool) {
	for _, col := range l.columns {
		if col.part == listedBar {
			l.bar(c, y, col, *lp.row)
			continue
		}
		l.cell(c, y, col, l.says(col.part, lp).fit(col.width))
	}
	if chosen {
		c.line(0, y, line{{"▸", keyInk}})
		chosenRow(c, 0, y, l.width, l.lit)
	}
}

func (l projectsList) bar(c *canvas, y int, col projectColumn, r views.ProjectRow) {
	amounts, hues := familyParts(r.ByFamily)
	eighthsBar(c, l.look, col.x, y, barUnits(amountOf(r.Worth), amountOf(l.rows[0].Worth), col.width*8), amounts, hues)
}

func (l projectsList) cell(c *canvas, y int, col projectColumn, said line) {
	switch col.part {
	case listedSessions, listedWorth, listedRequests:
		c.right(col.x+col.width, y, said)
	default:
		c.line(col.x, y, said)
	}
}

func (l projectsList) says(p projectsPart, lp listedProject) line {
	t := lp.totals
	switch p {
	case listedName:
		return lp.named
	case listedLive:
		if t.Live == 0 {
			return nil
		}
		return line{{"●", positiveInk}, {" " + prose.Grouped(t.Live), secondaryInk}}
	case listedSessions:
		return line{{prose.Grouped(t.Sessions), secondaryInk}}
	case listedWorth:
		return line{{t.Rounded(), titleInk}}
	case listedRequests:
		return line{{prose.Grouped(t.Requests), secondaryInk}}
	case listedLast:
		if lp.row != nil {
			return l.lastSays(*lp.row)
		}
	}
	return nil
}

func projectNamed(r views.ProjectRow) line {
	switch {
	case r.NoDirectory():
		return line{{noDirectory, dimInk}}
	case r.Temporary():
		return line{{temporaryFolders, dimInk}}
	}
	return line{{r.Name, titleInk}}
}

func (l projectsList) lastSays(r views.ProjectRow) line {
	switch {
	case r.Activity.Busy(l.now):
		return line{{"now", mutedInk}}
	case r.Last.IsZero():
		return nil
	}
	return line{{l.dial.TimeSaid(r.Last), mutedInk}}
}

func (l projectsList) targets(y, width int) []Target {
	targets := make([]Target, 0, l.shown)
	for i := range l.shown {
		targets = append(targets, Target{Y: y + 1 + i, Width: width, On: OnProject, Project: l.rows[l.first+i].Path})
	}
	return slices.Clip(targets)
}
