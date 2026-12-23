package screen

import (
	"context"
	"errors"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/setup"
)

type Ending int

const (
	// Paused is setup left before Done.
	Paused Ending = iota
	Finished
	ToDashboard
	Failed
)

// Left is how setup's screen was left. Unsaved includes every token made that isn't known saved,
// which the caller must show. Interrupted asks the caller to end as for an interrupt.
type Left struct {
	Ending      Ending
	Err         error
	Summary     setup.Summary
	Unsaved     []TokenLeft
	Interrupted bool
}

type TokenLeft struct {
	For     string
	Tokened setup.Tokened
}

func (l Left) UnsavedPrinted() []string {
	var lines []string
	for i, u := range l.Unsaved {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(append(lines, "For "+u.For+":"), u.Tokened.Printed()...)
	}
	return lines
}

type walk struct {
	step        dashboard.SetupStep
	passed      []dashboard.SetupStep
	done        bool
	failed      error
	toDashboard bool
	// kept also holds the last job's outcome, for Run to take in if the screen goes first.
	kept chan tea.Msg
}

// A step with no action is done on reaching it.
var actions = map[dashboard.SetupStep]func(Steps) job{
	dashboard.SetupPriming: readDay,
	dashboard.SetupService: serviceStep,
	dashboard.SetupLink:    linkClaude,
	dashboard.SetupSkill:   skill,
}

func openingOn(step dashboard.SetupStep) walk {
	step = min(max(step, dashboard.SetupAccounts), dashboard.SetupDone)
	return walk{step: step, passed: dashboard.SetupSteps()[:step]}.reached(step)
}

// Accounts has no action, but is done only once the accounts are read.
func (w walk) reached(step dashboard.SetupStep) walk {
	_, acts := actions[step]
	w.step, w.done, w.failed = step, !acts && step != dashboard.SetupAccounts, nil
	return w.keeping()
}

func (w walk) keeping() walk {
	w.kept = make(chan tea.Msg, 1)
	return w
}

// The place is j's alone, so the send can't block: if it did, Run, which waits for every job,
// would hang.
func (w walk) keep(j job) job {
	kept := w.kept
	return func(ctx context.Context) tea.Msg {
		msg := j(ctx)
		if msg != nil {
			select {
			case kept <- msg:
			default:
			}
		}
		return msg
	}
}

func (w walk) onward() walk {
	w.passed = append(slices.Clip(w.passed), w.step)
	return w.reached(w.step + 1)
}

func (w walk) finished(err error) walk {
	w.done, w.failed = true, err
	return w
}

var finishingSaid = "Setup is finishing the " + dashboard.SetupService.Title() + " step: the router it replaces ends its requests first, which can take a minute or two."

func (w walk) finishingService() bool {
	return w.step == dashboard.SetupService && !w.done
}

func (w walk) left() Left {
	switch {
	case w.failed != nil:
		return Left{Ending: Failed, Err: w.failed}
	case w.step != dashboard.SetupDone:
		return Left{Ending: Paused}
	case w.toDashboard:
		return Left{Ending: ToDashboard}
	}
	return Left{Ending: Finished}
}

func (m Model) action() tea.Cmd {
	if act, ok := actions[m.walk.step]; ok {
		return m.jobs.write(m.walk.keep(act(m.steps)))
	}
	return nil
}

func (m Model) entered() (tea.Model, tea.Cmd) {
	switch w := m.walk; {
	case !w.done || w.failed != nil:
		return m, nil
	case w.step == dashboard.SetupDone:
		m.walk.toDashboard = true
		return m, tea.Quit
	case w.step == dashboard.SetupAccounts:
		return m.accountsEntered()
	case w.step == dashboard.SetupPriming:
		return m.dayEntered()
	case w.step == dashboard.SetupLink:
		return m.linkEntered()
	}
	return m.movedOn()
}

func (m Model) movedOn() (tea.Model, tea.Cmd) {
	m.walk, m.scroll, m.spins = m.walk.onward(), 0, m.spins+1
	return m, tea.Batch(m.action(), m.armSpin())
}

type servicedMsg struct {
	serviced setup.Serviced
	err      error
}

func serviceStep(steps Steps) job {
	return func(ctx context.Context) tea.Msg {
		serviced, err := steps.Service(ctx)
		return servicedOf(ctx, serviced, err)
	}
}

// Once ctx is done, a step counts only if its swap of the service began, as the swap runs to its
// end. A router restart before the swap isn't covered.
func servicedOf(ctx context.Context, serviced setup.Serviced, err error) tea.Msg {
	cut := ctx.Err() != nil || errors.Is(err, accounts.ErrInterrupted)
	switch {
	case cut && serviced.Swap == service.Swapped:
		err = nil
	case ctx.Err() != nil && serviced.Swap == service.NotSwapped:
		return nil
	}
	return servicedMsg{serviced: serviced, err: err}
}

func (m Model) serviced(msg servicedMsg) (Model, tea.Cmd) {
	serviced := msg.serviced
	serviced.Said = slices.Clone(serviced.Said)
	for i := range serviced.Said {
		serviced.Said[i].Detail = prose.Clean(serviced.Said[i].Detail)
	}
	m.service = &serviced
	m.walk = m.walk.finished(msg.err)
	return m.askAgain()
}

type skilledMsg struct {
	said setup.Said
	err  error
}

func skill(steps Steps) job {
	return func(context.Context) tea.Msg {
		said, err := steps.Skill()
		return skilledMsg{said: said, err: err}
	}
}

func (m Model) skilled(msg skilledMsg) Model {
	said := msg.said
	said.Detail = prose.Clean(said.Detail)
	m.skill = &said
	m.walk = m.walk.finished(msg.err)
	return m
}
