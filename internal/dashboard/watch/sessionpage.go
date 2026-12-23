package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

// held is the page's lines, held between looks, and taken counts the reads that
// changed them. built is what shown was made of, nil before it is, and until is when
// the clock makes it stale. turns counts the turns opened, so a read for an earlier
// one is dropped.
type sessionShown struct {
	id      string
	held    views.HeldPage
	taken   int
	awaited awaitedReads
	shown   dashboard.SessionShown
	built   *pageBasis
	until   time.Time
	card    turnCarding
	turns   int
	// asked is which opening this is, from 1. 0 while the page loads.
	asked int
	// turnWaited is set once the open turn's read has taken LoadingAfter. wholeAsked is
	// set once a read of the whole session was asked for, until a page is built, so it's
	// asked for once.
	turnWaited bool
	wholeAsked bool
}

type sessionReadMsg struct {
	asked int
	id    string
	held  views.HeldPage
}

func (s *sessionShown) frame() *dashboard.SessionShown {
	if s == nil {
		return nil
	}
	shown := s.shown
	return &shown
}

// The tab stays as it is until the page's lines are read. The page shows loading only
// if that takes longer than LoadingAfter.
func (m Model) openSession(id string) (Model, tea.Cmd) {
	m.opening, m.pending = m.opening+1, id
	m, read := m.readAsked()
	return m, tea.Batch(read, m.after(LoadingAfter, pageLoadingMsg{asked: m.opening, id: id}))
}

// A page's read and the tail's never run together. If they did, the tail's mark could
// move past where the page's read of today ended, and the page would miss the lines
// between. What the page reads past the mark comes again at the tail's next read, and
// the page takes each line once.
func (m Model) readAsked() (Model, tea.Cmd) {
	if m.pending == "" || m.tail.reading {
		return m, nil
	}
	id := m.pending
	m.pending, m.tail = "", m.tail.wholeAsked()
	return m, m.readSession(m.opening, id)
}

func (m Model) readSession(asked int, id string) tea.Cmd {
	l, prices, keep, now := m.ledgerSessions(), m.cfg.Prices, m.cfg.LedgerKeep, m.now()
	stream := m.traffic.stream(now)
	return func() tea.Msg {
		if l == nil {
			return sessionReadMsg{asked: asked, id: id, held: views.HoldPage(id, views.SessionsRead{}, prices, keep, now)}
		}
		return sessionReadMsg{asked: asked, id: id, held: views.ReadPage(l, id, stream, prices, keep, now)}
	}
}

// A read is dropped if another page was asked for since, or this one was closed. If
// the store holds the session newer than the read does, the page takes the store's.
func (m Model) sessionRead(msg sessionReadMsg) Model {
	m.tail = m.tail.wholeLanded()
	m.arrived = max(m.arrived, msg.asked)
	if msg.asked == m.opening {
		m = m.heldWith(msg.held.Found())
		held := msg.held.Joined(m.held)
		m.session = &sessionShown{id: msg.id, held: held, shown: dashboard.SessionShown{Home: m.cfg.Home}, asked: msg.asked}
	}
	return m
}

// One read of the ledger runs at a time, and a page asked for goes first.
func (m Model) readPage() (Model, tea.Cmd) {
	switch {
	case m.pending != "":
		return m.readAsked()
	case m.session == nil || m.cfg.Ledger == nil || !m.tail.due || m.tail.busy() || m.log.reading:
		return m, nil
	}
	return m.readTail(m.now())
}

// pageFold is what a read of the tail does for the open page. late are days before
// today to be read again whole. awaited is when each day the page awaits a line on was
// last read, once this read is done.
type pageFold struct {
	id      string
	held    views.HeldPage
	late    []string
	awaited awaitedReads
}

type pageTaken struct {
	id      string
	held    views.HeldPage
	changed bool
}

// The late days are those the tail missed that the page lacks lines of, and those it
// awaits a line on that could have come since they were last read.
func (m Model) pageFold(now time.Time) *pageFold {
	s := m.session
	if s == nil || s.asked == 0 {
		return nil
	}
	live := m.pageLive(s.id, now)
	due, awaited := s.awaited.due(s.held.Awaited(live), live.Stream, now, m.tail.at)
	late := slices.Concat(due, s.held.Unread(m.tail.missed(views.Today(now))))
	return &pageFold{id: s.id, held: s.held, late: slices.Compact(slices.Sorted(slices.Values(late))), awaited: awaited}
}

func (m Model) pageAwaiting(f *pageFold) Model {
	if f == nil {
		return m
	}
	s := *m.session
	s.awaited = f.awaited
	m.session = &s
	return m
}

func (f pageFold) taken(today views.LedgerDay) *pageTaken {
	t := pageTaken{id: f.id}
	t.held, t.changed = f.held.On(today.Date)
	return &t
}

// The page may have closed, or opened a turn, while the read ran. A read for another
// session is dropped, and the turn is taken from the page as it is now, with the
// read's lines added.
func (m Model) pageTook(t pageTaken, read tailLines) Model {
	if m.session == nil || m.session.id != t.id {
		return m
	}
	now := m.now()
	was := m.numbersDrawn(now)
	s := *m.session
	held, fed := t.held.TurnOf(m.session.held, read.all()...).Held(m.held)
	s.held = held
	if t.changed || fed {
		s.taken++
	}
	m.session = &s
	m = m.relived(t, now)
	m.numbers = m.numbers.changed(was, m.numbersDrawn(now), now)
	return m
}

// The page is built again only if what it's made of changed, or the clock passed
// until. One that can't be built, as no router lists it and it has no request, stays
// as last built, and closes if it never was. One that needs its session read whole
// stays too, and has the tail read at once, but only once until a page is built.
func (m Model) relived(msg tea.Msg, now time.Time) Model {
	if _, frame := msg.(frameMsg); frame || m.session == nil || m.session.asked == 0 {
		return m
	}
	s := *m.session
	live := m.pageLive(s.id, now)
	live.Stream = live.Stream.Of(s.id)
	if basis := m.pageBasis(live); !s.built.same(basis) || !now.Before(s.until) {
		built, ok := s.held.Build(live)
		if built.ReadsWhole {
			m.tail.due = m.tail.due || !s.wholeAsked
			s.wholeAsked = true
			if s.shown.Page.Session == "" {
				s.shown = dashboard.SessionShown{Page: views.AskedPage(s.id, m.sessions, m.cfg.Projects), Home: m.cfg.Home, Loading: true}
			}
			m.session = &s
			return m
		}
		s.wholeAsked = false
		if !ok && s.shown.Page.Session == "" {
			m.session = nil
			return m
		}
		if ok {
			s.shown.Page, s.shown.Story, s.shown.Requests, s.shown.Loading = built.Page, built.Story, built.Requests, false
			s.shown.RequestsLoading = built.RequestsLoading && s.turnWaited
			if built.Open != 0 {
				s.shown.Open, s.shown.Turn = built.Open, built.Open
			}
		}
		s.built, s.until = &basis, built.Until
	}
	s.shown = following(m.session.shown, s.shown, m.pageView(s.shown))
	m.session = &s
	return m
}

type pageBasis struct {
	taken int
	live  views.PageLive
	open  int
}

func (b *pageBasis) same(o pageBasis) bool {
	return b != nil && b.taken == o.taken && b.live.Same(o.live) && b.open == o.open
}

func (m Model) pageBasis(live views.PageLive) pageBasis {
	s := m.session
	return pageBasis{taken: s.taken, live: live.Kept(), open: s.shown.Open}
}

// While the router doesn't answer, the session is as the router last listed it.
func (m Model) pageLive(id string, now time.Time) views.PageLive {
	return views.PageLive{Routed: views.Routed(m.sessions, id), Unlisted: !m.answering(), Stream: m.traffic.stream(now), Projects: m.cfg.Projects, Now: now}
}

func (m Model) pageFrame(shown dashboard.SessionShown) dashboard.Frame {
	return dashboard.Frame{Width: m.size.Width, Height: m.size.Height, Session: &shown}
}

func (m Model) pageView(shown dashboard.SessionShown) dashboard.PageScrolling {
	return m.pageFrame(shown).PageScrolling()
}

// The newest turn is followed until another is chosen. A turn is matched by its
// number, as its index moves.
func following(was, is dashboard.SessionShown, v dashboard.PageScrolling) dashboard.SessionShown {
	i := turnAt(is, is.Turn)
	if i < 0 || was.Open == 0 && turnAt(was, was.Turn) <= 0 {
		i = 0
	}
	return choosing(is, i, v)
}

// Newest first. -1 if the page has no such turn.
func turnAt(shown dashboard.SessionShown, n int) int {
	return shown.Page.TurnIndex(n)
}

// Every change to the page's rows comes through here, so the turn and request chosen
// stay in view whatever changed them. Keys come by keptInView, turnChosen or
// scrollTurns, the rest by following, which relived runs after every message but a
// frame's.
func choosing(shown dashboard.SessionShown, i int, v dashboard.PageScrolling) dashboard.SessionShown {
	shown.RequestsScroll = v.Requests.Keeping(shown.RequestsScroll, shown.Request, 0)
	turns := shown.Page.Turns
	if len(turns) == 0 {
		shown.Turn, shown.Scroll = 0, 0
		return shown
	}
	i = min(max(i, 0), len(turns)-1)
	shown.Turn = turns[i].Turn
	shown.Scroll = v.Turns.Keeping(shown.Scroll, i, v.Kept)
	return shown
}

func (m Model) sessionKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.session.shown.Loading {
		return m.loadingKey(key)
	}
	k := key.String()
	if by, ok := scrollKey(k); ok {
		return m.scrollSession(by), nil
	}
	if m.session.shown.Open != 0 {
		if next, cmd, ok := m.turnKey(k); ok {
			return next, cmd
		}
	}
	switch k {
	case "esc":
		return m.closeSession(), nil
	case "tab", "shift+tab":
		return m.pageKey(key)
	case "up":
		return m.moveTurn(-1), nil
	case "down":
		return m.moveTurn(1), nil
	case "enter":
		return m.openTurn()
	case "t":
		return m.openPicker()
	}
	return m, nil
}

func (m Model) loadingKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		return m.closeSession(), nil
	case "tab", "shift+tab":
		return m.pageKey(key)
	case "t":
		return m.openPicker()
	}
	return m, nil
}

func (m Model) closeSession() Model {
	m.session = nil
	return m.unasked()
}

// Moving opening on drops a read under way as it lands. Clearing pending drops one
// that waits.
func (m Model) unasked() Model {
	m.opening, m.pending = m.opening+1, ""
	return m
}

func (m Model) moveTurn(by int) Model {
	return m.turnChosen(turnAt(m.session.shown, m.session.shown.Turn) + by)
}

func (m Model) turnChosen(i int) Model {
	s := *m.session
	s.shown = choosing(s.shown, i, m.pageView(s.shown))
	m.session = &s
	return m
}

func (m Model) scrollTurns(by scrollStep) Model {
	s := *m.session
	v := m.pageView(s.shown)
	s.shown.Scroll = by.from(s.shown.Scroll, v.Turns)
	s.shown = choosing(s.shown, inViewAt(turnAt(s.shown, s.shown.Turn), s.shown.Scroll, v.Turns), v)
	m.session = &s
	return m
}

// With a turn open, a click on any turn closes it first.
func (m Model) clickTurn(n int) (tea.Model, tea.Cmd) {
	if open := m.session.shown.Open; open != 0 {
		m = m.closeTurn()
		if n == open {
			return m, nil
		}
	} else if n == m.session.shown.Turn {
		return m.pressed(namedPresses["enter"])
	}
	if i := turnAt(m.session.shown, n); i >= 0 {
		return m.turnChosen(i), nil
	}
	return m, nil
}
