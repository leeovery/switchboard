package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// since and until are zero where not known.
type stood struct {
	cell         Cell
	since, until time.Time
	projected    bool
}

var wasCells = map[status.WasKind]Cell{
	status.WasTokenless: CellTokenless, status.WasLimited: CellLimited, status.WasRefused: CellRefused,
	status.WasUnread: CellUnknown, status.WasCapped: CellCapped, status.WasRoom: CellRoom,
}

func stoodThen(was status.Was) stood {
	return stood{cell: wasCells[was.Kind], since: was.Since, until: was.Until}
}

// A hold whose lift isn't known holds all along.
func (s stood) holdsAt(t time.Time) bool {
	return s.until.IsZero() || t.Before(s.until)
}

// A refused read is still drawn as last read, but nothing says when the account
// next has room.
type ahead struct {
	tokenless, unknown, refusedRead bool
	holds                           []stood
	outs                            []runOut
}

type runOut struct {
	at, resets time.Time
	cell       Cell
}

func aheadOf(a status.AccountNow) ahead {
	h := ahead{tokenless: !a.TokenSet, unknown: a.TokenSet && !a.Read, refusedRead: a.RefusedRead != 0}
	if a.Held && a.Hold.Every {
		h.holds = append(h.holds, stood{cell: CellLimited, since: a.LimitSince, until: a.Hold.Until})
	}
	if a.TokenRefused {
		h.holds = append(h.holds, stood{cell: CellRefused, since: a.RefusedSince, until: a.Refusal.Until})
	}
	if a.CapHolds {
		h.holds = append(h.holds, stood{cell: CellCapped, since: a.CapSince, until: a.CapBack})
	}
	for _, win := range a.Windows {
		if !win.Shared || !win.RunsOutAhead || win.Out.At.IsZero() {
			continue
		}
		out := runOut{at: win.Out.At, resets: win.Next, cell: CellLimited}
		if win.Out.Reserve {
			out.cell = CellCapped
		}
		h.outs = append(h.outs, out)
	}
	return h
}

// The order is status.Moment.Then's. An unread account's holds are all that's
// known of it, so it's unknown rather than with room.
func (h ahead) at(t time.Time) stood {
	if h.tokenless {
		return stood{cell: CellTokenless}
	}
	for _, cell := range []Cell{CellLimited, CellRefused, CellCapped} {
		if s, ok := h.heldAt(cell, t); ok {
			return s
		}
	}
	if h.unknown {
		return stood{}
	}
	if slices.ContainsFunc(h.outs, func(o runOut) bool { return t.Before(o.at) }) {
		return stood{cell: CellRunsOut}
	}
	return stood{cell: CellRoom}
}

func (h ahead) heldAt(cell Cell, t time.Time) (stood, bool) {
	return asOne(h.partsAt(t, func(c Cell) bool { return c == cell }))
}

func (h ahead) partsAt(t time.Time, kept func(Cell) bool) []stood {
	var parts []stood
	for _, p := range h.holds {
		if kept(p.cell) && p.holdsAt(t) {
			parts = append(parts, p)
		}
	}
	for _, o := range h.outs {
		if kept(o.cell) && o.holdsAt(t) {
			parts = append(parts, stood{cell: o.cell, since: o.at, until: o.resets, projected: true})
		}
	}
	return parts
}

func (o runOut) holdsAt(t time.Time) bool {
	return !t.Before(o.at) && (o.resets.IsZero() || t.Before(o.resets))
}

func (h ahead) turns(from, to time.Time) []time.Time {
	var at []time.Time
	for _, p := range h.holds {
		at = append(at, p.until)
	}
	for _, o := range h.outs {
		at = append(at, o.at, o.resets)
	}
	at = slices.DeleteFunc(at, func(t time.Time) bool { return !t.After(from) || !t.Before(to) })
	slices.SortFunc(at, time.Time.Compare)
	return slices.CompactFunc(at, time.Time.Equal)
}

func (h ahead) roomFrom(t time.Time) time.Time {
	if h.refusedRead {
		return time.Time{}
	}
	for !t.IsZero() {
		lift, held := asOne(h.partsAt(t, Cell.held))
		if !held {
			break
		}
		t = lift.until
	}
	return t
}

func (h ahead) drawnFrom(i int, now time.Time) (time.Time, bool) {
	at := now
	for _, p := range h.holds[:i] {
		if p.until.IsZero() {
			return time.Time{}, false
		}
		at = score.Later(at, p.until)
	}
	return at, h.holds[i].holdsAt(at)
}

// score.Earlier takes a zero start, from before anything known, as the earliest.
func asOne(parts []stood) (stood, bool) {
	if len(parts) == 0 {
		return stood{}, false
	}
	one := parts[0]
	for _, p := range parts[1:] {
		if earlier := score.Earlier(one.since, p.since); !earlier.Equal(one.since) {
			one.since, one.projected = p.since, p.projected
		}
		if one.until.IsZero() || p.until.IsZero() {
			one.until = time.Time{}
		} else {
			one.until = score.Later(one.until, p.until)
		}
	}
	return one, true
}
