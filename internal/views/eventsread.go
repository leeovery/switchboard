package views

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/status"
)

// FactsReach is how long before the first day shown events are read from, so
// a move after midnight knows a pressure event before it. A 5-hour run-out
// falls within it.
const FactsReach = 5 * time.Hour

func EventsFrom(first time.Time) time.Time {
	return Today(first).Start.Add(-FactsReach)
}

// EventsRead are the router's events, from the files and from each status
// document since, the document's version winning. Changing it makes a new one,
// so a frame holding it never sees it change.
type EventsRead struct {
	since time.Time
	held  map[eventKey]Event
	// ID is 0 if the last document gave no events at all.
	newest EventKey
	looked bool
}

func ReadEvents(filed Events, first, now time.Time) EventsRead {
	return ReadEventsFrom(filed, EventsFrom(first), now)
}

func ReadEventsFrom(filed Events, since, now time.Time) EventsRead {
	return readBetween(filed, since, dayfile.DayStart(now.Local(), 1))
}

func readBetween(filed Events, since, to time.Time) EventsRead {
	r := EventsRead{since: since, held: make(map[eventKey]Event)}
	r.file(filed, since, to)
	return r
}

func (r EventsRead) Since() time.Time {
	return r.since
}

// since and until are zero if nothing before the events held was read.
type EventsFiled struct {
	since, until time.Time
	events       []Event
}

// Took moves since back only if what was read still meets it: r may have let go
// of days while the read was under way. An event found replaces the version
// held.
func (r EventsRead) Took(f EventsFiled) EventsRead {
	took := r.clone()
	if f.since.Before(took.since) && !f.until.Before(took.since) {
		took.since = f.since
	}
	for _, e := range f.events {
		if !e.Event.At.Before(took.since) {
			took.hold(e)
		}
	}
	return took
}

func (r EventsRead) From(day LedgerDay) EventsRead {
	return r.Reaching(EventsFrom(day.Start))
}

func (r EventsRead) Reaching(since time.Time) EventsRead {
	if !since.After(r.since) {
		return r
	}
	from := r.clone()
	from.since = since
	maps.DeleteFunc(from.held, func(_ eventKey, e Event) bool { return e.Event.At.Before(since) })
	return from
}

func (r EventsRead) Back(filed Events, first time.Time) EventsFiled {
	return r.BackTo(filed, EventsFrom(first))
}

func (r EventsRead) BackTo(filed Events, since time.Time) EventsFiled {
	if !since.Before(r.since) {
		return EventsFiled{}
	}
	return EventsFiled{since: since, until: r.since, events: filedBetween(filed, since, r.since)}
}

func (r EventsRead) Look(m status.Moment, run time.Time) EventsRead {
	looked, _ := r.Looked(m, run)
	return looked
}

// Looked reports false if nothing held changed, so what's built of r stands.
func (r EventsRead) Looked(m status.Moment, run time.Time) (EventsRead, bool) {
	newest := EventKey{Run: run, ID: m.EventsKept.Newest}
	var fresh []Event
	for _, e := range m.Events {
		newest.ID = max(newest.ID, e.ID)
		given := Event{Key: EventKey{Run: run, ID: e.ID}, Event: e}
		if held, ok := r.held[given.Key.same()]; !e.At.Before(r.since) && (!ok || !held.Event.Same(e)) {
			fresh = append(fresh, given)
		}
	}
	looked := r
	if len(fresh) > 0 {
		looked = r.clone()
		for _, e := range fresh {
			looked.hold(e)
		}
	}
	looked.newest, looked.looked = newest, true
	return looked, len(fresh) > 0
}

// Skips reports whether events the router told since the last document are
// missing from m, so only its files have them. The router's EventsKept cover
// every pool, so a pool's document skips none by leaving others out. It's false
// across a restart.
func (r EventsRead) Skips(m status.Moment, run time.Time) bool {
	if !r.looked || !r.newest.Run.Equal(run) {
		return false
	}
	if m.EventsKept != (status.EventsKept{}) {
		return m.EventsKept.Oldest > r.newest.ID+1
	}
	if len(m.Events) == 0 {
		return false
	}
	oldest := slices.MinFunc(m.Events, func(a, b status.Event) int { return cmp.Compare(a.ID, b.ID) })
	return oldest.ID > r.newest.ID+1
}

// Refiled is for the router stopping or restarting: events it filed after the
// last look are in no later document.
func (r EventsRead) Refiled(filed Events, from, now time.Time) EventsFiled {
	if from.Before(r.since) {
		from = r.since
	}
	return EventsFiled{events: filedBetween(filed, from, dayfile.DayStart(now.Local(), 1))}
}

func (r EventsRead) Events() []Event {
	return slices.SortedFunc(maps.Values(r.held), func(a, b Event) int {
		return cmp.Or(a.Event.At.Compare(b.Event.At), a.Key.Run.Compare(b.Key.Run), cmp.Compare(a.Key.ID, b.Key.ID))
	})
}

func (r EventsRead) clone() EventsRead {
	held := maps.Clone(r.held)
	if held == nil {
		held = make(map[eventKey]Event)
	}
	return EventsRead{since: r.since, held: held, newest: r.newest, looked: r.looked}
}

func (r *EventsRead) file(filed Events, from, to time.Time) {
	for _, e := range filedBetween(filed, from, to) {
		r.hold(e)
	}
}

// In the order filed, so of an event's versions the last is the one held.
func filedBetween(filed Events, from, to time.Time) []Event {
	if filed == nil {
		return nil
	}
	var found []Event
	for line := range filed.Between(from, to) {
		found = append(found, filedEvent(line))
	}
	return found
}

func filedEvent(line events.Line) Event {
	return Event{Key: EventKey{Run: line.Run, ID: line.ID}, Event: line.Event}
}

func (r *EventsRead) hold(e Event) {
	r.held[e.Key.same()] = e
}
