package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/readings"
)

// seen are the readings the watch took itself, while the router didn't answer or as it probes,
// which the history holds none of. Both come oldest first; at one time the history's come first.
func RunwayReadings(filed, seen []readings.Reading) []readings.Reading {
	if len(seen) == 0 {
		return filed
	}
	joined := slices.Concat(filed, seen)
	slices.SortStableFunc(joined, byReadingTime)
	return joined
}
