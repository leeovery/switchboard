package watch

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/status"
)

const noteFor = 4 * time.Second

var errOrdering = errors.New("the router is still carrying out the last order")

type orderedMsg struct {
	order order
	// The card that gave the order, which may have closed since, or given way to
	// another.
	card int
	err  error
}

// With no accounts, sessions are routed on their merits again. With a session,
// it's of that one alone, which goes to the first account.
type order struct {
	session  string
	accounts []string
	move     bool
}

func (o order) give(ctx context.Context, s Source) error {
	switch {
	case o.session != "" && len(o.accounts) == 0:
		return s.UnpinSession(ctx, o.session)
	case o.session != "":
		return s.PinSession(ctx, o.session, o.accounts[0])
	case len(o.accounts) == 0:
		return s.Unpin(ctx)
	}
	return s.Pin(ctx, o.accounts, o.move)
}

// Accounts are named by id, never by label.
func (o order) log(err error) {
	var of []any
	if o.session != "" {
		of = []any{"session", status.ShownID(o.session)}
	}
	accounts := strings.Join(o.accounts, ",")
	switch {
	case err != nil:
		logger.Warn("the router didn't take an order", append(of, "accounts", accounts, "move", o.move, "error", err)...)
	case len(o.accounts) == 0:
		logger.Info("unpinned", of...)
	default:
		logger.Info("pinned", append(of, "accounts", accounts, "move", o.move)...)
	}
}

func (m Model) command(o order) (Model, tea.Cmd) {
	card := m.routing.card
	switch {
	case !m.answering():
		return m.refused(card, m.moment(m.now()).Fallback.Refusal())
	case m.ordering:
		return m.refused(card, errOrdering)
	}
	m.ordering = true
	ctx, source := m.ctx, m.cfg.Source
	return m, func() tea.Msg {
		return orderedMsg{order: o, card: card, err: o.give(ctx, source)}
	}
}

func (m Model) ordered(msg orderedMsg) (tea.Model, tea.Cmd) {
	m.ordering = false
	msg.order.log(msg.err)
	if errors.Is(m.routing.refused, errOrdering) {
		m.routing.refused = nil
	}
	var said tea.Cmd
	switch {
	case msg.err != nil:
		m, said = m.refused(msg.card, msg.err)
	case m.cardOpen(msg.card):
		m, said = m.uncover()
	}
	m, read := m.reread()
	return m, tea.Batch(said, read)
}

func (m Model) refused(card int, err error) (Model, tea.Cmd) {
	if m.cardOpen(card) {
		m.routing.refused = err
		return m, nil
	}
	return m.noting(err.Error())
}

func (m Model) cardOpen(card int) bool {
	return m.open == routingOpen && m.routing.card == card
}

// While a card covers the page the note is held, and its time starts once the page
// shows again.
func (m Model) noting(note string) (Model, tea.Cmd) {
	m.note = note
	if m.open != nothingOpen {
		m.noteUntil = time.Time{}
		return m, nil
	}
	m.noteUntil = m.now().Add(noteFor)
	return m, m.after(noteFor, noteMsg{})
}

func (m Model) seen() (Model, tea.Cmd) {
	if m.note == "" || !m.noteUntil.IsZero() {
		return m, nil
	}
	return m.noting(m.note)
}

type noteMsg struct{}

// The read under way may be from before what prompts this, so another follows it.
func (m Model) reread() (Model, tea.Cmd) {
	switch {
	case !m.routed():
		return m, nil
	case m.fetching:
		m.again = true
		return m, nil
	default:
		return m.read(status.Read{})
	}
}

func (m Model) answering() bool {
	return m.routed() && m.lost.IsZero()
}
