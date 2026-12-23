package router

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
)

// A pin spends the reserves of the accounts it names. s.mu must be held, the
// pools regrouped.
func (s *state) reserveOf(a account) float64 {
	if pool, ok := s.grouped.in(a.ID); ok && slices.Contains(s.pinnedIn(pool), a.ID) {
		return 0
	}
	return a.Reserve
}

// It reports whether any window's last recorded reserve changed, for the state
// file. s.mu must be held, the pools regrouped.
func (s *state) toHistory(id string, changed []quota.Window, at time.Time, from readings.Source) (renoted bool) {
	return s.note(id, s.recording(id, changed, at, from))
}

// Besides what changed, a window read now is recorded again if its last line
// had another reserve, so what follows is judged by the right one. s.mu must be
// held, the pools regrouped.
func (s *state) recording(id string, changed []quota.Window, at time.Time, from readings.Source) []readings.Reading {
	a, _ := s.accounts.byID(id)
	u, reserve := s.usage[id], s.reserveOf(a)
	lines := slices.Clone(changed)
	for _, w := range u.latest() {
		if u.readAt[w.Key].Equal(at) && !u.recordedAs(w.Key, reserve) && !slices.ContainsFunc(changed, func(c quota.Window) bool { return c.Key == w.Key }) {
			lines = append(lines, w)
		}
	}
	return readings.Under(readings.Of(id, lines, at, from), reserve)
}

// The reserve is noted only if the history queued the lines. It reports whether
// any window's changed. s.mu must be held.
func (s *state) note(id string, lines []readings.Reading) (renoted bool) {
	if len(lines) == 0 || !s.history(lines) {
		return false
	}
	u := s.usage[id]
	for _, r := range lines {
		if !u.recordedAs(r.Key, *r.Reserve) {
			u.recordedUnder[r.Key], renoted = *r.Reserve, true
		}
	}
	return renoted
}

// A day's summary judges each stretch by the reserve in force, so a changed
// reserve is recorded even if the use hasn't moved. A window not freshly read
// is left for its next reading, as this one may be long out of date. s.mu must
// be held, the pools regrouped.
func (s *state) restate(at time.Time) {
	renoted := false
	for _, a := range s.accounts {
		u, reserve := s.usage[a.ID], s.reserveOf(a)
		var due []quota.Window
		for _, w := range u.latest() {
			if !u.recordedAs(w.Key, reserve) && u.fresh(w, at) {
				due = append(due, w)
			}
		}
		renoted = s.note(a.ID, readings.Under(readings.Of(a.ID, due, at, readings.FromReserve), reserve)) || renoted
	}
	if renoted {
		s.changed()
	}
}

// Call it only once the readings history is open, or the lines are dropped.
func (s *state) restateNow() {
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.regroup()
	s.restate(now)
}

func (u *usage) recordedAs(key string, reserve float64) bool {
	recorded, ok := u.recordedUnder[key]
	return ok && recorded == reserve
}

func (u *usage) fresh(w quota.Window, at time.Time) bool {
	read := u.readAt[w.Key]
	return !read.IsZero() && at.Sub(read) <= staleAfter && !w.ResetBy(at)
}
