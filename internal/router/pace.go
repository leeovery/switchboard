package router

import (
	"iter"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// A share of a window an hour. A slower rate counts as none, so a window's
// entry goes once its use has long stopped.
const FastLeast = 1e-6

// By window key, the levels its use was read at in the last half hour, in
// order, after the last level before that, as a baseline.
type trails map[string][]score.Reading

// held is the window's reading before kept. It returns how much its use rose, a
// share of the window.
func (u *usage) note(held, kept quota.Window, at time.Time) float64 {
	rise, afresh := score.Risen(u.trails[kept.Key], held, kept)
	fast := u.fast[kept.Key]
	if afresh {
		fast = forecast.Fast{}
	}
	u.fast[kept.Key] = fast.Rose(rise, at)
	u.trails[kept.Key] = score.Noted(u.trails[kept.Key], held, kept, at)
	return rise
}

func (u *usage) forgetRates(key string) {
	delete(u.trails, key)
	delete(u.fast, key)
}

// Replays the readings history as the router starts, so the rates and trails
// outlast a restart. Everything is judged as it stood at each reading: which
// pool each account was in, its reserve and the pins. The pools' room is judged
// besides at each moment it changed with no reading to show it. It returns how
// many readings the trails keep.
func (s *state) seed(history iter.Seq[readings.Reading]) int {
	read := slices.Collect(history)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.regroup()
	taking := newSeeding(read, s.policy.Perishable)
	also, moves := s.judgedAlso(), s.movesKept()
	for i, r := range read {
		for ; len(also) > 0 && !r.At.Before(also[0]); also = also[1:] {
			if i > 0 {
				s.judgeSeeded(taking, also[0])
			}
		}
		moves = s.forgetMovedBy(moves, r.At)
		if u, ok := s.takenUp(r); ok {
			s.takeUpReading(taking, u, r)
		} else if s.restates(r) {
			s.takeUpReserve(taking, r)
		}
	}
	for _, m := range moves {
		clear(s.usage[m.account].fast)
	}
	if len(read) > 0 {
		for _, at := range also {
			s.judgeSeeded(taking, at)
		}
	}
	kept := 0
	for of, w := range taking.last {
		u := s.usage[of.account]
		if held, ok := u.windows[of.key]; !ok || !held.ResetsAt.Equal(w.ResetsAt) {
			u.forgetRates(of.key)
		}
		kept += len(u.trails[of.key])
	}
	return kept
}

// The moments the pools' room changed with no reading to show it: a pin set, an
// account joining another pool, or refused reads starting to hold one. In
// order, each once. s.mu must be held.
func (s *state) judgedAlso() []time.Time {
	set := s.joinedAt()
	for _, pin := range s.pins {
		if !pin.IsZero() {
			set = append(set, pin.Since)
		}
	}
	for _, u := range s.usage {
		if u.readRefused() {
			set = append(set, u.refusedSince)
		}
	}
	slices.SortFunc(set, time.Time.Compare)
	return slices.CompactFunc(set, time.Time.Equal)
}

// It reports false for an account not configured, and for a line that only
// records a changed reserve, as nothing was read then. s.mu must be held.
func (s *state) takenUp(r readings.Reading) (*usage, bool) {
	u, configured := s.usage[r.Account]
	return u, configured && r.Source != readings.FromReserve
}

// s.mu must be held, the pools regrouped.
func (s *state) takeUpReading(taking seeding, u *usage, r readings.Reading) {
	of, w := windowOf{account: r.Account, key: r.Key}, r.Window()
	rise := u.note(taking.last[of], w, r.At)
	taking.last[of], taking.under[of] = w, r.Reserve
	s.rose(s.inAt(r.At), r.Account, r.Key, rise, r.At)
	s.judgeSeeded(taking, r.At)
}

// s.mu must be held.
func (s *state) restates(r readings.Reading) bool {
	_, configured := s.usage[r.Account]
	return configured && r.Source == readings.FromReserve
}

// s.mu must be held, the pools regrouped.
func (s *state) takeUpReserve(taking seeding, r readings.Reading) {
	taking.under[windowOf{account: r.Account, key: r.Key}] = r.Reserve
	s.judgeSeeded(taking, r.At)
}

// The trails stay, as when an account moves live. It returns the moves after
// at. s.mu must be held.
func (s *state) forgetMovedBy(moves []poolMove, at time.Time) []poolMove {
	i := 0
	for ; i < len(moves) && !moves[i].at.After(at); i++ {
		clear(s.usage[moves[i].account].fast)
	}
	return moves[i:]
}

// s.mu must be held, the pools regrouped.
func (s *state) judgeSeeded(taking seeding, at time.Time) {
	week := func(a account) (quota.Window, float64, bool) {
		w, under, ok := taking.weekAt(a.ID, s.weekHeld, at)
		return w, readings.ReserveThen(under, a.Reserve), ok
	}
	s.judgeRooms(rooms{in: s.inAt(at), week: week, pinned: s.pinnedAt(at), shut: (*usage).shutThen}, at)
}

// last and under are each window's last reading and reserve so far. first is
// each account's first reading of its shared week.
type seeding struct {
	week  string
	last  map[windowOf]quota.Window
	under map[windowOf]*float64
	first map[string]readings.Reading
}

func newSeeding(read []readings.Reading, week string) seeding {
	taking := seeding{week: week, last: make(map[windowOf]quota.Window), under: make(map[windowOf]*float64), first: make(map[string]readings.Reading)}
	for _, r := range read {
		if _, seen := taking.first[r.Account]; !seen && r.Key == week {
			taking.first[r.Account] = r
		}
	}
	return taking
}

// Before the first reading of the week, it's taken to have stood at that
// reading since it began, so the time before counts. The reserve is nil if none
// was recorded. It reports false before the week began, or if that isn't known.
func (t seeding) weekAt(id string, held func(id string) (quota.Window, bool), at time.Time) (quota.Window, *float64, bool) {
	of := windowOf{account: id, key: t.week}
	under, restated := t.under[of]
	if w, ok := t.last[of]; ok {
		return w, under, true
	}
	first, ok := t.first[id]
	w := first.Window()
	if !restated {
		under = first.Reserve
	}
	if !ok {
		w, ok = held(id)
	}
	began, _, known := w.Span()
	return w, under, ok && known && !at.Before(began)
}

// It reports false if the window hasn't been read or isn't running.
func (u *usage) pace(policy score.Policy, now time.Time) (score.Pace, bool) {
	w, ok := u.windows[policy.Pressure]
	if !ok {
		return score.Pace{}, false
	}
	return score.PaceOf(w, u.trails[w.Key], now)
}

// It reports false if the window hasn't been read for long enough.
func (u *usage) recentRate(key string, now time.Time) (float64, bool) {
	w, ok := u.windows[key]
	if !ok {
		return 0, false
	}
	rate, _, ok := score.RecentRate(w, u.trails[key], now)
	return rate, ok
}

func (u *usage) rates(now time.Time) []status.Rate {
	fast := make(map[string]float64, len(u.fast))
	for key := range u.fast {
		fast[key] = u.fastRate(key, now)
	}
	return status.RatesOf(u.latest(), u.trails, fast, now)
}

// A share of the window an hour. Zero once the window has reset, as the rate is
// of the one before.
func (u *usage) fastRate(key string, now time.Time) float64 {
	if w, ok := u.windows[key]; !ok || w.ResetBy(now) {
		return 0
	}
	if rate := u.fast[key].Rate(now); rate >= FastLeast {
		return rate
	}
	return 0
}

// spent is set if a pin spends the account's reserve. Zero if the pace isn't
// known.
func (u *usage) pressure(a account, policy score.Policy, spent bool, now time.Time) status.Pressure {
	return status.PressureFrom(policy, status.Pressing{
		ID: a.ID, Reserve: a.Reserve, Latest: u.latest(), Trails: u.trails, Spent: spent, Shut: u.shut(now, policy.IsShared),
	}, now)
}
