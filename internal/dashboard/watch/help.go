package watch

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
)

type helping struct {
	scroll int
	over   pageKeys
}

// The keys listed are the page's as it stood when help opened, so a document that
// lands meanwhile moves nothing in it.
func (m Model) openHelp() Model {
	m = m.cover(helpOpen)
	now := m.now()
	m.help = helping{over: m.keys(m.running(now), m.pool(now), m.dial(now))}
	return m
}

func (m Model) helpKey(key string) (tea.Model, tea.Cmd) {
	if key == "?" || key == "esc" {
		return m.uncover()
	}
	if by, ok := scrollKey(key); ok {
		return m.scrollHelp(by), nil
	}
	return m, nil
}

func (m Model) scrollHelp(by scrollStep) Model {
	f, _, _ := m.screen(m.now())
	m.help.scroll = by.from(m.help.scroll, f.CardScrolling())
	return m
}

func (m Model) helpCard() dashboard.Help {
	return dashboard.Help{Keys: m.helpKeys(), Scroll: m.help.scroll}
}

func (m Model) sessionKeys() pageKeys {
	if m.session.shown.Loading {
		return pageKeys{own: m.sessionListings(false)[:1], coloured: m.coloured()}
	}
	pin, pinned := m.pinKey()
	return pageKeys{
		own:      m.sessionListings(m.session.shown.Open != 0),
		pin:      pin,
		pinned:   pinned,
		coloured: m.coloured(),
	}
}

func (m Model) sessionListings(open bool) []keyListing {
	esc, move, enter := dashboard.Key{Key: "esc", Does: "back"}, dashboard.Key{Key: "↑↓", Does: "turn"}, dashboard.Key{Key: "enter", Does: "its requests"}
	if open {
		esc.Does, move.Does, enter.Does = "close", "request", "open"
	}
	return []keyListing{
		{Key: esc, works: true, leads: true}, {Key: move, works: true, apart: true}, {Key: enter, works: true, phoneDoes: "open"},
	}
}

func (m Model) helpKeys() []dashboard.Key {
	f := m.page.frame
	f.Width, f.Height = m.size.Width, m.size.Height
	return m.help.over.helpKeys(f.KeysScroll(m.page.doc, m.page.at))
}
