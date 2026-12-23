package dashboard

import (
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// Worth never leaves, as the list ranks by it.
const (
	modelGivesWay = iota + 1
	startedGivesWay
	requestsGiveWay
)

var projectColumns = []listPart{listSession, listOn, listModel, listState, listStarted, listRequests, listWorth}

type projectSessions struct {
	sessionsByDay
	top    int
	rows   int
	scroll int
}

// SessionsMeasured holds the column widths of a page's ended sessions, whose
// words hold still, so a frame measures only those running and not a long
// period's every session. It holds for the page it measured, by pointer. name is
// the widest name plain, marked with Nerd Font's marks.
type SessionsMeasured struct {
	of           *views.ProjectPage
	widest       []int
	name, marked int
}

func MeasureSessions(page *views.ProjectPage, m status.Moment, now time.Time, dial views.Dial) SessionsMeasured {
	words := sessionWords{m: m, now: now, gone: dial.Gone()}
	widest := make([]int, len(projectColumns))
	for i, p := range projectColumns {
		widest[i] = words.widest(p, page.Sessions, sessionStill)
	}
	return SessionsMeasured{
		of: page, widest: widest,
		name: widestSaid(page.Sessions, sessionStill, nameCells(false)), marked: widestSaid(page.Sessions, sessionStill, nameCells(true)),
	}
}

// Of takes what was measured as that of page, which views' ProjectLive told
// afresh of the page measured: its ended sessions say the same.
func (m SessionsMeasured) Of(page *views.ProjectPage) SessionsMeasured {
	m.of = page
	return m
}

func sessionStill(s views.PeriodSession) bool {
	return !sessionRunning(s)
}

func sessionRunning(s views.PeriodSession) bool {
	return s.Running
}

func projectSessionsOf(words sessionWords, page *views.ProjectPage, dial views.Dial, measured SessionsMeasured, width int) projectSessions {
	words.gone = dial.Gone()
	s := projectSessions{words: words, lines: listLines(page.Sessions, page.Unkept, dial, words.now), width: width}
	if measured.of != page {
		measured = MeasureSessions(page, words.m, words.now, dial)
	}
	s.columns = s.columnsOf(width, page.Sessions, measured)
	return s
}

// No width comes from the rows in view, so the columns hold still as SESSIONS
// scrolls.
func (s projectSessions) columnsOf(width int, sessions []views.PeriodSession, measured SessionsMeasured) []listColumn {
	parts := make([]flex.Part, len(projectColumns))
	for i, p := range projectColumns {
		w := max(measured.widest[i], s.words.widest(p, sessions, sessionRunning))
		parts[i] = flex.Part{Least: w, Natural: w, Gap: listGap}
	}
	parts[0] = flex.Part{Least: listSessionLeast, Natural: sessionNatural(s.namesWhole(sessions, measured)), Grows: true}
	parts[1].Least = min(parts[1].Natural, listOnLeast)
	parts[2].Leaves, parts[4].Leaves, parts[5].Leaves = modelGivesWay, startedGivesWay, requestsGiveWay
	spans, _ := flex.Lay(width-listFrom, parts...)
	return columnsAt(spans, projectColumns)
}

func (s projectSessions) namesWhole(sessions []views.PeriodSession, measured SessionsMeasured) int {
	name := measured.name
	if s.words.glyphs {
		name = measured.marked
	}
	return max(name, widestSaid(sessions, sessionRunning, nameCells(s.words.glyphs)))
}

func (w sessionWords) widest(p listPart, sessions []views.PeriodSession, of func(views.PeriodSession) bool) int {
	col := listColumn{part: p}
	cells := ansi.StringWidth(col.head())
	for _, s := range sessions {
		if of(s) {
			cells = max(cells, w.says(col, s).width())
		}
	}
	return cells
}

func (s projectSessions) within(top, rows int) projectSessions {
	s.top, s.rows = top, rows
	s.sessionsByDay = s.sessionsByDay.within(s.paged().page())
	return s
}

// outLeast keeps the "out of view" row from costing a session where two, each
// under a rule, would show without it.
const outLeast = 4

func outFits(rows int) bool {
	_, fits := flex.Lay(rows, flex.Part{Least: outLeast}, flex.Part{Least: 1})
	return fits
}

func (s projectSessions) paged() rowsPaged {
	rows := s.rows - 2
	return rowsPaged{rows: rows, content: len(s.lines), heads: s.heads(), says: outFits(rows)}
}

func (s projectSessions) draw(c *canvas) {
	paged := s.paged()
	if paged.page() == 0 {
		return
	}
	c.line(0, s.top, line{{"SESSIONS", headingInk}})
	columnHeads(c, s.top+1, s.columns)
	s.drawPage(c, s.top+2, paged, s.scroll)
	if at, ok := paged.saysOn(); ok {
		from, to := paged.shown(s.scroll)
		above, below := s.outOfView(paged.top(from, to), to)
		c.line(listFrom, s.top+2+at, outOfView(above, below, s.width-listFrom, sessionsOut...))
	}
}

func (s projectSessions) targets() []Target {
	return s.sessionsByDay.targets(s.top+2, s.paged(), s.scroll)
}
