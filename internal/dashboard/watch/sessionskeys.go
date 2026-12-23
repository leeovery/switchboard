package watch

import (
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

func (m Model) sessionsListings(dial views.Dial) []keyListing {
	sessions := m.view == dashboard.Sessions
	list := sessions && m.sessionsTab.shown.Shown == dashboard.SessionsList
	return slices.Concat([]keyListing{
		{Key: sessionsViewKey, works: sessions, apart: true},
	}, dialListings(dial, list), []keyListing{
		{Key: sessionsChooseKey, works: sessions, apart: true},
		{Key: m.sessionsOpenKey("its page"), works: sessions, apart: list},
		{Key: dashboard.Key{Key: "esc", Does: "deselect"}, works: sessions && m.sessionsTab.shown.Opens(), helpful: true},
	})
}

var (
	sessionsViewKey   = dashboard.Key{Key: "[ ]", Does: "view"}
	sessionsChooseKey = dashboard.Key{Key: "↑↓", Does: "session"}
)

func (m Model) sessionsOpenKey(does string) dashboard.Key {
	return dashboard.Key{Key: "enter", Does: does, Off: !m.sessionsTab.shown.Opens()}
}

// In the design's order, not the wide line's.
func (m Model) sessionsPhoneKeys() []dashboard.Key {
	if m.sessionsTab.shown.Shown == dashboard.SessionsList {
		return []dashboard.Key{sessionsChooseKey, sessionsViewKey}
	}
	return []dashboard.Key{sessionsChooseKey, m.sessionsOpenKey("open"), sessionsViewKey}
}
