package capture

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

// world is a scenario's base with what has happened since laid over it.
type world struct {
	base     *base
	readings readingsOf
	used     map[windowOf]float64
	read     map[windowOf]readings.Reading
	limits   map[string]status.Limit
	events   []status.Event
	sessions []status.Session
	sent     map[string]int
	started  int
	pin      status.Pin
	pins     map[string]ownPin
}

// The world's sessions and pins are its own to change, and share nothing with
// b.
func (b *base) startingOut() world {
	sessions := slices.Clone(b.listed)
	for i := range sessions {
		sessions[i].Assignments = slices.Clone(sessions[i].Assignments)
	}
	return world{
		base: b, sessions: sessions, pins: maps.Clone(b.pins), pin: b.world.pin,
		used: make(map[windowOf]float64), read: make(map[windowOf]readings.Reading),
		limits: make(map[string]status.Limit), sent: make(map[string]int),
	}
}

func (w world) accountsAt(now time.Time) accountWorld {
	a := w.base.world
	a.history = slices.Concat(w.base.current, w.readings.read)
	a.limits = maps.Clone(a.limits)
	if a.limits == nil {
		a.limits = make(map[string]status.Limit)
	}
	maps.Copy(a.limits, w.limits)
	a.sessions = maps.Clone(a.sessions)
	if a.sessions == nil {
		a.sessions = make(map[string]int)
	}
	for id, n := range w.sent {
		a.sessions[id] += n
	}
	a.events = slices.Concat(a.events, w.events)
	a.pin, a.best, a.fresh = w.pin, w.destination(now), true
	a.routed, a.stream = nil, nil
	return a
}

// Each session counts once, however many accounts it went to, as the router
// counts them.
func (w world) document(now time.Time) status.Document {
	doc := w.accountsAt(now).document(now)
	doc.Sessions = w.base.sessions + w.started
	return doc
}

func (w world) listing(now time.Time, told []router.StreamEvent) []status.Session {
	doing := make(map[[3]string]string)
	for _, f := range flying(told, now) {
		what := status.Asking
		if !f.FirstAt.IsZero() {
			what = status.Answering
		}
		doing[[3]string{f.Session, f.Model, f.Account}] = what
	}
	listed := make([]status.Session, len(w.sessions))
	for i, s := range w.sessions {
		pin := w.pins[s.ID]
		s.Pin, s.Assignments = pin.account, slices.Clone(s.Assignments)
		for j := range s.Assignments {
			a := &s.Assignments[j]
			a.Pinned, a.PinnedAt = pin.account != "" && a.Account == pin.account, time.Time{}
			if a.Pinned {
				a.PinnedAt = pin.at.UTC()
			}
			a.InFlight = doing[[3]string{s.ID, a.Model, a.Account}]
			if a.Auto != "" {
				a.Auto, _ = w.routedAs(*a, ownPin{}, false, now)
			}
		}
		slices.SortStableFunc(s.Assignments, seenLater)
		listed[i] = s
	}
	slices.SortStableFunc(listed, func(a, b status.Session) int { return seenLater(a.Assignments[0], b.Assignments[0]) })
	return listed
}

func seenLater(a, b status.Assignment) int {
	return b.LastSeen.Compare(a.LastSeen)
}

func (w *world) seat(session, model string) *status.Assignment {
	for i := range w.sessions {
		if w.sessions[i].ID != session {
			continue
		}
		for j := range w.sessions[i].Assignments {
			if a := &w.sessions[i].Assignments[j]; a.Model == model {
				return a
			}
		}
	}
	return nil
}

func (w world) limitOf(id string, at time.Time) (status.Limit, bool) {
	l, ok := w.limits[id]
	if !ok {
		l, ok = w.base.world.limits[id]
	}
	return l, ok && l.Until.After(at)
}

func (w world) room(id string, at time.Time) bool {
	_, held := w.limitOf(id, at)
	refused, ok := w.base.world.refused[id]
	return !held && (!ok || !refused.Until.After(at))
}

// pinned is the best where the pin names it and it has room, as a world names
// its best rather than scoring. Else it's the pin's first with room.
func (w world) pinned(at time.Time) (string, bool) {
	if w.pin.Has(w.base.best) && w.room(w.base.best, at) {
		return w.base.best, true
	}
	i := slices.IndexFunc(w.pin.Accounts, func(id string) bool { return w.room(id, at) })
	if i < 0 {
		return "", false
	}
	return w.pin.Accounts[i], true
}

func (w world) destination(at time.Time) string {
	if id, ok := w.pinned(at); ok {
		return id
	}
	return w.base.best
}

func (w world) routed(session string, a status.Assignment, at time.Time) (string, string) {
	pin, own := w.pins[session]
	return w.routedAs(a, pin, own, at)
}

// routedAs follows the router: the global pin moves a session once, only if it
// was put on its account before the pin was given.
func (w world) routedAs(a status.Assignment, pin ownPin, own bool, at time.Time) (string, string) {
	from := a.Account
	moving, pinning := w.pinned(at)
	switch {
	case own && pin.account != from && w.room(pin.account, at):
		return pin.account, status.ReasonPinned
	case !own && pinning && w.pin.Move && !w.pin.Has(from) && a.AssignedAt.Before(w.pin.Since):
		return moving, status.ReasonMovedByPin
	case !w.room(from, at):
		return w.destination(at), w.movedOff(from, at)
	}
	return from, ""
}

func (w world) movedOff(id string, at time.Time) string {
	why := status.WhyNoRoom
	if _, held := w.limitOf(id, at); held {
		why = status.WhyLimit
	} else if _, refused := w.base.world.refused[id]; refused {
		why = status.WhyRefused
	}
	return status.ReasonMovedOff + id + " " + why
}

// As the router has them: of the session's model seen last that names a
// directory.
func (w world) placeOf(session string) (string, string) {
	var last status.Assignment
	for _, s := range w.sessions {
		if s.ID != session {
			continue
		}
		for _, a := range s.Assignments {
			if a.Dir != "" && (last.Dir == "" || a.LastSeen.After(last.LastSeen)) {
				last = a
			}
		}
	}
	return last.Dir, last.Project
}

func (w *world) tell(e status.Event) {
	e.ID = w.base.events + len(w.events) + 1
	if e.Session != "" {
		dir, project := w.placeOf(e.Session)
		e.Dir, e.Project = cmp.Or(e.Dir, dir), cmp.Or(e.Project, project)
	}
	w.events = append(w.events, e)
}

func (w *world) seated(id, session, model, dir, reason string, at time.Time) {
	w.sessions = append(w.sessions, status.Session{ID: session, Assignments: []status.Assignment{assigned(model, id, dir, reason, at, at, "")}})
	w.sent[id]++
	w.started++
}

func (w *world) seen(session, model string, at time.Time) {
	if a := w.seat(session, model); a != nil {
		a.LastSeen = at.UTC()
	}
}

func (w *world) move(session, model, to string, at time.Time, reason string) {
	a := w.seat(session, model)
	from := a.Account
	a.Account, a.Reason, a.AssignedAt, a.LastSeen = to, reason, at.UTC(), at.UTC()
	w.sent[to]++
	e := status.Event{At: at, Kind: status.EventMoved, Session: session, Model: model, From: from, To: to, Reason: reason}
	if i, ok := w.holding(from, at); ok {
		e.ForcedBy, e.Limit = w.events[i].ID, w.events[i].ID
		w.counted(i, to)
	}
	w.tell(e)
}

func (w world) holding(id string, at time.Time) (int, bool) {
	if l, ok := w.limits[id]; !ok || !l.Until.After(at) {
		return 0, false
	}
	for i, e := range slices.Backward(w.events) {
		if e.Kind == status.EventLimit && e.Account == id {
			return i, true
		}
	}
	return 0, false
}

// The limit's To is "" once its moves have gone to more than one account.
func (w *world) counted(i int, to string) {
	limit := &w.events[i]
	if limit.Count == 0 || limit.To == to {
		limit.To = to
	} else {
		limit.To = ""
	}
	limit.Count++
}

func (w *world) limit(id string, at time.Time) {
	session, _ := w.lastRead(id, fiveHourKey)
	w.reading(session, 1, at)
	newest := w.base.limits
	for _, l := range w.limits {
		newest = max(newest, l.ID)
	}
	w.limits[id] = status.Limit{ID: newest + 1, Windows: []string{fiveHourKey}, Until: session.ResetsAt.UTC()}
	w.tell(status.Event{At: at, Kind: status.EventLimit, Account: id, Windows: []string{fiveHourKey}, Until: session.ResetsAt, Limit: newest + 1})
}

func (w world) lastRead(id, key string) (readings.Reading, bool) {
	at := windowOf{account: id, key: key}
	if r, ok := w.read[at]; ok {
		return r, true
	}
	r, ok := w.base.latest[at]
	return r, ok
}

// The use is in whole hundredths, as Claude gives it.
func (w *world) reading(r readings.Reading, use float64, at time.Time) {
	w.readings.at(window{account: r.Account, key: r.Key, resets: r.ResetsAt}, at, use)
	w.read[windowOf{account: r.Account, key: r.Key}] = w.readings.read[len(w.readings.read)-1]
}

// A window is read again only where its use changes by a hundredth, as the
// readings history keeps it, and not once it has reset.
func (w *world) answered(id string, chars int, at time.Time) {
	used := float64(chars) * sessionPerChar
	for _, share := range []struct {
		key  string
		used float64
	}{{fiveHourKey, used}, {weekKey, used * weekPerSession}} {
		last, ok := w.lastRead(id, share.key)
		if !ok || !last.ResetsAt.After(at) {
			continue
		}
		k := windowOf{account: id, key: share.key}
		w.used[k] += share.used
		if use := hundredths(min(w.base.latest[k].Utilization+w.used[k], 1)); use != last.Utilization {
			w.reading(last, use, at)
		}
	}
}

// The share of the 5-hour window a streamed character uses, and of that the
// week does.
const (
	sessionPerChar = 1.0 / 16_000_000
	weekPerSession = 1.0 / 8
)

func (w *world) setPin(accounts []string, move bool, at time.Time) {
	w.pin = status.Pin{Accounts: slices.Clone(accounts), Since: at, Move: move}
	w.tell(status.Event{At: at, Kind: status.EventPin, Accounts: slices.Clone(accounts), Account: accounts[0], Move: move, By: byDashboard})
}

func (w *world) unpin(at time.Time) {
	if w.pin.IsZero() {
		return
	}
	w.tell(status.Event{At: at, Kind: status.EventAuto, Accounts: w.pin.Accounts, By: byDashboard})
	w.pin = status.Pin{}
}

func (w *world) pinSession(session, account string, at time.Time) {
	w.pins[session] = ownPin{account: account, at: at}
	w.tell(status.Event{At: at, Kind: status.EventPin, Account: account, Session: session, By: byDashboard})
}

func (w *world) unpinSession(session string, at time.Time) {
	was, ok := w.pins[session]
	if !ok {
		return
	}
	delete(w.pins, session)
	w.tell(status.Event{At: at, Kind: status.EventAuto, Account: was.account, Session: session, By: byDashboard})
}

const byDashboard = string(router.ByDashboard)
