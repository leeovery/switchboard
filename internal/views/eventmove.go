package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// EventMove is what a move came to. Written is zero and Cost nil until the next
// request writes the context again, and where the cache would have run out
// anyway. Cost is nil too if unpriced.
type EventMove struct {
	Request string
	At      time.Time
	Written int
	Cost    *ledger.Picodollars
	Rewrote bool
}

func (m EventMove) CostSaid() string {
	return rewriteSaid(m.Rewrote, m.Cost)
}

// An event has no request id, so this takes the like move in flight as e
// happened, the last to arrive. A move enters the story only once its line is
// written, so until then e has none, never an earlier like one.
func moveOf(s *story, e status.Event) *move {
	var made *move
	for i := range s.moves {
		m := &s.moves[i]
		if m.from != e.From || m.to != e.To || e.Model != "" && m.model != e.Model || !m.by.inFlightAt(e.At) {
			continue
		}
		if made == nil || !m.at.Before(made.at) {
			made = m
		}
	}
	return made
}

func eventMove(m *move) *EventMove {
	if m == nil {
		return nil
	}
	made := &EventMove{Request: m.by.request, At: m.at, Cost: m.cost, Rewrote: m.rewrote != nil}
	if made.Rewrote {
		made.Written = m.written
	}
	return made
}
