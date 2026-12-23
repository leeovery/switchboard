package backdrop_test

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"weak"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
)

func TestTheMouseMovingOrLetGoNeverReachesTheScreen(t *testing.T) {
	tests := []struct {
		name   string
		msg    tea.Msg
		heeded bool
	}{
		{name: "a drag, a cell on", msg: tea.MouseMotionMsg{X: 4, Y: 7, Button: tea.MouseLeft}},
		{name: "a button let go", msg: tea.MouseReleaseMsg{X: 4, Y: 7, Button: tea.MouseLeft}},
		{name: "a click", msg: tea.MouseClickMsg{X: 4, Y: 7, Button: tea.MouseLeft}, heeded: true},
		{name: "the wheel", msg: tea.MouseWheelMsg{X: 4, Y: 7, Button: tea.MouseWheelDown}, heeded: true},
		{name: "a key", msg: tea.KeyPressMsg{Code: 'j', Text: "j"}, heeded: true},
	}
	for _, tt := range tests {
		if got := backdrop.Heeded(nil, tt.msg); (got != nil) != tt.heeded || tt.heeded && got != tt.msg {
			t.Errorf("%s reaches the screen as %v; want it to reach it %v", tt.name, got, tt.heeded)
		}
	}
}

type stepped struct {
	steps int
}

type step struct{}

func (s stepped) Init() tea.Cmd {
	return func() tea.Msg { return step{} }
}

func (s stepped) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(step); ok {
		s.steps++
		return s, tea.Quit
	}
	return s, nil
}

func (s stepped) View() tea.View {
	return tea.NewView("")
}

func (s stepped) Backdrop() backdrop.Backdrop {
	return backdrop.Backdrop{}
}

func TestAFilterHeedingTheScreenIsGivenItAsItsLastStepLeftIt(t *testing.T) {
	// Set, these have Bubble Tea write a trace or panic log in the working directory.
	t.Setenv("TEA_TRACE", "")
	t.Setenv("TEA_DEBUG", "")
	quitting := -1
	heed := backdrop.Heeding(func(s stepped, msg tea.Msg) tea.Msg {
		if _, ok := msg.(tea.QuitMsg); ok {
			quitting = s.steps
		}
		return msg
	})
	var out bytes.Buffer
	last, err := backdrop.Run(stepped{}, &out, func() {}, tea.WithInput(nil), tea.WithoutSignals(), tea.WithFilter(heed))
	if err != nil || last.steps != 1 {
		t.Fatalf("Run() = %+v, %v; want the screen quit after its step", last, err)
	}
	if quitting != 1 {
		t.Errorf("the filter saw the screen quit having taken %d steps, want the one it took", quitting)
	}
}

func TestAFilterHeedingTheScreenPassesOverAModelRunDidntWrap(t *testing.T) {
	heed := backdrop.Heeding(func(stepped, tea.Msg) tea.Msg {
		t.Error("the filter was told of a model Run didn't wrap")
		return nil
	})
	if got := heed(stepped{}, step{}); got != (step{}) {
		t.Errorf("the filter gave %v, want the message as it was", got)
	}
}

type payload struct {
	read []byte
}

type replacing struct {
	held  *payload
	first weak.Pointer[payload]
	let   *bool
}

type collected struct {
	let bool
}

func (s replacing) Init() tea.Cmd {
	return func() tea.Msg { return step{} }
}

func (s replacing) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case step:
		s.held = &payload{read: make([]byte, 1<<10)}
		first := s.first
		return s, func() tea.Msg {
			runtime.GC()
			return collected{let: first.Value() == nil}
		}
	case collected:
		*s.let = msg.let
		return s, tea.Quit
	}
	return s, nil
}

func (s replacing) View() tea.View {
	return tea.NewView("")
}

func (s replacing) Backdrop() backdrop.Backdrop {
	return backdrop.Backdrop{}
}

func startingWithPayload(let *bool) replacing {
	held := &payload{read: make([]byte, 1<<10)}
	return replacing{held: held, first: weak.Make(held), let: let}
}

func TestAScreenAStepLeftBehindIsLetGoWhileItRuns(t *testing.T) {
	t.Setenv("TEA_TRACE", "")
	t.Setenv("TEA_DEBUG", "")
	var let bool
	var out bytes.Buffer
	if _, err := backdrop.Run(startingWithPayload(&let), &out, func() {}, tea.WithInput(nil), tea.WithoutSignals()); err != nil {
		t.Fatal(err)
	}
	if !let {
		t.Error("the payload the screen started with was still held once a step replaced it, want it let go")
	}
}

type stopping struct {
	back backdrop.Backdrop
	stop func(stopping) (tea.Model, tea.Cmd)
}

func (s stopping) Init() tea.Cmd {
	return func() tea.Msg { return step{} }
}

func (s stopping) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(step); ok {
		return s.stop(s)
	}
	return s, nil
}

func (s stopping) View() tea.View {
	return tea.NewView("")
}

func (s stopping) Backdrop() backdrop.Backdrop {
	return s.back
}

func TestRunThrowsAwayWhatWasTypedUnreadLastHoweverTheScreenStops(t *testing.T) {
	t.Setenv("TEA_TRACE", "")
	t.Setenv("TEA_DEBUG", "")
	stops := []struct {
		name      string
		stop      func(stopping) (tea.Model, tea.Cmd)
		wantError bool
	}{
		{name: "a quit", stop: func(s stopping) (tea.Model, tea.Cmd) { return s, tea.Quit }},
		{name: "an interrupt", stop: func(s stopping) (tea.Model, tea.Cmd) { return s, tea.Interrupt }, wantError: true},
		{name: "a panic Bubble Tea recovers from", stop: func(stopping) (tea.Model, tea.Cmd) { panic("a bug") }, wantError: true},
	}
	for _, tt := range stops {
		t.Run(tt.name, func(t *testing.T) {
			screen := stopping{back: backdrop.Backdrop{}.DrawIn(lakeTheme(t)), stop: tt.stop}
			var out bytes.Buffer
			var unread []string
			_, err := backdrop.Run(screen, &out, func() { unread = append(unread, out.String()) }, tea.WithInput(nil), tea.WithoutSignals())

			if (err != nil) != tt.wantError {
				t.Errorf("Run() error = %v, want an error: %v", err, tt.wantError)
			}
			if !strings.HasSuffix(out.String(), ansi.ResetBackgroundColor) {
				t.Errorf("the screen's output ends %q, want the background put back", out.String())
			}
			if len(unread) != 1 || unread[0] != out.String() {
				t.Errorf("what was typed unread was thrown away %d times, the output then %q; want once, after the screen's last", len(unread), unread)
			}
		})
	}
}

func TestUnreadLeavesWhatIsntATerminalAlone(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, err := io.WriteString(w, "typed"); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	backdrop.Unread(r)()
	if got, err := io.ReadAll(r); err != nil || string(got) != "typed" {
		t.Errorf("the pipe holds %q, %v, want what was written to it, unread", got, err)
	}
}
