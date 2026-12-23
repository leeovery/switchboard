package views_test

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/status/statustest"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

func TestRunwaysLanesAgreeWithTheMoment(t *testing.T) {
	for _, c := range agreementCases() {
		t.Run(c.name, func(t *testing.T) {
			m, now := c.from.Moment, c.from.Timeline.NowColumn()
			l := views.Lanes{}.Look(c.from)
			for _, lane := range l.Accounts {
				a, _ := m.Account(lane.ID)
				if got, want := lane.Cells[now], asRouted(a); got != want && (want != views.CellRoom || !got.HasRoom()) {
					t.Errorf("%s's now's column is %d, want %d, as it's routed (%d)", a.ID, got, want, a.Routing.Kind)
				}
				if w, ok := a.Window(judgedKey(c.from)); ok && !lane.Use.Highest && (lane.Use.Used != w.Used || lane.Use.Read != read(w)) {
					t.Errorf("%s's use is %v, read %v; want %v, read %v, as usage has it", a.ID, lane.Use.Used, lane.Use.Read, w.Used, read(w))
				}
				for _, s := range lane.Stretches {
					if s.First <= now && now <= s.Last && !s.Back.Equal(a.Back) && !carriedOn(a, a.Back, s.Back) {
						t.Errorf("%s's stretch holding now is back %v, want %v, as the moment has it", a.ID, s.Back, a.Back)
					}
					if s.Projected && !slices.ContainsFunc(a.Windows, func(w status.WindowNow) bool { return w.RunsOutAhead && w.Out.At.Equal(s.Start) }) {
						t.Errorf("%s's stretch starts ~%v, where none of its windows runs out", a.ID, s.Start)
					}
				}
			}
			if want, ok := poolWindowOf(m, judgedKey(c.from)); ok && len(l.Accounts) >= 2 && l.Pool.Of != want {
				t.Errorf("the pool is of %d, want %d, as the moment's pool counts the view's window", l.Pool.Of, want)
			}
			if want := judgedKey(c.from); l.Pool.Of > 0 && l.Pool.Key != want {
				t.Errorf("the pool's room is of the window %q, want %q, the view's", l.Pool.Key, want)
			}
			if coming := views.RunwayComing(m); !inOrderAmong(coming, m.ComingUp) {
				t.Errorf("COMING UP lists %v, not in order among the moment's %v", coming, m.ComingUp)
			}
		})
	}
}

type laneCase struct {
	name string
	from views.LanesFrom
}

func agreementCases() []laneCase {
	var cases []laneCase
	for _, hm := range statustest.HardMoments(claude.Policy()) {
		m, read := hm.Doc.At(hm.Now, claude.Policy()), docReadings(hm.Doc)
		for _, j := range judgings {
			from := views.LanesFrom{Moment: m, Readings: read, Timeline: j.timeline(hm.Now, 136), Key: j.key}
			cases = append(cases, laneCase{name: hm.Name + ", judging " + j.name, from: from})
		}
	}
	for _, rm := range viewstest.RunwayMoments() {
		if from := rm.From(); from.Timeline.NowColumn() >= 0 {
			cases = append(cases, laneCase{name: rm.Name, from: from})
		}
	}
	return cases
}

func docReadings(doc status.Document) []readings.Reading {
	var read []readings.Reading
	for _, a := range doc.Accounts {
		if !a.FetchedAt.IsZero() {
			read = append(read, readings.Of(a.ID, a.Windows, a.FetchedAt, readings.FromAnswer)...)
		}
	}
	slices.SortStableFunc(read, func(a, b readings.Reading) int { return a.At.Compare(b.At) })
	return read
}

var judgings = []struct {
	name, key string
	timeline  func(now time.Time, columns int) views.Timeline
}{
	{name: "the 5-hour", key: claude.FiveHourWindow, timeline: viewstest.FiveHourTimeline},
	{name: "the week", timeline: views.LiveTimeline},
}

func judgedKey(from views.LanesFrom) string {
	return cmp.Or(from.Key, claude.WeekWindow)
}

func asRouted(a status.AccountNow) views.Cell {
	if !a.TokenSet {
		return views.CellTokenless
	}
	switch a.Routing.Kind {
	case status.RoutingLimited:
		return views.CellLimited
	case status.RoutingRefused, status.RoutingLapsed:
		if a.RefusedRead != 0 {
			return asLastRead(a)
		}
		return views.CellRefused
	case status.RoutingCapped:
		return views.CellCapped
	}
	if !a.Read {
		return views.CellUnknown
	}
	return views.CellRoom
}

func asLastRead(a status.AccountNow) views.Cell {
	switch {
	case a.Held && a.Hold.Every:
		return views.CellLimited
	case a.TokenRefused:
		return views.CellRefused
	case !a.Read:
		return views.CellUnknown
	case a.CapHolds:
		return views.CellCapped
	}
	return views.CellRoom
}

func read(w status.WindowNow) bool {
	return w.Kind != status.WindowTokenless && w.Kind != status.WindowUnread
}

func carriedOn(a status.AccountNow, back, carried time.Time) bool {
	return slices.ContainsFunc(a.Windows, func(w status.WindowNow) bool {
		return w.RunsOutAhead && !w.Out.At.After(back) && w.Next.Equal(carried)
	})
}

func poolWindowOf(m status.Moment, key string) (int, bool) {
	pool := m.Pool()
	i := slices.IndexFunc(pool.Windows, func(w status.PoolWindowNow) bool { return w.Key == key })
	if i < 0 {
		return 0, false
	}
	return pool.Windows[i].Of, true
}

func inOrderAmong(some, all []status.Upcoming) bool {
	i := 0
	for _, u := range some {
		for i < len(all) && all[i] != u {
			i++
		}
		if i == len(all) {
			return false
		}
		i++
	}
	return true
}
