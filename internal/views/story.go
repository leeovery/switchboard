package views

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
)

// LedgerDay is the local day a view is built on, as the ledger files and prices its lines.
type LedgerDay struct {
	Start time.Time
	Date  string
}

// In time.Local whatever now's zone, as the ledger files lines.
func Today(now time.Time) LedgerDay {
	return LedgerDay{Start: dayfile.DayStart(now.Local(), 0), Date: dayfile.DateOf(now)}
}

func (d LedgerDay) Holds(t time.Time) bool {
	return !t.Before(d.Start)
}

// A story is what a session's requests tell, taken in in order (inOrder).
type story struct {
	prices ledger.Table
	day    LedgerDay

	// first and last are unset till begun.
	begun       bool
	first, last flight
	naming      naming
	sessionPlace
	// Unmetered till a request of each kind is taken in.
	used, usedMain heldRequest
	// Set once a request says its class. An older Claude Code or router says none.
	classed  bool
	requests int
	worth    Worth
	moves    []move
	// By thread.
	ends  map[string]time.Time
	lives map[string]time.Duration
}

func newStory(prices ledger.Table, d LedgerDay) *story {
	return &story{prices: prices, day: d, ends: make(map[string]time.Time), lives: make(map[string]time.Duration)}
}

func storyOf(requests []heldRequest, prices ledger.Table, d LedgerDay) *story {
	s := newStory(prices, d)
	for i := range requests {
		s.add(&requests[i])
	}
	return s
}

// A move's cost and its rewriting request are replaced, never changed, so clones may share them.
func (s *story) cloned() *story {
	c := *s
	c.moves = slices.Clone(s.moves)
	c.ends, c.lives = maps.Clone(s.ends), maps.Clone(s.lives)
	return &c
}

func (s *story) told(requests []heldRequest) *story {
	c := s.cloned()
	for i := range requests {
		c.add(&requests[i])
	}
	return c
}

// on tells the story on a later day with none of whose requests it holds, giving what pricing them
// afresh there would. A move's cost is worked again only where its model's prices changed.
func (s *story) on(day LedgerDay) *story {
	c := s.cloned()
	was := c.day.Date
	c.day, c.requests, c.worth = day, 0, Worth{}
	for _, r := range []*heldRequest{&c.used, &c.usedMain} {
		if r.metered() {
			*r = r.pricedOn(c.prices, day.Date)
		}
	}
	for i := range c.moves {
		m := &c.moves[i]
		if m.rewrote == nil {
			continue
		}
		rewrote := m.rewrote.pricedOn(c.prices, day.Date)
		m.rewrote = &rewrote
		if !c.prices.SamePrices(m.model, was, day.Date) {
			m.cost = c.rewriteCost(m)
		}
	}
	return c
}

func isRequest(l *ledger.Line) bool {
	return sessionsRequest(kindOf(l), l.Session)
}

func sessionsRequest(kind RowKind, session string) bool {
	return kind == RowRequest && session != ""
}

func (s *story) add(r *heldRequest) {
	if !s.begun {
		s.begun, s.first = true, r.flight
	}
	s.last = r.flight
	s.sessionPlace = s.after(r.place())
	class, from := r.class.Value(), r.from.Value()
	s.classed = s.classed || class != ""
	main := class == ledger.ClassMain
	at := r.arrived()
	s.naming.see(r.model.Value(), r.account.Value(), class, at)
	if r.metered() {
		s.used = *r
		if main {
			s.usedMain = *r
		}
	}
	if s.day.Holds(at) {
		s.requests++
		s.worth.addSummed(r.worth, r.priced)
	}
	if from != "" {
		s.moves = append(s.moves, move{by: r.flight, tried: r.tried, at: at, model: r.model.Value(), from: from, to: r.account.Value(), reason: r.reason.Value()})
	}
	if main || class == "" && from != "" {
		s.rewrites(r)
	}
	thread := r.thread()
	s.ends[thread] = score.Later(s.ends[thread], r.ended())
	if r.life != 0 {
		s.lives[thread] = r.life
	}
}

// The same rule as the router's assignment of the session, so a session resumed outside every
// terminal session loses its name.
type sessionPlace struct {
	dir, project, name string
}

func (p sessionPlace) after(q sessionPlace) sessionPlace {
	placed := q.dir != "" || q.project != ""
	if !placed && q.name == "" {
		return p
	}
	if !placed {
		q.project = p.project
	}
	q.dir = cmp.Or(q.dir, p.dir)
	return q
}

const classCompaction = "compaction"

func (s *story) life(thread string) time.Duration {
	if life, ok := s.lives[thread]; ok {
		return life
	}
	return ledger.LongCache
}

type move struct {
	by                      flight
	tried                   []ledger.Tried
	at                      time.Time
	model, from, to, reason string
	settled                 bool
	written                 int
	cost                    *ledger.Picodollars
	rewrote                 *heldRequest
}

// A conversation's first request after a move settles it, writing its context again on the account
// it went to. No cost is kept if its thread's cache would have run out by then anyway.
func (s *story) rewrites(r *heldRequest) {
	thread := r.thread()
	end, ok := s.ends[thread]
	warm := !ok || !r.arrived().After(end.Add(s.life(thread)))
	tokens, _ := r.spend.Tokens()
	model, account := r.model.Value(), r.account.Value()
	for i := range s.moves {
		m := &s.moves[i]
		if m.settled || m.model != model {
			continue
		}
		m.settled = true
		if m.to != account {
			continue
		}
		m.written = tokens.CacheWrite
		if !warm {
			continue
		}
		rewrote := *r
		m.rewrote = &rewrote
		m.cost = s.rewriteCost(m)
	}
}

func (s *story) rewriteCost(m *move) *ledger.Picodollars {
	r := m.rewrote
	if w, priced := s.prices.CacheWriteSpend(m.model, r.geo.Value(), r.spend, s.day.Date); priced && len(w.Unpriced) == 0 {
		return &w.Cost
	}
	return nil
}

// A line read apart from the story's own still matches, by flight.is.
func (s *story) toldOf(id string, at time.Time) (first bool, made *move, rewrote bool) {
	first = s.begun && s.first.is(id, at)
	for i := range s.moves {
		m := &s.moves[i]
		if m.by.is(id, at) {
			made = m
		}
		rewrote = rewrote || m.rewrote != nil && m.rewrote.is(id, at)
	}
	return first, made, rewrote
}

func sameRequest(l *ledger.Line, id string, at time.Time) bool {
	return flightOf(l).is(id, at)
}

// A line's TotalMS is cut to the millisecond, so it may have ended up to 1 ms later.
func inFlight(at, arrived, ended time.Time) bool {
	return !at.Before(arrived) && at.Before(ended.Add(time.Millisecond))
}

// A session's models are routed apart, so another model's move says nothing of how this one came to
// the account. Nil if the model's last move wasn't today's and onto it.
func (s *story) moveOnto(model, account string) *move {
	m := movedOnto(s.moves, model, account, func(m *move) (string, string) { return m.model, m.to })
	if m == nil || !s.day.Holds(m.at) {
		return nil
	}
	return m
}

func (s *story) latestMove(model string) *move {
	for i, m := range slices.Backward(s.moves) {
		if m.model == model {
			return &s.moves[i]
		}
	}
	return nil
}

// It prices the main conversation's last metered prompt, so a side request such as a title never
// stands in for it. It's false once the cache has run out, unless a request in flight keeps it
// warm.
func (s *story) moveCost(now time.Time, flying func(model string) bool) (ledger.Picodollars, bool) {
	prompt, life, cold := s.moving()
	if prompt == nil {
		return 0, false
	}
	model := prompt.model.Value()
	if !flying(model) && !now.Before(cold) {
		return 0, false
	}
	return s.prices.RewriteSpend(model, prompt.geo.Value(), prompt.spend, life, s.day.Date)
}

func (s *story) moving() (prompt *heldRequest, life time.Duration, cold time.Time) {
	prompt = &s.used
	if s.classed {
		prompt = &s.usedMain
	}
	if !prompt.metered() {
		return nil, 0, time.Time{}
	}
	thread := prompt.thread()
	life = s.life(thread)
	return prompt, life, s.ends[thread].Add(life + time.Nanosecond)
}
