package views

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// PaceSpan is a longer span than the router's hour, and what was recorded of it.
type PaceSpan struct {
	From, To time.Time
	// Every pool's.
	Lines    iter.Seq[ledger.Held]
	Readings Readings
	// The accounts configured, of every pool.
	Accounts config.Accounts
	// The table the router counts by, or PercentWorth wouldn't fit what's summed here.
	Prices ledger.Table
}

// PaceSince is now's pace with its use taken over the span. The use is measured by what the span's
// own rises were worth, or by the router's worth if they're too few, or can't be the pool's alone.
func (p PoolRead) PaceSince(now status.Pace, in PaceSpan) Paced {
	of := paceSums{sessions: make(map[string]*sessionSum)}
	sizes := p.sizes(in.Accounts)
	// A request says which pool it was in, but a rise only whose it was. So the two part where an
	// account has changed pools, or gone.
	parted := false
	for h := range in.Lines {
		kept := p.keeps(h.Pool)
		if _, there := sizes[h.Account]; h.Counted() && h.Account != "" && there != kept {
			parted = true
		}
		if kept {
			of.add(&h.Line, in.Prices)
		}
	}
	if risen := in.risen(sizes); !parted && risen >= pace.WorthOver-score.Tolerance && of.dollars > 0 {
		now.PercentWorth, now.Unknown = of.dollars/risen/100, ""
	}
	now.From, now.To, now.Advice = in.From.UTC(), in.To.UTC(), pace.AdviceNone
	rate := func(float64) float64 { return 0 }
	if now.Unknown == "" {
		hours := in.To.Sub(in.From).Hours()
		rate = func(dollars float64) float64 { return dollars / now.PercentWorth / 100 / hours }
	}
	now.Used, now.Sessions = rate(of.dollars), of.paced(rate)
	return Paced{Pace: now, since: true}
}

// In dollars. A subagent "" is the main conversation.
type paceSums struct {
	dollars  float64
	sessions map[string]*sessionSum
}

type sessionSum struct {
	name    string
	namedAt time.Time
	dollars float64
	by      map[string]float64
}

func (p *paceSums) add(l *ledger.Line, prices ledger.Table) {
	if !l.Counted() {
		return
	}
	w, priced := prices.Request(l, dayfile.DateOf(l.At))
	if !priced || w.Cost <= 0 {
		return
	}
	dollars := float64(w.Cost) / float64(ledger.Dollar)
	p.dollars += dollars
	if l.Session == "" {
		return
	}
	s, ok := p.sessions[l.Session]
	if !ok {
		s = &sessionSum{by: make(map[string]float64)}
		p.sessions[l.Session] = s
	}
	if l.Name != "" && !l.At.Before(s.namedAt) {
		s.name, s.namedAt = l.Name, l.At
	}
	s.dollars += dollars
	s.by[l.AgentID] += dollars
}

func (p *paceSums) paced(rate func(dollars float64) float64) []status.PacedSession {
	paced := make([]status.PacedSession, 0, len(p.sessions))
	for id, s := range p.sessions {
		session := status.PacedSession{ID: id, Name: s.name, Used: rate(s.dollars), Worth: s.dollars, Main: rate(s.by[""])}
		for _, subagent := range slices.Sorted(maps.Keys(s.by)) {
			if dollars := s.by[subagent]; subagent != "" {
				session.Subagents = append(session.Subagents, status.PacedSubagent{ID: subagent, Used: rate(dollars), Worth: dollars})
			}
		}
		slices.SortStableFunc(session.Subagents, func(a, b status.PacedSubagent) int { return cmp.Compare(b.Worth, a.Worth) })
		paced = append(paced, session)
	}
	slices.SortFunc(paced, func(a, b status.PacedSession) int {
		return cmp.Or(cmp.Compare(b.Worth, a.Worth), cmp.Compare(a.ID, b.ID))
	})
	return paced
}

// risen is how far the shared weeks of the accounts sized rose in the span, summed as a share of the
// largest one's.
func (in PaceSpan) risen(sizes map[string]float64) float64 {
	week := claude.Policy().Perishable
	length, ok := quota.Length(week)
	if !ok || len(sizes) == 0 {
		return 0
	}
	climbs := make(map[string]*ledger.Climb)
	var risen float64
	// A week's readings before the span say where each account stood as it began.
	for r := range in.Readings.Between(in.From.Add(-length), in.To) {
		size, sized := sizes[r.Account]
		if r.Key != week || !sized {
			continue
		}
		climb, ok := climbs[r.Account]
		if !ok {
			climb = ledger.NewClimb(week, nil)
			climbs[r.Account] = climb
		}
		if by, took := climb.Take(r.Window(), r.At); took && !r.At.Before(in.From) {
			risen += by * size
		}
	}
	return risen / slices.Max(slices.Collect(maps.Values(sizes)))
}

// In Pro weeks, of the accounts configured in the pool now.
func (p PoolRead) sizes(accounts config.Accounts) map[string]float64 {
	var ids, plans []string
	for _, a := range accounts {
		if p.reads(a.ID) {
			ids, plans = append(ids, a.ID), append(plans, a.Plan)
		}
	}
	each, _ := ledger.Pricing.Sizes(plans)
	sizes := make(map[string]float64, len(ids))
	for i, id := range ids {
		sizes[id] = float64(each[i])
	}
	return sizes
}

// FirstRequest is of the pool's among lines, which are oldest first. It reads no further, and
// reports false if there's none.
func (p PoolRead) FirstRequest(lines iter.Seq[ledger.Held]) (time.Time, bool) {
	for h := range p.Lines(lines) {
		if h.Counted() {
			return h.At, true
		}
	}
	return time.Time{}, false
}
