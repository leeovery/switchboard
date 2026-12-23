package watch

import (
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type graphsTab struct {
	// lanes, pool and spans keep what they judged of the past from look to look,
	// so each look is given the last one's. pool is kept while POOL hides, too.
	lanes map[views.RunwayWindow]views.Lanes
	shown map[views.RunwayWindow]dashboard.WindowLanes
	// look, poolLook and spanLook are nil but in tests, which count the builds
	// through them.
	look     func(views.Lanes, views.LanesFrom) views.Lanes
	hours    *views.HoursPage
	pool     views.PoolStack
	poolLook func(views.PoolStack, views.PoolStackFrom) views.PoolStack
	spans    map[views.RunwayWindow]views.PoolSpan
	spanLook func(views.PoolSpan, views.PoolRoomFrom) views.PoolSpan
	// The moment last built at, as each moment is built once.
	builtAt *status.HeldMoment
}

func (m Model) graphsBuilt() Model {
	t := m.graphsTab
	if m.view != dashboard.Graphs || m.session != nil || t.builtAt != nil && t.builtAt == m.taking.moment {
		return m
	}
	now := m.now()
	mo, live, r := m.moment(now), liveSpan(now), m.runwayTab
	read, look := r.readingsOf(live, live), lanesLooking(t.look)
	lanes := make(map[views.RunwayWindow]views.Lanes)
	shown := make(map[views.RunwayWindow]dashboard.WindowLanes)
	for _, w := range m.graphsWindows() {
		tl := m.graphsTimeline(w, mo, now)
		built := look(t.lanes[w], views.LanesFrom{
			Moment: mo, Readings: read, Days: m.runwayDays(tl, now), Kept: r.kept, Seen: r.seen.from(), Timeline: tl,
		})
		lanes[w], shown[w] = built, dashboard.WindowLanes{Window: w, Timeline: tl, Lanes: &built}
	}
	if m.graphs.Has(dashboard.GraphsPool) {
		t.pool = m.graphsPool(t, mo, read)
	}
	if m.graphs.Has(dashboard.GraphsGlance) {
		t.spans = m.graphsSpans(t, mo, read)
	}
	t.lanes, t.shown, t.hours, t.builtAt = lanes, shown, m.graphsHours(), m.taking.moment
	m.graphsTab = t
	return m
}

func (m Model) graphsPool(t graphsTab, mo status.Moment, read []readings.Reading) views.PoolStack {
	return poolLooking(t.poolLook)(t.pool, views.PoolStackFrom{
		Moment: mo, Readings: read, ReadThrough: m.runwayTab.live.through, Columns: dashboard.GraphsPoolColumns(m.size.Width),
	})
}

func (m Model) graphsSpans(t graphsTab, mo status.Moment, read []readings.Reading) map[views.RunwayWindow]views.PoolSpan {
	w := dashboard.GraphsWindow
	return map[views.RunwayWindow]views.PoolSpan{w: spanLooking(t.spanLook)(t.spans[w], views.PoolRoomFrom{
		Moment: mo, Readings: read, ReadThrough: m.runwayTab.live.through, Key: w.KeyIn(mo),
		Columns: dashboard.GraphsGlanceColumns(m.size.Width, m.graphs, m.cfg.Accounts),
	})}
}

func (m Model) graphsShows(s dashboard.GraphsSection) bool {
	return m.view == dashboard.Graphs && m.session == nil && m.graphs.Has(s)
}

func (m Model) graphsReadsHistory() bool {
	return len(m.graphsWindows()) > 0 || m.graphsShows(dashboard.GraphsPool) || m.graphsShows(dashboard.GraphsGlance)
}

// Runway's live view as Runway would draw it on this terminal, so what's said
// under each lane is what Runway says.
func (m Model) graphsTimeline(w views.RunwayWindow, mo status.Moment, now time.Time) views.Timeline {
	return m.runwayTab.shown.Live().Labelled(mo).TimelineAt(now, m.cfg.WeekStarts, m.size.Width)
}

func (m Model) graphsWindows() []views.RunwayWindow {
	if m.view != dashboard.Graphs || m.session != nil {
		return nil
	}
	return dashboard.GraphsWindows(m.graphs)
}

func (m Model) lanesBuilt() Model {
	return m.runwayBuilt().graphsBuilt()
}

func (m Model) lanesShown() bool {
	return m.view == dashboard.Runway && m.session == nil || m.graphsReadsHistory()
}

// Graphs' have no columns, as what lanes want of the ledger is the same at any
// width.
func (m Model) lanesTimelines(now time.Time) []views.Timeline {
	if m.view == dashboard.Runway && m.session == nil {
		return []views.Timeline{m.runwayTimeline(now)}
	}
	var timelines []views.Timeline
	for range m.graphsWindows() {
		timelines = append(timelines, views.LiveTimeline(now, 0))
	}
	return timelines
}

func lanesLooking(look func(views.Lanes, views.LanesFrom) views.Lanes) func(views.Lanes, views.LanesFrom) views.Lanes {
	if look == nil {
		return views.Lanes.Look
	}
	return look
}

func poolLooking(look func(views.PoolStack, views.PoolStackFrom) views.PoolStack) func(views.PoolStack, views.PoolStackFrom) views.PoolStack {
	if look == nil {
		return views.PoolStack.Look
	}
	return look
}

func spanLooking(look func(views.PoolSpan, views.PoolRoomFrom) views.PoolSpan) func(views.PoolSpan, views.PoolRoomFrom) views.PoolSpan {
	if look == nil {
		return views.PoolSpan.Look
	}
	return look
}
