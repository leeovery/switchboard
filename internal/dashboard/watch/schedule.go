package watch

import (
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
)

const (
	// After a wake, the network may not be back yet.
	retryReadAfter = 2 * time.Minute
	tickSlack      = dashboard.TickSlack
)

// The wait doubles with each failure in a row, up to interval, so one that lasts, such
// as a refused token, settles to a read an interval.
func backoff(failures int, failed bool, interval time.Duration) (int, time.Duration) {
	if !failed {
		return 0, interval
	}
	failures++
	wait := retryReadAfter
	for i := 1; i < failures && wait < interval; i++ {
		wait *= 2
	}
	return failures, min(wait, interval)
}

func tickDelay(now time.Time) time.Duration {
	return dashboard.TickDelay(now)
}
