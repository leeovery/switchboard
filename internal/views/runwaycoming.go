package views

import "github.com/leeovery/switchboard/internal/status"

// A model's own window and primes are left out, as Runway's lanes draw neither.
func RunwayComing(m status.Moment) []status.Upcoming {
	var coming []status.Upcoming
	for _, u := range m.ComingUp {
		if runwayLists(m, u) {
			coming = append(coming, u)
		}
	}
	return coming
}

func runwayLists(m status.Moment, u status.Upcoming) bool {
	switch u.Kind {
	case status.UpcomingBack:
		return u.Window == ""
	case status.UpcomingRunsOut, status.UpcomingReset:
		return m.Policy().IsShared(u.Window)
	}
	return false
}
