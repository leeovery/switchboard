// Package screen runs setup's full screen, a page a step, drawn by dashboard.Setup. It calls
// setup through Steps, its long work on goroutines it owns, so tests drive it as a terminal would.
package screen

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/theme"
)

// A full screen leaves nowhere else to say what went wrong.
var logger = logs.For("setup")

type Steps interface {
	Standing(ctx context.Context) (setup.RouterStanding, error)
	Review() (setup.Review, error)
	ReviewOf(ctx context.Context, id string) (setup.Reviewed, error)
	Priming() (setup.Primed, error)
	SetDay(day string) (config.Day, error)
	Service(ctx context.Context) (setup.Serviced, error)
	Skill() (setup.Said, error)
	CheckAdding(adding setup.Adding) (accounts.Adding, error)
	CheckPool(pool accounts.NewPool) (setup.CheckedPool, error)
	EditAccount(id string, edit setup.Edit) (accounts.Edited, error)
	RemoveAccount(id string) (accounts.Removed, error)
	Answer(ctx context.Context, asked *setup.Asked, answer accounts.Answer) (setup.Tokened, error)
	MakeToken(ctx context.Context, f setup.TokenFor, report func(setup.Making)) (setup.Tokened, error)
	Reopen(ctx context.Context, at setup.Making) error
	PasteToken(ctx context.Context, f setup.TokenFor, pasted string) (setup.Tokened, error)
	Link(ctx context.Context) (setup.LinkFound, error)
	AskAgain(ctx context.Context, found setup.LinkFound) (setup.LinkFound, error)
	AddLine(found setup.LinkFound) (setup.LinkFound, error)
	Hooks() setup.Said
}

type Config struct {
	Steps Steps
	// A zero Step is Accounts, the first.
	Step dashboard.SetupStep
	// A nil Now is the system clock, and a nil After a real timer.
	Now   func() time.Time
	After func(d time.Duration, msg tea.Msg) tea.Cmd
	// Await runs the wait for a making's next step: nil runs it as any command. A test holds it.
	Await func(wait tea.Cmd) tea.Cmd
	// A nil Pair draws without colour, as NO_COLOR asks.
	Pair *theme.Pair
	// Size stands in for a width or height the terminal gives as zero.
	Size Size
	// Holding, if set, is told as the screen goes with a token's making in hand, before the
	// terminal is given back and ctrl+c is an interrupt again: the caller then holds interrupts
	// till it has shown what's given back. It may be told more than once.
	Holding func()
}

type Size struct {
	Width, Height int
}

func (s Size) or(known Size) Size {
	return Size{Width: cmp.Or(s.Width, known.Width), Height: cmp.Or(s.Height, known.Height)}
}

// Model is the screen's state. Build one with New.
type Model struct {
	steps Steps
	now   func() time.Time
	after func(d time.Duration, msg tea.Msg) tea.Cmd
	await func(wait tea.Cmd) tea.Cmd
	jobs  *jobs

	size Size

	coloured bool
	pair     theme.Pair
	showing  theme.Theme
	backdrop backdrop.Backdrop

	walk     walk
	status   status
	firstRun bool
	// chosen is a place in the review, or one past the last for + add an account.
	chosen int
	// The cards are nil unless open. newPool is open over add or edit. The reserve card opens once.
	add          *addCard
	edit         *editCard
	newPool      *newPoolCard
	remove       *removeCard
	token        *tokenCard
	paste        *pasteCard
	which        *whichCard
	reserve      *reserveCard
	reserveAsked bool
	// held is every making whose token isn't known saved, whatever card is open.
	makings     int
	held        heldTokens
	interrupted bool
	// marking counts p's writes not yet answered. rereading is set from a change till the accounts
	// are read again, and madeFor is the account to choose then.
	marking   int
	rereading bool
	madeFor   string
	// accountsFailed's zero value is a failed read of the accounts.
	accountsFailed dashboard.AccountsFailed
	priming        *primingForm
	service        *setup.Serviced
	// found is as setup gave it, to hand back to setup, and link is it made safe to show.
	found     *setup.LinkFound
	link      *setup.LinkFound
	offer     *offerCard
	linkEnded bool
	hook      *setup.Said
	skill     *setup.Said
	scroll    int
	// A spinner move armed for an earlier spins is dropped, so no spinner runs two chains of moves.
	spins int
}

// Once ctx is done, New's screen takes in no job's outcome.
func New(ctx context.Context, cfg Config) Model {
	m := Model{steps: cfg.Steps, now: cfg.Now, after: cfg.After, await: cfg.Await, jobs: newJobs(ctx), size: cfg.Size, walk: openingOn(cfg.Step)}
	if m.now == nil {
		m.now = time.Now
	}
	if m.after == nil {
		m.after = after
	}
	if m.await == nil {
		m.await = func(wait tea.Cmd) tea.Cmd { return wait }
	}
	if cfg.Pair != nil {
		m.coloured, m.pair, m.backdrop = true, *cfg.Pair, backdrop.New()
	}
	m.status = m.status.asking()
	return m
}

func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.armTick(), m.ask(), m.action(), m.armSpin()}
	if m.coloured {
		cmds = append(cmds, backdrop.Ask(m.after))
	}
	return tea.Batch(cmds...)
}

// An interrupt held through a save has the screen leaving: a key or paste queued before its
// quit must do nothing, so the card stays for Run to give back.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.interrupted && typed(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.pressed(msg)
	case tea.PasteMsg:
		return m.pasted(msg.Content), nil
	case tea.MouseWheelMsg:
		return m.wheeled(msg), nil
	case tea.WindowSizeMsg:
		return m.resized(msg)
	case tea.BackgroundColorMsg:
		return m.settled(m.backdrop.Answered(msg.Color, m.pair, m.now()))
	case backdrop.Unanswered:
		return m.settled(m.backdrop.NoAnswer())
	case backdrop.SaysDark, backdrop.SaysLight:
		return m.onBackdrop(m.backdrop.Reported(msg, m.now()))
	case tea.RawMsg:
		return m.onBackdrop(m.backdrop.Written(msg, m.now()))
	case backdrop.ModeDue:
		return m.onBackdrop(m.backdrop.AskMode())
	case tickMsg:
		return m, m.armTick()
	case spinMsg:
		if msg.spins != m.spins {
			return m, nil
		}
		return m, m.armSpin()
	case standingMsg:
		m.status = m.status.standingAnswered(msg)
		return m, nil
	case reviewMsg:
		return m.reviewed(msg).check()
	case checkedMsg:
		m.status = m.status.checkAnswered(msg)
		return m.check()
	case primedMsg:
		return m.primed(msg)
	case daySetMsg:
		return m.daySet(msg)
	case servicedMsg:
		return m.serviced(msg)
	case linkedMsg:
		return m.linked(msg)
	case addedMsg:
		return m.added(msg)
	case hookedMsg:
		return m.hooked(msg), nil
	case skilledMsg:
		return m.skilled(msg), nil
	case addCheckedMsg:
		return m.addChecked(msg)
	case poolCheckedMsg:
		return m.poolChecked(msg)
	case editedMsg:
		return m.editSaved(msg)
	case removedMsg:
		return m.removed(msg)
	case primaryMsg:
		return m.marked(msg)
	case reservedMsg:
		return m.reserved(msg)
	case makingMsg:
		return m.madeStep(msg)
	case tokenedMsg:
		return m.tokened(msg)
	case reopenedMsg:
		return m.reopened(msg), nil
	case pastedMsg:
		return m.pasteSaved(msg)
	case answeredMsg:
		return m.answered(msg)
	}
	return m, nil
}

func typed(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg:
		return true
	}
	return false
}

func (m Model) pressed(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case m.carded():
		return m.cardPressed(key)
	case m.typing():
		return m.typedIn(key)
	}
	switch k := key.String(); k {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "enter":
		return m.entered()
	case "tab":
		return m.focused(true), nil
	case "c", "d":
		return m, copied(m.page().Copies(k))
	default:
		if k == "r" && m.checkable() {
			return m.checkingAgain()
		}
		if by, ok := m.choosing(k); ok {
			return m.chose(by), nil
		}
		if a, ok := m.chosenAccount(); ok && slices.Contains(accountKeys, k) {
			return m.accountKey(k, a)
		}
		if rows, pages, ok := dashboard.ScrollKey(k); ok {
			return m.scrolled(rows, pages), nil
		}
	}
	return m, nil
}

func (m Model) resized(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	given := Size{Width: msg.Width, Height: msg.Height}
	m.size = given.or(m.size)
	m, asks := m.chosenInView().onBackdrop(m.backdrop.Resized(m.after))
	if m.size == given {
		return m, asks
	}
	// Bubble Tea cuts every frame to the size in the last size message it passed on, so the
	// model passes on the size it draws at.
	size := tea.WindowSizeMsg{Width: m.size.Width, Height: m.size.Height}
	return m, tea.Batch(asks, func() tea.Msg { return size })
}

type tickMsg struct{}

// A timer's clock stops while a Mac sleeps, so ticks are short and each reads the wall clock.
func (m Model) armTick() tea.Cmd {
	return m.after(dashboard.TickDelay(m.now()), tickMsg{})
}

type spinMsg struct {
	spins int
}

func (m Model) armSpin() tea.Cmd {
	if d, spins := m.page().SpinDelay(); spins {
		return m.after(d, spinMsg{spins: m.spins})
	}
	return nil
}

func (m Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	if m.coloured && !m.backdrop.Settled() {
		return v
	}
	look := m.look()
	v.SetContent(strings.Join(m.page().Draw(m.size.Width, m.size.Height, look), "\n"))
	v.BackgroundColor = m.backdrop.Background(look)
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) page() dashboard.Setup {
	s := dashboard.Setup{
		Now: m.now(), Summary: m.summary(), Passed: m.walk.passed, Status: m.status.line(),
		UnderWay: !m.walk.done, Scroll: m.scroll, Linking: dashboard.SetupLinkPage{Asking: m.asking(), Ended: m.linkEnded, Hook: m.hook, Offer: m.offer.drawn()},
	}
	if m.walk.step == dashboard.SetupAccounts {
		s.Accounts = m.accountsPage()
	}
	if m.priming != nil {
		s.Priming = m.priming.page()
	}
	return s
}

// failure is never "", as it must still read as a failure.
func failure(err error) string {
	return cmp.Or(prose.Clean(err.Error()), "failed")
}

func (m Model) summary() setup.Summary {
	s := setup.Summary{At: m.walk.step, Review: m.status.review, Service: m.service, Link: m.link, Skill: m.skill}
	if m.walk.failed != nil {
		s.Failure = failure(m.walk.failed)
	}
	if m.priming != nil {
		s.Primed = &m.priming.set
	}
	return s
}

func copied(text string) tea.Cmd {
	if text == "" {
		return nil
	}
	return tea.SetClipboard(text)
}

func (m Model) Backdrop() backdrop.Backdrop {
	return m.backdrop
}

func (m Model) look() dashboard.Look {
	if !m.coloured {
		return dashboard.NoColour()
	}
	return dashboard.Screen(m.showing)
}

func (m Model) settled(b backdrop.Backdrop, afresh bool, asks ...tea.Cmd) (Model, tea.Cmd) {
	m.backdrop = b
	if afresh {
		m.backdrop, m.showing = b.DrawInForce(m.pair)
	}
	return m, tea.Batch(asks...)
}

func (m Model) onBackdrop(b backdrop.Backdrop, asks tea.Cmd) (Model, tea.Cmd) {
	m.backdrop = b
	return m, asks
}
