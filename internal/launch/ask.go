package launch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/router"
)

// AskTimeout leaves time for a router on a slow machine, while a stuck one
// holds Claude Code up for a few seconds at most.
const AskTimeout = 5 * time.Second

const (
	// launchd may be bringing the router back, or it may be restarting.
	comingBack = 2 * time.Second
	askAgain   = 200 * time.Millisecond
	// The router looks at the config every 3 seconds, so this leaves it time
	// for one look.
	takeUp = 5 * time.Second
)

// Patience is how long to wait for the router. The zero Patience is
// switchboard's own waits.
type Patience struct {
	// Answer is counted from the first ask.
	Answer time.Duration
	// Back is how long to keep asking a router that isn't running, from the
	// first ask. Zero asks once, unless the whole Patience is zero.
	Back time.Duration
	// Again is the gap between asks.
	Again time.Duration
	// TakeUp is how long a router has to take up the config's pools.
	TakeUp time.Duration
}

var patient = Patience{Answer: AskTimeout, Back: comingBack, Again: askAgain, TakeUp: takeUp}

func (p Patience) orDefault() Patience {
	if p == (Patience{}) {
		return patient
	}
	p.Answer = cmp.Or(p.Answer, AskTimeout)
	p.Again = cmp.Or(p.Again, askAgain)
	p.TakeUp = cmp.Or(p.TakeUp, takeUp)
	return p
}

// Ask asks again only if the router isn't running. A slow one already has the
// ask, and another would add to its work. An answer counts even if it lands as
// the deadline passes.
func (p Patience) Ask(ctx context.Context, r Router) (router.Health, error) {
	p = p.orDefault()
	began := time.Now()
	deadline := began.Add(p.Answer)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	asking, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for {
		h, err := r.Health(asking)
		switch {
		case isContextErr(err):
			return router.Health{}, cutOff(ctx, asking, deadline.Sub(began), err)
		case !router.IsNotRunning(err):
			return h, err
		}
		next := time.Now().Add(p.Again)
		if next.After(began.Add(p.Back)) || !next.Before(deadline) {
			return h, err
		}
		// The pause ends before the deadline, so only the caller can cut it
		// off.
		if paused := pause(asking, time.Until(next)); paused != nil {
			return router.Health{}, paused
		}
	}
}

// The router's client has a deadline of its own, which can cut an ask off too.
func cutOff(ctx, asking context.Context, had time.Duration, err error) error {
	switch {
	case cancelled(ctx):
		return err
	case asking.Err() != nil:
		return fmt.Errorf("no answer within %v", max(had, 0).Round(time.Millisecond))
	default:
		return err
	}
}

func isContextErr(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func cancelled(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled)
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("ask the router: %w", ctx.Err())
	}
}
