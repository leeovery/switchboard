package router

import (
	"context"
	"time"
)

const (
	unreadFor = 5 * time.Minute
	// For every window longer than a day, so its last use is read before it
	// goes.
	beforeWeekReset = 5 * time.Minute
	// The wait doubles with each probe in a row that reads nothing, up to
	// retryMost.
	firstRetry = 2 * time.Minute
	// The probes in a row that take the wait to retryMost, so more needn't be
	// counted.
	backingOff = 5
	// Probed more often, an account whose token is refused would only fill the
	// log.
	retryMost = 30 * time.Minute
	// A timer's clock stops while a Mac sleeps, so a probe due then goes out
	// within this of its waking.
	roundEvery  = time.Minute
	roundWait   = 10 * time.Second
	onItsRounds = "on its rounds"
)

// An account whose 5-hour window has lapsed is probed only if the window that
// starts would reset before its next prime. One whose week is about to reset
// unread is probed whatever the priming.
type rounds struct {
	accounts accounts
	state    *state
	probes   *probes
	// Whether a window started now would reset before the account is next
	// primed. Always true without priming.
	clears func(id string, now time.Time) bool
}

func newRounds(as accounts, state *state, probes *probes, primer *primer) *rounds {
	clears := func(string, time.Time) bool { return true }
	if primer != nil {
		clears = primer.clears
	}
	return &rounds{accounts: as, state: state, probes: probes, clears: clears}
}

func (r *rounds) run(ctx context.Context) {
	for {
		r.look(ctx)
		select {
		case <-time.After(roundEvery):
		case <-ctx.Done():
			return
		}
	}
}

func (r *rounds) look(ctx context.Context) {
	r.probes.await(ctx, r.accounts.sendable(), r.state.rounding(r.clears), roundWait, onItsRounds)
}

// misses can be below 0 in a state file edited by hand.
func retryAfter(misses int) time.Duration {
	if misses <= 0 {
		return reprobeAfter
	}
	return min(firstRetry<<(min(misses, backingOff)-1), retryMost)
}
