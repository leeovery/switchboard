package watch

import (
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/textfield"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

type findWalk struct {
	typed textfield.Text
	// By date, held for the run, so each day is read once.
	days map[string][]views.DaySession
	// Held only while the find is open. summed is set once they've been read since
	// it opened.
	summaries []ledger.Summary
	summed    bool
	// Counts the openings. Summaries read for an earlier one are dropped.
	opening int
	reading bool
	// A session picked that has ended, till the table pauses at its newest line.
	landing *views.FoundSession
	// The session picked last, which joins the panel's.
	picked *views.FoundSession
}

// summed says which it holds: the summaries, or one day's sessions.
type findReadMsg struct {
	summed    bool
	opening   int
	summaries []ledger.Summary
	date      string
	sessions  []views.DaySession
}

// Nothing if the find has no row, as it would take every key while drawn nowhere.
// The summaries are read afresh, as a day may have been summarised since.
func (m Model) openLogFind() (Model, tea.Cmd) {
	if !m.logFrame().LogFinds() {
		return m, nil
	}
	m.log.page.Finding = dashboard.LogFinding{Open: true}
	m.log.find.typed, m.log.find.summed = textfield.Text{}, false
	m.log.find.opening++
	return m, nil
}

// A session's page open over the Log takes the keys, and the find waits under it.
func (m Model) finding() bool {
	return m.shownView() == dashboard.Log && m.log.page.Finding.Open
}

func (m Model) logFindKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := m.log.page.Finding
	switch key.String() {
	case "esc":
		f, m = dashboard.LogFinding{}, m.unasked()
		m.log.find = m.log.find.closed()
	case "enter":
		return m.foundPicked(), nil
	case "up":
		f = f.Stepped(-1)
	case "down":
		f = f.Stepped(1)
	default:
		if typed, ok := m.log.find.typed.Pressed(key); ok {
			return m.typedInFind(typed), nil
		}
		return m, nil
	}
	m.log.page.Finding = f
	return m, nil
}

func (m Model) pasted(text string) Model {
	if m.open != nothingOpen || !m.finding() {
		return m
	}
	return m.typedInFind(m.log.find.typed.Pasted(text))
}

func (m Model) typedInFind(typed textfield.Text) Model {
	m.log.find.typed = typed
	m.log.page.Finding = m.log.page.Finding.Retyped(typed.Value(), typed.Cursor())
	m.log.page.Finding = m.logFrame().FindInView()
	return m
}

func (m Model) foundPicked() Model {
	s, ok := m.log.page.Finding.Pick()
	if !ok {
		return m
	}
	m.log.page = m.log.page.FoundOnly(s.ID)
	m.log.find = m.log.find.closed()
	m.log.find.picked, m.log.find.landing = &s, nil
	if s.Ended {
		m.log.find.landing = &s
	}
	return m
}

func (w findWalk) closed() findWalk {
	w.typed, w.summaries, w.summed = textfield.Text{}, nil, false
	return w
}

func (m Model) foundSessions() []views.FoundSession {
	if s := m.log.find.picked; s != nil {
		return []views.FoundSession{*s}
	}
	return nil
}

func (m Model) readFind() (Model, tea.Cmd) {
	if m.view != dashboard.Log {
		return m, nil
	}
	m = m.landed()
	if !m.finding() {
		return m, nil
	}
	now, w := m.now(), m.log.find
	m.log.page.Finding.Found = views.FindSessions(views.FindSources{
		Typed: m.log.page.Finding.Typed, Today: m.logSessions(now), Read: w.days, Summaries: w.summaries, Oldest: m.log.oldest, Now: now,
	})
	return m.walkFind()
}

func (m Model) walkFind() (Model, tea.Cmd) {
	r, oldest, next, opening := m.logReaders(), m.log.oldest.Day, m.log.page.Finding.Found.Next, m.log.find.opening
	if m.log.find.reading || r.ledger == nil || oldest.Date == "" {
		return m, nil
	}
	var read func() tea.Msg
	switch {
	case !m.log.find.summed:
		read = func() tea.Msg {
			return findReadMsg{summed: true, opening: opening, summaries: r.pool.Days(r.ledger).Days(oldest.Start)}
		}
	case next != "":
		read = func() tea.Msg { return findReadMsg{date: next, sessions: views.DaySessionsOn(r.ledger, next, r.pool)} }
	default:
		return m, nil
	}
	m.log.find.reading = true
	return m, read
}

// The days held are copied, never written to, as the find already built reads
// them.
func (m Model) findRead(msg findReadMsg) Model {
	m.log.find.reading = false
	switch {
	case msg.summed && (msg.opening != m.log.find.opening || !m.log.page.Finding.Open):
		return m
	case msg.summed:
		m.log.find.summaries, m.log.find.summed = msg.summaries, true
		return m
	}
	days := maps.Clone(m.log.find.days)
	if days == nil {
		days = make(map[string][]views.DaySession)
	}
	days[msg.date] = msg.sessions
	m.log.find.days = days
	return m
}

func (m Model) landingOn() *views.FoundSession {
	s := m.log.find.landing
	if s == nil || !slices.Equal(m.log.page.Filter.Sessions, []string{s.ID}) {
		return nil
	}
	return s
}

func (m Model) reaching() bool {
	s := m.landingOn()
	if s == nil {
		return false
	}
	_, ok := m.log.oldest.DayBefore(m.log.from)
	return ok && m.log.from.Date > s.Day.Date
}

// It waits till every day held serves the filter, so the line is chosen from a
// table built through it.
func (m Model) landed() Model {
	switch {
	case m.landingOn() == nil:
		m.log.find.landing = nil
	case !m.reaching() && !m.log.reading && m.log.served():
		m.log.page = m.log.page.Chose(-1, m.logRows())
		m.log.find.landing = nil
	}
	return m
}

// Found is left out, as a session picked of another day would be found as today's.
func (m Model) logSessions(now time.Time) []views.LogSession {
	p := m.log.page
	return views.LogSessions(views.LogSessionSources{
		Read: m.log.read, Held: m.held, Lines: p.Requests.Count(views.Today(now).Date).Sessions, Events: p.Events.Today.Sessions,
		Running: m.sessions, Unlisted: !m.answering(), Stream: m.logStream(now), Projects: m.cfg.Projects, Now: now,
	})
}

func findKeys() []dashboard.Key {
	return []dashboard.Key{{Key: "↑↓", Does: "pick"}, {Key: "enter", Does: "filter"}, {Key: "esc", Does: "cancel"}}
}
