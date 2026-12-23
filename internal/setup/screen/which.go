package screen

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
)

type whichCard struct {
	f      setup.TokenFor
	ended  setup.Tokened
	asked  *setup.Asked
	from   *tokenCard
	chosen int
	saving bool
	kept   chan answeredMsg
}

func whichAsked(f setup.TokenFor, ended setup.Tokened, from *tokenCard) *whichCard {
	return &whichCard{f: f, ended: ended, asked: ended.Asked, from: from}
}

func (c whichCard) drawn(now time.Time) *dashboard.SetupWhichCard {
	ask := c.asked.Asking(now)
	for i, says := range ask.Says {
		ask.Says[i] = prose.Clean(says)
	}
	for i, choice := range ask.Choices {
		ask.Choices[i].Label = prose.Clean(choice.Label)
	}
	return &dashboard.SetupWhichCard{Label: prose.Clean(c.f.Name()), Ask: ask, Chosen: c.chosen}
}

// On esc a token made is shown in its making's card, as it lasts a year on the account.
func (m Model) whichPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	card := *m.which
	switch key.String() {
	case "esc":
		m.which, m.token = nil, card.from
		if card.made() {
			m.token = card.from.showing(card.ended)
		}
		return m, nil
	case "enter":
		card.saving, card.kept = true, make(chan answeredMsg, 1)
		m.which = &card
		return m, m.jobs.write(answer(m.steps, card.asked, card.chosen, card.kept))
	case "up", "k":
		card.chosen = max(card.chosen-1, 0)
	case "down", "j":
		card.chosen = min(card.chosen+1, len(card.asked.Question.Choices))
	}
	m.which = &card
	return m, nil
}

type answeredMsg struct {
	tokened setup.Tokened
	err     error
}

func answer(steps Steps, asked *setup.Asked, choice int, kept chan<- answeredMsg) job {
	return func(ctx context.Context) tea.Msg {
		tokened, err := steps.Answer(ctx, asked, asked.Answered(choice))
		ended := answeredMsg{tokened: tokened, err: err}
		kept <- ended
		return ended
	}
}

func (m Model) answered(msg answeredMsg) (Model, tea.Cmd) {
	if m.which == nil {
		return m, nil
	}
	card := *m.which
	m.which = nil
	switch r := msg.tokened.Result; {
	case msg.err != nil || r == setup.TokenSaved:
		return m.tokenSaved(card.f, makingOf(card.from), msg.tokened.ID, msg.err)
	case r == setup.TokenAsked:
		m.which = whichAsked(card.f, msg.tokened, card.from)
	case r == setup.TokenCancelled:
	case card.made():
		if len(msg.tokened.Shown) > 0 {
			m.held = m.held.unsavedAs(card.from.told.making, msg.tokened)
		}
		m.token = card.from.showing(msg.tokened)
	default:
		unsaved := msg.tokened.Unsaved().Clean()
		m.token = &tokenCard{f: card.f, unsaved: &unsaved}
	}
	return m, nil
}

func (c whichCard) made() bool {
	return c.from != nil && len(c.ended.Shown) > 0
}
