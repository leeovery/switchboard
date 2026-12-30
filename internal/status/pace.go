package status

import (
	"time"

	"github.com/leeovery/switchboard/internal/pace"
)

// Pace is how fast a pool uses its accounts' shared week, against the most it
// can take. Every use but Recent is over the hour from From to To, and each is a
// share of the pool's largest account an hour, as what's to come to is.
type Pace struct {
	// "" in a config from before pools.
	PoolID    string `json:"pool_id,omitempty"`
	PoolLabel string `json:"pool_label,omitempty"`
	// Zero while it's PaceStarting.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
	// Why no use is known, so each reads 0. "" if they're known.
	Unknown PaceUnknown `json:"unknown,omitempty"`
	Used    float64     `json:"used"`
	// Over the last pace.RecentMinutes. nil if no use is known, over a longer span,
	// and from a router too old to say.
	Recent *float64 `json:"recent,omitempty"`
	// 0 if the pool has no room.
	CanTake float64 `json:"can_take"`
	// When more next comes back. Zero if none does in the week ahead.
	Until time.Time `json:"until,omitzero"`
	// What a hundredth of the largest account's week is worth in dollars, 0 while
	// that isn't known.
	PercentWorth float64 `json:"percent_worth,omitzero"`
	// nil while the pool's sessions are told of its pace, false if the config says not to.
	Told *bool `json:"told,omitempty"`
	// Those that used anything in the last two hours, the most use in the last one
	// first.
	Sessions []PacedSession `json:"sessions"`
}

type PaceUnknown string

const (
	// Nothing has been judged yet, as while a router that has just started takes up
	// what was used before.
	PaceStarting PaceUnknown = "starting"
	// The accounts' weeks have risen too little in the last day to measure by.
	PaceTooLittleUse PaceUnknown = "too little use"
)

type PacedSession struct {
	ID   string  `json:"id"`
	Name string  `json:"name,omitempty"`
	Used float64 `json:"used"`
	// What its requests would have cost through the API, in dollars.
	Worth float64 `json:"worth"`
	// 0 unless it's asked to come to something, as the pool stands now.
	ComeTo float64 `json:"come_to,omitzero"`
	// Why it's told nothing. UntoldLighter is only while the pool is too fast, so a
	// long-running session has none on pace. "" if no use is known.
	Untold Untold `json:"untold,omitempty"`
	// The main conversation's own part.
	Main      float64         `json:"main"`
	Subagents []PacedSubagent `json:"subagents,omitempty"`
}

type Untold string

const (
	UntoldNew   Untold = "new"
	UntoldSmall Untold = "small"
	// A long-running session, with the pool too fast but others using more.
	UntoldLighter Untold = "lighter"
)

type PacedSubagent struct {
	ID    string  `json:"id"`
	Used  float64 `json:"used"`
	Worth float64 `json:"worth"`
}

// PaceTold is what a long-running session is told now. Every figure is a share
// of the pool's largest account an hour.
type PaceTold struct {
	Advice   pace.Advice `json:"advice"`
	PoolUsed float64     `json:"pool_used"`
	CanTake  float64     `json:"can_take"`
	Used     float64     `json:"used"`
	ComeTo   float64     `json:"come_to"`
	// Rank is where its use stands among the LongRunning sessions, 1 the most. 0
	// from a router too old to say.
	Rank        int `json:"rank,omitzero"`
	LongRunning int `json:"long_running,omitzero"`
	// The subagents that used anything in the hour, and the range of their uses.
	Subagents int     `json:"subagents,omitzero"`
	Lowest    float64 `json:"lowest,omitzero"`
	Highest   float64 `json:"highest,omitzero"`
}

// until is when more comes back than r's capacity.
func PaceOf(r pace.Reading, until time.Time) Pace {
	of := shareOf(r.Capacity.Largest)
	p := Pace{
		Used: of(r.Used), CanTake: of(r.Capacity.Rate), Until: until, PercentWorth: r.ProWeek * r.Capacity.Largest / 100,
		Sessions: []PacedSession{},
	}
	switch {
	case r.At.IsZero():
		p.Unknown = PaceStarting
		return p
	case r.ProWeek <= 0:
		p.Unknown = PaceTooLittleUse
	default:
		p.Recent = new(of(r.Recent))
	}
	p.From, p.To = r.Span()
	for _, s := range r.Sessions {
		p.Sessions = append(p.Sessions, pacedSession(s, of))
	}
	return p
}

func pacedSession(s pace.SessionUse, of func(float64) float64) PacedSession {
	paced := PacedSession{ID: s.ID, Name: s.Name, Used: of(s.Used), Worth: s.Dollars, ComeTo: of(s.ComeTo), Main: of(s.Main), Untold: whyUntold(s)}
	for _, a := range s.Subagents {
		paced.Subagents = append(paced.Subagents, PacedSubagent{ID: a.ID, Used: of(a.Used), Worth: a.Dollars})
	}
	return paced
}

func whyUntold(s pace.SessionUse) Untold {
	switch {
	case s.Kind == pace.SessionNew:
		return UntoldNew
	case s.Kind == pace.SessionSmall:
		return UntoldSmall
	case s.Lighter:
		return UntoldLighter
	}
	return ""
}

func PaceToldOf(t pace.Telling) PaceTold {
	of := shareOf(t.Capacity.Largest)
	return PaceTold{
		Advice: t.Advice, PoolUsed: of(t.PoolUsed), CanTake: of(t.Capacity.Rate), Used: of(t.Used), ComeTo: of(t.ComeTo),
		Rank: t.Rank, LongRunning: t.LongRunning, Subagents: t.Subagents, Lowest: of(t.Lowest), Highest: of(t.Highest),
	}
}

// Both in Pro weeks. A pool whose accounts have no size has no shares.
func shareOf(largest float64) func(float64) float64 {
	return func(weeks float64) float64 {
		if largest <= 0 {
			return 0
		}
		return weeks / largest
	}
}
