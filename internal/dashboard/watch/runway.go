package watch

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// builtAt has the lanes built once a message. back is held for the run. seen are
// readings the watch probed itself, which the history lacks. kept is the start of the
// history's first day, zero if it holds none or couldn't say. warned has a failure to
// say it logged once.
type runwayTab struct {
	shown       dashboard.RunwayShown
	lanes       views.Lanes
	look        func(views.Lanes, views.LanesFrom) views.Lanes
	builtAt     *status.HeldMoment
	lately      latelyBuilt
	live        readingsTail
	back        []heldSpan
	seen        seenReadings
	kept        time.Time
	due         bool
	reading     bool
	readingLive bool
	warned      bool
}

// through is when the last read was asked, so held has every reading by then. Zero
// before one lands.
type readingsTail struct {
	span    readingsSpan
	read    func() []readings.Reading
	held    []readings.Reading
	through time.Time
}

type heldSpan struct {
	span readingsSpan
	held []readings.Reading
}

// Each window's run is carried in from from to start.
type readingsSpan struct {
	from, start, end time.Time
}

func (s readingsSpan) is(o readingsSpan) bool {
	return s.from.Equal(o.from) && s.start.Equal(o.start) && s.end.Equal(o.end)
}

// kept counts only if keptAsked is set. It's zero if the history holds no day, or on
// keptErr.
type runwayReadMsg struct {
	span      readingsSpan
	held      []readings.Reading
	asked     time.Time
	keptAsked bool
	kept      time.Time
	keptErr   error
	beginning
}

// No window runs longer than a week, so a run that holds at a span's start began
// within it.
const carriedFor = 7

// The live span covers every live view: today, this week and GLANCE's pool, which
// reaches a week back from now. In the hour after midnight, in the week after the
// clocks go forward, that week starts a day earlier than seven days back. The tail is
// read afresh only when the span moves.
func liveSpan(now time.Time) readingsSpan {
	start := dayfile.DayStart(now, -7)
	if weekBack := dayfile.DayStart(now.Add(-7*quota.Day), 0); weekBack.Before(start) {
		start = weekBack
	}
	return readingsSpan{from: dayfile.DayStart(start, -carriedFor), start: start, end: dayfile.DayStart(now, 7)}
}

// Today and this week are judged by the live tail, and a day or a week gone by its own
// span.
func spanOf(tl views.Timeline, live readingsSpan) readingsSpan {
	if !tl.Start.Before(live.start) {
		return live
	}
	return readingsSpan{from: dayfile.DayStart(tl.Start, -carriedFor), start: tl.Start, end: tl.End}
}

// holds is only of spans before the live one.
func (t runwayTab) holds(s readingsSpan) ([]readings.Reading, bool) {
	i := slices.IndexFunc(t.back, func(h heldSpan) bool { return h.span.is(s) })
	if i < 0 {
		return nil, false
	}
	return t.back[i].held, true
}

func (t runwayTab) readingsOf(s, live readingsSpan) []readings.Reading {
	filed := t.live.held
	if !s.is(live) {
		filed, _ = t.holds(s)
	}
	return views.RunwayReadings(filed, t.seen.readings())
}

// at is when each account was last read, by id.
type seenReadings struct {
	looks []seenLook
	at    map[string]time.Time
}

type seenLook struct {
	at   time.Time
	read []readings.Reading
}

// The router files its own readings in the history, so only a document the watch
// probed is joined, each account's reading once.
func (s seenReadings) saw(look status.Moment) seenReadings {
	if look.Routed {
		return s
	}
	at := maps.Clone(s.at)
	if at == nil {
		at = make(map[string]time.Time)
	}
	looks := slices.Clip(s.looks)
	for _, a := range look.Accounts {
		if a.ReadAt.After(at[a.ID]) {
			looks = append(looks, seenLook{at: a.ReadAt, read: look.ReadingsOf(a.ID)})
			at[a.ID] = a.ReadAt
		}
	}
	return seenReadings{looks: looks, at: at}
}

func (s seenReadings) since(t time.Time) seenReadings {
	s.looks = slices.DeleteFunc(slices.Clone(s.looks), func(l seenLook) bool { return l.at.Before(t) })
	return s
}

func (s seenReadings) from() time.Time {
	if len(s.looks) == 0 {
		return time.Time{}
	}
	return slices.MinFunc(s.looks, func(a, b seenLook) int { return a.at.Compare(b.at) }).at
}

func (s seenReadings) readings() []readings.Reading {
	var read []readings.Reading
	for _, l := range s.looks {
		read = append(read, l.read...)
	}
	return read
}

func (m Model) runwayTimeline(now time.Time) views.Timeline {
	return m.runwayTab.shown.TimelineAt(now, m.cfg.WeekStarts, m.size.Width)
}

// A read landing a document has built the lanes already, for the numbers it compares,
// so they're not built twice.
func (m Model) runwayLooked(msg tea.Msg) Model {
	if _, frame := msg.(frameMsg); frame {
		return m
	}
	return m.lanesBuilt()
}

// The lanes are built here, before the look's numbers are compared, so each number is
// drawn from its own document.
func (m Model) runwaySaw(look status.Moment) Model {
	m.runwayTab.seen = m.runwayTab.seen.saw(look)
	return m.lanesBuilt()
}

// The labels are sized first, as the timeline's columns are counted after them.
func (m Model) runwayBuilt() Model {
	if m.view != dashboard.Runway || m.session != nil || m.runwayTab.builtAt != nil && m.runwayTab.builtAt == m.taking.moment {
		return m
	}
	now := m.now()
	mo := m.moment(now)
	m.runwayTab.shown = m.runwayTab.shown.Labelled(mo)
	t, tl, live := m.runwayTab, m.runwayTimeline(now), liveSpan(now)
	t.lanes = lanesLooking(t.look)(t.lanes, views.LanesFrom{
		Moment: mo, Readings: t.readingsOf(spanOf(tl, live), live), Days: m.runwayDays(tl, now), Kept: t.kept, Seen: t.seen.from(), Timeline: tl,
	})
	lanes := t.lanes
	t.shown.Timeline, t.shown.Lanes = tl, &lanes
	t.lately = m.latelyTold(mo)
	t.shown.Coming, t.shown.Lately = views.RunwayComing(mo), t.lately.sentences
	t.builtAt = m.taking.moment
	m.runwayTab = t
	return m
}

// A day or a week by name is judged by the ledger's days, whose summaries give its
// highest use and its resets. So is a timeline that reaches back before the readings
// history's first day. Each takes the week before it too, as its readings do.
func (m Model) runwayWants(tl views.Timeline) (first, last time.Time, ok bool) {
	from := dayfile.DayStart(tl.Start, -carriedFor)
	_, _, named := tl.Named()
	if kept := m.runwayTab.kept; !named && (kept.IsZero() || !from.Before(kept)) {
		return time.Time{}, time.Time{}, false
	}
	return civilOf(from), civilOf(tl.End.Add(-time.Nanosecond)), true
}

// A dayfile.Civil day: t's date in its own zone, at midnight UTC.
func civilOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Past the last 12 months, days are read a calendar year at a time, so stepping back
// week by week doesn't read each week alone.
func runwayReach(first, now time.Time, starts time.Weekday) time.Time {
	year := 0
	if first.Before(civilOf(views.DaysFrom(0, now, starts))) {
		year = first.Year()
	}
	return views.DaysFrom(year, now, starts)
}

// Of the tab's timelines, the one reaching back furthest decides.
func (m Model) runwayFrom(now time.Time) (time.Time, bool) {
	var first time.Time
	wanted := false
	for _, tl := range m.lanesTimelines(now) {
		if from, _, ok := m.runwayWants(tl); ok && (!wanted || from.Before(first)) {
			first, wanted = from, true
		}
	}
	if !wanted {
		return time.Time{}, false
	}
	return runwayReach(first, now, m.cfg.WeekStarts), true
}

// nil also until readPast has read them.
func (m Model) runwayDays(tl views.Timeline, now time.Time) []ledger.Summary {
	first, last, ok := m.runwayWants(tl)
	if !ok {
		return nil
	}
	past, held := m.past.reaching(runwayReach(first, now, m.cfg.WeekStarts), m.begun.began)
	if !held {
		return nil
	}
	return past.Summaries(first, last)
}

// One read of the history runs at a time. A span stepped back to is read once and held
// for the run. The live tail is made again when its span moves, then read on at each
// look for what the history gained. Where the history begins is asked when the span
// moves, and at each look while it's unknown, as on a fresh install.
func (m Model) readRunway() (Model, tea.Cmd) {
	t := m.runwayTab
	lanes := m.lanesShown()
	if !lanes || m.cfg.Readings == nil || t.reading {
		return m, nil
	}
	now := m.now()
	live := liveSpan(now)
	read := historyRead{span: live}
	if lanes && m.view == dashboard.Runway {
		read.span = spanOf(m.runwayTimeline(now), live)
	}
	switch _, held := t.holds(read.span); {
	case !read.span.is(live) && held:
		return m, nil
	case !read.span.is(live):
		read.tail = m.cfg.Readings.Tail(read.span.from, read.span.start, read.span.end)
	case !live.is(t.live.span) || t.live.read == nil:
		t.live = readingsTail{span: live, read: m.cfg.Readings.Tail(live.from, live.start, live.end), held: t.live.held, through: t.live.through}
		t.seen = t.seen.since(live.from)
		read.tail, read.kept = t.live.read, m.cfg.Readings
	case t.due:
		read.tail, t.due = t.live.read, false
		if t.kept.IsZero() {
			read.kept = m.cfg.Readings
		}
	default:
		return m, nil
	}
	read.began = m.begun.beganAsked(m.ledgerStart())
	t.reading, t.readingLive = true, read.span.is(live)
	m.runwayTab = t
	return m, read.cmd(now)
}

// kept and began are nil if the read doesn't ask them.
type historyRead struct {
	span  readingsSpan
	tail  func() []readings.Reading
	kept  views.Readings
	began views.LedgerStart
}

func (r historyRead) cmd(now time.Time) tea.Cmd {
	return func() tea.Msg {
		msg := runwayReadMsg{span: r.span, held: r.tail(), asked: now}
		if r.kept != nil {
			msg.keptAsked = true
			msg.kept, msg.keptErr = historyKept(r.kept)
		}
		if r.began != nil {
			msg.beginning = ledgerBegan(r.began, now)
		}
		return msg
	}
}

func historyKept(history views.Readings) (time.Time, error) {
	first, err := history.FirstDay()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return time.Time{}, nil
	case err != nil:
		return time.Time{}, err
	}
	return first, nil
}

// A read is of the live span or of one stepped back to. The live span can't move under
// a read, as readRunway changes it only between reads.
func (m Model) runwayRead(msg runwayReadMsg) Model {
	t := m.runwayTab
	t.reading = false
	if msg.span.is(t.live.span) {
		t.live.held, t.live.through = msg.held, msg.asked
	} else {
		t.back = append(slices.Clip(t.back), heldSpan{span: msg.span, held: msg.held})
	}
	if msg.keptAsked {
		t.kept = msg.kept
	}
	if msg.keptErr != nil && !t.warned {
		logger.Warn("couldn't read where the readings history begins", "error", msg.keptErr)
		t.warned = true
	}
	m.runwayTab = t
	return m.learned(msg.beginning)
}

var runwayStepKeys = map[string]int{"left": -1, "right": 1}

func (m Model) runwayKey(key string) (Model, bool) {
	if m.view != dashboard.Runway {
		return m, false
	}
	s, now := m.runwayTab.shown, m.now()
	var next dashboard.RunwayShown
	var changed bool
	if by, ok := runwayStepKeys[key]; ok {
		next, changed = s.Stepped(by, now, m.cfg.WeekStarts)
		changed = changed && m.runwayReaches(next, now)
	} else if key == "a" {
		next, changed = s.Collapsing(), true
	} else {
		return m, false
	}
	if changed {
		m = m.showRunway(next)
	}
	return m, true
}

// A week gone is reached only once the ledger has said where it began.
func (m Model) runwayReaches(r dashboard.RunwayShown, now time.Time) bool {
	tl := r.TimelineAt(now, m.cfg.WeekStarts, 0)
	_, last, named := tl.Named()
	began := m.begun.began
	return !named || !tl.Now.IsZero() || !began.IsZero() && !last.Before(civilOf(began))
}

// A step back is never kept.
func (m Model) showRunway(r dashboard.RunwayShown) Model {
	was := m.runwayTab.shown
	m.runwayTab.shown = r
	if kept := r.Kept(); kept != was.Kept() {
		m = m.keepPrefs("what Runway shows", func(prefs *theme.Prefs) { prefs.Runway = kept }, "collapsed", kept.Collapsed)
	}
	return m
}
