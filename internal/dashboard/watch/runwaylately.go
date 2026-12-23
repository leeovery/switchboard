package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// opened is set by the first read of the files, found by a later one. Looks can take
// in events while either is under way.
type latelyReadMsg struct {
	opened *views.EventsRead
	found  *views.EventsFiled
}

// One read of the events runs at a time, the Log's among them, as both take into one
// read. After the first, the files are read again if the router stopped, restarted or
// skipped events, and further back if the Log read them first, over a shorter span.
func (m Model) readLately() (Model, tea.Cmd) {
	if m.view != dashboard.Runway || !m.runwayTab.shown.Back.IsZero() {
		return m, nil
	}
	now := m.now()
	m.events.lately = true
	m = m.eventsLetGo(now)
	if m.cfg.Events == nil || m.events.reading || m.log.reading {
		return m, nil
	}
	filed, week := m.cfg.Events, views.RunwayLatelyFrom(now)
	if !m.events.opened {
		return m.readingLately(func() latelyReadMsg {
			read := views.ReadEventsFrom(filed, week, now)
			return latelyReadMsg{opened: &read}
		})
	}
	events, from, refiled := m.events.refiling(m.answering(), m.news.router)
	held := events.read
	switch {
	case refiled:
		m.events = events
		return m.readingLately(func() latelyReadMsg {
			found := held.Refiled(filed, from, now)
			return latelyReadMsg{found: &found}
		})
	case held.Since().After(week):
		return m.readingLately(func() latelyReadMsg {
			found := held.BackTo(filed, week)
			return latelyReadMsg{found: &found}
		})
	}
	return m, nil
}

func (m Model) readingLately(read func() latelyReadMsg) (Model, tea.Cmd) {
	m.events.reading = true
	return m, func() tea.Msg { return read() }
}

// The read can hold older versions of the document's events, so the document's are
// taken in again over them.
func (m Model) latelyRead(msg latelyReadMsg) Model {
	m.events.reading = false
	m.events = m.events.took(msg.opened, msg.found).looked(m.moment(m.now()), m.news.router, m.answering())
	return m
}

type latelyBuilt struct {
	changes   int
	day       string
	sentences []views.Sentence
}

// LATELY is told again only if the events held changed, the day turned, as its words
// name days, or its oldest left the week.
func (m Model) latelyTold(mo status.Moment) latelyBuilt {
	was, day := m.runwayTab.lately, views.Today(mo.Now).Date
	if m.events.opened && was.changes == m.events.changes && was.day == day && was.within(mo.Now) {
		return was
	}
	return latelyBuilt{changes: m.events.changes, day: day, sentences: views.RunwayLately(mo, m.latelyHeld(mo))}
}

// The oldest sentence is last.
func (b latelyBuilt) within(now time.Time) bool {
	return len(b.sentences) == 0 || !b.sentences[len(b.sentences)-1].At.Before(views.RunwayLatelyFrom(now))
}

// Until the files are read, the events are the document's own.
func (m Model) latelyHeld(mo status.Moment) []views.Event {
	if !m.events.opened {
		return views.EventsSince(time.Time{}, mo, m.news.router.StartedAt, nil)
	}
	return m.events.read.Events()
}
