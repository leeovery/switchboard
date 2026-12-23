package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
)

// Look builds each from the last, which holds the judged past till its inputs
// change.
type Lanes struct {
	Accounts []Lane
	Pool     Pool
	Drawn    Drawn
	Learning bool

	then judge
	past heldPast
}

type judge func(m status.Moment, a status.AccountNow, read status.Readings, reach status.Reach, told []status.Span, t time.Time) status.Was

type LanesFrom struct {
	Moment status.Moment
	// Readings are oldest first, each window's run before the timeline carried in
	// (readings.CarriedRuns), so a hold begun before it starts when it did.
	Readings []readings.Reading
	Days     []ledger.Summary
	// Kept is when the readings history's first day starts: earlier days are drawn
	// from their summaries. Zero means it holds every day.
	Kept time.Time
	// Seen is when the watch's own readings begin, zero where it read none.
	Seen     time.Time
	Timeline Timeline
	// Key "" is the week's window.
	Key string
}

func (from LanesFrom) reach() status.Reach {
	return status.Reach{Kept: from.Kept, Seen: from.Seen}
}

// Beyond are stretches past the timeline, which no column draws.
type Lane struct {
	ID        string
	Cells     []Cell
	Resets    []Reset
	Stretches []LaneStretch
	Beyond    []LaneStretch
	// Room is set where it has room all week: through the columns still ahead, and
	// past the timeline till the view's window resets.
	Room bool
	Use  Use
	New  LaneNew
}

// LaneNew is judged by the readings given alone, about two weeks of them live,
// so an account added again after longer away is new again (accepted, 18
// November 2026).
type LaneNew struct {
	Since   time.Time
	Columns int
}

type Cell int

const (
	CellUnknown Cell = iota
	CellRoom
	// From now's column on only.
	CellRunsOut
	CellCapped
	CellLimited
	CellRefused
	CellTokenless
)

func (c Cell) HasRoom() bool {
	return c == CellRoom || c == CellRunsOut
}

// Relies on the cells' order: every cell from CellCapped on is a hold.
func (c Cell) held() bool {
	return c >= CellCapped
}

type Reset struct {
	Column int
	At     time.Time
	Back   bool
}

type LaneStretch struct {
	Cell Cell
	// Start is zero where not known.
	Start     time.Time
	Projected bool
	// Back is when room returns, zero where not known. Lifts is when the stretch's
	// own hold lifts, set only where the next stretch holds the account on.
	Back, Lifts time.Time
	AsItResets  bool
	// Column is where its words start.
	Column, First, Last int
	Over                bool
}

func (s LaneStretch) Ends() (at time.Time, lifts bool) {
	if !s.Lifts.IsZero() {
		return s.Lifts, true
	}
	return s.Back, false
}

// A lane can start after its hold did, as the live week starts a day before
// now, so the router's own time is the fallback.
func (l Lane) HeldSince(a status.AccountNow, key string, tl Timeline) time.Time {
	w, _ := a.Window(key)
	var held Cell
	var told time.Time
	switch w.Kind {
	case status.WindowLimited:
		held, told = CellLimited, w.Since
	case status.WindowCapped:
		held, told = CellCapped, a.CapSince
	default:
		return time.Time{}
	}
	if s, ok := l.stretchAt(tl.NowColumn()); ok && s.Cell == held && !s.Projected && !s.Start.IsZero() {
		return s.Start
	}
	return told
}

func (l Lane) stretchAt(col int) (LaneStretch, bool) {
	i := slices.IndexFunc(l.Stretches, func(s LaneStretch) bool { return s.First <= col && col <= s.Last })
	if i < 0 {
		return LaneStretch{}, false
	}
	return l.Stretches[i], true
}

type Use struct {
	Key string
	// Used counts only where Read is set. Highest says it's the highest the days
	// shown read, not how it stands.
	Used                                   float64
	Read, Highest                          bool
	Tokenless, TokenForeign, Unread, Stale bool
	StaleCause                             status.StaleCause
	ReadAt                                 time.Time
}

func (l Lanes) Look(from LanesFrom) Lanes {
	past := l.past
	if !past.holds(from) {
		past = l.judgePast(from)
	}
	look := Lanes{then: l.then, past: past, Accounts: make([]Lane, 0, len(from.Moment.Accounts))}
	for i, a := range from.Moment.Accounts {
		if !from.lacks(a) {
			look.Accounts = append(look.Accounts, from.laneOf(a, past.accounts[i], l.judging()))
		}
	}
	look.Pool = from.poolOf(look.Accounts)
	look.Drawn = drawnOf(look.Accounts)
	look.Learning = from.Moment.Learning && from.Timeline.NowColumn() >= 0
	return look
}

func (l Lanes) judging() judge {
	if l.then == nil {
		return status.Moment.Then
	}
	return l.then
}

func (from LanesFrom) laneOf(a status.AccountNow, past pastOf, then judge) Lane {
	tl := from.Timeline
	h := from.sinceRead(aheadOf(a), a, past, then)
	stood := make([]stood, max(tl.Columns, 0))
	for c := range stood {
		if c < len(past.was) {
			stood[c] = stoodThen(past.was[c])
		} else {
			stood[c] = h.at(tl.Moment(c))
		}
	}
	lane := Lane{ID: a.ID, Cells: make([]Cell, len(stood)), Stretches: laneStretches(stood, tl, h.holds), Use: from.useOf(a)}
	for c, s := range stood {
		lane.Cells[c] = s.cell
	}
	lane.Resets = from.marked(a, lane.Stretches)
	lane.Stretches = backWithRoom(lane.Stretches, h, tl.NowColumn())
	lane.Beyond = from.beyond(a, h)
	resets := from.resetsKnown(a, past)
	asItResets(lane.Stretches, resets)
	asItResets(lane.Beyond, resets)
	lane.Room = len(lane.Beyond) == 0 && roomThrough(lane.Cells[from.saysFrom():])
	lane.New = newStretch(past.since, lane.Cells, tl)
	return lane
}

func newStretch(since time.Time, cells []Cell, tl Timeline) LaneNew {
	if since.IsZero() {
		return LaneNew{}
	}
	n := 0
	for n < len(cells) && cells[n] == CellUnknown && tl.Moment(n).Before(since) {
		n++
	}
	if n == 0 {
		return LaneNew{}
	}
	return LaneNew{Since: since, Columns: n}
}

func asItResets(stretches []LaneStretch, resets []time.Time) {
	for i, s := range stretches {
		ends, _ := s.Ends()
		stretches[i].AsItResets = !ends.IsZero() && slices.ContainsFunc(resets, ends.Equal)
	}
}

// A week stepped back to that holds now has these too: it ends on its last day,
// not as the window resets.
func (from LanesFrom) beyond(a status.AccountNow, h ahead) []LaneStretch {
	tl := from.Timeline
	w, ok := a.Window(from.viewKey())
	if !ok || w.Next.IsZero() || tl.NowColumn() < 0 || tl.Columns < 1 {
		return nil
	}
	last := tl.Columns - 1
	end := tl.Moment(last)
	stretches := gathered(nil, h.at(end), last, end)
	for i, t := range h.turns(end, w.Next) {
		stretches = gathered(stretches, h.at(t), tl.Columns+i, t)
	}
	if len(stretches) > 0 && stretches[0].First == last {
		stretches = stretches[1:]
	}
	for i := range stretches {
		stretches[i].Column = tl.Columns
	}
	return backWithRoom(stretches, h, tl.NowColumn())
}

// A hold under another is dated as it's first drawn, which is how the readings
// will date it once its columns are past.
func (from LanesFrom) sinceRead(h ahead, a status.AccountNow, past pastOf, then judge) ahead {
	if from.Timeline.NowColumn() < 0 {
		return h
	}
	for i, p := range h.holds {
		at, drawn := h.drawnFrom(i, from.Timeline.Now)
		if !p.since.IsZero() || !drawn {
			continue
		}
		if was := then(from.Moment, a, past.read, from.reach(), past.told, at); wasCells[was.Kind] == p.cell {
			h.holds[i].since = was.Since
		}
	}
	return h
}

func laneStretches(stood []stood, tl Timeline, holds []stood) []LaneStretch {
	var stretches []LaneStretch
	now := tl.NowColumn()
	for c, s := range stood {
		if !s.cell.held() {
			continue
		}
		stretches = gathered(stretches, s, c, tl.Moment(c))
		if c == now {
			stretches[len(stretches)-1].begunAt(holds)
		}
	}
	for i := range stretches {
		s := &stretches[i]
		s.Column, s.Over = s.First, tl.over(s.Last)
		if !s.Start.IsZero() {
			s.Column = max(tl.Column(s.Start), 0)
		}
	}
	return stretches
}

func gathered(stretches []LaneStretch, st stood, c int, at time.Time) []LaneStretch {
	if !st.cell.held() {
		return stretches
	}
	if n := len(stretches); n > 0 && stretches[n-1].holdsOn(st, c, at) {
		stretches[n-1].Last, stretches[n-1].Back = c, st.until
		return stretches
	}
	return append(stretches, LaneStretch{Cell: st.cell, Start: st.since, Projected: st.projected, Back: st.until, First: c, Last: c})
}

// The router's event beats the readings, unless the stretch began earlier: one
// unbroken hold can pass from a window the readings no longer tell.
func (s *LaneStretch) begunAt(holds []stood) {
	for _, h := range holds {
		if h.cell == s.Cell && !h.since.IsZero() && (s.Start.IsZero() || h.since.Before(s.Start)) {
			s.Start, s.Projected = h.since, false
		}
	}
}

func backWithRoom(stretches []LaneStretch, h ahead, now int) []LaneStretch {
	for i := len(stretches) - 1; i >= 0; i-- {
		s := &stretches[i]
		heldOn := i+1 < len(stretches) && s.heldOnBy(stretches[i+1])
		if heldOn {
			s.Lifts = s.Back
		}
		if now >= 0 && s.Last >= now {
			s.Back = h.roomFrom(s.Back)
		} else if heldOn {
			s.Back = stretches[i+1].Back
		}
	}
	return stretches
}

func (s LaneStretch) heldOnBy(next LaneStretch) bool {
	return next.First == s.Last+1 && !s.Back.IsZero() && !next.Start.After(s.Back)
}

func (s LaneStretch) holdsOn(st stood, c int, at time.Time) bool {
	return s.Last == c-1 && s.Cell == st.cell && (s.Back.IsZero() || s.Back.After(at))
}

func (from LanesFrom) viewKey() string {
	if from.Key != "" {
		return from.Key
	}
	return RunwayWeek.KeyIn(from.Moment)
}

func (RunwayWindow) KeyIn(m status.Moment) string {
	for _, key := range m.SharedWindows() {
		if quota.MultiDay(key) {
			return key
		}
	}
	return ""
}

func (from LanesFrom) lacks(a status.AccountNow) bool {
	w, _ := a.Window(from.viewKey())
	return w.Without()
}

func (from LanesFrom) saysFrom() int {
	if _, _, named := from.Timeline.Named(); named {
		return 0
	}
	return max(from.Timeline.NowColumn(), 0)
}

func roomThrough(cells []Cell) bool {
	return !slices.ContainsFunc(cells, func(c Cell) bool { return !c.HasRoom() })
}
