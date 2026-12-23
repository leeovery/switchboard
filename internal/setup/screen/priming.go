package screen

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
)

type primingForm struct {
	set     setup.Primed
	read    string
	day     entry
	typing  bool
	refused string
}

func (f primingForm) page() *dashboard.SetupPrimingPage {
	return &dashboard.SetupPrimingPage{Day: f.day.field(f.typing), Refused: f.refused}
}

func (f primingForm) typed() string {
	return strings.TrimSpace(f.day.value())
}

type primedMsg struct {
	primed setup.Primed
	err    error
}

func readDay(steps Steps) job {
	return func(context.Context) tea.Msg {
		primed, err := steps.Priming()
		return primedMsg{primed: primed, err: err}
	}
}

func (m Model) primed(msg primedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.walk = m.walk.finished(msg.err)
		return m, nil
	}
	var read string
	if day := msg.primed.Day; day != (config.Day{}) {
		read = day.String()
	}
	m.priming = &primingForm{set: msg.primed, read: read, day: entryOf(read), typing: true}
	m.walk = m.walk.finished(nil)
	if msg.primed.Skipped {
		return m.movedOn()
	}
	return m, nil
}

func (m Model) dayEntered() (tea.Model, tea.Cmd) {
	typed := m.priming.typed()
	if typed == m.priming.read {
		return m.movedOn()
	}
	if _, err := config.ParseDay(typed); err != nil {
		f := *m.priming
		f.refused = refusal(err)
		m.priming = &f
		return m, nil
	}
	m.walk = m.walk.keeping()
	m.walk.done = false
	return m, m.jobs.write(m.walk.keep(setDay(m.steps, typed)))
}

func refusal(err error) string {
	if wrong, ok := errors.AsType[*config.WrongValue](err); ok {
		return prose.Clean(wrong.Why)
	}
	return prose.Clean(err.Error())
}

type daySetMsg struct {
	day config.Day
	err error
}

func setDay(steps Steps, day string) job {
	return func(context.Context) tea.Msg {
		set, err := steps.SetDay(day)
		return daySetMsg{day: set, err: err}
	}
}

func (m Model) daySet(msg daySetMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.walk = m.walk.finished(msg.err)
		return m, nil
	}
	f := *m.priming
	f.set.Day = msg.day
	m.priming = &f
	return m.movedOn()
}

func (m Model) typing() bool {
	return m.walk.step == dashboard.SetupPriming && m.priming != nil && m.priming.typing && m.walk.done && m.walk.failed == nil
}

func (m Model) typedIn(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k := key.String(); k {
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		return m.entered()
	case "esc":
		return m.focused(false), nil
	}
	if day, ok := m.priming.day.pressed(key); ok {
		return m.edited(day), nil
	}
	if rows, pages, ok := dashboard.ScrollKey(key.String()); ok {
		return m.scrolled(rows, pages), nil
	}
	return m, nil
}

func (m Model) pasted(text string) Model {
	switch {
	case m.newPool != nil:
		if !m.newPool.checking {
			card := m.newPool.pasted(text)
			m.newPool = &card
		}
	case m.add != nil && !m.add.checking:
		card := m.add.pasted(text)
		m.add = &card
	case m.edit != nil && !m.edit.saving:
		card := m.edit.pasted(text)
		m.edit = &card
	case m.paste != nil && !m.paste.checking:
		card := m.paste.pasted(text)
		m.paste = &card
	case m.reserve != nil && !m.reserve.saving:
		card := m.reserve.pasted(text)
		m.reserve = &card
	case m.typing():
		return m.edited(m.priming.day.pasted(text))
	}
	return m
}

func (m Model) edited(day entry) Model {
	f := *m.priming
	if day.value() != f.day.value() {
		f.refused = ""
	}
	f.day = day
	m.priming = &f
	return m
}

func (m Model) focused(typing bool) Model {
	if m.walk.step != dashboard.SetupPriming || m.priming == nil || m.walk.failed != nil {
		return m
	}
	f := *m.priming
	f.typing = typing
	m.priming = &f
	return m
}
