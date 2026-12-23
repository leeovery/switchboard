package screen

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/setup"
)

type pasteCard struct {
	form
	f        setup.TokenFor
	from     *tokenCard
	token    entry
	checking bool
	kept     chan pastedMsg
}

func (m Model) pasting(f setup.TokenFor, from *tokenCard) Model {
	m.token = nil
	m.paste = &pasteCard{chosen: setup.TokenField, f: f, from: from, token: entry{hidden: true}}
	return m
}

func (c pasteCard) drawn() *dashboard.SetupPasteCard {
	return &dashboard.SetupPasteCard{Name: c.f.Name(), Token: c.token.field(!c.checking), Checking: c.checking, Why: c.why}
}

func (c pasteCard) pasted(text string) pasteCard {
	c.retyped(&c.token, c.token.pasted(text))
	return c
}

func (m Model) pastePressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.token, m.paste = m.paste.from, nil
		return m, nil
	case "enter":
		return m.pasteSaving()
	}
	card := *m.paste
	if card.typed(&card.token, key) {
		m.paste = &card
	}
	return m, nil
}

// It does nothing while any account's check is out, so the token is compared with every account.
func (m Model) pasteSaving() (tea.Model, tea.Cmd) {
	if m.status.checksOut() {
		return m, nil
	}
	card := *m.paste
	card.checking, card.kept = true, make(chan pastedMsg, 1)
	card.f.Organizations = m.organizations()
	m.paste = &card
	m.spins++
	return m, tea.Batch(m.jobs.write(pasteToken(m.steps, card.f, card.token.value(), card.kept)), m.armSpin())
}

type pastedMsg struct {
	tokened setup.Tokened
	err     error
}

func pasteToken(steps Steps, f setup.TokenFor, pasted string, kept chan<- pastedMsg) job {
	return func(ctx context.Context) tea.Msg {
		tokened, err := steps.PasteToken(ctx, f, pasted)
		ended := pastedMsg{tokened: tokened, err: err}
		kept <- ended
		return ended
	}
}

func (m Model) pasteSaved(msg pastedMsg) (Model, tea.Cmd) {
	if m.paste == nil {
		return m, nil
	}
	card := *m.paste
	switch r := msg.tokened.Result; {
	case msg.err != nil && card.from != nil:
		why := redact.Text(msg.err.Error(), card.token.value())
		logger.Warn("a token pasted couldn't be saved", card.f.Logged("error", why)...)
		m.token, m.paste = card.from.notSaved(why), nil
		return m.askAgain()
	case msg.err != nil:
		m.paste = nil
		return m.tokenSaved(card.f, makingOf(card.from), "", msg.err)
	case r == setup.TokenSaved:
		m.paste = nil
		return m.tokenSaved(card.f, makingOf(card.from), msg.tokened.ID, nil)
	case r == setup.TokenCancelled:
		m.paste = nil
		return m, nil
	case r == setup.TokenAsked:
		m.paste = nil
		m.which = whichAsked(card.f, msg.tokened, card.from)
		return m, nil
	}
	card.checking, card.token = false, entry{hidden: true}
	card.form = card.refusedAt(setup.TokenField, msg.tokened.Refusal())
	m.paste = &card
	return m, nil
}

func (m Model) tokenSaved(f setup.TokenFor, making int, id string, err error) (Model, tea.Cmd) {
	if err == nil {
		m.madeFor, m.held = id, m.held.savedFor(f, making)
	}
	return m.changed(err)
}
