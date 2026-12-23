package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// A session goes IdleHour without a request before the router lets it go, its cache cold: it leaves
// the router's listing, and its next request has its account chosen afresh. ledger.LongCache is the
// cache's own hour.
const IdleHour = time.Hour

// Running is a session on one account: a row on each account its models go to.
type Running struct {
	Account, Session string
	Model, Family    string
	Dir              string
	Why              status.Words
	Activity         Activity
}

// Lines are read only to name the sessions.
func RunningOf(m status.Moment, live ListLive, held HeldSessions) []Running {
	return runningOf(m, newLister(live.Running, live.Unlisted, live.Stream, live.Projects, m.Now), held)
}

// Which rows there are doesn't depend on what names a session, so no lines are read.
func RunningCountsOf(m status.Moment, sessions []status.Session, s Stream) map[string]int {
	return RunningCounts(RunningOf(m, ListLive{Running: sessions, Stream: s}, HeldSessions{}))
}

func runningOf(m status.Moment, by lister, held HeldSessions) []Running {
	var running []Running
	for _, a := range m.Accounts {
		var on []Running
		for _, session := range by.running {
			if r, ok := by.runningOn(m, session, a.ID, held); ok {
				on = append(on, r)
			}
		}
		slices.SortStableFunc(on, func(x, y Running) int { return y.Activity.LastSeen.Compare(x.Activity.LastSeen) })
		running = append(running, on...)
	}
	return running
}

func RunningOn(running []Running, id string) []Running {
	var on []Running
	for _, r := range running {
		if r.Account == id {
			on = append(on, r)
		}
	}
	return on
}

func RunningIn(running []Running, id string, d Dial) []Running {
	if d.Gone() {
		return nil
	}
	return RunningOn(running, id)
}

func RunningCounts(running []Running) map[string]int {
	counts := make(map[string]int)
	for _, r := range running {
		counts[r.Account]++
	}
	return counts
}

// A nil running means the dashboard holds no listing, so the moment's own count is used. An empty
// one counts none.
func SessionsOn(a status.AccountNow, running map[string]int) int {
	if running == nil {
		return a.Sessions
	}
	return running[a.ID]
}

func PoolSessions(m status.Moment, running map[string]int) int {
	n := 0
	for _, a := range m.Accounts {
		if a.InPool {
			n += SessionsOn(a, running)
		}
	}
	return n
}

// now must be before stops.
func runs(a status.Assignment, now time.Time) bool {
	return now.Before(stops(a))
}

func stops(a status.Assignment) time.Time {
	return lapsed(score.Later(a.LastSeen, a.AssignedAt))
}

func lapsed(at time.Time) time.Time {
	return at.Add(IdleHour + time.Nanosecond)
}

// The router's own listing holds only sessions that run, but one the watch still holds while the
// router doesn't answer grows stale, so every view reads every listing through this.
func runningNow(sessions []status.Session, now time.Time) []status.Session {
	return slices.DeleteFunc(slices.Clone(sessions), func(s status.Session) bool {
		return !slices.ContainsFunc(s.Assignments, func(a status.Assignment) bool { return runs(a, now) })
	})
}

// The row is named by the model that names the session where that goes to this account, running or
// not, else by the model seen there last.
func (by lister) runningOn(m status.Moment, s status.Session, id string, held HeldSessions) (Running, bool) {
	there := slices.DeleteFunc(slices.Clone(s.Assignments), func(a status.Assignment) bool { return a.Account != id || !runs(a, m.Now) })
	if len(there) == 0 {
		return Running{}, false
	}
	named := slices.MaxFunc(there, func(x, y status.Assignment) int { return x.LastSeen.Compare(y.LastSeen) })
	_, model := by.names(s.ID, held.namingOf(s.ID))
	if i := slices.IndexFunc(s.Assignments, func(a status.Assignment) bool { return a.Account == id && a.Model == model }); i >= 0 {
		named = s.Assignments[i]
	}
	return Running{
		Account: id, Session: s.ID, Model: named.Model, Family: named.Name(), Why: whyRunning(m, s.ID, named),
		Dir: listedDir(by.routed[s.ID], held.dirOf(s.ID)), Activity: by.known(busiest(by.h.at(s.ID, id, s.Assignments))),
	}, true
}

// placed applies to the listing the moves and sightings the stream told since. It leaves the
// sessions given as they were.
func (s Stream) placed(sessions []status.Session, h hearing) []status.Session {
	placed := make([]status.Session, len(sessions))
	for i, session := range sessions {
		session.Assignments = slices.Clone(session.Assignments)
		placed[i] = session
	}
	for _, m := range newestMoves(s.unlisted()) {
		brought := brought(sessions, m)
		i := slices.IndexFunc(placed, func(session status.Session) bool { return session.ID == m.Session })
		if i < 0 {
			placed = slices.Insert(placed, 0, status.Session{ID: m.Session, Assignments: []status.Assignment{brought}})
			continue
		}
		if j := slices.IndexFunc(placed[i].Assignments, func(a status.Assignment) bool { return a.Model == m.Model }); j >= 0 {
			placed[i].Assignments[j] = brought
		} else {
			placed[i].Assignments = append(placed[i].Assignments, brought)
		}
	}
	for _, session := range placed {
		for i, a := range session.Assignments {
			session.Assignments[i].LastSeen = score.Later(a.LastSeen, h.seats[Seat{Session: session.ID, Model: a.Model, Account: a.Account}].last)
		}
	}
	return placed
}

func newestMoves(moves []Moved) []Moved {
	type model struct{ session, model string }
	newest := make(map[model]int, len(moves))
	for i, m := range moves {
		newest[model{session: m.Session, model: m.Model}] = i
	}
	var kept []Moved
	for i, m := range moves {
		if newest[model{session: m.Session, model: m.Model}] == i {
			kept = append(kept, m)
		}
	}
	return kept
}

// The router's reason stays with the listed model. FamilyOf is how the router names a model's
// family.
func brought(sessions []status.Session, m Moved) status.Assignment {
	for _, s := range sessions {
		if s.ID != m.Session {
			continue
		}
		for _, a := range s.Assignments {
			if a.Model == m.Model {
				a.Account, a.AssignedAt = m.To, m.At
				return a
			}
		}
	}
	return status.Assignment{Model: m.Model, Family: ledger.FamilyOf(m.Model), Account: m.To, AssignedAt: m.At}
}

func cameAt(a status.Assignment) time.Time {
	if a.Pinned && !a.PinnedAt.IsZero() {
		return a.PinnedAt
	}
	return a.AssignedAt
}

// ▲ marks the account new sessions go to.
func whyRunning(m status.Moment, session string, a status.Assignment) status.Words {
	facts := status.Facts{To: a.Account, At: cameAt(a), Best: a.Account == m.Next, Now: m.Now}
	i := slices.IndexFunc(m.Events, func(e status.Event) bool {
		return e.Kind == status.EventMoved && e.Session == session && e.Model == a.Model && e.To == a.Account
	})
	if i >= 0 {
		facts.From = m.Events[i].From
	}
	return status.RunningWords(a.Reason, facts)
}
