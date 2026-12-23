package watch

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// A build is made again only if its basis changes. So whatever it reads must be in
// its basis, or it goes stale, and nothing a frame or a tick moves may be, or it's
// made afresh at each.
type logBuilt struct {
	lines    *linesBasis
	requests *requestsBasis
	events   *eventsBasis
	panel    *panelBasis
}

// What the stream told isn't here, as it places a line once only, when the line is
// first taken in.
type linesBasis struct {
	lined  int
	filter views.LogFilter
	day    string
}

func (b *linesBasis) same(o linesBasis) bool {
	return b != nil && b.lined == o.lined && b.filter.Equal(o.filter) && b.day == o.day
}

// Neither the moment nor an answer's progress is here, as a row in flight works
// those out as it's drawn.
type requestsBasis struct {
	lined  int
	told   streamTold
	filter views.LogFilter
	day    string
}

func (b *requestsBasis) same(o requestsBasis) bool {
	return b != nil && b.lined == o.lined && b.told.sameRows(o.told) && b.filter.Equal(o.filter) && b.day == o.day
}

type eventsBasis struct {
	held   int
	events int
	stored int
	// The accounts held now as their reads were refused, which a hold's card
	// reads.
	heldByRead []string
	shows      views.EventFilter
	day        string
}

func (b *eventsBasis) same(o eventsBasis) bool {
	return b != nil && b.held == o.held && b.events == o.events && b.stored == o.stored && slices.Equal(b.heldByRead, o.heldByRead) &&
		b.shows.Equal(o.shows) && b.day == o.day
}

type panelBasis struct {
	// For Requests, the changes to its lines. For Events, every change, with
	// events counting those to the events held.
	held   int
	events int
	stored int
	told   streamTold
	of     dashboard.LogView
	filter views.LogFilter
	shows  views.EventFilter
	ticked []string
	listed []status.Session
	found  *views.FoundSession
	// Its sessions' doing is told to the minute.
	minute time.Time
}

func (b *panelBasis) same(o panelBasis) bool {
	return b != nil && b.held == o.held && b.events == o.events && b.stored == o.stored && b.told.sameRows(o.told) && b.of == o.of && b.filter.Equal(o.filter) && b.shows.Equal(o.shows) &&
		slices.Equal(b.ticked, o.ticked) && views.SameListings(b.listed, o.listed) && b.found == o.found && b.minute.Equal(o.minute)
}

// rowChanges counts the changes to the requests' rows, so comparing two costs
// nothing of the requests. An answer's progress isn't counted.
type streamTold struct {
	answering, live bool
	rowChanges      int
}

func (m Model) logTold() streamTold {
	if !m.answering() {
		return streamTold{}
	}
	t := m.traffic
	return streamTold{answering: true, live: t.live, rowChanges: t.rowChanges}
}

func (s streamTold) sameRows(o streamTold) bool {
	return s == o
}

func (m Model) linesBasis(filter views.LogFilter, now time.Time) linesBasis {
	return linesBasis{lined: m.log.lined, filter: filter, day: views.Today(now).Date}
}

func (m Model) requestsBasis(filter views.LogFilter, now time.Time) requestsBasis {
	return requestsBasis{lined: m.log.lined, told: m.logTold(), filter: filter, day: views.Today(now).Date}
}

func (m Model) eventsBasis(shows views.EventFilter, heldByRead []string, now time.Time) eventsBasis {
	return eventsBasis{
		held: m.log.held, events: m.events.changes, stored: m.stored, heldByRead: heldByRead, shows: shows, day: views.Today(now).Date,
	}
}

func (m Model) panelBasis(p dashboard.LogPanel, now time.Time) panelBasis {
	held, events := m.log.lined, 0
	if p.Of == dashboard.LogEvents {
		held, events = m.log.held, m.events.changes
	}
	return panelBasis{
		held: held, events: events, stored: m.stored, told: m.logTold(), of: p.Of, filter: p.Filter, shows: p.Shows, ticked: p.TickedSessions(),
		listed: views.KeptListings(m.sessions), found: m.log.find.picked, minute: now.Truncate(time.Minute),
	}
}
