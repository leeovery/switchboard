package dashboard

import (
	"cmp"
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

type sessionLine struct {
	session *views.PeriodSession
	ruled   bool
	said    line
}

func (l sessionLine) row() bool {
	return l.session != nil && !l.ruled
}

func sessionLines(sessions []views.PeriodSession) []sessionLine {
	lines := make([]sessionLine, 0, len(sessions))
	for i := range sessions {
		s := &sessions[i]
		if s.EndedOn != "" && (i == 0 || sessions[i-1].EndedOn != s.EndedOn) {
			lines = append(lines, sessionLine{session: s, ruled: true})
		}
		lines = append(lines, sessionLine{session: s})
	}
	return lines
}

type sessionsByDay struct {
	words   sessionWords
	columns []listColumn
	lines   []sessionLine
	width   int
	lit     string
}

// A day rule shows with the first session under it or not at all.
func (s sessionsByDay) within(page int) sessionsByDay {
	if _, fits := flex.Lay(page, flex.Part{Least: 1}, flex.Part{Least: 1}); !fits {
		s.lines = slices.DeleteFunc(slices.Clone(s.lines), func(l sessionLine) bool { return l.ruled })
	}
	return s
}

func (s sessionsByDay) heads() []headed {
	var heads []headed
	for i, l := range s.lines {
		if l.ruled {
			heads = append(heads, headed{at: i, first: i + 1})
		}
	}
	return heads
}

// A rule never stays over words that follow its sessions, so none shows
// without a session under it.
func (s sessionsByDay) kept() []keptHeading {
	var kept []keptHeading
	for i, l := range s.lines {
		switch n := len(kept); {
		case l.ruled:
			kept = append(kept, keptHeading{at: i, end: i + 1})
		case l.row() && n > 0:
			kept[n-1].end = i + 1
		}
	}
	return kept
}

func (s sessionsByDay) drawPage(c *canvas, y int, paged rowsPaged, scroll int) {
	from, to := paged.shown(scroll)
	if at, ok := paged.keeps(from, to); ok {
		s.drawLine(c, y, s.lines[at])
	}
	for i := paged.top(from, to); i < to; i++ {
		s.drawLine(c, y+paged.rowOf(from, to, i), s.lines[i])
	}
}

func (s sessionsByDay) drawLine(c *canvas, y int, l sessionLine) {
	switch {
	case l.ruled:
		endedRule(c, y, s.width, line{{"ended " + prose.DayGone(s.words.now, cmp.Or(l.session.Ended, s.words.now)), dimInk}})
	case l.session == nil:
		c.line(listFrom, y, l.said.fit(s.width-listFrom))
	default:
		s.words.sessionRow(c, y, s.columns, *l.session, s.width, l.session.Session == s.lit)
	}
}

func (s sessionsByDay) lineOf(id string) int {
	for i, l := range s.lines {
		if l.row() && l.session.Session == id {
			return i
		}
	}
	return -1
}

// Only a step shows the words after the last session: a scroll or a click
// keeps the sessions where they were.
func (s sessionsByDay) stepRevealing(paged rowsPaged, offset, r int) int {
	offset = paged.revealing(offset, r)
	if s.lastRow() == r {
		if after := paged.revealing(offset, len(s.lines)-1); paged.shows(after, r) {
			return after
		}
	}
	return offset
}

func (s sessionsByDay) lastRow() int {
	for i, l := range slices.Backward(s.lines) {
		if l.row() {
			return i
		}
	}
	return -1
}

func (s sessionsByDay) targets(y int, paged rowsPaged, scroll int) []Target {
	var targets []Target
	from, to := paged.shown(scroll)
	for i := paged.top(from, to); i < to; i++ {
		if l := s.lines[i]; l.row() {
			targets = append(targets, Target{Y: y + paged.rowOf(from, to, i), Width: s.width, On: OnSession, Session: l.session.Session})
		}
	}
	return targets
}

func (s sessionsByDay) outOfView(top, to int) (above, below int) {
	return sessionsAmong(s.lines[:top]), sessionsAmong(s.lines[to:])
}

func sessionsAmong(lines []sessionLine) int {
	n := 0
	for _, l := range lines {
		if l.row() {
			n++
		}
	}
	return n
}
