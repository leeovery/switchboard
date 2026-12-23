package watch

import (
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/views"
)

// split is what v has YEAR show, and isn't kept for the next watch.
type trendsPast struct {
	split  views.YearAsk
	year   *views.YearPage
	yearOf pastOf
	days   *views.DaysPage
	daysOf pastOf
}

// held counts the changes to the days held.
type pastOf struct {
	held  int
	day   string
	split views.YearAsk
}

func (m Model) trendsDaysWanted() bool {
	return m.graphsHoursWanted() || m.yearWanted() || m.modelsWanted()
}

func (m Model) yearWanted() bool {
	return m.shownView() == dashboard.Graphs && (m.graphs.Has(dashboard.GraphsYear) || m.graphs.Has(dashboard.GraphsMonths))
}

func (m Model) modelsWanted() bool {
	return m.shownView() == dashboard.Graphs && m.graphs.Has(dashboard.GraphsModels)
}

// The days are read only if something a page is built of changed, never for each
// frame. If v had YEAR show a version the days no longer use, it goes back to all use.
func (m Model) trendsBuilt() Model {
	if !m.past.last.held() {
		return m
	}
	now := m.now()
	t, of := m.trends, pastOf{held: m.past.held, day: dayfile.DateOf(now)}
	yearOf := of
	yearOf.split = t.split
	year := m.yearWanted() && (t.year == nil || t.yearOf != yearOf)
	models := m.modelsWanted() && (t.days == nil || t.daysOf != of)
	if !year && !models {
		return m
	}
	past := m.past.last.past.Since(nil, now)
	if year {
		t.split = usedAsk(t.split, past)
		yearOf.split = t.split
		t.year, t.yearOf = new(past.Year(t.split)), yearOf
	}
	if models {
		t.days, t.daysOf = new(past.Days()), of
	}
	m.trends = t
	return m
}

var trendsSteps = map[string]int{"left": -1, "right": 1}

func (m Model) trendsKey(key string) (Model, bool) {
	if !m.yearWanted() {
		return m, false
	}
	var next dashboard.GraphsShown
	var changed bool
	switch key {
	case "v":
		next, changed = m.graphsShown().Cycled()
	case "left", "right":
		next, changed = m.graphsShown().Moved(trendsSteps[key])
	default:
		return m, false
	}
	if changed {
		m.trends.split = next.Split
	}
	return m, true
}
