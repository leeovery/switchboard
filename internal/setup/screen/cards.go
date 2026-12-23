package screen

import (
	"context"
	"errors"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
)

type form struct {
	chosen, refused setup.Field
	why             string
}

func (f form) next(fields []setup.Field) form {
	f.chosen = fields[(slices.Index(fields, f.chosen)+1)%len(fields)]
	return f
}

func (f *form) typed(field *entry, key tea.KeyPressMsg) bool {
	now, ok := field.pressed(key)
	f.retyped(field, now)
	return ok
}

func (f *form) retyped(field *entry, now entry) {
	if f.refused == f.chosen && now.value() != field.value() {
		f.refused, f.why = setup.NoField, ""
	}
	*field = now
}

func (f form) unrefused(field setup.Field) form {
	if f.refused == field {
		f.refused, f.why = setup.NoField, ""
	}
	return f
}

func (f form) refusing(refused *setup.Refused) form {
	return f.refusedAt(refused.Field, refused.Why)
}

func (f form) refusedAt(field setup.Field, why string) form {
	f.refused, f.why = field, prose.Clean(why)
	return f
}

func moved(key tea.KeyPressMsg) (by int, ok bool) {
	switch key.String() {
	case "left":
		return -1, true
	case "right":
		return 1, true
	}
	return 0, false
}

// From noPlan, ← chooses the last plan and → the first.
func planMoved(plan, by, plans int) int {
	if plan == noPlan && by < 0 {
		return plans - 1
	}
	return min(max(plan+by, 0), plans-1)
}

type editCard struct {
	form
	opened         setup.Reviewed
	label, reserve entry
	plan           int
	pool           *poolField
	primary        bool
	saving         bool
}

func editing(a setup.Reviewed, review *setup.Review) *editCard {
	plan := max(slices.Index(a.PlanChoices(), a.PlanChosen()), 0)
	c := &editCard{chosen: setup.LabelField, opened: a, label: entryOf(a.Label), reserve: entryOf(a.ReserveTyped()), plan: plan}
	if review != nil && len(review.Pools) > 1 {
		c.pool = poolOf(review, a.Pool)
	}
	return c
}

func (c editCard) fields() []setup.Field {
	if c.pool == nil {
		return []setup.Field{setup.LabelField, setup.PlanField, setup.PrimaryField, setup.ReserveField}
	}
	return []setup.Field{setup.LabelField, setup.PlanField, setup.PoolField, setup.PrimaryField, setup.ReserveField}
}

func (c editCard) moving() bool {
	if c.pool == nil {
		return false
	}
	p, ok := c.pool.choice()
	return !ok || p.Held || !config.SamePool(p.ID, c.opened.Pool)
}

// primaryHeld means Primary shows yes and can't change.
func (c editCard) primaryHeld() bool {
	if !c.moving() {
		return c.opened.Primary
	}
	p, ok := c.pool.choice()
	return ok && !p.Accounts
}

func (c editCard) hints() (primary, reserve string) {
	if c.pool == nil {
		return "", ""
	}
	p, ok := c.pool.choice()
	if !ok {
		p = setup.NewPoolChoice
	}
	return p.PrimaryHint(), p.ReserveHint()
}

func (c editCard) drawn() *dashboard.SetupEditCard {
	plans := c.opened.PlanChoices()
	primaryHint, reserveHint := c.hints()
	card := &dashboard.SetupEditCard{
		Name: c.opened.Name(), Label: c.label.field(c.chosen == setup.LabelField), Reserve: c.reserve.field(c.chosen == setup.ReserveField),
		Plans: plans, Plan: plans[c.plan], Primary: c.primary || c.primaryHeld(), PrimaryHint: primaryHint, ReserveHint: reserveHint,
		Chosen: c.chosen, Refused: c.refused, Why: c.why,
	}
	if c.pool != nil {
		card.Pool = c.pool.drawn(setup.MovingHint)
	}
	return card
}

// Primary isn't asked for where it's held: accounts marks an account moved into an empty pool
// primary itself.
func (c editCard) edit() (setup.Edit, bool) {
	var e setup.Edit
	if label := c.label.value(); label != c.opened.Label {
		e.Label = &label
	}
	if plan := c.opened.PlanChoices()[c.plan]; plan != c.opened.PlanChosen() {
		e.Plan = &plan
	}
	if c.moving() {
		id, made := c.pool.placed()
		if e.NewPool = made; made == nil {
			e.Pool = &id
		}
	}
	e.Reserve = c.opened.ReserveChange(c.reserve.value())
	e.Primary = c.primary && (c.moving() || !c.opened.Primary)
	return e, e.Label != nil || e.Plan != nil || e.Pool != nil || e.NewPool != nil || e.Reserve != nil || e.Primary
}

func (c editCard) pressed(key tea.KeyPressMsg) (editCard, bool) {
	if field := c.typedIn(); field != nil {
		ok := c.typed(field, key)
		return c, ok
	}
	by, ok := moved(key)
	switch {
	case !ok:
	case c.chosen == setup.PlanField:
		c.plan = planMoved(c.plan, by, len(c.opened.PlanChoices()))
	case c.chosen == setup.PoolField:
		pool := c.pool.moved(by)
		c.pool, c.form, c.primary = &pool, c.unrefused(setup.PoolField), false
	case !c.primaryHeld():
		c.primary = by > 0
	}
	return c, ok
}

func (c editCard) makingPool() bool {
	if c.pool == nil {
		return false
	}
	_, chosen := c.pool.choice()
	return !chosen
}

func (c editCard) pasted(text string) editCard {
	if field := c.typedIn(); field != nil {
		c.retyped(field, field.pasted(text))
	}
	return c
}

func (c *editCard) typedIn() *entry {
	switch c.chosen {
	case setup.LabelField:
		return &c.label
	case setup.ReserveField:
		return &c.reserve
	}
	return nil
}

type removeCard struct {
	id, name, refused string
	removing          bool
}

func (c removeCard) drawn() *dashboard.SetupRemoveCard {
	return &dashboard.SetupRemoveCard{Name: c.name, Refused: c.refused}
}

func (m Model) carded() bool {
	return m.add != nil || m.edit != nil || m.newPool != nil || m.remove != nil || m.token != nil || m.paste != nil || m.which != nil || m.reserve != nil || m.offer != nil
}

func (m Model) cardPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.String() == "ctrl+c":
		return m, tea.Quit
	case m.newPool != nil:
		if m.newPool.checking {
			return m, nil
		}
		return m.newPoolPressed(key)
	case m.add != nil && !m.add.checking:
		return m.addPressed(key)
	case m.edit != nil && !m.edit.saving:
		return m.editPressed(key)
	case m.remove != nil && !m.remove.removing:
		return m.removePressed(key)
	case m.paste != nil && !m.paste.checking:
		return m.pastePressed(key)
	case m.which != nil && !m.which.saving:
		return m.whichPressed(key)
	case m.reserve != nil && !m.reserve.saving:
		return m.reservePressed(key)
	case m.token != nil:
		return m.tokenPressed(key)
	case m.offer != nil:
		return m.offerPressed(key)
	}
	return m, nil
}

func (m Model) editPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.edit = nil
		return m, nil
	case "enter":
		if m.edit.makingPool() {
			m.newPool = newPoolOpened(m.edit.pool.made)
			return m, nil
		}
		return m.saved()
	case "tab":
		card := *m.edit
		card.form = card.next(card.fields())
		m.edit = &card
		return m, nil
	}
	if card, ok := m.edit.pressed(key); ok {
		m.edit = &card
	}
	return m, nil
}

type editedMsg struct {
	err error
}

func (m Model) saved() (tea.Model, tea.Cmd) {
	edit, asks := m.edit.edit()
	if !asks {
		m.edit = nil
		return m, nil
	}
	card := *m.edit
	card.saving = true
	m.edit = &card
	return m, m.jobs.write(editAccount(m.steps, card.opened.ID, edit))
}

func editAccount(steps Steps, id string, edit setup.Edit) job {
	return func(context.Context) tea.Msg {
		_, err := steps.EditAccount(id, edit)
		return editedMsg{err: err}
	}
}

func (m Model) editSaved(msg editedMsg) (Model, tea.Cmd) {
	if refused, ok := errors.AsType[*setup.Refused](msg.err); ok && m.edit != nil {
		card := *m.edit
		card.saving, card.form = false, card.refusing(refused)
		m.edit = &card
		return m, nil
	}
	m.edit = nil
	return m.changed(msg.err)
}

func (m Model) changed(err error) (Model, tea.Cmd) {
	if err == nil {
		m.rereading = true
		return m.askAgain()
	}
	m.walk, m.accountsFailed = m.walk.finished(err), dashboard.AccountsNotSaved
	if _, left := errors.AsType[*accounts.TokenFileLeft](err); left {
		m.accountsFailed = dashboard.AccountsNotDeleted
		return m.askAgain()
	}
	return m, nil
}

func (m Model) removePressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.remove = nil
	case "enter":
		card := *m.remove
		card.removing = true
		m.remove = &card
		return m, m.jobs.write(removeAccount(m.steps, card.id))
	}
	return m, nil
}

type removedMsg struct {
	err error
}

func removeAccount(steps Steps, id string) job {
	return func(context.Context) tea.Msg {
		_, err := steps.RemoveAccount(id)
		return removedMsg{err: err}
	}
}

func (m Model) removed(msg removedMsg) (Model, tea.Cmd) {
	if refused, ok := errors.AsType[*setup.Refused](msg.err); ok && m.remove != nil {
		card := *m.remove
		card.removing, card.refused = false, prose.Clean(refused.Why)
		m.remove = &card
		return m, nil
	}
	m.remove = nil
	return m.changed(msg.err)
}

type primaryMsg struct {
	err error
}

func (m Model) madePrimary(a setup.Reviewed) (Model, tea.Cmd) {
	if a.Primary {
		return m, nil
	}
	m.marking++
	id, steps := a.ID, m.steps
	return m, m.jobs.write(func(context.Context) tea.Msg {
		_, err := steps.EditAccount(id, setup.Edit{Primary: true})
		return primaryMsg{err: err}
	})
}

func (m Model) marked(msg primaryMsg) (Model, tea.Cmd) {
	m.marking--
	return m.changed(msg.err)
}
