package screen

import (
	"context"
	"errors"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/setup"
)

type reserveCard struct {
	form
	opened  setup.Reviewed
	reserve entry
	saving  bool
}

func (c reserveCard) drawn() *dashboard.SetupReserveCard {
	return &dashboard.SetupReserveCard{Name: c.opened.Name(), Reserve: c.reserve.field(true), Why: c.why}
}

func (c reserveCard) pressed(key tea.KeyPressMsg) (reserveCard, bool) {
	ok := c.typed(&c.reserve, key)
	return c, ok
}

func (c reserveCard) pasted(text string) reserveCard {
	c.retyped(&c.reserve, c.reserve.pasted(text))
	return c
}

func (m Model) askingReserve() *reserveCard {
	if !m.firstRun || m.reserveAsked {
		return nil
	}
	accounts := m.status.review.Accounts
	i := slices.IndexFunc(accounts, func(a setup.Reviewed) bool { return a.Primary })
	if i < 0 || accounts[i].Reserve != 0 {
		return nil
	}
	return &reserveCard{chosen: setup.ReserveField, opened: accounts[i]}
}

func (m Model) reservePressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.reserve = nil
		return m.movedOn()
	case "enter":
		return m.reserveEntered()
	}
	if card, ok := m.reserve.pressed(key); ok {
		m.reserve = &card
	}
	return m, nil
}

func (m Model) reserveEntered() (tea.Model, tea.Cmd) {
	card := *m.reserve
	change := card.opened.ReserveChange(card.reserve.value())
	if change == nil {
		m.reserve = nil
		return m.movedOn()
	}
	card.saving = true
	m.reserve = &card
	id, steps := card.opened.ID, m.steps
	return m, m.jobs.write(func(context.Context) tea.Msg {
		_, err := steps.EditAccount(id, setup.Edit{Reserve: change})
		return reservedMsg{err: err}
	})
}

type reservedMsg struct {
	err error
}

func (m Model) reserved(msg reservedMsg) (tea.Model, tea.Cmd) {
	if refused, ok := errors.AsType[*setup.Refused](msg.err); ok && m.reserve != nil {
		card := *m.reserve
		card.saving, card.form = false, card.refusing(refused)
		m.reserve = &card
		return m, nil
	}
	m.reserve = nil
	m, reread := m.changed(msg.err)
	if msg.err != nil {
		return m, reread
	}
	onward, cmd := m.movedOn()
	return onward, tea.Batch(reread, cmd)
}
