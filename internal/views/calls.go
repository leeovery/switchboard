package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/status"
)

// Call is a session's row on an account in Sessions' Switchboard.
type Call struct {
	Running
	// "" if neither the router nor the lines name one.
	Dir string
	// From is "" unless the named model's latest move brought it here.
	From string
}

func CallsOf(m status.Moment, live ListLive, sessions HeldSessions) []Call {
	held := sessions.at(m.Now)
	by := newLister(live.Running, live.Unlisted, live.Stream, live.Projects, m.Now)
	running := runningOf(m, by, held)
	calls := make([]Call, len(running))
	for i, r := range running {
		story := held.storyOf(r.Session)
		calls[i] = Call{Running: r, Dir: by.dir(r.Session, story), From: from(r, story, live.Stream.Moves)}
	}
	return calls
}

func from(r Running, s *story, moves []Moved) string {
	model := r.Model
	lined := s.latestMove(model)
	for _, m := range slices.Backward(moves) {
		if m.Session != r.Session || m.Model != model {
			continue
		}
		if lined == nil || !m.At.Before(lined.at) {
			return movedFrom(m.From, m.To, r.Account)
		}
		break
	}
	if lined == nil || !s.day.Holds(lined.at) {
		return ""
	}
	return movedFrom(lined.from, lined.to, r.Account)
}

func movedFrom(from, to, account string) string {
	if to != account {
		return ""
	}
	return from
}
