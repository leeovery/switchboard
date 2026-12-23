package views

import (
	"iter"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
)

type readBack struct {
	LedgerRows
	newest []ledger.Held
	asked  int
}

func (b *readBack) Session(string, ...ledger.Span) iter.Seq[ledger.Held] {
	b.asked++
	return slices.Values(b.newest)
}

func heldIn(pool string) ledger.Held {
	return ledger.Held{Pool: pool}
}

func restingOn(pools []string, after ...string) ledger.SessionFrom {
	s := ledger.SessionFrom{Base: &ledger.SessionBase{Date: "2026-10-06", Pools: pools}}
	for _, pool := range after {
		s.Lines = append(s.Lines, ledger.Line{Pool: pool})
	}
	return s
}

func TestASessionOnADigestedDayIsInThePoolItsNewestLineRecorded(t *testing.T) {
	const first = "b2n8"
	tests := []struct {
		name    string
		session ledger.SessionFrom
		newest  []ledger.Held
		pool    string
		split   bool
		asked   int
	}{
		{name: "both pools' state, read back", session: restingOn([]string{"b2n8", "q7mt"}), newest: []ledger.Held{heldIn("q7mt"), heldIn("b2n8")}, pool: "q7mt", split: true, asked: 1},
		{name: "both pools' state, read back to none's", session: restingOn([]string{"", "q7mt"}), newest: []ledger.Held{heldIn(""), heldIn("q7mt")}, pool: first, split: true, asked: 1},
		{name: "both pools' state, its lines pruned", session: restingOn([]string{"b2n8", "q7mt"}), pool: first, split: true, asked: 1},
		{name: "one pool's state, another's lines after", session: restingOn([]string{"b2n8"}, "q7mt", "q7mt"), pool: "q7mt", split: true},
		{name: "none's state, the first pool's lines after", session: restingOn(nil, "b2n8"), pool: first},
		{name: "one pool's state alone", session: restingOn([]string{"q7mt"}), pool: "q7mt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			back := &readBack{newest: tt.newest}
			read := SessionsRead{sessions: map[string]ledger.SessionFrom{"s": tt.session}}
			pool, split := read.PoolNow(back, "s", first)
			if pool != tt.pool || split != tt.split || back.asked != tt.asked {
				t.Errorf("PoolNow = %q, split %v, reading back %d times; want %q, split %v, reading back %d times", pool, split, back.asked, tt.pool, tt.split, tt.asked)
			}
		})
	}
}

func TestASessionNotReadIsInNoPool(t *testing.T) {
	back := &readBack{newest: []ledger.Held{heldIn("q7mt")}}
	if pool, split := (SessionsRead{}).PoolNow(back, "s", "b2n8"); pool != "" || split || back.asked != 0 {
		t.Errorf("PoolNow of a session not read = %q, split %v, reading back %d times; want none, unsplit, reading nothing", pool, split, back.asked)
	}
}
