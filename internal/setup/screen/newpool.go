package screen

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
)

type newPoolCard struct {
	label    entry
	dirs     []entry
	chosen   int
	refused  setup.Field
	dir      int
	why      string
	checking bool
}

func newPoolOpened(held *accounts.NewPool) *newPoolCard {
	c := &newPoolCard{}
	if held != nil {
		c.label = entryOf(held.Label)
		for _, d := range held.Dirs {
			c.dirs = append(c.dirs, entryOf(d))
		}
	}
	if len(c.dirs) == 0 {
		c.dirs = []entry{{}}
	}
	return c
}

func (c newPoolCard) another() int {
	return len(c.dirs) + 1
}

func (c *newPoolCard) typedIn() (*entry, setup.Field, int) {
	switch {
	case c.chosen == 0:
		return &c.label, setup.PoolLabelField, 0
	case c.chosen < c.another():
		return &c.dirs[c.chosen-1], setup.DirsField, c.chosen - 1
	}
	return nil, setup.NoField, 0
}

func (c newPoolCard) retyped(now entry) newPoolCard {
	field, of, dir := c.typedIn()
	if field == nil {
		return c
	}
	if c.refused == of && (of != setup.DirsField || c.dir == dir) && now.value() != field.value() {
		c.refused, c.why = setup.NoField, ""
	}
	*field = now
	return c
}

func (c newPoolCard) pressed(key tea.KeyPressMsg) (newPoolCard, bool) {
	field, _, _ := c.typedIn()
	if field == nil {
		return c, false
	}
	now, ok := field.pressed(key)
	return c.retyped(now), ok
}

func (c newPoolCard) pasted(text string) newPoolCard {
	if field, _, _ := c.typedIn(); field != nil {
		return c.retyped(field.pasted(text))
	}
	return c
}

// pool skips empty directories: the second result is each given one's place on the card.
func (c newPoolCard) pool() (accounts.NewPool, []int) {
	pool := accounts.NewPool{Label: c.label.value()}
	var at []int
	for i, d := range c.dirs {
		if dir := strings.TrimSpace(d.value()); dir != "" {
			pool.Dirs, at = append(pool.Dirs, dir), append(at, i)
		}
	}
	return pool, at
}

func (c newPoolCard) drawn() *dashboard.SetupNewPoolCard {
	dirs := make([]dashboard.Field, len(c.dirs))
	for i, d := range c.dirs {
		dirs[i] = d.field(c.chosen == i+1)
	}
	return &dashboard.SetupNewPoolCard{
		Label: c.label.field(c.chosen == 0), Dirs: dirs, Chosen: c.chosen,
		Refused: c.refused, Dir: c.dir, Why: c.why,
	}
}

func (m Model) newPoolPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	card := *m.newPool
	switch key.String() {
	case "esc":
		m.newPool = nil
		return m, nil
	case "tab":
		card.chosen = (card.chosen + 1) % (card.another() + 1)
	case "enter":
		if card.chosen == card.another() {
			card.dirs = append(card.dirs, entry{})
			card.chosen = len(card.dirs)
			break
		}
		card.checking = true
		m.newPool = &card
		pool, _ := card.pool()
		return m, m.jobs.read(checkPool(m.steps, pool))
	default:
		if now, ok := card.pressed(key); ok {
			card = now
		}
	}
	m.newPool = &card
	return m, nil
}

type poolCheckedMsg struct {
	pool    accounts.NewPool
	checked setup.CheckedPool
	err     error
}

func checkPool(steps Steps, pool accounts.NewPool) job {
	return func(context.Context) tea.Msg {
		checked, err := steps.CheckPool(pool)
		return poolCheckedMsg{pool: pool, checked: checked, err: err}
	}
}

func (m Model) poolChecked(msg poolCheckedMsg) (Model, tea.Cmd) {
	if m.newPool == nil {
		return m, nil
	}
	card := *m.newPool
	card.checking = false
	if refused, ok := errors.AsType[*setup.Refused](msg.err); ok {
		_, at := card.pool()
		card.refused, card.why, card.dir = refused.Field, prose.Clean(refused.Why), 0
		if refused.Field == setup.DirsField && refused.Dir < len(at) {
			card.dir = at[refused.Dir]
		}
		m.newPool = &card
		return m, nil
	}
	m.newPool = nil
	if msg.err != nil {
		m.add, m.edit = nil, nil
		m.walk, m.accountsFailed = m.walk.finished(msg.err), dashboard.AccountsNotChecked
		return m, nil
	}
	pool := msg.pool
	pool.Dirs = msg.checked.Dirs
	switch {
	case m.add != nil:
		add := *m.add
		held := add.pool.holding(pool, msg.checked.Missing)
		add.pool = &held
		add.form = add.unrefused(setup.PoolField)
		m.add = &add
	case m.edit != nil:
		edit := *m.edit
		held := edit.pool.holding(pool, msg.checked.Missing)
		edit.pool = &held
		edit.form = edit.unrefused(setup.PoolField)
		m.edit = &edit
	}
	return m, nil
}
