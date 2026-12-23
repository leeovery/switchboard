package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

type logCarding struct {
	request *views.RequestDetails
	event   *views.EventDetails
	// The build of its table that the details were made of.
	requests *requestsBasis
	events   *eventsBasis
	scroll   int
	// How many rows the card took when it was placed.
	placed int
}

func (t logTab) detailed() (logCarding, bool) {
	if line, ok := t.page.ChosenRequest(); ok {
		d, ok := line.Details()
		return logCarding{request: &d, requests: t.built.requests}, ok
	}
	_, event, ok := t.page.Chosen()
	if !ok || event == nil {
		return logCarding{}, false
	}
	d, ok := t.page.Events.Details(event.Key, t.read)
	return logCarding{event: &d, events: t.built.events}, ok
}

// Compared by pointer, as each build of a table makes a new basis.
func (c logCarding) current(b logBuilt) bool {
	return c.request != nil && c.requests == b.requests || c.event != nil && c.events == b.events
}

// A card is told from the lines up to FactsReach before its event, so one of just
// after midnight needs the day before.
func (t logTab) wantsFactsBack() bool {
	e := t.card.event
	return e != nil && e.Row.At.Add(-views.FactsReach).Before(t.from.Start)
}

func (m Model) openLogCard() (Model, tea.Cmd) {
	card, ok := m.log.detailed()
	if !ok {
		return m, nil
	}
	m.log.card = card
	return m.placeLogCard(), nil
}

func (m Model) placeLogCard() Model {
	var placed dashboard.LogCard
	m.log.page, placed = m.logFrame().LogFitted(m.logCard())
	m.log.card.placed = placed.Placed
	return m.cover(logCardOpen)
}

func (m Model) logCardKey(key string) (tea.Model, tea.Cmd) {
	switch {
	case key == "esc":
		return m.closeLogCard()
	case key == "up":
		return m.stepLogCard(-1), nil
	case key == "down":
		return m.stepLogCard(1), nil
	case key == "g" && m.log.card.event != nil:
		at := m.log.card.event.Row.At
		closed, cmd := m.closeLogCard()
		closed.log.page = closed.log.page.Landed(at, closed.logRows())
		return closed, cmd
	case key == "s" && m.logCard().Session() != "":
		return m.sessionOfCard()
	}
	if by, ok := scrollKey(key); ok {
		f, _, _ := m.screen(m.now())
		m.log.card.scroll = by.from(m.log.card.scroll, f.CardScrolling())
	}
	return m, nil
}

func (m Model) closeLogCard() (Model, tea.Cmd) {
	m.log.page, m.log.card = m.log.page.Unlifted(m.logRows()), logCarding{}
	return m.uncover()
}

// The card closes before the page is asked for, so esc on the page comes back to
// the Log as the card left it.
func (m Model) sessionOfCard() (Model, tea.Cmd) {
	id := m.logCard().Session()
	closed, cmd := m.closeLogCard()
	opened, read := closed.openSession(id)
	return opened, tea.Batch(cmd, read)
}

func (m Model) stepLogCard(by int) Model {
	m.log.page = m.log.page.Chose(by, m.logRows())
	if card, ok := m.log.detailed(); ok {
		m.log.card = card
	}
	return m.placeLogCard()
}

func (m Model) logCard() dashboard.LogCard {
	c := m.log.card
	return dashboard.LogCard{Request: c.request, Event: c.event, Scroll: c.scroll, Placed: c.placed}
}

// A request in flight is told as it is now, though the page behind the card stands
// still.
func (m Model) logCardAt(now time.Time) dashboard.LogCard {
	c := m.logCard()
	c.Stream = m.logStream(now)
	return c
}

func (m Model) followedByLogCard() Model {
	if m.open != logCardOpen || m.log.card.current(m.log.built) {
		return m
	}
	if card, ok := m.log.detailed(); ok {
		card.scroll, card.placed = m.log.card.scroll, m.log.card.placed
		m.log.card = card
	}
	return m
}
