package router

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
)

// It holds an account's last three moves. It's a count, not an age, as the
// history's two newest days can be of any age after the router has been
// stopped.
const joinedKept = 4

type poolJoined struct {
	Pool  string    `json:"pool"`
	Since time.Time `json:"since"`
}

// Oldest first. The state file keeps these, so a restarted router takes up each
// reading of the history in the pool its account was in then.
type poolsJoined []poolJoined

// A time before the first pool recorded gives that pool.
func (js poolsJoined) at(at time.Time) (string, bool) {
	if len(js) == 0 {
		return "", false
	}
	i := len(js) - 1
	for i > 0 && at.Before(js[i].Since) {
		i--
	}
	return js[i].Pool, true
}

func (js poolsJoined) joining(pool string, at time.Time) poolsJoined {
	if len(js) > 0 && config.SamePool(js[len(js)-1].Pool, pool) {
		return js
	}
	return append(js, poolJoined{Pool: pool, Since: at})
}

func (js poolsJoined) pruned() poolsJoined {
	return js[max(len(js)-joinedKept, 0):]
}

// An account that's in no pool joins none. s.mu must be held.
func (s *state) joinPools(at time.Time) (changed bool) {
	for _, a := range s.accounts {
		was := s.joined[a.ID]
		js := was
		if pool, in := s.grouped.in(a.ID); in {
			js = js.joining(pool, at)
		}
		if kept := js.pruned(); len(js) != len(was) || len(kept) != len(js) {
			s.joined[a.ID], changed = kept, true
		}
	}
	return changed
}

// An account moved while the router was down joins its pool as the router
// starts. s.mu must be held.
func (s *state) recallJoined(kept map[string]poolsJoined, now time.Time) (changed bool) {
	bySince := func(a, b poolJoined) int { return a.Since.Compare(b.Since) }
	for id, js := range kept {
		if _, configured := s.usage[id]; !configured {
			changed = true
			continue
		}
		if !slices.IsSortedFunc(js, bySince) {
			changed = true
		}
		s.joined[id] = slices.SortedStableFunc(slices.Values(js), bySince)
	}
	return s.joinPools(now) || changed
}

func (s *state) savedJoined() map[string]poolsJoined {
	saved := maps.Clone(s.joined)
	for id, js := range saved {
		saved[id] = slices.Clone(js)
	}
	return saved
}

// s.mu must be held whenever what it returns is called.
func (s *state) inAt(at time.Time) placing {
	return func(id string) (string, bool) {
		pool, recorded := s.joined[id].at(at)
		if !recorded {
			return s.grouped.in(id)
		}
		return s.grouped.standing(pool)
	}
}

// An account's first pool isn't a change, so it's left out. s.mu must be held.
func (s *state) joinedAt() []time.Time {
	var at []time.Time
	for _, js := range s.joined {
		for _, j := range js[min(1, len(js)):] {
			at = append(at, j.Since)
		}
	}
	return at
}

type poolMove struct {
	account string
	at      time.Time
}

// The step from no pools to pools, or back, isn't a move. s.mu must be held.
func (s *state) movesKept() []poolMove {
	var moves []poolMove
	for id, js := range s.joined {
		for i := 1; i < len(js); i++ {
			if from, to := js[i-1].Pool, js[i].Pool; from != "" && to != "" && !config.SamePool(from, to) {
				moves = append(moves, poolMove{account: id, at: js[i].Since})
			}
		}
	}
	slices.SortFunc(moves, func(a, b poolMove) int { return a.at.Compare(b.at) })
	return moves
}
