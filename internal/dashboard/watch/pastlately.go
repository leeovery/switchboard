package watch

import (
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/views"
)

type pastLately struct {
	// The end of the last day of the period the events are held for, zero for
	// none. reading is the same of the read under way.
	until   time.Time
	events  []views.Event
	held    int
	reading time.Time
	// Another day was wanted during the read, so ask again once it lands.
	again bool
}

func (p pastLately) holding(until time.Time, events []views.Event) pastLately {
	p.until, p.events, p.held = until, events, p.held+1
	return p
}

type pastLatelyReadMsg struct {
	until  time.Time
	events []views.Event
}

// With no reader of the files it holds no events at once, so LATELY isn't left
// loading. The reader takes concurrent reads, so this waits on neither the Log's
// reads nor Runway's.
func (m Model) askPastLately() (Model, tea.Cmd) {
	until, gone := m.period.Until(m.now(), m.cfg.WeekStarts)
	p := m.pastLately
	switch {
	case !gone || p.until.Equal(until) || p.reading.Equal(until):
		return m, nil
	case !p.reading.IsZero():
		m.pastLately.again = true
		return m, nil
	case m.cfg.Events == nil:
		m.pastLately = m.pastLately.holding(until, nil)
		return m, nil
	}
	filed := m.cfg.Events
	m.pastLately.reading = until
	return m, func() tea.Msg {
		return pastLatelyReadMsg{until: until, events: views.ReadLatelyTo(filed, until)}
	}
}

// Dropped if the dial has stepped to another last day since.
func (m Model) pastLatelyRead(msg pastLatelyReadMsg) (Model, tea.Cmd) {
	again := m.pastLately.again
	m.pastLately.reading, m.pastLately.again = time.Time{}, false
	if until, gone := m.period.Until(m.now(), m.cfg.WeekStarts); gone && until.Equal(msg.until) {
		m.pastLately = m.pastLately.holding(msg.until, msg.events)
	}
	if again {
		return m.readPastLately()
	}
	return m, nil
}

func (m Model) pastLatelyHeld() ([]views.Event, time.Time, bool) {
	until, gone := m.period.Until(m.now(), m.cfg.WeekStarts)
	if !gone || !m.pastLately.until.Equal(until) {
		return nil, time.Time{}, false
	}
	return m.pastLately.events, until, true
}

func (m Model) readPastLately() (Model, tea.Cmd) {
	if !m.detailShown() {
		return m, nil
	}
	return m.askPastLately()
}

func (m Model) pastLatelyAwaited() bool {
	_, _, held := m.pastLatelyHeld()
	return m.detailShown() && m.gone(m.now()) && !held
}

type latelyOf struct {
	// "" for all accounts.
	id   string
	held int
	// The words give a time beside the day it's told on, so they change as it
	// turns.
	day string
	// The sessions held name those the events tell of.
	stored int
}

type pastLatelyBuilt struct {
	of        latelyOf
	sentences []views.Sentence
}

// It may be told and hold no sentences. held counts from 1, so 0 was never told.
func (b pastLatelyBuilt) told() bool {
	return b.of.held > 0
}

func (m Model) pastLatelyTold(now time.Time) Model {
	events, until, held := m.pastLatelyHeld()
	if !m.detailShown() || !held {
		m.accounts.lately = pastLatelyBuilt{}
		return m
	}
	of := latelyOf{id: m.accounts.shown.Account(), held: m.pastLately.held, day: views.Today(now).Date, stored: m.stored}
	if m.accounts.lately.of == of {
		return m
	}
	dirs := views.SessionDirsOf(m.sessions, m.held)
	m.accounts.lately = pastLatelyBuilt{of: of, sentences: views.AccountLatelyTo(m.moment(now), events, of.id, until, math.MaxInt, dirs)}
	return m
}
