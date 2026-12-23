package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

type LogEvent struct {
	Key  EventKey
	At   time.Time
	Kind string
	Well bool
	// Session is "" for an account's event. Dir and Project come as a pair from the
	// event, else from the session's lines.
	Session, Dir, Project string
	Accounts              []string
	Line                  EventLine
	// Moved rises in place as each of its moves counts.
	Moved int
	Use   float64
	// Move is nil for any other event, and for a move no line read tells of.
	Move *EventMove
}

func (e LogEvent) MoveSaid() RowWords {
	m := e.Move
	if m == nil || m.Written == 0 || m.CostSaid() == "" {
		return nil
	}
	return RowWords{{Text: prose.Tokens(m.Written) + " cached again, " + m.CostSaid(), Kind: RowCost}}
}

type LogEventSources struct {
	From time.Time
	// Events reach back before From's day, so the first shown have their facts
	// worked out over those before.
	Events EventsRead
	Held   HeldSessions
	// A day Read holds through a filter is to the Events not yet read, as is every
	// day before it.
	Read   LogRead
	Filter EventFilter
	// Nil uses status.NameOfKey.
	Names func(key string) string
	// Nil where there's one pool or none.
	PoolNamed func(id string) string
	// Nil says none is held.
	HeldNow func(id string) bool
	Totals  []DayTotals
	Oldest  OldestDay
	// Filed is the first day the router filed events on. The zero OldestDay reads
	// none back.
	Filed OldestDay
	Now   time.Time
}

type EventsTable struct {
	Rows  []LogEvent
	Lines []EventsLine
	// Today counts the events the filter hides too.
	Today   EventCount
	told    []toldEvent
	names   func(key string) string
	heldNow func(id string) bool
	filed   OldestDay
	first   LedgerDay
}

func (t EventsTable) Reached() bool {
	_, more := t.filed.DayBefore(t.first)
	return !more
}

type EventsLine struct {
	Row    *LogEvent
	Rule   *DayRule
	Oldest *OldestDay
}

type toldEvent struct {
	event status.Event
	fact  eventFact
	row   LogEvent
}

func LogEvents(src LogEventSources) EventsTable {
	first, today := Today(src.From), Today(src.Now)
	if whole := src.Read.wholeFrom(); whole.Start.After(first.Start) {
		first = whole
	}
	read := src.Events.Events()
	telling, held := NewTelling(src.Names).NamingPools(src.PoolNamed).pairing(read), src.Held.at(src.Now)
	table := EventsTable{names: src.Names, filed: src.Filed, first: first, heldNow: src.HeldNow}
	for _, e := range read {
		line, fact := telling.tell(e, src.Now)
		if !first.Holds(e.Event.At) {
			continue
		}
		row := eventRow(e, line, fact, held.storyOf(e.Event.Session), src.Now)
		table.told = append(table.told, toldEvent{event: e.Event, fact: fact, row: row})
		shown := src.Filter.Keeps(row)
		if shown {
			table.Rows = append(table.Rows, row)
		}
		if today.Holds(e.Event.At) {
			table.Today.add(row, shown)
		}
	}
	table.Lines = eventsLines(table.Rows, first, src)
	return table
}

func eventsLines(rows []LogEvent, first LedgerDay, src LogEventSources) []EventsLine {
	var lines []EventsLine
	if oldest := src.Oldest; oldest.reached(first) {
		lines = append(lines, EventsLine{Oldest: &oldest})
	}
	rules := dayRulesOf(src.Totals)
	var last *LedgerDay
	for i := range rows {
		day := Today(rows[i].At)
		if last != nil && last.Date != day.Date {
			lines = append(lines, EventsLine{Rule: rules.between(*last, day)})
		}
		lines = append(lines, EventsLine{Row: &rows[i]})
		last = &day
	}
	return lines
}

func eventRow(e Event, line EventLine, fact eventFact, s *story, now time.Time) LogEvent {
	row := LogEvent{
		Key: e.Key, At: e.Event.At.In(now.Location()), Kind: e.Event.Kind, Well: wellAgain(e.Event),
		Session: e.Event.Session, Accounts: namedAccounts(e.Event), Line: line, Moved: fact.moved,
	}
	row.Dir, row.Project = eventPlace(e.Event, s)
	switch e.Event.Kind {
	case status.EventMoved:
		row.Move = eventMove(moveOf(s, e.Event))
	case status.EventCap:
		row.Use = capUse(e.Event)
	}
	return row
}

func eventPlace(e status.Event, s *story) (dir, project string) {
	if e.Dir != "" {
		return e.Dir, e.Project
	}
	return s.dir, s.project
}

func (t EventsTable) FilledFrom(rows int) (LedgerDay, bool) {
	for i, l := range slices.Backward(t.Lines) {
		first := i == 0 || t.Lines[i-1].Row == nil
		if l.Row != nil && first && len(t.Lines)-i >= rows {
			return Today(l.Row.At), true
		}
	}
	return LedgerDay{}, false
}
