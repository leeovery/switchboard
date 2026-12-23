package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

// placed is how many rows the card took as it opened, so it stays on its side of the
// line as its details grow.
type turnCarding struct {
	scroll, placed int
}

func (m Model) turnKey(key string) (Model, tea.Cmd, bool) {
	switch key {
	case "esc":
		return m.closeTurn(), nil, true
	case "up":
		return m.moveRequest(-1), nil, true
	case "down":
		return m.moveRequest(1), nil, true
	case "enter":
		next, cmd := m.openTurnCard()
		return next, cmd, true
	}
	return m, nil, false
}

// turnOpened tells one opening of a turn from any other: asked is the page's own,
// which no later page shares, and turns counts those that page has opened.
type turnOpened struct {
	asked, turns int
}

func (s *sessionShown) opened() turnOpened {
	return turnOpened{asked: s.asked, turns: s.turns}
}

func (m Model) turnOpen(o turnOpened) bool {
	return m.session != nil && m.session.opened() == o
}

type turnReadMsg struct {
	opened turnOpened
	turn   views.HeldTurn
}

type turnLoadingMsg struct {
	opened turnOpened
}

// The turn opens at once, and its requests come with its read. It says they're loading
// only if that takes longer than LoadingAfter.
func (m Model) openTurn() (Model, tea.Cmd) {
	s := *m.session
	if s.shown.Turn == 0 {
		return m, nil
	}
	s.shown.Open, s.shown.Request, s.shown.RequestsScroll = s.shown.Turn, 0, 0
	s.shown.RequestsRows = m.pageFrame(s.shown).RequestsFit()
	s.held, s.turns, s.turnWaited = s.held.Opening(s.shown.Turn, m.pageLive(s.id, m.now())), s.turns+1, false
	m.session = &s
	return m, tea.Batch(m.readTurn(), m.after(LoadingAfter, turnLoadingMsg{opened: s.opened()}))
}

// The message can come after the turn or its page closed, or after the read landed,
// when it changes nothing shown.
func (m Model) turnLoading(msg turnLoadingMsg) Model {
	if !m.turnOpen(msg.opened) {
		return m
	}
	s := *m.session
	s.turnWaited, s.built = true, nil
	m.session = &s
	return m
}

func (m Model) readTurn() tea.Cmd {
	s := m.session
	held, live, opened := s.held, m.pageLive(s.id, m.now()), s.opened()
	var l views.LedgerSession
	if m.cfg.Ledger != nil {
		l = m.cfg.Ledger
	}
	return func() tea.Msg {
		return turnReadMsg{opened: opened, turn: held.ReadTurn(l, live)}
	}
}

// A read for a turn or a page closed since is dropped.
func (m Model) turnRead(msg turnReadMsg) Model {
	if !m.turnOpen(msg.opened) {
		return m
	}
	s := *m.session
	s.held, s.taken = s.held.Turned(msg.turn), s.taken+1
	m.session = &s
	return m
}

func (m Model) closeTurn() Model {
	s := *m.session
	s.shown.Open, s.shown.Requests, s.shown.Request, s.shown.RequestsScroll, s.shown.RequestsLoading, s.shown.RequestsRows = 0, nil, 0, 0, false, 0
	s.held, s.turnWaited = s.held.Closing(), false
	m.session = &s
	return m
}

func (m Model) moveRequest(by int) Model {
	s := *m.session
	s.shown.Request = min(max(s.shown.Request+by, 0), max(len(s.shown.Requests)-1, 0))
	m.session = &s
	return m.keptInView()
}

func (m Model) scrollRequests(by scrollStep) Model {
	s := *m.session
	scrolling := m.pageView(s.shown).Requests
	s.shown.RequestsScroll = by.from(s.shown.RequestsScroll, scrolling)
	s.shown.Request = inViewAt(s.shown.Request, s.shown.RequestsScroll, scrolling)
	m.session = &s
	return m.keptInView()
}

func (m Model) keptInView() Model {
	s := *m.session
	s.shown = choosing(s.shown, turnAt(s.shown, s.shown.Turn), m.pageView(s.shown))
	m.session = &s
	return m
}

// The rows a turn's requests take depend on the size, so they're fitted again.
func (m Model) sessionResized() Model {
	if m.session == nil || m.session.shown.Open == 0 {
		return m
	}
	s := *m.session
	s.shown.RequestsRows = m.pageFrame(s.shown).RequestsFit()
	m.session = &s
	return m.keptInView()
}

func (m Model) scrollSession(by scrollStep) Model {
	if m.session.shown.Open != 0 {
		return m.scrollRequests(by)
	}
	return m.scrollTurns(by)
}

func (m Model) clickRequest(i int) (tea.Model, tea.Cmd) {
	if i == m.session.shown.Request {
		return m.openTurnCard()
	}
	return m.moveRequest(i - m.session.shown.Request), nil
}

func inViewAt(i, scroll int, s dashboard.Scrolling) int {
	if s.Page > 0 {
		i = min(max(i, scroll), scroll+s.Page-1)
	}
	return i
}

func (m Model) chosenRequest() (views.LogLine, bool) {
	if m.session == nil {
		return views.LogLine{}, false
	}
	shown := m.session.shown
	if shown.Open == 0 || shown.Request < 0 || shown.Request >= len(shown.Requests) {
		return views.LogLine{}, false
	}
	return shown.Requests[shown.Request], true
}

func (m Model) openTurnCard() (Model, tea.Cmd) {
	if _, ok := m.chosenRequest(); !ok {
		return m, nil
	}
	return m.placeTurnCard(), nil
}

// The page stands still behind the card until a key steps the card on.
func (m Model) placeTurnCard() Model {
	s := *m.session
	s.card = turnCarding{}
	m.session = &s
	_, placed := m.frame(m.now()).LogFitted(m.turnCard())
	s.card.placed = placed.Placed
	return m.cover(turnCardOpen)
}

func (m Model) turnCard() dashboard.LogCard {
	line, ok := m.chosenRequest()
	if !ok {
		return dashboard.LogCard{}
	}
	details, _ := line.Details()
	return dashboard.LogCard{Request: &details, Scroll: m.session.card.scroll, Placed: m.session.card.placed}
}

// A request in flight ticks on in the card, while the page behind stands still.
func (m Model) turnCardAt(now time.Time) dashboard.LogCard {
	c := m.turnCard()
	c.Stream = m.traffic.stream(now)
	return c
}

func (m Model) turnCardKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		return m.uncover()
	case "up":
		return m.moveRequest(-1).placeTurnCard(), nil
	case "down":
		return m.moveRequest(1).placeTurnCard(), nil
	}
	if by, ok := scrollKey(key); ok {
		f, _, _ := m.screen(m.now())
		return m.turnCardScrolled(by.from(m.session.card.scroll, f.CardScrolling())), nil
	}
	return m, nil
}

func (m Model) turnCardScrolled(scroll int) Model {
	s := *m.session
	s.card.scroll = scroll
	m.session = &s
	return m
}
