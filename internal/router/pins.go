package router

import (
	"maps"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/status"
)

// By pool id, with "" for the one pin of a config from before pools. Never
// changed once made, only replaced whole, so a choice can read them without a
// lock.
type pins map[string]status.Pin

func (ps pins) with(pool string, pin status.Pin) pins {
	next := maps.Clone(ps)
	if next == nil {
		next = make(pins)
	}
	next[pool] = pin
	return next
}

// The pin is zero if the pool had none.
func (ps pins) without(pool string) (pins, status.Pin) {
	next := maps.Clone(ps)
	was := next[pool]
	delete(next, pool)
	return next, was
}

// A pin fitted dropped whole.
type gonePin struct {
	pool string
	pin  status.Pin
}

func (g gonePin) unpinned() Unpinned {
	return Unpinned{Accounts: g.pin.Accounts, By: ByRouter, Pool: g.pool}
}

// An account that leaves a pool leaves its pin, and doesn't come back to it
// with the account. The pin from before pools settles in one pool, so it never
// follows its accounts into another. A closed table can't say which pool any
// account is in, so the pins stand, and none is lost before the pools come
// back.
func (ps pins) fitted(t *poolTable) (next pins, gone []gonePin, changed bool) {
	if t.closed != "" {
		return ps, nil, false
	}
	next = make(pins, len(ps))
	keep := func(from, into string, pin status.Pin) {
		if g, went := next.fit(t, from, into, pin); went {
			gone = append(gone, g)
		}
	}
	for _, pool := range slices.Sorted(maps.Keys(ps)) {
		if pool != "" || !t.pooled() {
			keep(pool, pool, ps[pool])
		}
	}
	if before, ok := ps[""]; ok && t.pooled() {
		keep("", t.home(before.Accounts), before)
	}
	return next, gone, !maps.EqualFunc(next, ps, samePin)
}

// from is the pool it was kept under, for the log. It returns the pin that
// goes, false if none does.
func (ps pins) fit(t *poolTable, from, into string, pin status.Pin) (gonePin, bool) {
	if !t.within(into) {
		logger.Warn("pin dropped: its pool is no longer configured", append(poolSaid(from), "accounts", strings.Join(pin.Accounts, ","))...)
		return gonePin{pool: from, pin: pin}, true
	}
	held := slices.DeleteFunc(slices.Clone(pin.Accounts), func(id string) bool { return !t.holds(into, id) })
	for _, id := range except(pin.Accounts, held) {
		logger.Warn("dropped from its pool's pin: the account is no longer in the pool", append(poolSaid(into), "account", id)...)
	}
	if len(held) == 0 {
		return gonePin{pool: into, pin: pin}, true
	}
	pin.Accounts = held
	return ps.take(into, pin)
}

// The later pin stands, or the one the pool has if they're as late. It returns
// the pin that goes, false if none does.
func (ps pins) take(pool string, pin status.Pin) (gonePin, bool) {
	held, ok := ps[pool]
	if !ok {
		ps[pool] = pin
		return gonePin{}, false
	}
	stands, goes := pin, held
	if !pin.Since.After(held.Since) {
		stands, goes = held, pin
	}
	logger.Warn("pin dropped: a later one holds in its pool", append(poolSaid(pool), "accounts", strings.Join(goes.Accounts, ","))...)
	ps[pool] = stands
	return gonePin{pool: pool, pin: goes}, true
}

func samePin(a, b status.Pin) bool {
	return slices.Equal(a.Accounts, b.Accounts) && a.Since.Equal(b.Since) && a.Move == b.Move
}

// A pin spends the reserves of the accounts it names.
func (ps pins) spends(t *poolTable, id string) bool {
	pool, ok := t.in(id)
	return ok && ps[pool].Has(id)
}

func (ps pins) said() string {
	var each []string
	for _, pool := range slices.Sorted(maps.Keys(ps)) {
		accounts := strings.Join(ps[pool].Accounts, ",")
		if pool != "" {
			accounts = pool + ":" + accounts
		}
		each = append(each, accounts)
	}
	return strings.Join(each, " ")
}

// The one pool its accounts are all in, or else the first.
func (t *poolTable) home(ids []string) string {
	var in []string
	for _, id := range ids {
		if pool, ok := t.in(id); ok {
			in = append(in, pool)
		}
	}
	slices.Sort(in)
	if in = slices.Compact(in); len(in) == 1 {
		return in[0]
	}
	return t.first
}

// Empty for the one pool of a config from before pools.
func poolSaid(pool string) []any {
	if pool == "" {
		return nil
	}
	return []any{"pool", pool}
}
