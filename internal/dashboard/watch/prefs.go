package watch

import (
	"errors"
	"slices"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/theme"
)

// Prefs keeps the dashboard's preferences for the next watch.
type Prefs interface {
	// Update changes the preferences as change says, and keeps them.
	Update(change func(*theme.Prefs)) error
}

var errNowhereToKeep = errors.New("there are no preferences to keep it in")

type prefsChange struct {
	what   string
	change func(*theme.Prefs)
	attrs  []any
	// The themes to draw the choice in, nil unless it changes the choice.
	themes *theme.Listing
}

// One write runs at a time, off Update, and takes every change since the last, in
// order, so none lands after a later one.
type keeping struct {
	// The changes no write has been seen to keep. The first writing of them are in
	// the write under way.
	unkept  []prefsChange
	writing int
	gate    *prefsGate
	// What this watch shows, kept or not, whatever another dashboard keeps
	// meanwhile.
	shown theme.Prefs
}

// mu lets one write through at a time. Once stopped, none is, as keepLeft has
// already made its changes.
type prefsGate struct {
	mu      sync.Mutex
	stopped bool
}

// choice and pair are set only if changes changed the choice of themes.
type prefsKeptMsg struct {
	changes []prefsChange
	choice  theme.Choice
	pair    theme.Pair
	err     error
}

func (m Model) keepPrefs(what string, change func(*theme.Prefs), attrs ...any) Model {
	return m.toKeep(prefsChange{what: what, change: change, attrs: attrs})
}

// The change shows at once, whether or not it can be kept.
func (m Model) toKeep(c prefsChange) Model {
	c.change(&m.keeping.shown)
	if m.cfg.Prefs == nil {
		return m
	}
	m.keeping.unkept = append(slices.Clip(m.keeping.unkept), c)
	return m
}

func (m Model) keepChoice(change func(theme.Choice) theme.Choice, attrs ...any) (Model, tea.Cmd) {
	// Its own, not m's field, whose address would keep all of m from being freed.
	listing := m.themes.card.listing
	c := prefsChange{
		what:   "the theme chosen",
		change: func(prefs *theme.Prefs) { prefs.Choice = change(prefs.Choice) },
		attrs:  attrs,
		themes: &listing,
	}
	if m.cfg.Prefs == nil {
		prefsKeptMsg{changes: []prefsChange{c}, err: errNowhereToKeep}.noteUnkept()
		return m.themeNotKept()
	}
	return m.toKeep(c), nil
}

func (m Model) keptPrefs() (Model, tea.Cmd) {
	if m.keeping.writing > 0 || len(m.keeping.unkept) == 0 {
		return m, nil
	}
	m.keeping.writing = len(m.keeping.unkept)
	prefs, gate, changes := m.cfg.Prefs, m.keeping.gate, m.keeping.unkept
	return m, func() tea.Msg {
		return gate.keep(prefs, changes)
	}
}

func (g *prefsGate) keep(prefs Prefs, changes []prefsChange) prefsKeptMsg {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return prefsKeptMsg{changes: changes}
	}
	return write(prefs, changes)
}

// then replaces the process, so it runs under the lock: no other write is cut off
// part way.
func (g *prefsGate) keepThen(prefs Prefs, changes []prefsChange, then func() error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(changes) > 0 {
		write(prefs, changes).noteUnkept()
	}
	return then()
}

func write(prefs Prefs, changes []prefsChange) prefsKeptMsg {
	var kept theme.Prefs
	err := prefs.Update(func(p *theme.Prefs) {
		for _, c := range changes {
			c.change(p)
		}
		kept = *p
	})
	msg := prefsKeptMsg{changes: changes, err: err}
	if themes := themesOf(changes); themes != nil && err == nil {
		msg.choice, msg.pair = kept.Choice, themes.Pair(kept.Choice)
	}
	return msg
}

func themesOf(changes []prefsChange) *theme.Listing {
	for _, c := range slices.Backward(changes) {
		if c.themes != nil {
			return c.themes
		}
	}
	return nil
}

func (m Model) prefsWritten(msg prefsKeptMsg) (Model, tea.Cmd) {
	m.keeping.unkept, m.keeping.writing = m.keeping.unkept[len(msg.changes):], 0
	msg.noteUnkept()
	switch {
	case themesOf(msg.changes) == nil:
		return m, nil
	case msg.err != nil:
		return m.themeNotKept()
	}
	logger.Info("theme chosen", "theme", msg.choice.Theme, "light", msg.choice.Light, "dark", msg.choice.Dark)
	return m.themeKept(msg.choice, msg.pair), nil
}

// These include the changes of a write still under way, which stopped then has
// write nothing, so it can't land after a later one.
func (m Model) keepLeft() {
	gate := m.keeping.gate
	gate.mu.Lock()
	defer gate.mu.Unlock()
	gate.stopped = true
	if len(m.keeping.unkept) > 0 {
		write(m.cfg.Prefs, m.keeping.unkept).noteUnkept()
	}
}

func (msg prefsKeptMsg) noteUnkept() {
	if msg.err == nil {
		return
	}
	for _, c := range msg.changes {
		logger.Warn("couldn't keep "+c.what, append(slices.Clip(c.attrs), "error", msg.err)...)
	}
}
