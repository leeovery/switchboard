package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

// PoolNow lets a verb given a session and no pool read it in one pool, never every pool's work
// together. "" where held is empty, or names no pool and first is "", as before the move to pools.
func PoolNow(held []ledger.Held, first string) string {
	if len(held) == 0 {
		return ""
	}
	return ledger.PoolRecorded(held[len(held)-1].Pool, first)
}

// A split session is in the pool of its newest line: of those after the state it rests on, else the
// newest read back, else, its lines pruned, the first pool. It reports no pool for a session r
// didn't read.
func (r SessionsRead) PoolNow(l LedgerSession, id, first string) (pool string, split bool) {
	s, ok := r.sessions[id]
	if !ok {
		return "", false
	}
	if pool, split = poolsOf(s, first); !split {
		return pool, false
	}
	if len(s.Lines) > 0 {
		return ledger.PoolRecorded(s.Lines[len(s.Lines)-1].Pool, first), true
	}
	for h := range l.Session(id) {
		return ledger.PoolRecorded(h.Pool, first), true
	}
	return first, true
}

// "" where the session records no pool.
func poolsOf(s ledger.SessionFrom, first string) (pool string, split bool) {
	var recorded []string
	if s.Base != nil {
		recorded = ledger.RecordedPools(s.Base.Pools)
	}
	for _, line := range s.Lines {
		recorded = append(recorded, line.Pool)
	}
	if len(recorded) == 0 {
		return "", false
	}
	one := ledger.PoolRecorded(recorded[0], first)
	return one, slices.ContainsFunc(recorded[1:], func(pool string) bool { return !ledger.RecordedIn(pool, one, first) })
}
