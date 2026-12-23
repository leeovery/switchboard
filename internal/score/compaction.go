package score

import "time"

// A compaction move is only for room that would otherwise be lost: more than atRisk of the window.
const atRisk = 0.02

type Verdict int

const (
	// StaysUnknown is a reset or rate that isn't known, or no account chosen.
	StaysUnknown Verdict = iota
	StaysSame
	StaysResetsLater
	StaysNotAtRisk
	Moves
)

type Move struct {
	Verdict Verdict
	// To is "" when none was chosen.
	To string
	// Left is zero when it isn't known.
	Left float64
}

// AtCompaction is judged at the first request after a compaction, when the session has little
// cache left to lose. It moves only to an account whose perishable window resets sooner and, at
// its recent rate, would end with more than atRisk unused.
func (p Policy) AtCompaction(own, choice Candidate, now time.Time) Move {
	m := Move{To: choice.ID}
	if choice.ID == own.ID {
		m.Verdict = StaysSame
		return m
	}
	ours, oursKnown := p.perishableReset(own, now)
	theirs, theirsKnown := p.perishableReset(choice, now)
	left, leftKnown := p.LeftAtReset(choice, now)
	m.Left = left
	switch {
	case !oursKnown || !theirsKnown:
		m.Verdict = StaysUnknown
	case !theirs.Before(ours):
		m.Verdict = StaysResetsLater
	case !leftKnown:
		m.Verdict = StaysUnknown
	case left <= atRisk+Tolerance:
		m.Verdict = StaysNotAtRisk
	default:
		m.Verdict = Moves
	}
	return m
}

// LeftAtReset is false if the rate isn't known, as a made-up rate would make up what's left.
func (p Policy) LeftAtReset(c Candidate, now time.Time) (float64, bool) {
	w, ok := find(c.Windows, p.Perishable)
	if !ok || w.ResetsAt.IsZero() || !c.PerishableKnown {
		return 0, false
	}
	switch at := ProjectAt(w, c.PerishableRate, now); at.Kind {
	case OnPace:
		return max(1-c.Reserve-at.AtReset, 0), true
	case RunsOut, Exhausted:
		return 0, true
	}
	return 0, false
}

func (p Policy) perishableReset(c Candidate, now time.Time) (time.Time, bool) {
	w, ok := find(c.Windows, p.Perishable)
	if !ok || w.ResetsAt.IsZero() || w.ResetBy(now) {
		return time.Time{}, false
	}
	return w.ResetsAt, true
}
