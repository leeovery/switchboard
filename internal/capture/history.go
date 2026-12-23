package capture

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/router"
)

type trail struct {
	account, window string
	start           time.Time
	readings        []router.HistoryPoint
}

const sessionLength = 5 * time.Hour

func (t trail) history(step time.Duration, now time.Time) router.AccountHistory {
	h := router.AccountHistory{ID: t.account, Start: t.start}
	for at := t.start; !at.After(now); at = at.Add(step) {
		i, found := slices.BinarySearchFunc(t.readings, at, func(r router.HistoryPoint, at time.Time) int { return r.At.Compare(at) })
		if !found {
			i--
		}
		if i >= 0 {
			h.Points = append(h.Points, router.HistoryPoint{At: at, Utilization: t.readings[i].Utilization})
		}
	}
	return h
}
