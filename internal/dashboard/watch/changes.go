package watch

import (
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

type changes struct {
	from origin
	// states is what ROUTING says; words is the one word Accounts says, which is
	// coarser: an idle account is open.
	states cues[string, state]
	words  cues[string, status.AccountState]
	outs   cues[dashboard.Ref, bool]
}

type cues[K comparable, V comparable] struct {
	found map[K]V
	// When each thing still picked out was seen to change.
	since map[K]time.Time
}

func (c cues[K, V]) seen(found map[K]V, now time.Time, turned func(was, is V) bool) cues[K, V] {
	since := lasting(c.since, now, highlightFor)
	for key, is := range found {
		if was, ok := c.found[key]; ok && turned(was, is) {
			since[key] = now
		}
	}
	return cues[K, V]{found: found, since: since}
}

func (c changes) looked(look status.Moment, from router.Health) changes {
	read := originOf(look, from)
	if !read.follows(c.from) {
		c = changes{}
	}
	c.from = read
	return c.found(look)
}

// The clock changes states with no read: a limit lifts at its reset, or a window's
// words turn to out ~.
func (c changes) ticked(m status.Moment) changes {
	if !c.from.read {
		return c
	}
	return c.found(m)
}

func (c changes) found(m status.Moment) changes {
	c.states = c.states.seen(statesOf(m), m.Now, func(was, is state) bool { return was != is })
	c.words = c.words.seen(statesInAWord(m), m.Now, func(was, is status.AccountState) bool { return was != is })
	c.outs = c.outs.seen(outsOf(m), m.Now, func(was, is bool) bool { return is && !was })
	return c
}

// The clauses after says's first words are left out, as their times move on with
// nothing changed. So is whether new sessions come to the account or the pin
// spends its cap, which the page marks elsewhere.
type state struct {
	kind status.RoutingKind
	says string
}

func stateOf(routing status.Routing) state {
	kind := routing.Kind
	switch kind {
	case status.RoutingNext:
		kind = status.RoutingOpen
	case status.RoutingCappedPinned:
		kind = status.RoutingCapped
	}
	return state{kind: kind, says: routing.Says}
}

func statesOf(m status.Moment) map[string]state {
	states := make(map[string]state, len(m.Accounts))
	for _, a := range m.Accounts {
		states[a.ID] = stateOf(a.Routing)
	}
	return states
}

func statesInAWord(m status.Moment) map[string]status.AccountState {
	states := make(map[string]status.AccountState, len(m.Accounts))
	for _, a := range m.Accounts {
		states[a.ID] = a.Routing.Kind.State()
	}
	return states
}

func outsOf(m status.Moment) map[dashboard.Ref]bool {
	outs := make(map[dashboard.Ref]bool)
	for _, a := range m.Accounts {
		for _, w := range a.Windows {
			outs[dashboard.Ref{Account: a.ID, Window: w.Key}] = w.RunsOut
		}
	}
	return outs
}

func (c changes) faded(now time.Time) map[string]float64 {
	return fading(c.states.since, now, highlightFor)
}

func (c changes) wordFaded(now time.Time) map[string]float64 {
	return fading(c.words.since, now, highlightFor)
}

func (c changes) turnedOut(now time.Time) map[dashboard.Ref]float64 {
	return fading(c.outs.since, now, highlightFor)
}
