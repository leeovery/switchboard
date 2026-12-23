package status

import (
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

// The fold, which reads every reading in turn, is kept here as the reference
// the index is judged against. Each random history has a seed of its own, so a
// failure can be run again from its number.
func TestTheIndexJudgesAsTheFoldOfEveryReadingDid(t *testing.T) {
	const histories, moments = 1500, 12
	m := Moment{policy: score.Policy{Shared: []string{"5h", "7d"}, Started: "5h", Pressure: "5h"}}
	for n := range uint64(histories) {
		h := randomHistory(n)
		indexed := Index(slices.Clone(h.read))
		for range moments {
			at := h.moment()
			got, want := m.readBy(h.account, indexed, h.reach, at), foldBy(m, h.account, h.read, h.reach, at)
			if !sameWindowsRead(got, want) {
				t.Fatalf("history %d at %s: the windows read are\n%+v\nwant, as the fold has them,\n%+v", n, at.Format(time.DateTime), got, want)
			}
			if got, want := m.Then(h.account, indexed, h.reach, h.told, at), foldThen(m, h.account, h.read, h.reach, h.told, at); !sameWas(got, want) {
				t.Fatalf("history %d at %s: Then = %+v, want %+v, as the fold has it", n, at.Format(time.DateTime), got, want)
			}
			for _, key := range []string{"5h", "7d", "7d_oi"} {
				got, known := m.RoomThen(h.account, indexed, h.told, key, at)
				want, wantKnown := foldRoomThen(m, h.account, h.read, h.told, key, at)
				if math.Abs(got-want) > 1e-12 || known != wantKnown {
					t.Fatalf("history %d at %s: RoomThen(%s) = %v, %t, want %v, %t, as the fold has it", n, at.Format(time.DateTime), key, got, known, want, wantKnown)
				}
			}
		}
	}
}

type history struct {
	read    []readings.Reading
	account AccountNow
	reach   Reach
	told    []Span
	from    time.Time
	length  time.Duration
	rng     *rand.Rand
}

// Around each reserve's cap, and at and past a limit.
var uses = []float64{0.1, 0.5, 0.79, 0.8, 0.85, 0.9, 0.95, 0.99, 1, 1.2}

// A third of the readings record one of these, the rest none.
var reserves = []float64{0, 0.05, 0.1, 0.2}

func randomHistory(seed uint64) history {
	rng := rand.New(rand.NewPCG(seed, 0x5eed))
	h := history{from: time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC), rng: rng}
	resets := map[string]time.Time{}
	at := h.from
	for range 1 + rng.IntN(60) {
		at = at.Add(time.Duration(rng.IntN(4)) * time.Duration(10+rng.IntN(80)) * time.Minute)
		key := []string{"5h", "7d", "7d_oi"}[rng.IntN(3)]
		length, _ := quota.Length(key)
		if resets[key].IsZero() {
			resets[key] = h.from.Add(length)
		}
		for !resets[key].After(at) && rng.IntN(3) > 0 {
			resets[key] = resets[key].Add(length)
		}
		r := readings.Reading{At: at, Account: "work", Key: key, Utilization: uses[rng.IntN(len(uses))], ResetsAt: resets[key]}
		if rng.IntN(8) == 0 {
			r.ResetsAt = time.Time{}
		}
		if rng.IntN(7) == 0 {
			r.Status = quota.StatusRejected
		}
		if rng.IntN(9) == 0 {
			r.Account = "side"
		}
		if rng.IntN(3) == 0 {
			r.Reserve = new(reserves[rng.IntN(len(reserves))])
		}
		h.read = append(h.read, r)
	}
	h.length = at.Sub(h.from) + time.Hour
	reserve := reserves[rng.IntN(len(reserves))]
	h.account = AccountNow{ID: "work", TokenSet: true, Reserve: reserve, ReserveHolds: reserve > 0 && rng.IntN(4) > 0, Floor: 1 - reserve}
	h.reach = Reach{Kept: h.edge(), Seen: h.edge()}
	for range rng.IntN(4) {
		h.told = append(h.told, h.span())
	}
	return h
}

func (h history) edge() time.Time {
	if h.rng.IntN(2) == 0 {
		return time.Time{}
	}
	return h.across()
}

func (h history) span() Span {
	s := Span{Kind: []WasKind{WasLimited, WasCapped, WasRefused}[h.rng.IntN(3)], From: h.across()}
	if s.Kind != WasRefused {
		s.Windows = [][]string{nil, {"5h"}, {"7d"}, {"7d_oi"}}[h.rng.IntN(4)]
	}
	if h.rng.IntN(5) > 0 {
		s.Until = s.From.Add(time.Duration(1+h.rng.IntN(300)) * time.Minute)
	}
	return s
}

func (h history) across() time.Time {
	return h.from.Add(time.Duration(h.rng.Int64N(int64(h.length))))
}

// Can be before the first reading.
func (h history) moment() time.Time {
	if h.rng.IntN(4) == 0 {
		return h.read[h.rng.IntN(len(h.read))].At
	}
	return h.across().Add(-30 * time.Minute)
}

func sameWindowsRead(a, b map[string]windowRead) bool {
	if len(a) != len(b) {
		return false
	}
	for key, w := range a {
		o, ok := b[key]
		if !ok || w.last != o.last || w.reserve != o.reserve || !sameRun(w.spent, o.spent) || !sameRun(w.capped, o.capped) {
			return false
		}
	}
	return true
}

func sameRun(a, b run) bool {
	return a.shown == b.shown && a.from.Equal(b.from) && a.lifted.Equal(b.lifted)
}

func sameWas(a, b Was) bool {
	return a.Kind == b.Kind && a.Since.Equal(b.Since) && a.Until.Equal(b.Until)
}

func foldThen(m Moment, a AccountNow, read []readings.Reading, reach Reach, told []Span, t time.Time) Was {
	if !a.TokenSet {
		return Was{Kind: WasTokenless}
	}
	was := stoodAt(foldBy(m, a, read, reach, t), told, t)
	if was.Kind == WasLimited || was.Kind == WasCapped {
		was.Since = foldRanBack(m, a, read, reach, told, was.Kind, was.Since)
	}
	return was
}

func foldRanBack(m Moment, a AccountNow, read []readings.Reading, reach Reach, told []Span, kind WasKind, from time.Time) time.Time {
	for !from.IsZero() {
		began := ranFrom(told, kind, m.policy.IsShared, from)
		for _, p := range shownAt(foldBy(m, a, read, reach, from), told, kind, from) {
			began = firstHeld(began, p.from)
		}
		if !began.Before(from) {
			break
		}
		from = began
	}
	return from
}

func foldRoomThen(m Moment, a AccountNow, read []readings.Reading, told []Span, key string, t time.Time) (float64, bool) {
	if !a.TokenSet {
		return 0, true
	}
	windows := foldBy(m, a, read, Reach{}, t)
	was := stoodAt(windows, told, t)
	switch {
	case was.Kind == WasUnread:
		return 0, false
	case len(toldAt(told, WasRefused, t)) > 0, was.Kind != WasRoom && key == m.policy.Started:
		return 0, true
	}
	var w windowRead
	var ok bool
	if m.policy.IsShared(key) {
		w, ok = windows[key]
	} else {
		for _, r := range read {
			if r.At.After(t) {
				break
			}
			if r.Account == a.ID && r.Key == key {
				w, ok = windowRead{last: r.Window(), reserve: foldReserve(a, r)}, true
			}
		}
	}
	if !ok {
		return 0, true
	}
	if until, held := quotaUntil(windows, told, t); held && outlasts(until, score.Current(w.last, t).ResetsAt) {
		return 0, true
	}
	return score.Room(w.last, 1-w.reserve, t), true
}

func foldReserve(a AccountNow, r readings.Reading) float64 {
	switch {
	case r.Reserve != nil:
		return *r.Reserve
	case a.ReserveHolds:
		return a.Reserve
	}
	return 0
}

// reached says, for each of the reach's edges, whether a reading was taken from
// it on.
type folded struct {
	last          quota.Window
	reserve       float64
	spent, capped run
	reached       [2]bool
}

func foldBy(m Moment, a AccountNow, read []readings.Reading, reach Reach, t time.Time) map[string]windowRead {
	windows := make(map[string]folded)
	for _, r := range read {
		if r.Account != a.ID || !m.policy.IsShared(r.Key) {
			continue
		}
		if !r.At.After(t) {
			windows[r.Key] = windows[r.Key].readAgain(r.Window(), r.At, reach, foldReserve(a, r))
			continue
		}
		if !slices.ContainsFunc(slices.Collect(maps.Values(windows)), func(w folded) bool { return w.liftable(r.At) }) {
			break
		}
		if w := windows[r.Key]; w.liftable(r.At) {
			windows[r.Key] = w.readAfter(r.Window(), r.At, foldReserve(a, r))
		}
	}
	byKey := make(map[string]windowRead, len(windows))
	for key, w := range windows {
		byKey[key] = windowRead{last: w.last, reserve: w.reserve, spent: w.spent, capped: w.capped}
	}
	return byKey
}

func (w folded) liftable(at time.Time) bool {
	return !w.last.ResetBy(at) && (w.spent.unlifted() || w.capped.unlifted())
}

func (w folded) readAfter(window quota.Window, at time.Time, reserve float64) folded {
	hold := score.HoldOf(window, reserve)
	w.spent = w.spent.liftedBy(w.last, hold >= score.HeldAtLimit, at)
	w.capped = w.capped.liftedBy(w.last, hold >= score.HeldAtCap, at)
	return w
}

func (r run) liftedBy(last quota.Window, holds bool, at time.Time) run {
	if r.unlifted() && !holds && !last.ResetBy(at) {
		r.lifted = at
	}
	return r
}

func (r run) unlifted() bool {
	return r.shown && r.lifted.IsZero()
}

func (w folded) readAgain(window quota.Window, at time.Time, reach Reach, reserve float64) folded {
	ranOn, begun := !w.last.ResetBy(at), at
	if w.untold(window, at, reach) {
		begun = time.Time{}
	}
	read := folded{
		last:    window,
		reserve: reserve,
		spent:   w.spent.joined(ranOn, score.Spent(window), begun),
		capped:  w.capped.joined(ranOn, score.HeldByReserve(window, reserve), begun),
	}
	for i, edge := range reach.edges() {
		read.reached[i] = w.reached[i] || !edge.IsZero() && !at.Before(edge)
	}
	return read
}

func (w folded) untold(window quota.Window, at time.Time, reach Reach) bool {
	for i, edge := range reach.edges() {
		if edge.IsZero() || at.Before(edge) || w.reached[i] {
			continue
		}
		if began, _, spanned := window.Span(); !spanned || began.Before(edge) {
			return true
		}
	}
	return false
}

func (r run) joined(ranOn, shows bool, begun time.Time) run {
	switch {
	case !shows:
		return run{}
	case ranOn && r.shown:
		return r
	}
	return run{shown: true, from: begun}
}
