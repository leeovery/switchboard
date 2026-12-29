package views

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// eventFacts work out what's told of events beyond their own fields, over a
// run of them taken in oldest first. The zero value works. Not safe for
// concurrent use.
type eventFacts struct {
	name func(key string) string
	// nil with one pool or none.
	pool    func(id string) string
	runsOut map[string]time.Time
	// The zero holdPairs, for events told one at a time, pairs none.
	holds holdPairs
}

type eventFact struct {
	// Zero if the reason passed no account over, or the run-out wasn't known or
	// had come.
	runsOut time.Time
	// to is "" if the sessions went to several accounts.
	moved int
	to    string
	// windows are those the event began with, not those that joined it, so what's
	// said of its start is what held then.
	windows []string
	// Set only for a limit, with the lift that brings the account back first.
	lifts  []windowsLift
	joined []joinedWindow
	// lifted is zero if the hold isn't known to have lifted. holding marks the
	// account's last unlifted hold, the only one that can still be holding.
	lifted  time.Time
	holding bool
	// "" with one pool or none.
	pool string
}

type joinedWindow struct {
	name string
	at   time.Time
}

type windowsLift struct {
	windows []string
	at      time.Time
}

func (f *eventFacts) liftsOf(e status.Event, keys []string) []windowsLift {
	if len(keys) == 0 {
		return []windowsLift{{at: e.Until}}
	}
	var lifts []windowsLift
	for _, key := range keys {
		at := e.LiftsOff(key)
		i := slices.IndexFunc(lifts, func(l windowsLift) bool { return l.at.Equal(at) })
		if i < 0 {
			i = len(lifts)
			lifts = append(lifts, windowsLift{at: at})
		}
		lifts[i].windows = append(lifts[i].windows, f.windowOf(key))
	}
	slices.SortStableFunc(lifts, func(a, b windowsLift) int { return a.at.Compare(b.at) })
	return lifts
}

func backFirst(lifts []windowsLift, back time.Time) []windowsLift {
	i := slices.IndexFunc(lifts, func(l windowsLift) bool { return l.at.Equal(back) })
	if i < 0 {
		return lifts
	}
	return slices.Concat(lifts[i:i+1], lifts[:i], lifts[i+1:])
}

func backFrom(e status.Event) time.Time {
	return e.Back(claude.Policy().IsShared)
}

func (f *eventFacts) told(e Event) eventFact {
	fact := f.take(e.Event)
	fact.lifted = f.liftOf(e)
	open, ok := f.holds.open[e.Event.Account]
	fact.holding = e.Event.Kind == status.EventHeld && ok && open == e.Key.same()
	return fact
}

func (f *eventFacts) liftOf(e Event) time.Time {
	if e.Event.Kind != status.EventHeld {
		return time.Time{}
	}
	return cmp.Or(e.Event.Until, f.holds.lifts[e.Key.same()])
}

type holdPairs struct {
	lifts map[eventKey]time.Time
	open  map[string]eventKey
}

// holdLifts pairs each hold the router didn't end, as across a restart, with
// the next room again of its account that names a hold's cause. A hold that a
// newer one follows first is never open.
func holdLifts(events []Event) holdPairs {
	lifts := make(map[eventKey]time.Time)
	open := make(map[string]eventKey)
	byTime := slices.SortedFunc(slices.Values(events), func(a, b Event) int {
		return cmp.Or(a.Event.At.Compare(b.Event.At), a.Key.Run.Compare(b.Key.Run), cmp.Compare(a.Key.ID, b.Key.ID))
	})
	for _, e := range byTime {
		switch held, ok := open[e.Event.Account]; {
		case e.Event.Kind == status.EventHeld && e.Event.Until.IsZero():
			open[e.Event.Account] = e.Key.same()
		case e.Event.Kind == status.EventHeld:
			delete(open, e.Event.Account)
		case e.Event.Kind == status.EventRoom && e.Event.Reason != "" && ok:
			lifts[held] = e.Event.At
			delete(open, e.Event.Account)
		}
	}
	return holdPairs{lifts: lifts, open: open}
}

// stoodAt puts events back as they stood at until. The router refiles an event
// as it changes, days on, and a read keeps the last version.
//
// The files don't keep a widened or shortened until, or when a window joined a
// limit that named none, so those stay as last filed.
func stoodAt(events []Event, until time.Time) []Event {
	given := make(map[eventKey]bool, len(events))
	for _, e := range events {
		given[e.Key.same()] = true
	}
	stood := make([]Event, len(events))
	moved := make(map[eventKey]*movedBy)
	for i, e := range events {
		e.Event = forcedAt(e, given)
		e.Event = joinedBefore(e.Event, until)
		if e.Event.Kind == status.EventHeld && !e.Event.Until.Before(until) {
			e.Event.Until = time.Time{}
		}
		if into, ok := lineOf(e); ok {
			if moved[into] == nil {
				moved[into] = &movedBy{}
			}
			moved[into].add(e.Event.Session, e.Event.To)
		}
		stood[i] = e
	}
	for i, e := range stood {
		switch e.Event.Kind {
		case status.EventLimit, status.EventCap, status.EventRefused, status.EventHeld:
			stood[i].Event.Count, stood[i].Event.To = moved[e.Key.same()].moved()
		}
	}
	return stood
}

func forcedAt(e Event, given map[eventKey]bool) status.Event {
	s := e.Event
	if s.Kind != status.EventMoved {
		return s
	}
	named := func(id int) int {
		if given[EventKey{Run: e.Key.Run, ID: id}.same()] {
			return id
		}
		return 0
	}
	s.ForcedBy, s.Limit = named(s.ForcedBy), named(s.Limit)
	return s
}

func joinedBefore(e status.Event, until time.Time) status.Event {
	late := func(key string) bool {
		at, ok := e.Joined[key]
		return ok && !at.Before(until)
	}
	if !slices.ContainsFunc(e.Windows, late) {
		return e
	}
	e.Windows = slices.DeleteFunc(slices.Clone(e.Windows), late)
	joined := maps.Clone(e.Joined)
	maps.DeleteFunc(joined, func(key string, _ time.Time) bool { return late(key) })
	e.Joined = joined
	return e
}

type movedBy struct {
	sessions, to []string
}

func (m *movedBy) add(session, to string) {
	if !slices.Contains(m.sessions, session) {
		m.sessions = append(m.sessions, session)
	}
	if !slices.Contains(m.to, to) {
		m.to = append(m.to, to)
	}
}

func (m *movedBy) moved() (count int, to string) {
	if m == nil {
		return 0, ""
	}
	if len(m.to) == 1 {
		to = m.to[0]
	}
	return len(m.sessions), to
}

func (f *eventFacts) take(e status.Event) eventFact {
	fact := eventFact{runsOut: f.passedOver(e)}
	var began []string
	for _, key := range e.Windows {
		if at, ok := e.Joined[key]; ok {
			fact.joined = append(fact.joined, joinedWindow{name: f.windowOf(key), at: at})
		} else {
			began = append(began, key)
			fact.windows = append(fact.windows, f.windowOf(key))
		}
	}
	if e.Kind == status.EventLimit {
		fact.lifts = backFirst(f.liftsOf(e, began), backFrom(e))
	}
	switch e.Kind {
	case status.EventLimit, status.EventCap, status.EventRefused, status.EventHeld:
		fact.moved, fact.to = e.Count, e.To
	case status.EventPressure:
		f.pressed(e)
	}
	if (e.Force || e.Kind == status.EventPaced) && f.pool != nil {
		fact.pool = f.pool(e.Pool)
	}
	return fact
}

func (f *eventFacts) passedOver(e status.Event) time.Time {
	passed := status.PassedOver(e.Reason)
	if passed == "" {
		return time.Time{}
	}
	if until := f.runsOut[passed]; e.At.Before(until) {
		return until
	}
	return time.Time{}
}

func (f *eventFacts) pressed(e status.Event) {
	if e.Until.IsZero() {
		return
	}
	if f.runsOut == nil {
		f.runsOut = make(map[string]time.Time)
	}
	f.runsOut[prose.Clean(e.Account)] = e.Until
}

func (f *eventFacts) windowOf(key string) string {
	switch {
	case key == "":
		return "window"
	case f.name == nil:
		return status.InProse(status.NameOfKey(key))
	}
	return status.InProse(f.name(key))
}
