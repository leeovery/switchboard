package router

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// In Pro weeks.
func (as accounts) sizes() map[string]float64 {
	plans := make([]string, len(as))
	for i, a := range as {
		plans[i] = a.Plan
	}
	each, _ := ledger.Pricing.Sizes(plans)
	sizes := make(map[string]float64, len(as))
	for i, size := range each {
		sizes[as[i].ID] = float64(size)
	}
	return sizes
}

// In Pro weeks. An account in no pool has none. s.mu must be held.
func (s *state) sizesIn(t *poolTable) map[string]float64 {
	sizes := make(map[string]float64, len(s.accounts))
	for _, pool := range t.each() {
		maps.Copy(sizes, t.routed(pool, s.accounts).sizes())
	}
	return sizes
}

// An account that has changed pools leaves its past use with the old one, and
// its fast rates are forgotten so it brings no demand. The first pool takes the
// rate kept from before pools. A closed table can't say which pool any account
// is in, so the last grouping stands. s.mu must be held.
func (s *state) regroup() *poolTable {
	t := s.pools.current()
	if t == s.grouped || t.closed != "" {
		return s.grouped
	}
	s.forgetMoved(s.grouped, t)
	if s.grouped.within("") && t.pooled() {
		s.days[t.first] = s.days[""]
	}
	maps.DeleteFunc(s.days, func(pool string, _ forecast.Day) bool { return !t.within(pool) })
	s.sizes, s.grouped = s.sizesIn(t), t
	s.pacePools()
	if s.joinPools(s.now().UTC()) {
		s.changed()
	}
	return t
}

// s.mu must be held.
func (s *state) pacePools() {
	largest := make(map[string]float64)
	for _, pool := range s.grouped.each() {
		largest[pool] = 0
		for _, a := range s.grouped.routed(pool, s.accounts) {
			largest[pool] = max(largest[pool], s.sizes[a.ID])
		}
	}
	s.paces.regroup(largest, s.grouped.first)
}

// The pools first coming in moves no account. s.mu must be held.
func (s *state) forgetMoved(was, now *poolTable) {
	if !was.pooled() || !now.pooled() {
		return
	}
	for _, a := range s.accounts {
		from, _ := was.in(a.ID)
		if to, _ := now.in(a.ID); to != from {
			clear(s.usage[a.ID].fast)
			logger.Debug("forgot the rates of an account that moved pools", "account", a.ID, "from", from, "pool", to)
		}
	}
}

// rise is a share of the window. Only the shared week counts. s.mu must be
// held, the pools regrouped.
func (s *state) rose(in placing, id, key string, rise float64, at time.Time) {
	pool, size, counts := s.countsIn(in, id)
	if key == s.policy.Perishable && counts {
		weeks := rise * size
		s.days[pool] = s.days[pool].Rose(weeks, at)
		s.paces.rose(pool, weeks, at)
	}
}

// An account's use counts for the pool it was in, by its size. It reports false
// for one in no pool then, or with no size, as it's configured no more or is in
// no pool now. s.mu must be held.
func (s *state) countsIn(in placing, id string) (pool string, size float64, counts bool) {
	pool, placed := in(id)
	size = s.sizes[id]
	return pool, size, placed && size > 0
}

// Whether seed counted the account's rises then, so what it spent counts too.
func (s *state) counted(id string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, counts := s.countsIn(s.inAt(at), id)
	return counts
}

// It reports false for an account in no pool.
type placing func(id string) (string, bool)

func (in placing) holds(pool string) func(id string) bool {
	return func(id string) bool {
		placed, ok := in(id)
		return ok && placed == pool
	}
}

// What the pools' room is judged by at a moment, now or in the history. shut is
// whether an account could take no request of any model.
type rooms struct {
	in     placing
	week   func(a account) (quota.Window, float64, bool)
	pinned func(pool string) []string
	shut   func(u *usage, at time.Time, shared func(key string) bool) bool
}

// s.mu must be held, the pools regrouped.
func (s *state) roomsNow() rooms {
	week := func(a account) (quota.Window, float64, bool) {
		w, ok := s.weekHeld(a.ID)
		return w, a.Reserve, ok
	}
	return rooms{in: s.grouped.in, week: week, pinned: s.pinnedIn, shut: (*usage).shut}
}

// s.mu must be held, the pools regrouped.
func (s *state) judgeRooms(by rooms, at time.Time) {
	for _, pool := range s.grouped.each() {
		s.days[pool] = s.days[pool].Open(s.roomy(by, pool, at), at)
	}
}

// Judged by the shared week alone, as a new session would be routed. A pin
// spends its accounts' reserves. s.mu must be held, the pools regrouped.
func (s *state) roomy(by rooms, pool string, at time.Time) bool {
	isWeek := func(key string) bool { return key == s.policy.Perishable }
	var candidates []score.Candidate
	for _, a := range s.accounts.held(by.in.holds(pool)) {
		if w, reserve, ok := by.week(a); ok && a.hasToken() && !by.shut(s.usage[a.ID], at, isWeek) {
			candidates = append(candidates, score.Candidate{ID: a.ID, Windows: []quota.Window{w}, Reserve: reserve})
		}
	}
	_, ok := s.policy.Choose(candidates, by.pinned(pool), isWeek, "", at)
	return ok
}

// Every new pool table comes through here, so an account moved out of the pool
// whose pin named it is restated as it moves.
func (s *state) repin(ps pins) {
	at := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.regroup()
	s.pins = ps
	s.judgeRooms(s.roomsNow(), at)
	s.restate(at)
}

// Unlike repin, it doesn't judge the pools' room: seed replays the history
// next, and a judgement made now would come after every time it replays.
func (s *state) recallPins(ps pins) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pins = ps
}

// s.mu must be held.
func (s *state) pinnedIn(pool string) []string {
	return s.pins[pool].Accounts
}

// No earlier pin is kept, so before the present one was set there are none.
// s.mu must be held when the result is called.
func (s *state) pinnedAt(at time.Time) func(pool string) []string {
	return func(pool string) []string {
		if pin := s.pins[pool]; !at.Before(pin.Since) {
			return pin.Accounts
		}
		return nil
	}
}

// s.mu must be held.
func (s *state) weekHeld(id string) (quota.Window, bool) {
	w, ok := s.usage[id].windows[s.policy.Perishable]
	return w, ok
}

func (s *state) answered(tokens quota.Tokens, onAccount time.Duration, at time.Time) {
	weight := forecast.Weight(int64(tokens.Input), int64(tokens.Output), int64(tokens.CacheWrite), int64(tokens.CacheRead))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = s.hold.Answered(weight, onAccount, at)
	s.routine()
}

// Nil if none of the pool's accounts has been read. With too few hours of room
// for a day rate, it's the fast rate.
func (s *state) demand(now time.Time, pool string) *status.Demand {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.regroup()
	if !slices.ContainsFunc(t.routed(pool, s.accounts), func(a account) bool { return len(s.usage[a.ID].windows) > 0 }) {
		return nil
	}
	s.judgeRooms(s.roomsNow(), now)
	demand := &status.Demand{Hold: holdPoints(s.hold.Points(now)), Learning: s.hold.Learning(now)}
	if rate, over, ok := s.days[pool].Rate(now); ok {
		demand.Day, demand.Hours = rate, over.Hours()
	} else {
		demand.Day = s.poolFast(pool, now)
	}
	return demand
}

func holdPoints(points []forecast.Point) []status.HoldPoint {
	held := make([]status.HoldPoint, len(points))
	for i, p := range points {
		held[i] = status.HoldPoint{Hours: p.After.Hours(), Share: p.Share}
	}
	return held
}

// In Pro weeks an hour. s.mu must be held, the pools regrouped.
func (s *state) poolFast(pool string, now time.Time) float64 {
	var fast float64
	for _, a := range s.grouped.routed(pool, s.accounts) {
		fast += s.sizes[a.ID] * s.usage[a.ID].fastRate(s.policy.Perishable, now)
	}
	return fast
}
