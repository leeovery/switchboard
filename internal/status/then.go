package status

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

type WasKind int

// In the order stoodAt tries them: the first that holds is the one said.
const (
	// Without a usable token now, whatever it had then.
	WasTokenless WasKind = iota + 1
	WasLimited
	WasRefused
	WasUnread
	WasCapped
	WasRoom
)

// Since and Until are zero if they aren't known.
type Was struct {
	Kind         WasKind
	Since, Until time.Time
}

// Span is a hold the router told of. From is zero if it's from before anything
// known. One naming a window only dates a hold the readings show too. One
// naming none holds back every request, and only the router tells of it.
type Span struct {
	Kind        WasKind
	From, Until time.Time
	Windows     []string
}

func (s Span) holds(t time.Time) bool {
	return !t.Before(s.From) && s.Until.After(t)
}

// A hold that began before the window's current period was of an earlier one,
// so doesn't date this one.
func (s Span) heldFrom(w quota.Window) (time.Time, bool) {
	switch {
	case len(s.Windows) == 0:
		return s.From, true
	case !slices.Contains(s.Windows, w.Key):
		return time.Time{}, false
	}
	if start, _, spanned := w.Span(); spanned && s.From.Before(start) {
		return time.Time{}, false
	}
	return s.From, true
}

// One span a window, as a window can join a hold late, and a limit can lift off
// one before another.
func (e Event) holds() []Span {
	if len(e.Windows) == 0 {
		return []Span{{From: e.At, Until: e.Until}}
	}
	spans := make([]Span, len(e.Windows))
	for i, key := range e.Windows {
		spans[i] = Span{From: e.joinedAt(key), Until: e.LiftsOff(key), Windows: []string{key}}
	}
	return spans
}

func (e Event) joinedAt(key string) time.Time {
	if at, ok := e.Joined[key]; ok {
		return at
	}
	return e.At
}

func (e Event) heldFrom(w quota.Window) (time.Time, bool) {
	for _, s := range e.holds() {
		if from, ok := s.heldFrom(w); ok {
			return from, true
		}
	}
	return time.Time{}, false
}

// Told adds the limit or refusal holding at Now, if the router no longer keeps
// its event.
func (m Moment) Told(id string) []Span {
	told := m.doc.toldBy(id)
	a, _ := m.doc.Account(id)
	if a.Limit.holds(m.Now) && len(a.Limit.Windows) == 0 {
		told = untold(told, Span{Kind: WasLimited, Until: a.Limit.Until}, m.Now)
	}
	if a.Refused.holds(m.Now) && a.Refused.Family == "" {
		told = untold(told, Span{Kind: WasRefused, Until: a.Refused.Until}, m.Now)
	}
	return told
}

func (d Document) toldBy(id string) []Span {
	var told []Span
	for _, e := range d.Events {
		switch {
		case e.Account != id:
		case e.Kind == EventLimit:
			told = d.heldBy(told, id, e, WasLimited)
		case e.Kind == EventCap:
			told = d.heldBy(told, id, e, WasCapped)
		case e.Kind == EventRefused && e.Family == "":
			told = append(told, Span{Kind: WasRefused, From: e.At, Until: e.Until})
		}
	}
	return told
}

func (d Document) heldBy(told []Span, id string, e Event, kind WasKind) []Span {
	for _, s := range e.holds() {
		s.Kind, s.Until = kind, d.roomAfter(id, s.From, s.Until)
		told = append(told, s)
	}
	return told
}

// A router from before told of room when a limit lifted early, but left the
// limit's Until as it was.
func (d Document) roomAfter(id string, from, until time.Time) time.Time {
	for _, e := range d.Events {
		if e.Kind == EventRoom && e.Account == id && e.At.After(from) && e.At.Before(until) {
			until = e.At
		}
	}
	return until
}

func untold(told []Span, s Span, now time.Time) []Span {
	if slices.ContainsFunc(told, func(held Span) bool { return held.Kind == s.Kind && len(held.Windows) == 0 && held.holds(now) }) {
		return told
	}
	return append(told, s)
}

// Then is one rule for every past moment, and at Now agrees with the moment
// itself. It goes by each shared window's last reading by t, and by the holds
// the router told of. A hold passed on from one window to another counts as
// one, begun with the first. Since is zero if what's read may not reach back to
// its start.
func (m Moment) Then(a AccountNow, read Readings, reach Reach, told []Span, t time.Time) Was {
	if !a.TokenSet {
		return Was{Kind: WasTokenless}
	}
	was := stoodAt(m.readBy(a, read, reach, t), told, t)
	if was.Kind == WasLimited || was.Kind == WasCapped {
		was.Since = m.ranBack(a, read, reach, told, was.Kind, was.Since)
	}
	return was
}

func stoodAt(windows map[string]windowRead, told []Span, t time.Time) Was {
	if was, ok := heldAs(WasLimited, slices.Concat(toldAt(told, WasLimited, t), shownAt(windows, told, WasLimited, t))); ok {
		return was
	}
	if was, ok := heldAs(WasRefused, toldAt(told, WasRefused, t)); ok {
		return was
	}
	if len(windows) == 0 {
		return Was{Kind: WasUnread}
	}
	if was, ok := heldAs(WasCapped, shownAt(windows, told, WasCapped, t)); ok {
		return was
	}
	return Was{Kind: WasRoom}
}

// RoomThen is in accounts' worth, as the pool counts it. It's false if nothing
// was read of the account by t. A refused read isn't in the history, so it
// counts only from Now on.
func (m Moment) RoomThen(a AccountNow, read Readings, told []Span, key string, t time.Time) (float64, bool) {
	if !a.TokenSet {
		return 0, true
	}
	// A reach only dates a hold's start, which isn't asked for here.
	windows := m.readBy(a, read, Reach{}, t)
	was := stoodAt(windows, told, t)
	switch {
	case was.Kind == WasUnread:
		return 0, false
	case len(toldAt(told, WasRefused, t)) > 0, a.heldByRead() && !t.Before(m.Now), was.Kind != WasRoom && key == m.policy.Started:
		return 0, true
	}
	w, ok := m.readOf(windows, a, read, key, t)
	if !ok {
		return 0, true
	}
	if until, held := quotaUntil(windows, told, t); held && outlasts(until, score.Current(w.last, t).ResetsAt) {
		return 0, true
	}
	return score.Room(w.last, floorUnder(w.reserve), t), true
}

func quotaUntil(windows map[string]windowRead, told []Span, t time.Time) (time.Time, bool) {
	parts := slices.Concat(toldAt(told, WasLimited, t), shownAt(windows, told, WasLimited, t), shownAt(windows, told, WasCapped, t))
	if len(parts) == 0 {
		return time.Time{}, false
	}
	lifts := make([]time.Time, len(parts))
	for i, p := range parts {
		lifts[i] = p.until
	}
	return lastLift(lifts), true
}

func (m Moment) readOf(windows map[string]windowRead, a AccountNow, read Readings, key string, t time.Time) (windowRead, bool) {
	if m.policy.IsShared(key) {
		w, ok := windows[key]
		return w, ok
	}
	r, ok := read.readingBy(a.ID, key, t)
	return windowRead{last: r.Window(), reserve: readings.ReserveThen(r.Reserve, a.reserveNow())}, ok
}

// One window can take over a hold another began, so this steps back to each
// hold that began before from and lasted past it.
func (m Moment) ranBack(a AccountNow, read Readings, reach Reach, told []Span, kind WasKind, from time.Time) time.Time {
	for !from.IsZero() {
		began := ranFrom(told, kind, m.policy.IsShared, from)
		for _, p := range shownAt(m.readBy(a, read, reach, from), told, kind, from) {
			began = firstHeld(began, p.from)
		}
		if !began.Before(from) {
			break
		}
		from = began
	}
	return from
}

// Kept is when the readings history begins, and Seen when the dashboard's own
// readings do, which the history doesn't hold. Zero reaches back past anything
// asked for.
type Reach struct {
	Kept, Seen time.Time
}

func (r Reach) edges() [2]time.Time {
	return [2]time.Time{r.Kept, r.Seen}
}

type windowRead struct {
	last          quota.Window
	reserve       float64
	spent, capped run
}

// from is zero if the readings don't tell. lifted is zero unless a reading
// shows it lifted before the window's reset.
type run struct {
	shown        bool
	from, lifted time.Time
}

func (m Moment) readBy(a AccountNow, read Readings, reach Reach, t time.Time) map[string]windowRead {
	windows := make(map[string]windowRead)
	for _, s := range read.of[a.ID] {
		if !m.policy.IsShared(s.key) {
			continue
		}
		if w, ok := s.readBy(t, reach, a.reserveNow()); ok {
			windows[s.key] = w
		}
	}
	return windows
}

func (w windowRead) heldAt(kind WasKind, t time.Time) (part, bool) {
	r := w.spent
	if kind == WasCapped {
		r = w.capped
	}
	if !r.shown || w.last.ResetBy(t) {
		return part{}, false
	}
	until := w.last.ResetsAt
	if !r.lifted.IsZero() {
		until = r.lifted
	}
	return part{from: r.from, until: until}, true
}

// Each is zero if it isn't known.
type part struct {
	from, until time.Time
}

func shownAt(windows map[string]windowRead, told []Span, kind WasKind, t time.Time) []part {
	var parts []part
	for _, w := range windows {
		if p, ok := w.heldAt(kind, t); ok {
			if at, ok := reachedAt(told, kind, w.last, t); ok {
				p.from = at
			}
			parts = append(parts, p)
		}
	}
	return parts
}

func reachedAt(told []Span, kind WasKind, window quota.Window, t time.Time) (time.Time, bool) {
	var at time.Time
	var found bool
	for _, s := range told {
		from, held := s.heldFrom(window)
		switch {
		case s.Kind != kind || len(s.Windows) == 0 || !held || from.After(t):
		case !s.Until.IsZero() && !s.Until.After(t):
		case !found || from.After(at):
			at, found = from, true
		}
	}
	return at, found
}

// A hold naming a window is left out, as the readings show it.
func toldAt(told []Span, kind WasKind, t time.Time) []part {
	var parts []part
	for _, s := range told {
		if s.Kind == kind && len(s.Windows) == 0 && s.holds(t) {
			parts = append(parts, part{from: s.From, until: s.Until})
		}
	}
	return parts
}

func heldAs(kind WasKind, parts []part) (Was, bool) {
	if len(parts) == 0 {
		return Was{}, false
	}
	was := Was{Kind: kind, Since: parts[0].from, Until: parts[0].until}
	for _, p := range parts[1:] {
		was.Since = firstHeld(was.Since, p.from)
		if was.Until.IsZero() || p.until.IsZero() {
			was.Until = time.Time{}
		} else {
			was.Until = score.Later(was.Until, p.until)
		}
	}
	return was, true
}

func ranFrom(told []Span, kind WasKind, shared func(string) bool, from time.Time) time.Time {
	for {
		i := slices.IndexFunc(told, func(s Span) bool { return s.heldOnPast(kind, shared, from) })
		if i < 0 {
			return from
		}
		from = told[i].From
	}
}

// A hold whose lift isn't known lasts past nothing, its Until zero.
func (s Span) heldOnPast(kind WasKind, shared func(string) bool, at time.Time) bool {
	every := len(s.Windows) == 0 || slices.ContainsFunc(s.Windows, shared)
	return s.Kind == kind && every && s.From.Before(at) && s.Until.After(at)
}
