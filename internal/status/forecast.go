package status

import (
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// Seams, so a test can count how often each is played.
var (
	playWeeks = forecast.Forecast
	marginOf  = forecast.MarginOf
)

type weeksAhead struct {
	policy score.Policy
	outs   map[string]forecast.Out
	margin *marginAhead
}

// marginAhead is played only if asked for, as it costs a dozen plays. It holds
// no pool and no func, so a document worked out twice still compares equal.
type marginAhead struct {
	once   sync.Once
	margin forecast.Margin
}

func (d Document) forecasted(policy score.Policy) Document {
	d.weeks = nil
	if pool, ok := d.forecastPool(policy); ok {
		d.weeks = &weeksAhead{policy: policy, outs: playWeeks(pool), margin: &marginAhead{}}
	}
	return d
}

// The pool is built again rather than kept. It's the one the weeks were played
// from, as nothing it reads changes after forecasted.
func (d Document) poolMargin() forecast.Margin {
	if d.weeks == nil {
		return forecast.Margin{}
	}
	ahead := d.weeks.margin
	ahead.once.Do(func() {
		if pool, ok := d.forecastPool(d.weeks.policy); ok {
			ahead.margin = marginOf(pool)
		}
	})
	return ahead.margin
}

// SteadyPace is forecast.Steady of the document's pool, played afresh at each
// call: a caller that needs it more than once keeps it.
func (d Document) SteadyPace(policy score.Policy) (rate float64, until time.Time, ok bool) {
	pool, ok := d.forecastPool(policy)
	if !ok {
		return 0, time.Time{}, false
	}
	return forecast.Steady(pool)
}

func (d Document) withWeeks(policy score.Policy) Document {
	if d.weeks != nil && d.weeks.policy.Equal(policy) {
		return d
	}
	return d.forecasted(policy)
}

func (d Document) weekAhead(id string, w quota.Window, policy score.Policy) (forecast.Out, bool) {
	if d.weeks == nil || w.Key != policy.Perishable {
		return forecast.Out{}, false
	}
	out, ok := d.weeks.outs[id]
	return out, ok
}

func (d Document) forecastPool(policy score.Policy) (forecast.Pool, bool) {
	if d.Demand == nil || d.GeneratedAt.IsZero() {
		return forecast.Pool{}, false
	}
	at := d.GeneratedAt
	plans := make([]string, len(d.Accounts))
	for i, a := range d.Accounts {
		plans[i] = a.Plan
	}
	sizes, _ := ledger.Pricing.Sizes(plans)
	accounts := make([]forecast.Account, len(d.Accounts))
	for i, a := range d.Accounts {
		week, _ := a.WindowAt(policy.Perishable, at, policy)
		from, takes := a.takesFrom(at)
		accounts[i] = forecast.Account{
			ID: a.ID, Week: week, Reserve: a.Reserve, Floor: d.floor(a), Size: float64(sizes[i]),
			Fast: a.fast(policy.Perishable), Takes: takes, TakesFrom: from,
		}
	}
	return forecast.Pool{
		Now: at, Policy: policy, Accounts: accounts, Pinned: d.Pin.Accounts, Day: d.Demand.Day, Held: d.Demand.curve(),
	}, true
}

// A refusal of the token has a known end. A refused read hasn't, so the account
// takes nothing for the whole play.
func (a Account) takesFrom(at time.Time) (time.Time, bool) {
	switch {
	case a.Takes(at):
		return time.Time{}, true
	case a.tokenRefused(at) && a.Takes(a.Refused.Until):
		return a.Refused.Until, true
	}
	return time.Time{}, false
}

func (d Demand) curve() func(after time.Duration) float64 {
	points := make([]forecast.Point, len(d.Hold))
	for i, p := range d.Hold {
		points[i] = forecast.Point{After: time.Duration(p.Hours * float64(time.Hour)), Share: p.Share}
	}
	return forecast.Curve(points)
}

func headingOf(out forecast.Out) (Heading, time.Time) {
	if out.RunsOut.IsZero() {
		return Heading{Kind: score.OnPace, AtReset: out.AtReset}, time.Time{}
	}
	return Heading{Kind: score.RunsOut, At: out.RunsOut}, out.RunsOut
}
