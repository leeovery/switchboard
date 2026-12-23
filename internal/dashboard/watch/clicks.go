package watch

import (
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
)

func (m Model) clicked(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	click := msg.Mouse()
	switch {
	case click.Button != tea.MouseLeft || m.onPicker(click.X):
		return m, nil
	case m.open == logPanelOpen:
		return m.clickedLogPanel(click.X, click.Y), nil
	case m.open != nothingOpen:
		return m, nil
	}
	f, doc, at := m.screen(m.now())
	t, ok := targetAt(f.Targets(doc, at), click.X, click.Y)
	if !ok {
		return m, nil
	}
	return m.clickedOn(t)
}

func targetAt(targets []dashboard.Target, x, y int) (dashboard.Target, bool) {
	for _, t := range targets {
		if t.Y == y && t.X <= x && x < t.X+t.Width {
			return t, true
		}
	}
	return dashboard.Target{}, false
}

func (m Model) clickedOn(t dashboard.Target) (tea.Model, tea.Cmd) {
	if m.picker.open && !pickerTakes(t.On) {
		return m, nil
	}
	if next, cmd, ok := m.accountsClick(t); ok {
		return next, cmd
	}
	if next, cmd, ok := m.projectsClick(t); ok {
		return next, cmd
	}
	if next, cmd, ok := m.sessionsClick(t); ok {
		return next, cmd
	}
	switch t.On {
	case dashboard.OnTab:
		return m.acting().showTab(t.Tab), nil
	case dashboard.OnSubTab:
		if m.shownView() == dashboard.Log {
			m.log.page = m.log.page.Showing(dashboard.LogView(t.SubTab))
		}
	case dashboard.OnStep:
		return m.pressed(stepPress(t.Step))
	case dashboard.OnKey, dashboard.OnPress:
		if press, ok := pressOf(t.Key); ok {
			return m.pressed(press)
		}
	case dashboard.OnSection:
		return m.acting().toggle(t.Section), nil
	case dashboard.OnSession:
		return m.openSession(t.Session)
	case dashboard.OnTurn:
		return m.clickTurn(t.Turn)
	case dashboard.OnRequest:
		return m.clickRequest(t.Row)
	case dashboard.OnRow:
		return m.clickedLine(t.Row)
	}
	return m, nil
}

// The press goes to the picker, as every key does while it's open. A click on the
// page under it would press the page's key into the picker.
func pickerTakes(on dashboard.Clicked) bool {
	return on == dashboard.OnKey
}

func (m Model) clickedLine(at int) (tea.Model, tea.Cmd) {
	if m.log.page.Lit(at) {
		return m.openLogCard()
	}
	m.log.page = m.log.page.ChoseLine(at, m.logRows())
	return m, nil
}

func (m Model) onPicker(x int) bool {
	return m.picker.open && x >= m.size.Width-dashboard.PickerWidth(m.size.Width)
}

// A pair moves either way, so a click presses the way on: ↓, ] and →.
var namedPresses = map[string]tea.KeyPressMsg{
	"tab":   {Code: tea.KeyTab},
	"enter": {Code: tea.KeyEnter},
	"esc":   {Code: tea.KeyEscape},
	"end":   {Code: tea.KeyEnd},
	"↑":     {Code: tea.KeyUp},
	"↓":     {Code: tea.KeyDown},
	"←":     {Code: tea.KeyLeft},
	"→":     {Code: tea.KeyRight},
	"↑↓":    {Code: tea.KeyDown},
	"[ ]":   {Code: ']', Text: "]"},
	"←→":    {Code: tea.KeyRight},
}

func stepPress(way int) tea.KeyPressMsg {
	if way < 0 {
		return tea.KeyPressMsg{Code: '<', Text: "<"}
	}
	return tea.KeyPressMsg{Code: '>', Text: ">"}
}

// The key line gives p and q no target, so a stray click neither routes nor quits.
func pressOf(name string) (tea.KeyPressMsg, bool) {
	if press, ok := namedPresses[name]; ok {
		return press, true
	}
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 || size != len(name) {
		return tea.KeyPressMsg{}, false
	}
	return tea.KeyPressMsg{Code: r, Text: name}, true
}
