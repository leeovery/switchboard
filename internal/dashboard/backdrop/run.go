package backdrop

import (
	"io"

	tea "charm.land/bubbletea/v2"
)

type Screen interface {
	tea.Model
	Backdrop() Backdrop
}

// Run puts the background back however the screen stops that Bubble Tea catches.
// unread goes last, once Bubble Tea has given the terminal back, so keys and wheel
// turns a busy screen fell behind on aren't left for the shell.
func Run[S Screen](screen S, out io.Writer, unread func(), opts ...tea.ProgramOption) (S, error) {
	defer unread()
	last := screen
	_, err := tea.NewProgram(tracked[S]{last: &last}, append(opts, tea.WithOutput(out))...).Run()
	last.Backdrop().PutBack(out)
	return last, err
}

// A drag sends a message for every cell it crosses, so motion and releases are
// dropped before they redraw the screen.
func Heeded(_ tea.Model, msg tea.Msg) tea.Msg {
	switch msg.(type) {
	case tea.MouseMotionMsg, tea.MouseReleaseMsg:
		return nil
	}
	return msg
}

func Heeding[S Screen](heed func(S, tea.Msg) tea.Msg) func(tea.Model, tea.Msg) tea.Msg {
	return func(m tea.Model, msg tea.Msg) tea.Msg {
		t, ok := m.(tracked[S])
		if !ok {
			return msg
		}
		return heed(*t.last, msg)
	}
}

// Bubble Tea returns no model from a panic it recovers, so last keeps it. tracked
// holds it only there, as Bubble Tea keeps its first model till it stops, which
// would keep a replaced screen reachable.
type tracked[S Screen] struct {
	last *S
}

func (t tracked[S]) Init() tea.Cmd {
	return (*t.last).Init()
}

func (t tracked[S]) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := (*t.last).Update(msg)
	*t.last = next.(S)
	return t, cmd
}

func (t tracked[S]) View() tea.View {
	return (*t.last).View()
}
