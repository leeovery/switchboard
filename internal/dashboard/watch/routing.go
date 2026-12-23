package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// card counts the cards opened, so what comes back for an earlier one is known.
// session is "" on new sessions' card. picked counts only once chosen is set, and then
// none is auto.
type routing struct {
	card    int
	session string
	picked  []string
	chosen  bool
	cursor  int
	move    bool
	refused error
	priced  pricing
}

// listed was priced from the router's listing in of. listing outlives a card, so one
// opened during a listing waits on it.
type pricing struct {
	listed  []views.ListedSession
	of      []status.Session
	listing bool
}

type costedMsg struct {
	of     []status.Session
	listed []views.ListedSession
}

// A session's page still loading names no session to route, so p opens nothing there.
func (m Model) openRouting() (tea.Model, tea.Cmd) {
	switch key, listed := m.pinKey(); {
	case !listed:
		return m, nil
	case key.Off:
		return m.noting(m.moment(m.now()).Fallback.Refusal().Error())
	}
	var session string
	if m.shownView() == dashboard.SessionPage {
		if session = m.session.shown.Page.Session; session == "" {
			return m, nil
		}
	}
	now := m.now()
	mo := m.moment(now)
	m.routing = routing{card: m.routing.card + 1, session: session, priced: pricing{listing: m.routing.priced.listing}}
	picked := m.picks(mo)
	rows := dashboard.RoutingRows(mo, m.sessions, m.traffic.stream(now))
	m.routing.cursor = max(slices.IndexFunc(rows, func(row dashboard.RoutingRow) bool { return slices.Contains(picked, row.Account) }), 0)
	return m.cover(routingOpen), nil
}

func (m Model) routedPage() (views.SessionPage, bool) {
	if m.session == nil || m.routing.session == "" || m.session.shown.Page.Session != m.routing.session {
		return views.SessionPage{}, false
	}
	return m.session.shown.Page, true
}

func (m Model) moment(now time.Time) status.Moment {
	if held := m.taking.moment; held.Of(m.doc, now, m.cfg.Policy) {
		return held.Moment()
	}
	return m.doc.At(now, m.cfg.Policy)
}

// The pin named can include accounts that can't be picked.
func (m Model) standing(mo status.Moment) []string {
	if m.routing.session == "" {
		return pinned(mo)
	}
	if page, ok := m.routedPage(); ok && page.Pin != "" {
		return []string{page.Pin}
	}
	return nil
}

func pinned(mo status.Moment) []string {
	var ids []string
	for _, a := range mo.Accounts {
		if a.Pinned {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

// The router refuses a whole pin if any account it names has no usable token, which an
// account can lose after it was pinned. It takes one at its limit, or with its token
// refused.
func sendable(mo status.Moment, ids []string) []string {
	var sent []string
	for _, a := range mo.Accounts {
		if a.TokenSet && slices.Contains(ids, a.ID) {
			sent = append(sent, a.ID)
		}
	}
	return sent
}

// Until a key picks, the picks follow the pin, which an order still landing or the
// command line can change under an open card.
func (m Model) picks(mo status.Moment) []string {
	if m.routing.chosen {
		return m.routing.picked
	}
	return m.standing(mo)
}

func (m Model) routingKey(key string) (tea.Model, tea.Cmd) {
	now := m.now()
	mo := m.moment(now)
	rows := dashboard.RoutingRows(mo, m.sessions, m.traffic.stream(now))
	r := m.routing
	r.cursor, r.picked = min(r.cursor, len(rows)-1), m.picks(mo)
	switch key {
	case "esc":
		return m.uncover()
	case "enter":
		return m.apply()
	case "up":
		r.cursor = max(r.cursor-1, 0)
	case "down":
		r.cursor = min(r.cursor+1, len(rows)-1)
	case "space":
		r = r.picking(rows, r.cursor)
	case "m":
		r = r.ticking()
	}
	m.routing = r
	return m, nil
}

func (r routing) ticking() routing {
	if r.session == "" {
		r.move, r.refused = !r.move, nil
	}
	return r
}

func (r routing) picking(rows []dashboard.RoutingRow, i int) routing {
	switch row := rows[i]; {
	case !r.takes(row):
		return r
	case row.Account == "":
		r.picked = nil
	case r.session != "":
		r.picked = []string{row.Account}
	default:
		r.picked = toggled(r.picked, row.Account, rows)
	}
	r.chosen, r.refused = true, nil
	return r
}

// A pin from the command line can name an account the card can't pick. Space clears
// it, and can't pick it again.
func (r routing) takes(row dashboard.RoutingRow) bool {
	return row.Pickable || slices.Contains(r.picked, row.Account)
}

func toggled(picked []string, id string, rows []dashboard.RoutingRow) []string {
	var ids []string
	for _, row := range rows {
		if row.Account != "" && slices.Contains(picked, row.Account) != (row.Account == id) {
			ids = append(ids, row.Account)
		}
	}
	return ids
}

// With none to send, the order is auto, which moves none, m ticked or not.
func (m Model) apply() (Model, tea.Cmd) {
	mo := m.moment(m.now())
	picked, move, session := m.picks(mo), m.routing.move, m.routing.session
	sent := sendable(mo, picked)
	if !alters(picked, m.standing(mo), sent, move) {
		return m.uncover()
	}
	if len(sent) > 0 {
		return m.command(order{session: session, accounts: sent, move: move})
	}
	return m.command(order{session: session})
}

func alters(picked, named, sent []string, move bool) bool {
	return !slices.Equal(picked, named) || move && len(sent) > 0
}

func (m Model) routingCard(now time.Time) dashboard.RoutingCard {
	r, mo := m.routing, m.moment(now)
	rows := dashboard.RoutingRows(mo, m.sessions, m.traffic.stream(now))
	picked := m.picks(mo)
	sent := sendable(mo, picked)
	moving := m.moving(sent)
	card := dashboard.RoutingCard{
		Rows: rows, Picked: picked, Unsent: slices.DeleteFunc(slices.Clone(picked), func(id string) bool { return slices.Contains(sent, id) }),
		Cursor: min(r.cursor, len(rows)-1), Move: r.move, Moving: moving.Sessions, Cost: moving.Cost,
	}
	if page, ok := m.routedPage(); ok {
		card.Mode, card.Cost = dashboard.ThisSession, page.MoveCost
		card.Session = dashboard.RoutingSession{ID: page.Session, Dir: page.Dir, Home: m.cfg.Home, On: page.Account, Auto: page.Auto}
	}
	if r.refused != nil {
		card.Refused = r.refused.Error()
	}
	return card
}

func (m Model) closing() (Model, tea.Cmd) {
	if m.open != routingOpen || m.routing.session == "" {
		return m, nil
	}
	if _, ok := m.routedPage(); ok {
		if _, listed := m.pinKey(); listed {
			return m, nil
		}
	}
	return m.uncover()
}

// moving is nothing while m is clear.
func (m Model) moving(sent []string) views.Moving {
	if !m.routing.move {
		return views.Moving{}
	}
	return views.MovingTo(sent, m.sessions, m.routing.priced.listed)
}

// One listing runs at a time. If the sessions changed during it, they're listed again
// once it lands.
func (m Model) costing() (Model, tea.Cmd) {
	p := m.routing.priced
	if m.open != routingOpen || p.listing || views.SamePlaces(m.sessions, p.of) {
		return m, nil
	}
	if mo := m.moment(m.now()); m.moving(sendable(mo, m.picks(mo))).Sessions == 0 {
		return m, nil
	}
	m.routing.priced.listing = true
	of := m.sessions
	src := views.SessionSources{Running: of, Ledger: m.ledgerSessions(), Prices: m.cfg.Prices, Now: m.now()}
	return m, func() tea.Msg {
		return costedMsg{of: of, listed: views.ListSessions(src).Sessions}
	}
}

// A listing can land after the card closed, or after many looks. It prices whichever
// card is open.
func (m Model) costed(msg costedMsg) Model {
	m.routing.priced.listing = false
	if m.open == routingOpen {
		m.routing.priced.listed, m.routing.priced.of = msg.listed, msg.of
	}
	return m
}

// With --probe there's no router to pin through, whether one answers or not, so p
// isn't listed. If the router stops answering, p is faint.
func (m Model) pinKey() (dashboard.Key, bool) {
	key := pinWord
	key.Off = !m.answering()
	switch {
	case m.cfg.ProbeOnly:
		return key, false
	case m.shownView() == dashboard.SessionPage:
		page := m.session.shown.Page
		return key, !m.session.shown.Loading && page.Runs() && (m.asRead.accounts > 1 || page.Pin != "")
	}
	return key, m.asRead.accounts > 1 || m.asRead.pinned
}
