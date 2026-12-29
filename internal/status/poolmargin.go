package status

import (
	"time"

	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
)

// The zero value says nothing: there's no forecast, fewer than two accounts, or
// no room as the document was built.
type PoolMargin struct {
	margin forecast.Margin
	now    time.Time
}

func (m Moment) PoolMargin() PoolMargin {
	margin := m.doc.poolMargin()
	if margin.Kind == forecast.MarginRunsOut && !margin.RunsOut.After(m.Now) {
		return PoolMargin{}
	}
	return PoolMargin{margin: margin, now: m.Now}
}

func (p PoolMargin) RunsOut() (time.Time, bool) {
	return p.margin.RunsOut, p.margin.Kind == forecast.MarginRunsOut
}

// Such as "lasts the week, 15% to spare", or "runs out ~Sat · lasts if you use
// 20% less".
func (p PoolMargin) Words() Words {
	switch p.margin.Kind {
	case forecast.MarginLasts:
		return append(Words{Plain("lasts the week, ")}, p.spare()...)
	case forecast.MarginRunsOut:
		said := Words{Plain("runs out ~"), Time(prose.RunOut(p.now, p.margin.RunsOut))}
		// Not even 50% less use would last.
		if p.margin.Less == 0 {
			return said
		}
		return append(said, Plain(" · lasts if you use "), Figure(percentOf(p.margin.Less)), Plain(" less"))
	case forecast.MarginNone:
	}
	return nil
}

// Such as "15% to spare", or "out ~Sat".
func (p PoolMargin) ShortWords() Words {
	switch p.margin.Kind {
	case forecast.MarginLasts:
		return p.spare()
	case forecast.MarginRunsOut:
		return Words{Plain("out ~"), Time(prose.RunOut(p.now, p.margin.RunsOut))}
	case forecast.MarginNone:
	}
	return nil
}

func (p PoolMargin) spare() Words {
	switch spare := p.margin.Spare; {
	case spare < forecast.MarginStep:
		return Words{Plain("under "), Figure(percentOf(forecast.MarginStep)), Plain(" to spare")}
	case spare > forecast.MarginReach:
		return Words{Plain("over "), Figure(percentOf(forecast.MarginReach)), Plain(" to spare")}
	default:
		return Words{Figure(percentOf(spare)), Plain(" to spare")}
	}
}

// MarginSaid is a PoolMargin for JSON, its figures as fractions.
type MarginSaid struct {
	Lasts bool `json:"lasts"`
	// How much busier the pool could get and last, nil if it runs out.
	Spare   *float64  `json:"spare,omitempty"`
	RunsOut time.Time `json:"runs_out,omitzero"`
	// How much less use would last. 0 if not even MarginReach less would.
	Less float64 `json:"less,omitzero"`
}

func (d Document) WithMargin(now time.Time, policy score.Policy) Document {
	d.Margin = d.At(now, policy).PoolMargin().said()
	return d
}

func (p PoolMargin) said() *MarginSaid {
	switch p.margin.Kind {
	case forecast.MarginLasts:
		return &MarginSaid{Lasts: true, Spare: new(shareOfPace(p.margin.Spare))}
	case forecast.MarginRunsOut:
		return &MarginSaid{RunsOut: p.margin.RunsOut, Less: shareOfPace(p.margin.Less)}
	case forecast.MarginNone:
	}
	return nil
}

func shareOfPace(percent int) float64 {
	return float64(percent) / 100
}

func percentOf(n int) string {
	return prose.Percent(shareOfPace(n))
}
