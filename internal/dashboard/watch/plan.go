package watch

import (
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

// Over a local socket, which costs nothing upstream.
const lookEvery = 5 * time.Second

// Only a full read, once an interval, probes if the router doesn't answer. If a
// look did, a router away for a moment, restarting or slow on waking, would have
// every account probed at once, starting their lapsed windows off the priming
// schedule. While probing, the router is asked after once a minute, so the
// dashboard returns to it soon but never goes back and forth faster than that.
type plan struct {
	interval time.Duration
	// When the next full read is due.
	due time.Time
	// When the next look at the router's document is due.
	next time.Time
	// When to look again for a window that has reset, a grace period after it did.
	// Zero for none.
	reset time.Time
	// When the router last refreshed its accounts. A window that reset before then
	// has been read again.
	fresh time.Time
	// When a read last asked after the router.
	asked time.Time
	// The full reads that failed in a row, in whole or in part.
	failures int
}

func (p plan) full() status.Read {
	return status.Read{Probe: true}
}

func (p plan) at(now time.Time, routed bool) (status.Read, bool) {
	switch {
	case !now.Before(p.due):
		return p.full(), true
	case routed && !now.Before(p.next):
		return p.look(now), true
	case !routed && now.Truncate(time.Minute).After(p.asked):
		return status.Read{}, true
	default:
		return status.Read{}, false
	}
}

// The router reads idle accounts only on its rounds, so till then a window that
// has reset would say "resets now". So a look after a reset has it refresh first.
func (p plan) look(now time.Time) status.Read {
	if !p.reset.IsZero() && !now.Before(p.reset) {
		return status.AfterReset()
	}
	return status.Read{}
}

// What the router can't read is its rounds' to read again, so it brings no read
// sooner here.
func (p plan) landed(r status.Read, doc status.Document, routed bool, now time.Time) plan {
	p.asked = now
	if !routed {
		var wait time.Duration
		p.failures, wait = backoff(p.failures, doc.IncompleteAsRead(), p.interval)
		p.due = doc.NextFetchAsRead(now, wait)
		return p
	}
	if full(r) {
		p.failures, p.due = 0, now.Add(p.interval)
	}
	if r.Refresh > 0 {
		p.fresh = now
	}
	p.next = now.Add(lookEvery)
	p.reset = doc.RereadAfterResetAsRead(p.fresh)
	return p
}

func (p plan) failed(doc status.Document, now time.Time) plan {
	p.asked = now
	var wait time.Duration
	p.failures, wait = backoff(p.failures, true, p.interval)
	p.due = doc.NextFetchAsRead(now, wait)
	return p
}

func (p plan) missed(now time.Time) plan {
	p.asked, p.next = now, now.Add(lookEvery)
	return p
}
