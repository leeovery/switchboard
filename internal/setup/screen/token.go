package screen

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/setuptoken"
)

type tokenCard struct {
	f                 setup.TokenFor
	told              makingTold
	stop              context.CancelFunc
	step              setup.MakingStep
	address           setup.Making
	since             time.Time
	stopping, pasting bool
	unsaved           *setup.Unsaved
	madeUnsaved       bool
}

func (c tokenCard) stage() dashboard.TokenStage {
	switch {
	case c.unsaved != nil:
		return dashboard.TokenUnsaved
	case c.step >= setup.TokenMade:
		return dashboard.TokenChecking
	case c.stopping:
		return dashboard.TokenStopping
	case c.step >= setup.AddressReady:
		return dashboard.TokenWaiting
	}
	return dashboard.TokenStarting
}

func (c tokenCard) stopped(pasting bool) *tokenCard {
	c.stopping, c.pasting = true, pasting
	c.stop()
	return &c
}

func (c tokenCard) notSaved(why string) *tokenCard {
	unsaved := setup.Tokened{Result: setup.TokenNotSaved, Why: why, Shown: c.unsaved.Shown}.Unsaved().Clean()
	c.unsaved = &unsaved
	return &c
}

func (c tokenCard) showing(tokened setup.Tokened) *tokenCard {
	unsaved := tokened.Unsaved().Clean()
	c.unsaved, c.madeUnsaved = &unsaved, true
	return &c
}

func (c tokenCard) backTo() *tokenCard {
	if !c.madeUnsaved {
		return nil
	}
	return &c
}

func (c tokenCard) unopened() bool {
	return c.address.Opened == setuptoken.NotOpened
}

func (c tokenCard) drawn(now time.Time) *dashboard.SetupTokenCard {
	d := &dashboard.SetupTokenCard{Name: c.f.Name(), Stage: c.stage()}
	switch d.Stage {
	case dashboard.TokenWaiting:
		d.Waited, d.Opening, d.Private = now.Sub(c.since), prose.Clean(c.address.Opening()), c.address.Opened == setuptoken.OpenedPrivately
		if d.Unopened = c.unopened(); d.Unopened {
			d.Address = c.address.Address.Reveal()
		}
	case dashboard.TokenUnsaved:
		d.Unsaved = *c.unsaved
	}
	return d
}

// Steps are held as they come, so the making never waits on the screen. ended is kept for Run
// too, as the screen can go before it hears.
type makingTold struct {
	making int
	steps  chan setup.Making
	ended  chan tea.Msg
	kept   chan tokenedMsg
}

type makingMsg struct {
	making int
	at     setup.Making
}

type tokenedMsg struct {
	making  int
	tokened setup.Tokened
	err     error
}

func (t makingTold) next(ctx context.Context) tea.Msg {
	select {
	case at := <-t.steps:
		return makingMsg{making: t.making, at: at}
	case end := <-t.ended:
		// Every step was told before the making ended, so one still held is heard first.
		select {
		case at := <-t.steps:
			t.ended <- end
			return makingMsg{making: t.making, at: at}
		default:
			return end
		}
	case <-ctx.Done():
		return nil
	}
}

func (m Model) making(f setup.TokenFor) (Model, tea.Cmd) {
	m.makings++
	m.spins++
	// One place for each step, so the making never waits on the screen.
	told := makingTold{making: m.makings, steps: make(chan setup.Making, int(setup.CheckingToken)), ended: make(chan tea.Msg, 1), kept: make(chan tokenedMsg, 1)}
	ctx, stop := context.WithCancel(m.jobs.ctx)
	m.token = &tokenCard{f: f, told: told, stop: stop}
	m.held = m.held.with(heldToken{making: told.making, f: f, kept: told.kept})
	begin := m.jobs.begin(makeToken(m.jobs, m.steps, ctx, stop, f, told), told.ended)
	return m, tea.Batch(begin, m.listen(), m.armSpin())
}

func makeToken(js *jobs, steps Steps, ctx context.Context, stop context.CancelFunc, f setup.TokenFor, told makingTold) job {
	return func(runs context.Context) tea.Msg {
		defer stop()
		ended := tokenedMsg{making: told.making, tokened: setup.Tokened{Result: setup.TokenCancelled}}
		if done, ok := js.turn(ctx); ok {
			defer done()
			ended.tokened, ended.err = steps.MakeToken(ctx, f, func(at setup.Making) {
				select {
				case told.steps <- at:
				case <-runs.Done():
				}
			})
		}
		told.kept <- ended
		return ended
	}
}

func (m Model) makingCard() *tokenCard {
	switch {
	case m.paste != nil:
		return m.paste.from
	case m.which != nil:
		return m.which.from
	}
	return m.token
}

func (m Model) holding(holding func()) {
	if holding != nil && (m.makingCard() != nil || len(m.held) > 0) {
		holding()
	}
}

func (m Model) listen() tea.Cmd {
	told := m.token.told
	return m.await(m.jobs.read(told.next))
}

func (m Model) madeStep(msg makingMsg) (Model, tea.Cmd) {
	if m.token == nil || m.token.told.making != msg.making {
		return m, nil
	}
	card := *m.token
	card.step = msg.at.Step
	if msg.at.Step == setup.AddressReady {
		card.address, card.since = msg.at, m.now()
	}
	m.token = &card
	return m, m.listen()
}

func (m Model) tokened(msg tokenedMsg) (Model, tea.Cmd) {
	card := m.token
	if card == nil || card.told.making != msg.making {
		return m, nil
	}
	m, cmd := m.ended(*card, msg)
	if msg.tokened.InterruptHeld {
		m.interrupted = true
		return m, tea.Quit
	}
	return m, cmd
}

func (m Model) ended(card tokenCard, msg tokenedMsg) (Model, tea.Cmd) {
	switch r := msg.tokened.Result; {
	case msg.err != nil:
		m.token, m.held = nil, m.held.without(card.told.making)
		return m.tokenSaved(card.f, card.told.making, "", msg.err)
	case r == setup.TokenSaved:
		m.token = nil
		return m.tokenSaved(card.f, card.told.making, msg.tokened.ID, nil)
	case r == setup.TokenAsked:
		m.token = nil
		m.which = whichAsked(card.f, msg.tokened, &card)
		return m, nil
	case r == setup.TokenCancelled && card.pasting:
		return m.pasting(card.f, nil), nil
	case r == setup.TokenCancelled || r == setup.TokenInterrupted:
		m.token = nil
		return m, nil
	}
	unsaved := msg.tokened.Unsaved().Clean()
	card.unsaved = &unsaved
	card.madeUnsaved = msg.tokened.Result == setup.TokenUnread || msg.tokened.Result == setup.TokenNotSaved
	m.token = &card
	if msg.tokened.Result == setup.TokenNotSaved {
		return m.askAgain()
	}
	return m, nil
}

func (m Model) tokenPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	card := *m.token
	stage := card.stage()
	switch key.String() {
	case "esc":
		switch stage {
		case dashboard.TokenStarting, dashboard.TokenWaiting:
			m.token = card.stopped(false)
		case dashboard.TokenUnsaved:
			m.token = nil
		}
	case "p":
		switch stage {
		case dashboard.TokenStarting, dashboard.TokenWaiting:
			m.token = card.stopped(true)
		case dashboard.TokenUnsaved:
			return m.pasting(card.f, card.backTo()), nil
		}
	case "o":
		if stage == dashboard.TokenWaiting && !card.unopened() {
			return m, m.reopen(card.address)
		}
	case "c":
		if stage == dashboard.TokenWaiting && card.unopened() {
			return m, copied(m.page().Copies("c"))
		}
	case "enter":
		if stage == dashboard.TokenUnsaved && card.unsaved.Again {
			return m.madeOnceChecked(card.f)
		}
	}
	return m, nil
}

// madeOnceChecked begins nothing while any account's check is out, so the token is compared with
// every account.
func (m Model) madeOnceChecked(f setup.TokenFor) (Model, tea.Cmd) {
	if m.status.checksOut() {
		return m, nil
	}
	f.Organizations = m.organizations()
	return m.making(f)
}

type reopenedMsg struct {
	err error
}

func (m Model) reopen(at setup.Making) tea.Cmd {
	steps := m.steps
	return m.jobs.read(func(ctx context.Context) tea.Msg {
		return reopenedMsg{err: steps.Reopen(ctx, at)}
	})
}

func (m Model) reopened(msg reopenedMsg) Model {
	if msg.err != nil {
		logger.Warn("couldn't open the sign-in address again", "error", msg.err)
	}
	return m
}
