// Package viewstest builds the made-up events and ledger that the views' tests
// read.
package viewstest

import (
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// EventMoment's Events, Facts, Moves and Details are what's wanted; the rest is
// what's read.
type EventMoment struct {
	Name string
	// A version is filed under the local day it's written on.
	Filed []Filing
	// Live is newest first. Live and Run are zero where no router runs.
	Live       []status.Event
	Run        time.Time
	Now, Since time.Time
	// From is the first day the Log's Events show: Since, or the day after it
	// where Since reaches back for the facts of the first events.
	From time.Time
	// Events are each once, as last filed, oldest first.
	Events []events.Line
	// An event not in Facts has none.
	Facts map[Key]Facts
	// Lines are filed under the local day each request arrived on.
	Lines []ledger.Line
	// A move not in Moves is one no line tells of.
	Moves map[Key]Move
	// An event not in Details isn't checked.
	Details map[Key]Details
}

// Details are an event's details card, each item "name: value".
type Details struct {
	Headline  string
	Happened  []string
	KnownFrom string
	Then      []string
	Followed  []string
}

// Move's Written and Cost are zero where nothing was written again, or the
// cache would have run out anyway.
type Move struct {
	Request string
	Written int
	Cost    ledger.Picodollars
}

type Filing struct {
	Line  events.Line
	Filed time.Time
}

// An event's id is only unique within one router's run.
type Key struct {
	Run int64
	ID  int
}

func KeyOf(line events.Line) Key {
	return Key{Run: line.Run.UnixNano(), ID: line.ID}
}

// Facts' RunsOut is when the account passed over under pressure runs out, as
// its latest pressure event before said.
type Facts struct {
	RunsOut time.Time
	Moved   int
	To      string
	Windows []string
}

const (
	personal, side, work = "personal", "side", "work"
	fiveHour, week       = "5h", "7d"
)

var (
	fiveHourNamed = []string{"5-hour"}
	bothNamed     = []string{"5-hour", "week"}
)

// EventMoments without ledger lines are in London's time; those with lines are
// in time.Local, as the ledger files lines under local days.
func EventMoments() []EventMoment {
	london := zone("Europe/London")
	on := func(day, hour, minute int) time.Time { return time.Date(2026, 10, day, hour, minute, 0, 0, london) }
	return []EventMoment{
		restarted(on),
		joined(on),
		overlapping(on),
		eventFree(on),
		acrossMidnight(on),
		filedAgainToday(on),
		fallingBack(london),
		PressureTheDayBefore(),
		movedTwiceAlike(),
		capMovingOneTwice(),
		sideMoveSettled(),
		unpricedMove(),
		coldMove(),
		capCounting(),
		capDetails(),
		familyRefused(),
		heldAndLifted(),
		startedRead(),
		pins(),
		filledFromYesterday(),
		healthTurning(),
	}
}

// The second run's last event isn't filed yet.
func restarted(on func(day, hour, minute int) time.Time) EventMoment {
	first, second := on(6, 9, 0), on(7, 12, 0)
	pressure := status.Event{ID: 1, At: on(7, 11, 40), Kind: status.EventPressure, Account: personal, Windows: []string{fiveHour}, Until: on(7, 15, 10), Since: on(7, 11, 10)}
	limit := limitOf(2, on(7, 11, 50), on(7, 16, 0), fiveHour)
	reached := limitOf(1, on(7, 12, 0).Add(30*time.Second), on(7, 16, 0), fiveHour)
	passing := status.Event{ID: 3, At: on(7, 12, 10), Kind: status.EventMoved, Session: "s6", From: personal, To: side, Reason: status.PassingOver(status.Rescored(15*time.Hour), personal)}
	firstMoves := []status.Event{forcedBy(limit, 3, "s1", on(7, 11, 52)), forcedBy(limit, 4, "s2", on(7, 11, 55))}
	secondMove := forcedBy(reached, 2, "s5", on(7, 12, 5))
	return EventMoment{
		Name: "a router restarted, a limit holding across it",
		Filed: []Filing{
			filed(first, pressure, pressure.At),
			filed(first, limit, limit.At),
			filed(first, firstMoves[0], firstMoves[0].At), filed(first, counting(limit, 1, side), firstMoves[0].At),
			filed(first, firstMoves[1], firstMoves[1].At), filed(first, counting(limit, 2, side), firstMoves[1].At),
			filed(second, reached, reached.At),
			filed(second, secondMove, secondMove.At), filed(second, counting(reached, 1, side), secondMove.At),
		},
		Live: []status.Event{passing, secondMove, counting(reached, 1, side)},
		Run:  second,
		Now:  on(7, 12, 15), Since: on(7, 0, 0), From: on(7, 0, 0),
		Events: []events.Line{
			{Event: pressure, Run: first}, {Event: counting(limit, 2, side), Run: first},
			{Event: firstMoves[0], Run: first}, {Event: firstMoves[1], Run: first},
			{Event: counting(reached, 1, side), Run: second}, {Event: secondMove, Run: second}, {Event: passing, Run: second},
		},
		Facts: map[Key]Facts{
			{Run: first.UnixNano(), ID: 1}:  {Windows: fiveHourNamed},
			{Run: first.UnixNano(), ID: 2}:  {Moved: 2, To: side, Windows: fiveHourNamed},
			{Run: second.UnixNano(), ID: 1}: {Moved: 1, To: side, Windows: fiveHourNamed},
			{Run: second.UnixNano(), ID: 3}: {RunsOut: on(7, 15, 10)},
		},
	}
}

// The document holds the limit as of its last move, which isn't filed yet.
func joined(on func(day, hour, minute int) time.Time) EventMoment {
	run := on(7, 8, 0)
	limit := limitOf(1, on(7, 13, 0), on(7, 18, 0), fiveHour)
	both := limit
	both.Windows, both.Until = []string{fiveHour, week}, on(9, 21, 0)
	moves := []status.Event{forcedBy(limit, 2, "s1", on(7, 13, 2)), forcedBy(limit, 3, "s2", on(7, 13, 20))}
	return EventMoment{
		Name: "a limit joined, and filed again",
		Filed: []Filing{
			filed(run, limit, limit.At),
			filed(run, moves[0], moves[0].At), filed(run, counting(limit, 1, side), moves[0].At),
			filed(run, counting(both, 1, side), on(7, 13, 10)),
		},
		Live: []status.Event{moves[1], moves[0], counting(both, 2, side)},
		Run:  run,
		Now:  on(7, 13, 30), Since: on(7, 0, 0), From: on(7, 0, 0),
		Events: []events.Line{{Event: counting(both, 2, side), Run: run}, {Event: moves[0], Run: run}, {Event: moves[1], Run: run}},
		Facts:  map[Key]Facts{{Run: run.UnixNano(), ID: 1}: {Moved: 2, To: side, Windows: bothNamed}},
	}
}

// The document holds the newest 50; the files all but the last two.
func overlapping(on func(day, hour, minute int) time.Time) EventMoment {
	run := on(7, 6, 0)
	m := EventMoment{Name: "the document's newest 50 overlapping the files", Run: run, Now: on(7, 9, 0), Since: on(7, 0, 0), From: on(7, 0, 0)}
	const started, filedOf, livesOf = 60, 58, 50
	for id := 1; id <= started; id++ {
		e := status.Event{ID: id, At: on(7, 7, id), Kind: status.EventStarted, Account: work, Session: fmt.Sprintf("s%d", id), Reason: status.ReasonNew}
		if id <= filedOf {
			m.Filed = append(m.Filed, filed(run, e, e.At))
		}
		if id > started-livesOf {
			m.Live = append([]status.Event{e}, m.Live...)
		}
		m.Events = append(m.Events, events.Line{Event: e, Run: run})
	}
	return m
}

func eventFree(on func(day, hour, minute int) time.Time) EventMoment {
	run := on(6, 9, 0)
	told := []status.Event{
		{ID: 1, At: on(6, 9, 30), Kind: status.EventPrimed, Account: side, Windows: []string{fiveHour}, Until: on(6, 14, 30)},
		{ID: 2, At: on(6, 10, 0), Kind: status.EventStarted, Account: work, Session: "s1", Reason: status.ReasonNew},
		{ID: 3, At: on(6, 18, 0), Kind: status.EventRoom, Account: work, Windows: []string{fiveHour}},
		limitOf(4, on(6, 22, 0), on(7, 2, 0), fiveHour),
	}
	m := EventMoment{Name: "an event-free today", Run: run, Now: on(7, 9, 0), Since: on(7, 0, 0), From: on(7, 0, 0)}
	for _, e := range told {
		m.Filed, m.Live = append(m.Filed, filed(run, e, e.At)), append([]status.Event{e}, m.Live...)
	}
	return m
}

// The limit's last version is filed under 7 October, though it happened on the
// 6th.
func midnightLimit(on func(day, hour, minute int) time.Time) (limit status.Event, moves []status.Event, versions []Filing) {
	run := on(6, 9, 0)
	limit = limitOf(2, on(6, 23, 50), on(7, 3, 50), fiveHour)
	moves = []status.Event{forcedBy(limit, 3, "s1", on(6, 23, 51)), forcedBy(limit, 5, "s2", on(7, 0, 10))}
	versions = []Filing{
		filed(run, limit, limit.At),
		filed(run, moves[0], moves[0].At), filed(run, counting(limit, 1, side), moves[0].At),
		filed(run, moves[1], moves[1].At), filed(run, counting(limit, 2, side), moves[1].At),
	}
	return limit, moves, versions
}

func acrossMidnight(on func(day, hour, minute int) time.Time) EventMoment {
	run := on(6, 9, 0)
	limit, moves, versions := midnightLimit(on)
	pressure := status.Event{ID: 1, At: on(6, 23, 40), Kind: status.EventPressure, Account: personal, Windows: []string{fiveHour}, Until: on(7, 0, 30)}
	passing := status.Event{ID: 4, At: on(7, 0, 5), Kind: status.EventMoved, Session: "s3", From: personal, To: side, Reason: status.PassingOver(status.Rescored(time.Hour+10*time.Minute), personal)}
	return EventMoment{
		Name:  "a day's boundary between two events of one limit, read from the day before",
		Filed: append([]Filing{filed(run, pressure, pressure.At)}, append(versions, filed(run, passing, passing.At))...),
		Live:  []status.Event{moves[1], passing, moves[0], counting(limit, 2, side), pressure},
		Run:   run,
		Now:   on(7, 0, 20), Since: on(6, 0, 0), From: on(6, 0, 0),
		Events: []events.Line{
			{Event: pressure, Run: run}, {Event: counting(limit, 2, side), Run: run}, {Event: moves[0], Run: run},
			{Event: passing, Run: run}, {Event: moves[1], Run: run},
		},
		Facts: map[Key]Facts{
			{Run: run.UnixNano(), ID: 1}: {Windows: fiveHourNamed},
			{Run: run.UnixNano(), ID: 2}: {Moved: 2, To: side, Windows: fiveHourNamed},
			{Run: run.UnixNano(), ID: 4}: {RunsOut: on(7, 0, 30)},
		},
	}
}

// Read with no router running.
func filedAgainToday(on func(day, hour, minute int) time.Time) EventMoment {
	_, moves, versions := midnightLimit(on)
	return EventMoment{
		Name:   "a day's boundary between two events of one limit, read from the day after",
		Filed:  versions,
		Now:    on(7, 0, 20),
		Since:  on(7, 0, 0),
		From:   on(7, 0, 0),
		Events: []events.Line{{Event: moves[1], Run: on(6, 9, 0)}},
	}
}

// The clocks go back at 02:00, so both are at 01:30, and 01:40 is by the clocks
// gone back.
func fallingBack(london *time.Location) EventMoment {
	utc := func(hour, minute int) time.Time {
		return time.Date(2026, 10, 25, hour, minute, 0, 0, time.UTC).In(london)
	}
	run := time.Date(2026, 10, 24, 20, 0, 0, 0, london)
	pressure := status.Event{ID: 1, At: utc(0, 30), Kind: status.EventPressure, Account: personal, Windows: []string{fiveHour}, Until: utc(1, 40)}
	passing := status.Event{ID: 2, At: utc(1, 30), Kind: status.EventStarted, Account: side, Session: "s1", Reason: status.PassingOver(status.ReasonNew, personal)}
	return EventMoment{
		Name:   "two events at 01:30 as the clocks go back",
		Filed:  []Filing{filed(run, pressure, pressure.At)},
		Live:   []status.Event{passing, pressure},
		Run:    run,
		Now:    utc(2, 30),
		Since:  time.Date(2026, 10, 25, 0, 0, 0, 0, london),
		From:   time.Date(2026, 10, 25, 0, 0, 0, 0, london),
		Events: []events.Line{{Event: pressure, Run: run}, {Event: passing, Run: run}},
		Facts: map[Key]Facts{
			{Run: run.UnixNano(), ID: 1}: {Windows: fiveHourNamed},
			{Run: run.UnixNano(), ID: 2}: {RunsOut: utc(1, 40)},
		},
	}
}

func limitOf(id int, at, until time.Time, windows ...string) status.Event {
	return status.Event{ID: id, At: at, Kind: status.EventLimit, Account: work, Windows: windows, Until: until, Limit: 4}
}

func counting(e status.Event, count int, to string) status.Event {
	e.Count, e.To = count, to
	return e
}

func forcedBy(e status.Event, id int, session string, at time.Time) status.Event {
	return status.Event{ID: id, At: at, Kind: status.EventMoved, Session: session, From: e.Account, To: side, Reason: "moved: work hit its limit", Limit: e.ID, ForcedBy: e.ID}
}

func filed(run time.Time, e status.Event, at time.Time) Filing {
	return Filing{Line: events.Line{Event: e, Run: run}, Filed: at}
}

func zone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("viewstest: %v", err))
	}
	return loc
}
