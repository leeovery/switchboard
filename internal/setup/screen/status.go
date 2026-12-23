package screen

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/setup"
)

// status is what the status line and Accounts page go by. An answer to an earlier ask than the
// last is dropped.
type status struct {
	asked int
	// standing is nil until first answered, and review nil where no account has been read.
	standing *setup.RouterStanding
	reviewed bool
	review   *setup.Review
	read     int
	checking []string
}

type standingMsg struct {
	ask      int
	standing setup.RouterStanding
	err      error
}

type reviewMsg struct {
	ask    int
	review setup.Review
	err    error
}

type checkedMsg struct {
	read int
	id   string
	row  setup.Reviewed
	err  error
}

func (s status) asking() status {
	s.asked++
	return s
}

// The line is empty till both answer, as the router's part goes by the accounts.
func (s status) line() []setup.Part {
	if s.standing == nil || !s.reviewed {
		return nil
	}
	return setup.StatusLine(*s.standing, s.review)
}

func (s status) standingAnswered(msg standingMsg) status {
	if msg.err != nil || msg.ask < s.asked {
		return s
	}
	s.standing = &msg.standing
	return s
}

func (s status) reviewAnswered(msg reviewMsg) status {
	if msg.ask < s.asked {
		return s
	}
	s.reviewed = true
	if msg.err != nil {
		logger.Warn("couldn't read the accounts for setup's status line", "error", msg.err)
		return s
	}
	review := msg.review
	if s.review != nil {
		review = review.Keeping(*s.review)
	}
	s.review, s.read = &review, msg.ask
	return s
}

// An answer asked of an earlier read is kept only if it's of the same token. A failure is
// dropped, so the token read since is checked.
func (s status) checkAnswered(msg checkedMsg) status {
	s.checking = slices.DeleteFunc(slices.Clone(s.checking), func(id string) bool { return id == msg.id })
	if msg.err != nil {
		logger.Warn("couldn't check an account's token", "account", msg.id, "error", msg.err)
	}
	var review setup.Review
	switch {
	case s.review == nil:
		return s
	case msg.read == s.read:
		review = s.review.Checked(msg.id, msg.row, msg.err)
	case msg.err == nil:
		review = s.review.Keeping(setup.Review{Accounts: []setup.Reviewed{msg.row}})
	default:
		return s
	}
	s.review = &review
	return s
}

func (s status) checksOut() bool {
	return len(s.checking) > 0 || len(s.unchecked()) > 0
}

func (s status) unchecked() []string {
	if s.review == nil {
		return nil
	}
	var ids []string
	for _, a := range s.review.Accounts {
		if a.Token.State == setup.TokenRead && !slices.Contains(s.checking, a.ID) {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func (m Model) ask() tea.Cmd {
	ask, steps := m.status.asked, m.steps
	return tea.Batch(
		m.jobs.read(func(ctx context.Context) tea.Msg {
			standing, err := steps.Standing(ctx)
			return standingMsg{ask: ask, standing: standing, err: err}
		}),
		m.jobs.read(func(context.Context) tea.Msg {
			review, err := steps.Review()
			return reviewMsg{ask: ask, review: review, err: err}
		}),
	)
}

func (m Model) askAgain() (Model, tea.Cmd) {
	m.status = m.status.asking()
	return m, m.ask()
}

func (m Model) check() (Model, tea.Cmd) {
	ids, read, steps := m.status.unchecked(), m.status.read, m.steps
	if len(ids) == 0 {
		return m, nil
	}
	cmds := make([]tea.Cmd, len(ids))
	for i, id := range ids {
		cmds[i] = m.jobs.read(func(ctx context.Context) tea.Msg {
			row, err := steps.ReviewOf(ctx, id)
			return checkedMsg{read: read, id: id, row: row, err: err}
		})
	}
	m.status.checking = append(slices.Clip(m.status.checking), ids...)
	return m, tea.Batch(cmds...)
}
