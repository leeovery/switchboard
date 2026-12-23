package watch

import (
	"cmp"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// One read of the router's events serves the Log's Events and Runway's LATELY.
type heldEvents struct {
	read views.EventsRead
	// The files have been read. Looks add nothing till they have.
	opened bool
	// Counts the changes to read, for what's built of it to know.
	changes int
	told    logTold
	// When to read the files again from, for events a document skipped. Zero if
	// none did.
	skipped time.Time
	// Runway's LATELY wants the events, which keeps its week of them held.
	lately bool
	// A read for LATELY is under way. The Log's reads wait on it, and it on
	// theirs.
	reading bool
}

func (e heldEvents) holding(read views.EventsRead) heldEvents {
	e.read, e.changes = read, e.changes+1
	return e
}

func (e heldEvents) took(opened *views.EventsRead, found *views.EventsFiled) heldEvents {
	switch {
	case opened != nil:
		e.opened = true
		return e.holding(*opened)
	case found != nil:
		return e.holding(e.read.Took(*found))
	}
	return e
}

// Only a document the router answered with counts: a probed one tells of no
// events, and once the router's gone the one on screen is stale, so the files are
// read instead. told stays with the first router till its files are read again.
// For events skipped, the earliest moment is kept till then too.
func (e heldEvents) looked(look status.Moment, from router.Health, answering bool) heldEvents {
	if !e.opened || !look.Routed || !answering {
		return e
	}
	if e.read.Skips(look, from.StartedAt) && e.skipped.IsZero() {
		e.skipped = cmp.Or(e.told.at, e.read.Since())
	}
	if read, changed := e.read.Looked(look, from.StartedAt); changed {
		e = e.holding(read)
	} else {
		e.read = read
	}
	if e.told.at.IsZero() || e.told.run.Equal(from.StartedAt) {
		e.told = logTold{run: from.StartedAt, at: look.ReadAt}
	}
	return e
}

// What a router files after the last document it told is in no document. So its
// files are read from that document on, once it stops or another router takes its
// place.
func (e heldEvents) refiling(answering bool, routed router.Health) (heldEvents, time.Time, bool) {
	switch {
	case !e.told.at.IsZero() && (!answering || !e.told.run.Equal(routed.StartedAt)):
		from := e.told.at
		e.told = logTold{}
		return e, from, true
	case !e.skipped.IsZero():
		from := e.skipped
		e.skipped = time.Time{}
		return e, from, true
	}
	return e, time.Time{}, false
}

func (e heldEvents) reaching(since time.Time) heldEvents {
	if !e.opened {
		return e
	}
	if read := e.read.Reaching(since); !read.Since().Equal(e.read.Since()) {
		return e.holding(read)
	}
	return e
}

// None go while a read is under way. The Log spans the day it reads back to only
// as the read lands, and that day's events would be gone.
func (m Model) eventsLetGo(now time.Time) Model {
	if m.log.reading || m.events.reading {
		return m
	}
	var wanted []time.Time
	if m.log.opened {
		wanted = append(wanted, views.EventsFrom(m.log.from.Start))
	}
	if m.events.lately {
		wanted = append(wanted, dayfile.DayStart(views.RunwayLatelyFrom(now).Local(), 0))
	}
	if len(wanted) > 0 {
		m.events = m.events.reaching(slices.MinFunc(wanted, time.Time.Compare))
	}
	return m
}
