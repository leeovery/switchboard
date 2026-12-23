package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

// OpenAgain is the fewest words Runway's LATELY says of an account: its least width is reckoned
// from it.
const OpenAgain = "open again"

var runwayKinds = []string{status.EventCap, status.EventLimit, status.EventRefused, status.EventHeld, status.EventPressure, status.EventRoom}

func RunwayLatelyFrom(now time.Time) time.Time {
	return latelyFrom(now)
}

func latelyFrom(end time.Time) time.Time {
	return end.Add(-weekSpan)
}

func RunwayLately(m status.Moment, held []Event) []Sentence {
	since := RunwayLatelyFrom(m.Now)
	befell := side{
		tells: func(e status.Event) bool { return slices.Contains(runwayKinds, e.Kind) && !e.At.Before(since) },
		tell:  overview.tell,
	}
	newest := slices.Clone(held)
	slices.Reverse(newest)
	return toldFrom(m, newest, len(newest), befell, SessionDirs{})
}
