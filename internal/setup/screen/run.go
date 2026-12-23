package screen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/setup"
)

var ErrNotTerminal = errors.New("output isn't a terminal")

func Run(ctx context.Context, cfg Config, out io.Writer, environ []string) (Left, error) {
	if f, ok := out.(term.File); !ok || !term.IsTerminal(f.Fd()) {
		return Left{}, ErrNotTerminal
	}
	return run(ctx, cfg, out, backdrop.Unread(os.Stdin), waitedSaid, backdrop.Heeded, tea.WithEnvironment(environ))
}

func run(ctx context.Context, cfg Config, out io.Writer, unread func(), moment func(*jobs) <-chan time.Time, heed func(tea.Model, tea.Msg) tea.Msg, opts ...tea.ProgramOption) (Left, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := New(ctx, cfg)
	logger.Info("setup's screen started", "step", m.walk.step.Title())
	filter := tea.WithFilter(backdrop.Heeding(heeding(cfg.Holding, heed)))
	last, err := backdrop.Run(m, out, unread, append(opts, tea.WithContext(ctx), filter)...)
	// Bubble Tea's filter is passed by where it returns for a failure or a panic.
	last.holding(cfg.Holding)
	cancel()
	waitSaying(m.jobs.wait, moment(m.jobs), func() {
		if finishing(last.walk, m.jobs) {
			_, _ = fmt.Fprintln(out, finishingSaid)
		}
	})
	last = last.gone()
	left := last.walk.left()
	left.Summary = last.leaving()
	left.Unsaved, left.Interrupted = last.tokenLeft()
	logger.Info("setup's screen stopped", "step", last.walk.step.Title(), "failed", left.Ending == Failed)
	// In raw mode ctrl+c arrives as a key, so an interrupt comes from outside the terminal,
	// and leaves setup as q does.
	if err != nil && !errors.Is(err, tea.ErrInterrupted) {
		return left, fmt.Errorf("run setup's screen: %w", err)
	}
	return left, nil
}

func heeding(holding func(), heed func(tea.Model, tea.Msg) tea.Msg) func(Model, tea.Msg) tea.Msg {
	return func(m Model, msg tea.Msg) tea.Msg {
		switch msg.(type) {
		case tea.QuitMsg, tea.InterruptMsg:
			m.holding(holding)
		}
		return heed(m, msg)
	}
}

// waitingSaid is how long Run waits for setup's jobs, the screen gone, before saying so.
const waitingSaid = 500 * time.Millisecond

func waitedSaid(*jobs) <-chan time.Time {
	return time.After(waitingSaid)
}

func waitSaying(wait func(), moment <-chan time.Time, say func()) {
	waited := make(chan struct{})
	go func() {
		wait()
		close(waited)
	}()
	select {
	case <-waited:
		return
	case <-moment:
		say()
	}
	<-waited
}

func finishing(w walk, js *jobs) bool {
	return w.finishingService() && js.writes()
}

// gone takes in the walk's last outcome if the screen went first, as a swap or write it waited
// for ends later. Commands it gives are dropped: nothing runs now.
func (m Model) gone() Model {
	if m.walk.done && (m.offer == nil || !m.offer.adding) {
		return m
	}
	select {
	case msg := <-m.walk.kept:
		next, _ := m.Update(msg)
		return next.(Model)
	default:
		return m
	}
}

var errUnanswered = errors.New("setup was left before the API answered")

func (m Model) leaving() setup.Summary {
	s := m.summary()
	if s.Review == nil {
		return s
	}
	review := *s.Review
	for _, a := range s.Review.Accounts {
		review = review.Checked(a.ID, setup.Reviewed{}, errUnanswered)
	}
	s.Review = &review
	return s
}
