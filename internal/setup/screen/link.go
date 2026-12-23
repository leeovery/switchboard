package screen

import (
	"context"
	"errors"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
)

type linkedMsg struct {
	found setup.LinkFound
	again bool
	err   error
}

func linkClaude(steps Steps) job {
	return func(ctx context.Context) tea.Msg {
		found, err := steps.Link(ctx)
		return asked(ctx, linkedMsg{found: found, err: err})
	}
}

// Once ctx is done the asking was stopped, so what it found isn't what the shell runs.
func asked(ctx context.Context, msg linkedMsg) tea.Msg {
	if ctx.Err() != nil {
		return nil
	}
	return msg
}

func (m Model) asking() bool {
	w := m.walk
	return w.step == dashboard.SetupLink && !w.done && !m.linkEnded
}

// The offer card opens only after Link, never on asking again. What a failed step found is never
// shown, as it isn't what the step left.
func (m Model) linked(msg linkedMsg) (Model, tea.Cmd) {
	switch {
	case m.walk.step != dashboard.SetupLink:
		return m, nil
	case errors.Is(msg.err, accounts.ErrInterrupted):
		return m, tea.Quit
	case msg.err != nil:
		m.walk = m.walk.finished(msg.err)
		return m, nil
	}
	found := msg.found
	m.found, m.link = &found, cleanLink(&found)
	switch s := found.Shell.Situation; {
	case (s == setup.OfferLine || s == setup.OfferCompletions) && !msg.again:
		m.offer = &offerCard{}
	case found.Shell.Final():
		return m.ending()
	}
	m.walk = m.walk.finished(nil)
	return m, nil
}

func (m Model) checkable() bool {
	w := m.walk
	return w.step == dashboard.SetupLink && w.done && w.failed == nil && !m.linkEnded && m.found != nil && m.found.Shell.Remedy().Checkable
}

func (m Model) checkingAgain() (Model, tea.Cmd) {
	steps, found := m.steps, *m.found
	m.walk = m.walk.keeping()
	m.walk.done, m.spins = false, m.spins+1
	again := m.jobs.read(m.walk.keep(func(ctx context.Context) tea.Msg {
		again, err := steps.AskAgain(ctx, found)
		return asked(ctx, linkedMsg{found: again, again: true, err: err})
	}))
	return m, tea.Batch(again, m.armSpin())
}

type offerCard struct {
	adding bool
}

func (c *offerCard) drawn() *dashboard.SetupOfferCard {
	if c == nil {
		return nil
	}
	return &dashboard.SetupOfferCard{Adding: c.adding}
}

func (m Model) offerPressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := key.String()
	switch {
	case m.offer.adding:
		if k == "q" {
			return m, tea.Quit
		}
	case k == "enter":
		return m.addingLine()
	case k == "n" || k == "esc":
		m.offer = nil
		if m.found.Shell.Final() {
			return m.ending()
		}
	}
	return m, nil
}

type addedMsg struct {
	found setup.LinkFound
	err   error
}

func (m Model) addingLine() (Model, tea.Cmd) {
	steps, found := m.steps, *m.found
	m.walk = m.walk.keeping()
	m.offer, m.spins = &offerCard{adding: true}, m.spins+1
	add := m.jobs.write(m.walk.keep(func(context.Context) tea.Msg {
		added, err := steps.AddLine(found)
		return addedMsg{found: added, err: err}
	}))
	return m, tea.Batch(add, m.armSpin())
}

func (m Model) added(msg addedMsg) (Model, tea.Cmd) {
	m.offer = nil
	if msg.err != nil {
		m.walk = m.walk.finished(msg.err)
		return m, nil
	}
	found := msg.found
	m.found, m.link = &found, cleanLink(&found)
	switch {
	case found.Shell.Situation == setup.LineAdded:
		return m.checkingAgain()
	case found.Shell.Final():
		return m.ending()
	}
	return m, nil
}

func (m Model) linkEntered() (tea.Model, tea.Cmd) {
	if m.linkEnded {
		return m.movedOn()
	}
	return m.ending()
}

type hookedMsg struct {
	said setup.Said
}

// The step is under way till the hook is installed, so Skill doesn't write before it has.
func (m Model) ending() (Model, tea.Cmd) {
	m.walk = m.walk.keeping()
	m.linkEnded, m.walk.done = true, false
	steps := m.steps
	return m, m.jobs.write(m.walk.keep(func(context.Context) tea.Msg {
		return hookedMsg{said: steps.SessionHook()}
	}))
}

func (m Model) hooked(msg hookedMsg) Model {
	said := msg.said
	said.Detail = prose.Clean(said.Detail)
	m.hook = &said
	m.walk = m.walk.finished(nil)
	return m
}

// cleanLink leaves File as it is, as setup writes to it. What's offered to copy keeps its spacing.
func cleanLink(found *setup.LinkFound) *setup.LinkFound {
	if found == nil {
		return nil
	}
	cleaned := *found
	cleaned.Led = prose.Clean(found.Led)
	cleaned.Said = slices.Clone(found.Said)
	for i := range cleaned.Said {
		cleaned.Said[i].Detail = prose.Clean(cleaned.Said[i].Detail)
	}
	sh := &cleaned.Shell
	sh.Said.Detail, sh.Where, sh.Rival, sh.Front = prose.Clean(sh.Said.Detail), prose.Clean(sh.Where), prose.Clean(sh.Rival), prose.Clean(sh.Front)
	sh.Line, sh.Dir = prose.Visible(sh.Line), prose.Visible(sh.Dir)
	return &cleaned
}
