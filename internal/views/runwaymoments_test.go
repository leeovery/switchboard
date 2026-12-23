package views_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

func TestRunwaysLanesAtTheMomentsItHasToGetRight(t *testing.T) {
	for _, rm := range viewstest.RunwayMoments() {
		t.Run(rm.Name, func(t *testing.T) {
			from := rm.From()
			got := runwayFigures(views.Lanes{}.Look(from), from)
			for id, want := range rm.Want {
				for name, figure := range want {
					if g := got[id][name]; g != figure {
						t.Errorf("%s's %s = %q, want %q", laneNamed(id), name, g, figure)
					}
				}
			}
		})
	}
}

func laneNamed(id string) string {
	if id == "" {
		return "the view"
	}
	return id
}

func runwayFigures(l views.Lanes, from views.LanesFrom) map[string]viewstest.Figures {
	now := from.Moment.Now
	figures := map[string]viewstest.Figures{"": {
		viewstest.FigureNow:    nowColumn(from.Timeline),
		viewstest.FigureOf:     strconv.Itoa(l.Pool.Of),
		viewstest.FigurePool:   poolRuns(l.Pool),
		viewstest.FigureDrawn:  drawnSaid(l.Drawn),
		viewstest.FigureComing: comingSaid(views.RunwayComing(from.Moment), now),
	}}
	for _, lane := range l.Accounts {
		figures[lane.ID] = viewstest.Figures{
			viewstest.FigureCells:     cellRuns(lane.Cells),
			viewstest.FigureStretches: stretchesSaid(lane.Stretches, now),
			viewstest.FigureResets:    resetsSaid(lane.Resets, now),
			viewstest.FigureRoom:      map[bool]string{true: "yes", false: "no"}[lane.Room],
			viewstest.FigureUse:       useSaid(lane.Use, now),
		}
	}
	return figures
}

func nowColumn(tl views.Timeline) string {
	if c := tl.NowColumn(); c >= 0 {
		return strconv.Itoa(c)
	}
	return "none"
}

var cellWords = map[views.Cell]string{
	views.CellUnknown: "blank", views.CellRoom: "room", views.CellRunsOut: "runs out", views.CellCapped: "capped",
	views.CellLimited: "limited", views.CellRefused: "refused", views.CellTokenless: "no token",
}

func cellRuns(cells []views.Cell) string {
	words := make([]string, len(cells))
	for i, c := range cells {
		words[i] = cellWords[c]
	}
	return runsOf(words)
}

func poolRuns(p views.Pool) string {
	words := make([]string, len(p.Columns))
	for i, c := range p.Columns {
		words[i] = "blank"
		if c.Known {
			words[i] = strconv.Itoa(c.With)
		}
	}
	return runsOf(words)
}

func runsOf(words []string) string {
	var runs []string
	for first := 0; first < len(words); {
		last := first
		for last+1 < len(words) && words[last+1] == words[first] {
			last++
		}
		runs = append(runs, words[first]+" "+columnsSaid(first, last))
		first = last + 1
	}
	return strings.Join(runs, ", ")
}

func columnsSaid(first, last int) string {
	if first == last {
		return strconv.Itoa(first)
	}
	return fmt.Sprintf("%d-%d", first, last)
}

func stretchesSaid(stretches []views.LaneStretch, now time.Time) string {
	said := make([]string, len(stretches))
	for i, s := range stretches {
		said[i] = fmt.Sprintf("%s %s – %s", cellWords[s.Cell], edgeSaid(s.Start, s.Projected, now), timeSaid(s.Back, now))
		if !s.Lifts.IsZero() {
			said[i] += ", lifts " + timeSaid(s.Lifts, now)
		}
		if s.AsItResets {
			said[i] += ", as it resets"
		}
		said[i] += " @" + strconv.Itoa(s.Column) + " " + columnsSaid(s.First, s.Last)
		if s.Over {
			said[i] += ", over"
		}
	}
	return strings.Join(said, "; ")
}

func resetsSaid(resets []views.Reset, now time.Time) string {
	said := make([]string, len(resets))
	for i, r := range resets {
		said[i] = strconv.Itoa(r.Column) + " " + timeSaid(r.At, now)
		if r.Back {
			said[i] += " back"
		}
	}
	return strings.Join(said, ", ")
}

var staleCauses = map[status.StaleCause]string{status.StaleLapsed: "lapsed", status.StaleRefused: "refused", status.StaleFailed: "failed"}

func useSaid(u views.Use, now time.Time) string {
	share := fmt.Sprintf("%.0f%%", u.Used*100)
	switch {
	case u.Highest && u.Read:
		return u.Key + " highest " + share
	case u.Highest:
		return u.Key + " highest —"
	case u.Read && u.Stale:
		return u.Key + " " + share + " stale (" + staleCauses[u.StaleCause] + "), read " + timeSaid(u.ReadAt, now)
	case u.Read:
		return u.Key + " " + share
	case u.Tokenless:
		return "no token"
	case u.Unread:
		return "not read yet"
	}
	return "—"
}

func drawnSaid(d views.Drawn) string {
	said := make([]string, 0, len(d.Cells)+1)
	for _, c := range d.Cells {
		said = append(said, cellWords[c])
	}
	if d.Resets {
		said = append(said, "│")
	}
	return strings.Join(said, ", ")
}

func comingSaid(coming []status.Upcoming, now time.Time) string {
	said := make([]string, len(coming))
	for i, u := range coming {
		said[i] = timeSaid(u.At, now) + " " + u.Account + " " + u.Kind
		if u.Window != "" {
			said[i] += " " + u.Window
		}
		if u.Cap {
			said[i] += " cap"
		}
	}
	return strings.Join(said, "; ")
}

func edgeSaid(t time.Time, projected bool, now time.Time) string {
	if projected {
		return "~" + timeSaid(t, now)
	}
	return timeSaid(t, now)
}

func timeSaid(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	t = t.In(now.Location()).Round(time.Second)
	layout := "15:04"
	if t.Second() != 0 {
		layout += ":05"
	}
	if y, m, d := t.Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		layout = "Mon " + layout
	}
	return t.Format(layout)
}
