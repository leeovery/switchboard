package watch

import (
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

type PageKeys struct {
	Page string
	Keys []dashboard.Key
}

// The dashboard command's help reads its keys here, so it can't drift from the
// dashboard's own help. Each page lists every key it takes in any state.
func EveryPagesKeys() []PageKeys {
	pages := []PageKeys{{Page: "every page", Keys: slices.Concat([]dashboard.Key{tabViews, pinWord, poolKey, themesKey, refreshKey, helpKey, dashboard.Quit}, scrollKeys)}}
	for _, v := range dashboard.Views() {
		pages = append(pages, PageKeys{Page: v.Title(), Keys: toldOnce(tabListings(v)...)})
	}
	return append(pages, PageKeys{Page: "a session's page", Keys: toldOnce(Model{}.sessionListings(false), Model{}.sessionListings(true))})
}

// In each state that words a key differently, such as ↑↓ on the Log's Requests and
// on its Events.
func tabListings(v dashboard.View) [][]keyListing {
	m := Model{view: v}
	switch v {
	case dashboard.Overview:
		return [][]keyListing{m.overviewListings()}
	case dashboard.Accounts:
		return [][]keyListing{m.accountsListings(nil, views.Dial{})}
	case dashboard.Projects:
		sessions := m
		sessions.projects.shown.InSessions = true
		return [][]keyListing{m.projectsListings(views.Dial{}), sessions.projectsListings(views.Dial{})}
	case dashboard.Sessions:
		return [][]keyListing{m.sessionsListings(views.Dial{})}
	case dashboard.Runway:
		return [][]keyListing{m.runwayListings()}
	case dashboard.Graphs:
		return [][]keyListing{m.graphsListings()}
	case dashboard.Log:
		events := m
		events.log.page.Shown = dashboard.LogEvents
		return [][]keyListing{m.logListings(), events.logListings()}
	}
	return nil
}

// The states are taken together, place by place, so ↑↓ event follows ↑↓ request.
func toldOnce(states ...[]keyListing) []dashboard.Key {
	longest := 0
	for _, listed := range states {
		longest = max(longest, len(listed))
	}
	var keys []dashboard.Key
	for i := range longest {
		for _, listed := range states {
			if i >= len(listed) {
				continue
			}
			if told := (dashboard.Key{Key: listed[i].Key.Key, Does: listed[i].Does}); !slices.Contains(keys, told) {
				keys = append(keys, told)
			}
		}
	}
	return keys
}
