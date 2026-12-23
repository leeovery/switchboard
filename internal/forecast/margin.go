package forecast

import (
	"slices"
	"time"
)

const (
	// In whole percents of the pool's pace, as MarginReach is.
	MarginStep  = 5
	MarginReach = 50
	pace        = 100
)

type MarginKind int

const (
	// MarginNone: no room at Now, fewer than two accounts, or nothing to play.
	MarginNone MarginKind = iota
	MarginLasts
	MarginRunsOut
)

type Margin struct {
	Kind MarginKind
	// How much busier, in whole percents of its pace, a pool that lasts could get:
	// MarginReach+MarginStep means more than MarginReach.
	Spare int
	// Of a pool that runs out: when, and how much less use would last, in whole
	// percents, 0 if not even MarginReach less would.
	RunsOut time.Time
	Less    int
}

// MarginOf plays the pool as Forecast does, at paces MarginStep apart. A pace
// is every account's Fast and the pool's Day, scaled alike.
func MarginOf(p Pool) Margin {
	if len(p.Accounts) < 2 || !newPlay(p).roomAt(p.Now) {
		return Margin{}
	}
	out := runsOutAt(p, pace)
	if out.IsZero() {
		spare := 0
		for busier := pace + MarginStep; busier <= pace+MarginReach+MarginStep && runsOutAt(p, busier).IsZero(); busier += MarginStep {
			spare = busier - pace
		}
		return Margin{Kind: MarginLasts, Spare: spare}
	}
	m := Margin{Kind: MarginRunsOut, RunsOut: out}
	for less := pace - MarginStep; less >= pace-MarginReach; less -= MarginStep {
		if runsOutAt(p, less).IsZero() {
			m.Less = pace - less
			break
		}
	}
	return m
}

func runsOutAt(p Pool, percent int) time.Time {
	return newPlay(scaled(p, percent)).runOut()
}

func scaled(p Pool, percent int) Pool {
	by := float64(percent) / pace
	p.Accounts = slices.Clone(p.Accounts)
	for i := range p.Accounts {
		p.Accounts[i].Fast *= by
	}
	p.Day *= by
	return p
}

func (p *play) roomAt(t time.Time) bool {
	p.gather(t)
	_, ok := p.Policy.Choose(p.candidates, p.Pinned, p.applies, "", t)
	return ok
}

func (p *play) runOut() time.Time {
	for until := p.Now.Add(playSpan); p.next.Before(until) && p.ranOut.IsZero(); p.next = p.next.Add(playStep) {
		p.step(p.next)
	}
	return p.ranOut
}
