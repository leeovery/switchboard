package watch

import "github.com/leeovery/switchboard/internal/dashboard"

func (m Model) runwayListings() []keyListing {
	runway := m.view == dashboard.Runway
	return []keyListing{
		{Key: dashboard.Key{Key: "←→", Does: "week"}, works: runway, apart: true},
		{Key: dashboard.Key{Key: "a", Does: "collapse", Hidden: m.runwayTab.shown.Collapsed}, works: runway, apart: true, wide: true},
	}
}
