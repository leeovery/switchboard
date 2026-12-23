package capture

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/status"
)

func assigned(model, account, dir, reason string, since, seen time.Time, inFlight string) status.Assignment {
	return status.Assignment{
		Model: model, Family: claude.Provider{}.Family(model), Account: account, Dir: dir, Project: dir, InFlight: inFlight,
		Reason: reason, AssignedAt: since.UTC(), LastSeen: seen.UTC(),
	}
}

// Sessions with a request in flight were last seen as it was sent, as the
// stream has it. The frames draw 9c2e's card, so it says where auto would send
// it.
func routedSessions(now time.Time) []status.Session {
	at := func(hour, minute, second int) time.Time { return clockAt(now, 0, hour, minute, second) }
	return []status.Session{
		{ID: idD28C, Assignments: []status.Assignment{
			assigned(opus, "side", "~/Code/switchboard", reasonCapped, at(14, 31, 13), ago(now, sentD28C), status.Asking),
			assigned(haikuShort, "side", "~/Code/switchboard", status.ReasonNew, at(14, 31, 44), at(14, 31, 44), ""),
		}},
		{ID: idC61B, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/mobile", status.ReasonNew, at(14, 41, 11), ago(now, sentC61B), status.Answering)}},
		{ID: id41E0, Assignments: []status.Assignment{assigned(sonnet, "personal", "~/Code/docs", status.ReasonNew, at(12, 47, 12), ago(now, sent41E0), status.Answering)}},
		{ID: id7F3A, Assignments: []status.Assignment{assigned(sonnet, "side", "~/Code/api", reasonCapped, at(14, 31, 20), ago(now, time.Minute), "")}},
		{ID: idDB8A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/infra", reasonCapped, at(14, 31, 40), ago(now, 4*time.Minute), "")}},
		{ID: id9C2E, Assignments: []status.Assignment{keptWhereItRuns(assigned(opus, "personal", "~/Code/website", status.ReasonNew, at(11, 55, 31), at(14, 33, 7), ""))}},
	}
}

func keptWhereItRuns(a status.Assignment) status.Assignment {
	a.Auto = a.Account
	return a
}

func routedPastPersonalsLimit(now time.Time) []status.Session {
	limited := clockAt(now, 0, 14, 12, 0)
	sessions := routedSessions(now)
	for _, s := range sessions {
		for i, a := range s.Assignments {
			if a.Account == "personal" {
				s.Assignments[i] = assigned(a.Model, "side", a.Dir, reasonLimited, limited, a.LastSeen, a.InFlight)
			}
		}
	}
	return sessions
}

func listedSessions(now time.Time) []status.Session {
	at := func(hour, minute, second int) time.Time { return clockAt(now, 0, hour, minute, second) }
	return []status.Session{
		{ID: idD28C, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/switchboard", reasonCapped, at(14, 31, 13), at(14, 42, 0), status.Asking)}},
		{ID: id7F3A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/api", reasonCapped, at(14, 31, 20), at(14, 42, 1), status.Answering)}},
		{ID: idC61B, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/mobile", status.ReasonNew, at(14, 41, 11), at(14, 41, 53), status.Answering)}},
		{ID: id41E0, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/docs", status.ReasonNew, at(12, 47, 12), at(14, 41, 29), "")}},
		{ID: idDB8A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/infra", reasonCapped, at(14, 31, 40), at(14, 40, 59), "")}},
		{ID: id9C2E, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/website", status.ReasonNew, at(11, 55, 31), at(14, 33, 7), "")}},
	}
}

func routedAtTheLimit(now time.Time) []status.Session {
	at := func(hour, minute, second int) time.Time { return clockAt(now, 0, hour, minute, second) }
	return []status.Session{
		{ID: id41E0, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/docs", status.ReasonNew, at(12, 47, 12), now, status.Asking)}},
		{ID: idC61B, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/mobile", status.ReasonNew, at(14, 41, 11), now, status.Answering)}},
		{ID: idD28C, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/switchboard", reasonCapped, at(14, 31, 13), at(16, 5, 36), "")}},
		{ID: idDB8A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/infra", reasonCapped, at(14, 31, 40), at(16, 4, 55), "")}},
		{ID: id7F3A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/api", reasonCapped, at(14, 31, 20), at(16, 3, 12), "")}},
		{ID: id9C2E, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/website", status.ReasonNew, at(11, 55, 31), at(15, 52, 30), "")}},
	}
}

func routedAfterTheLimit(now time.Time) []status.Session {
	sessions := routedAtTheLimit(now.Add(-time.Second))
	moved := assigned(opus, "side", "~/Code/docs", reasonLimited, now, now, status.Asking)
	sessions[0] = status.Session{ID: id41E0, Assignments: []status.Assignment{moved}}
	sessions[1].Assignments[0].LastSeen = now.UTC()
	return sessions
}

func resumedRouted(now time.Time) status.Session {
	since := clockAt(now, 0, 9, 12, 0)
	return status.Session{ID: idF41A, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/api", rescoredF41A, since, now, status.Answering)}}
}

func routedResumed(now time.Time) []status.Session {
	sessions := routedSessions(now)
	i := slices.IndexFunc(sessions, func(s status.Session) bool { return s.ID == id9C2E })
	sessions[i] = resumedRouted(now)
	return sessions
}
