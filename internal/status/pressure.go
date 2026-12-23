package status

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// Trails are by window key. Spent is set if a pin spends the reserve, and Shut
// if no request can be taken, whatever the windows read.
type Pressing struct {
	ID      string
	Reserve float64
	Latest  []quota.Window
	Trails  map[string][]score.Reading
	Spent   bool
	Shut    bool
}

// PressureFrom is zero if the pace can't be said, as of a window not read or
// not running.
func PressureFrom(policy score.Policy, p Pressing, now time.Time) Pressure {
	i := slices.IndexFunc(p.Latest, func(w quota.Window) bool { return w.Key == policy.Pressure })
	if i < 0 {
		return Pressure{}
	}
	pace, ok := score.PaceOf(p.Latest[i], p.Trails[policy.Pressure], now)
	if !ok {
		return Pressure{}
	}
	current := policy.AsOf(p.Latest, now)
	c := score.Candidate{ID: p.ID, Windows: current, Reserve: p.Reserve, Rate: pace.Rate}
	if p.Spent {
		c.Reserve = 0
	}
	takes := func(reserve float64) bool {
		return !p.Shut && score.Available(current, reserve, policy.IsShared, now)
	}
	return pressureOf(policy, pace, c, takes, now)
}
