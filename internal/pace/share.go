package pace

import (
	"math"
	"slices"

	"github.com/leeovery/switchboard/internal/score"
)

// share says what each long-running session is to come to while the pool leans.
// sessions must have the most use first.
func (p *Pool) share(sessions []SessionUse) {
	var long []*SessionUse
	for i := range sessions {
		if sessions[i].Kind == SessionLongRunning {
			long = append(long, &sessions[i])
		}
	}
	switch p.leans {
	case AdviceEase:
		p.ease(long)
	case AdviceRoom:
		p.makeRoom(long)
	}
}

// The biggest user is always asked: with the pool over by overGap, its cut is a
// twenty-first of its use at least, past leastCut.
func (p *Pool) ease(long []*SessionUse) {
	others := p.used
	for _, s := range long {
		others -= s.Used
	}
	level := levelOf(long, max(p.capacity.Rate-others, 0))
	for _, s := range long {
		to := max(level, s.Used*(1-mostCut))
		if s.Used-to < s.Used*leastCut-score.Tolerance {
			s.Lighter = true
			continue
		}
		s.ComeTo = to
	}
}

// levelOf is what the sessions add up to budget at, each one over it cut to it:
// infinite if they do already.
func levelOf(mostFirst []*SessionUse, budget float64) float64 {
	for i, s := range slices.Backward(mostFirst) {
		if level := budget / float64(i+1); s.Used > level {
			return level
		}
		budget -= s.Used
	}
	return math.Inf(1)
}

func (p *Pool) makeRoom(long []*SessionUse) {
	if p.used <= 0 {
		return
	}
	for _, s := range long {
		s.ComeTo = s.Used * p.capacity.Rate / p.used
	}
}
