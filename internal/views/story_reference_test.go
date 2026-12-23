package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
)

// The story's fold over lines, kept as it was as the reference the fold over held requests is held
// to.

type lineStory struct {
	prices ledger.Table
	day    LedgerDay

	first, last    *ledger.Line
	naming         naming
	dir            string
	used, usedMain *ledger.Line
	classed        bool
	requests       int
	worth          Worth
	moves          []lineMove
	ends           map[string]time.Time
	lives          map[string]time.Duration
}

type request struct {
	*ledger.Line
	worth   Worth
	metered bool
}

func summed(prices ledger.Table, l *ledger.Line, date string) Worth {
	var w Worth
	w.addSummed(prices.Summed(l, date))
	return w
}

func requestsOf(lines []ledger.Line, prices ledger.Table, date string) []request {
	var requests []request
	for i := range lines {
		if l := &lines[i]; isRequest(l) {
			_, metered := l.Tokens()
			requests = append(requests, request{Line: l, worth: summed(prices, l, date), metered: metered})
		}
	}
	return requests
}

func newLineStory(prices ledger.Table, d LedgerDay) *lineStory {
	return &lineStory{prices: prices, day: d, ends: make(map[string]time.Time), lives: make(map[string]time.Duration)}
}

func lineStoryOf(requests []request, prices ledger.Table, d LedgerDay) *lineStory {
	s := newLineStory(prices, d)
	for _, r := range requests {
		s.add(r)
	}
	return s
}

func (s *lineStory) add(r request) {
	l := r.Line
	if s.first == nil {
		s.first = l
	}
	s.last = l
	if l.Dir != "" {
		s.dir = l.Dir
	}
	s.classed = s.classed || l.Class != ""
	main := l.Class == ledger.ClassMain
	s.naming.see(l.Model, l.Account, l.Class, l.At)
	if r.metered {
		s.used = l
		if main {
			s.usedMain = l
		}
	}
	if s.day.Holds(l.At) {
		s.requests++
		s.worth.add(r.worth)
	}
	if l.From != "" {
		s.moves = append(s.moves, lineMove{by: l, at: l.At, model: l.Model, from: l.From, to: l.Account, reason: l.Reason})
	}
	if main || l.Class == "" && l.From != "" {
		s.rewrites(l)
	}
	thread := lineThreadOf(l)
	s.ends[thread] = score.Later(s.ends[thread], ended(l))
	if life, ok := l.CacheLife(); ok {
		s.lives[thread] = life
	}
}

func lineThreadOf(l *ledger.Line) string {
	switch {
	case l.AgentID != "":
		return "agent " + l.AgentID
	case l.Class == ledger.ClassMain || l.Class == ledger.ClassCompaction:
		return "conversation"
	case l.Class == "":
		return "model " + l.Model
	}
	return l.Class + " " + l.Model
}

func (s *lineStory) life(thread string) time.Duration {
	if life, ok := s.lives[thread]; ok {
		return life
	}
	return ledger.LongCache
}

type lineMove struct {
	by                      *ledger.Line
	at                      time.Time
	model, from, to, reason string
	settled                 bool
	written                 int
	cost                    *ledger.Picodollars
	rewrote                 *ledger.Line
}

func (s *lineStory) rewrites(l *ledger.Line) {
	thread := lineThreadOf(l)
	end, ok := s.ends[thread]
	warm := !ok || !l.At.After(end.Add(s.life(thread)))
	tokens, _ := l.Tokens()
	for i := range s.moves {
		m := &s.moves[i]
		if m.settled || m.model != l.Model {
			continue
		}
		m.settled = true
		if m.to != l.Account {
			continue
		}
		m.written = tokens.CacheWrite
		if !warm {
			continue
		}
		m.rewrote = l
		if w, priced := s.prices.CacheWrite(l, s.day.Date); priced && len(w.Unpriced) == 0 {
			m.cost = &w.Cost
		}
	}
}

func (s *lineStory) toldOf(l *ledger.Line) (first bool, made *lineMove, rewrote bool) {
	first = s.first != nil && sameRequest(s.first, l.Request, l.At)
	for i := range s.moves {
		m := &s.moves[i]
		if sameRequest(m.by, l.Request, l.At) {
			made = m
		}
		rewrote = rewrote || m.rewrote != nil && sameRequest(m.rewrote, l.Request, l.At)
	}
	return first, made, rewrote
}

func (s *lineStory) moveOnto(model, account string) *lineMove {
	m := s.latestMove(model)
	if m == nil || !s.day.Holds(m.at) || m.to != account {
		return nil
	}
	return m
}

func (s *lineStory) latestMove(model string) *lineMove {
	for i, m := range slices.Backward(s.moves) {
		if m.model == model {
			return &s.moves[i]
		}
	}
	return nil
}

func (s *lineStory) moveCost(now time.Time, flying func(model string) bool) (ledger.Picodollars, bool) {
	prompt, life, cold := s.moving()
	if prompt == nil {
		return 0, false
	}
	if !flying(prompt.Model) && !now.Before(cold) {
		return 0, false
	}
	return s.prices.Rewrite(prompt, life, s.day.Date)
}

func (s *lineStory) moving() (prompt *ledger.Line, life time.Duration, cold time.Time) {
	prompt = s.used
	if s.classed {
		prompt = s.usedMain
	}
	if prompt == nil {
		return nil, 0, time.Time{}
	}
	thread := lineThreadOf(prompt)
	life = s.life(thread)
	return prompt, life, s.ends[thread].Add(life + time.Nanosecond)
}
