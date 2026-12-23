package dashboard

import (
	"slices"
	"strconv"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type eventsPart int

const (
	eventsAt eventsPart = iota
	eventsSession
	eventsKind
	eventsAccount
	eventsWhat
)

var eventHeads = [...]string{
	eventsAt: "at", eventsSession: "session", eventsKind: "event", eventsAccount: "account", eventsWhat: "what happened",
}

type eventColumn struct {
	part     eventsPart
	x, width int
}

const (
	eventsKindCells = 8
	eventsWhatLeast = 40
	eventsWhatBrief = 20
)

// The index of what happened's second part.
const eventsWhatPast = eventsWhat + 1

const (
	sessionLeaves = iota + 1
	whatShortened
	accountNarrows
)

func eventsAccountCells(m status.Moment) int {
	cells := labelsCells(m)
	switch len(cells) {
	case 0:
		return 0
	case 1:
		return cells[0]
	}
	return cells[0] + ansi.StringWidth(moveArrow) + cells[1]
}

func eventsParts(account int) []flex.Part {
	at, session := logColumnFacts[LogAt].width, logColumnFacts[LogSession].width
	named := recordedNames(account)
	named.Narrows, named.Gap = accountNarrows, logColumnGap
	return []flex.Part{
		eventsAt:       {Least: at, Natural: at},
		eventsSession:  {Least: session, Natural: session, Leaves: sessionLeaves, Gap: logColumnGap},
		eventsKind:     {Least: eventsKindCells, Natural: eventsKindCells, Gap: logColumnGap},
		eventsAccount:  named,
		eventsWhat:     {Least: eventsWhatBrief, Natural: eventsWhatBrief, Grows: true, Gap: logColumnGap},
		eventsWhatPast: {Least: eventsWhatLeast - eventsWhatBrief, Natural: eventsWhatLeast - eventsWhatBrief, Leaves: whatShortened},
	}
}

func eventsLaid(width, account int) []eventColumn {
	spans, _ := flex.Lay(width-logLeft, eventsParts(account)...)
	spans[eventsWhat].Size += spans[eventsWhatPast].Size
	var columns []eventColumn
	for part, s := range spans[:eventsWhatPast] {
		if !s.Left {
			columns = append(columns, eventColumn{part: eventsPart(part), x: logLeft + s.At, width: s.Size})
		}
	}
	return columns
}

const movedApart = 3

func (p LogPage) eventLines() madeLines {
	lines := make(madeLines, len(p.Events.Lines), len(p.Events.Lines)+1)
	for i, l := range p.Events.Lines {
		switch {
		case l.Row != nil:
			lines[i] = logLine{key: LogKey{event: l.Row.Key}, at: l.Row.At, event: l.Row}
		case l.Rule != nil:
			lines[i] = logLine{key: LogKey{other: ruleKey + l.Rule.Ended.Date + " " + l.Rule.Began.Date}, rule: l.Rule}
		default:
			lines[i] = logLine{key: LogKey{other: oldestKey}, oldest: l.Oldest}
		}
	}
	if p.eventsEmpty() {
		lines = append(lines, logLine{key: LogKey{other: emptyKey}, empty: noEventsToday})
	}
	return lines
}

func (p LogPage) eventsEmpty() bool {
	return p.Events.Today.Shown == 0
}

func eventsHeads(c *canvas, y int, columns []eventColumn) {
	for _, col := range columns {
		c.line(col.x, y, line{{eventHeads[col.part], dimInk}})
	}
}

func logEvent(m status.Moment, now time.Time, columns []eventColumn) func(c *canvas, y int, l logLine) {
	return func(c *canvas, y int, l logLine) {
		eventRow(c, y, *l.event, columns, m, now)
	}
}

func eventRow(c *canvas, y int, e views.LogEvent, columns []eventColumn, m status.Moment, now time.Time) {
	mark := eventMark(e.Kind, e.Well)
	mark.ink.bold = true
	c.line(0, y, line{mark})
	for _, col := range columns {
		c.line(col.x, y, eventCell(e, col.part, col.width, m, now))
	}
}

func eventCell(e views.LogEvent, part eventsPart, width int, m status.Moment, now time.Time) line {
	switch part {
	case eventsAt:
		return line{{prose.ToTheSecond(now, e.At), mutedInk}}
	case eventsSession:
		if prose.Clean(e.Session) == "" {
			return nil
		}
		return sessionCell(e.Session, e.Dir, true).fit(width)
	case eventsKind:
		return line{{e.Line.Kind, secondaryInk}}.fit(width)
	case eventsAccount:
		return accountCell(e, width, m)
	}
	return whatHappened(e, width, m)
}

func accountCell(e views.LogEvent, width int, m status.Moment) line {
	var names []string
	var l line
	for _, p := range e.Line.Account {
		if p.Kind != status.PartAccount {
			l = append(l, span{p.Text, mutedInk})
			continue
		}
		name := named(m, p.Text)
		names = append(names, name)
		l = append(l, span{asLabelled(name), accountInk})
	}
	if e.Kind == status.EventMoved && len(names) == 2 {
		return moveNames(names[0], names[1], width, accountInk)
	}
	return l.fit(width)
}

func whatHappened(e views.LogEvent, width int, m status.Moment) line {
	name := func(id string) string { return named(m, id) }
	var said line
	for _, p := range e.Line.What {
		part := span{p.Text, mutedInk}
		switch p.Kind {
		case status.PartAccount:
			part.text = asLabelled(name(p.Text))
		case status.PartUse:
			part.ink = usedInk(e.Use, ink{token: theme.VizRamp1, bold: true})
		case status.PartFigure:
			part = part.numbered(Number{Kind: NumberMoved, Of: eventKeyed(e.Key)})
		}
		said = append(said, part)
	}
	cached := e.MoveSaid()
	if len(cached) == 0 {
		return costKept(said, false, width)
	}
	return costKept(slices.Concat(said, line{spaces(movedApart)}, rowLine(cached, name)), true, width)
}

func eventKeyed(k views.EventKey) string {
	return strconv.FormatInt(k.Run.UnixNano(), 10) + " " + strconv.Itoa(k.ID)
}
