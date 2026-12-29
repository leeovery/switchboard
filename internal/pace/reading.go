package pace

import (
	"cmp"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/score"
)

// Reading is as of the last Judge. Every use is over the hour before it, in Pro
// weeks an hour.
type Reading struct {
	// Zero before the first Judge.
	At       time.Time
	Capacity Capacity
	Used     float64
	// What a Pro week is worth in dollars, 0 until the pool's week has risen enough
	// to say. Every Used is then 0, whatever the Dollars.
	ProWeek float64
	// Advice is AdviceNone until the pool has leaned one way for long enough.
	Advice Advice
	// Those that used anything in the last two hours, which can be nothing in the
	// last one. The most use first.
	Sessions []SessionUse
}

// Span is the hour every use is over: the minute under way isn't in it.
func (r Reading) Span() (from, to time.Time) {
	to = minuteOf(r.At).start()
	return to.Add(-time.Hour), to
}

type SessionUse struct {
	ID, Name string
	// What its requests in the hour would have cost.
	Dollars float64
	Used    float64
	Kind    SessionKind
	// ComeTo is its share of what the pool can take, all sessions scaled alike. 0
	// unless it's long-running and the pool's capacity is known.
	ComeTo float64
	// The main conversation's own part of Used.
	Main float64
	// Those that used anything in the hour, the most first.
	Subagents []SubagentUse
}

type SubagentUse struct {
	ID            string
	Dollars, Used float64
}

type SessionKind int

const (
	SessionUnknown SessionKind = iota
	SessionLongRunning
	// SessionSmall used too little in the last hour, and SessionNew in the hour
	// before it.
	SessionSmall
	SessionNew
)

type Telling struct {
	Advice   Advice
	Capacity Capacity
	// The pool's use, as in Reading, and the session's.
	PoolUsed, Used float64
	ComeTo         float64
	// The subagents that used anything in the hour, and the range of their uses.
	Subagents       int
	Lowest, Highest float64
}

func (p *Pool) Reading() Reading {
	r := Reading{At: p.at, Capacity: p.capacity, Used: p.used, ProWeek: p.proWeek, Advice: p.advice()}
	for id, s := range p.sessions {
		r.Sessions = append(r.Sessions, p.useOf(id, s))
	}
	slices.SortFunc(r.Sessions, func(a, b SessionUse) int {
		return cmp.Or(cmp.Compare(b.Dollars, a.Dollars), cmp.Compare(a.ID, b.ID))
	})
	return r
}

// Ask gives what a session's main conversation is to be told now. A true answer
// counts as told.
func (p *Pool) Ask(id string, at time.Time) (Telling, bool) {
	advice, before := p.advice(), p.told[id]
	if advice == AdviceNone || at.Sub(p.at) > fresh || at.Sub(before.last) < apart || advice == AdviceRoom && p.toldOfRoom(before) {
		return Telling{}, false
	}
	s, ok := p.sessions[id]
	if !ok {
		return Telling{}, false
	}
	use := p.useOf(id, s)
	if use.Kind != SessionLongRunning {
		return Telling{}, false
	}
	before.last = at
	if advice == AdviceRoom {
		before.room = at
	}
	p.told[id] = before
	t := Telling{Advice: advice, Capacity: p.capacity, PoolUsed: p.used, Used: use.Used, ComeTo: use.ComeTo}
	if n := len(use.Subagents); n > 0 {
		t.Subagents, t.Lowest, t.Highest = n, use.Subagents[n-1].Used, use.Subagents[0].Used
	}
	return t, true
}

func (p *Pool) useOf(id string, s *session) SessionUse {
	u := SessionUse{ID: id, Name: s.name}
	var before float64
	for subagent, spent := range s.spent {
		dollars := p.inHour(*spent, 0)
		u.Dollars += dollars
		before += p.inHour(*spent, hour)
		switch {
		case subagent == "":
			u.Main = p.proWeeks(dollars)
		case dollars > 0:
			u.Subagents = append(u.Subagents, SubagentUse{ID: subagent, Dollars: dollars, Used: p.proWeeks(dollars)})
		}
	}
	u.Used = p.proWeeks(u.Dollars)
	slices.SortFunc(u.Subagents, func(a, b SubagentUse) int {
		return cmp.Or(cmp.Compare(b.Dollars, a.Dollars), cmp.Compare(a.ID, b.ID))
	})
	u.Kind = p.kindOf(u.Used, p.proWeeks(before))
	if u.Kind == SessionLongRunning && p.used > 0 {
		u.ComeTo = u.Used * p.capacity.Rate / p.used
	}
	return u
}

func (p *Pool) kindOf(used, before float64) SessionKind {
	least := longRunning*p.capacity.Largest - score.Tolerance
	switch {
	case p.proWeek <= 0:
		return SessionUnknown
	case used < least:
		return SessionSmall
	case before < least:
		return SessionNew
	}
	return SessionLongRunning
}
