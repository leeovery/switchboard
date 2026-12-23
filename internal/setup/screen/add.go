package screen

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/setup"
)

type addCard struct {
	form
	label    entry
	plan     int
	pool     *poolField
	checking bool
}

func addOpened(review *setup.Review) *addCard {
	var implicit string
	if review != nil {
		if p, ok := review.Pools.Implicit(); ok {
			implicit = p.ID
		}
	}
	return &addCard{chosen: setup.LabelField, plan: noPlan, pool: poolOf(review, implicit)}
}

const noPlan = -1

func (c addCard) planChosen() string {
	if c.plan == noPlan {
		return ""
	}
	return setup.AddPlans()[c.plan]
}

func (c addCard) fields() []setup.Field {
	if c.pool == nil {
		return []setup.Field{setup.LabelField, setup.PlanField}
	}
	return []setup.Field{setup.LabelField, setup.PlanField, setup.PoolField}
}

func (c addCard) drawn() *dashboard.SetupAddCard {
	card := &dashboard.SetupAddCard{
		Label: c.label.field(c.chosen == setup.LabelField),
		Plans: setup.AddPlans(), Plan: c.planChosen(), Chosen: c.chosen, Refused: c.refused, Why: c.why,
	}
	if c.pool != nil {
		card.Pool = c.pool.drawn(c.pool.usedBy())
	}
	return card
}

func (c addCard) account() setup.Adding {
	adding := setup.Adding{Label: c.label.value(), Plan: c.planChosen()}
	if c.pool != nil {
		adding.Pool, adding.NewPool = c.pool.placed()
	}
	return adding
}

func (c addCard) pressed(key tea.KeyPressMsg) (addCard, bool) {
	if field := c.typedIn(); field != nil {
		ok := c.typed(field, key)
		return c, ok
	}
	by, ok := moved(key)
	switch {
	case !ok:
	case c.chosen == setup.PoolField:
		pool := c.pool.moved(by)
		c.pool, c.form = &pool, c.unrefused(setup.PoolField)
	default:
		c.plan, c.form = planMoved(c.plan, by, len(setup.AddPlans())), c.unrefused(setup.PlanField)
	}
	return c, ok
}

func (c addCard) pasted(text string) addCard {
	if field := c.typedIn(); field != nil {
		c.retyped(field, field.pasted(text))
	}
	return c
}

func (c *addCard) typedIn() *entry {
	if c.chosen == setup.LabelField {
		return &c.label
	}
	return nil
}

func (c addCard) makingPool() bool {
	if c.pool == nil {
		return false
	}
	_, chosen := c.pool.choice()
	return !chosen
}

func (m Model) addPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.add = nil
		return m, nil
	case "enter":
		if m.add.makingPool() {
			m.newPool = newPoolOpened(m.add.pool.made)
			return m, nil
		}
		if m.status.checksOut() {
			return m, nil
		}
		card := *m.add
		card.checking = true
		m.add = &card
		return m, m.jobs.read(checkAdding(m.steps, card.account()))
	case "tab":
		card := *m.add
		card.form = card.next(card.fields())
		m.add = &card
		return m, nil
	}
	if card, ok := m.add.pressed(key); ok {
		m.add = &card
	}
	return m, nil
}

type addCheckedMsg struct {
	adding accounts.Adding
	err    error
}

func checkAdding(steps Steps, adding setup.Adding) job {
	return func(context.Context) tea.Msg {
		checked, err := steps.CheckAdding(adding)
		return addCheckedMsg{adding: checked, err: err}
	}
}

func (m Model) addChecked(msg addCheckedMsg) (Model, tea.Cmd) {
	if m.add == nil {
		return m, nil
	}
	card := *m.add
	card.checking = false
	if refused, ok := errors.AsType[*setup.Refused](msg.err); ok {
		card.form = card.refusing(refused)
		m.add = &card
		return m, nil
	}
	m.add = nil
	if msg.err != nil {
		m.walk, m.accountsFailed = m.walk.finished(msg.err), dashboard.AccountsNotChecked
		return m, nil
	}
	return m.tokenFor(msg.adding)
}

func (m Model) tokenFor(adding accounts.Adding) (Model, tea.Cmd) {
	return m.making(setup.TokenFor{Account: adding.Account, NewPool: adding.NewPool, Add: true, Organizations: m.organizations()})
}
