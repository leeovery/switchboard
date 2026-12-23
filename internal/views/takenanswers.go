package views

import (
	"slices"
	"unique"

	"github.com/leeovery/switchboard/internal/ledger"
)

// Each line is reduced to its answer as it's taken, never held, so a busy day's read stays small.
type takenAnswers map[string]*dayAnswers

type dayAnswers struct {
	answers  []answered
	sessions []unique.Handle[string]
	pools    []unique.Handle[string]
}

func (t takenAnswers) take(date string, l ledger.Line) {
	if !isAnswer(&l) {
		return
	}
	d := t[date]
	if d == nil {
		d = &dayAnswers{}
		t[date] = d
	}
	d.answers = append(d.answers, answerOf(&l, false))
	d.sessions = append(d.sessions, unique.Make(l.Session))
	d.pools = append(d.pools, unique.Make(l.Pool))
}

// In one pool, each answer goes to the session RoutedIn's Owner gives, as a pool's read does. A nil
// in is every pool's.
func (t takenAnswers) in(in ledger.RoutedIn) takenAnswers {
	if in == nil {
		return t
	}
	owned := make(takenAnswers, len(t))
	for date, d := range t {
		sessions := make([]unique.Handle[string], len(d.sessions))
		for i, session := range d.sessions {
			sessions[i] = unique.Make(in.Owner(d.pools[i].Value(), session.Value()))
		}
		owned[date] = &dayAnswers{answers: d.answers, sessions: sessions, pools: d.pools}
	}
	return owned
}

// Days up to after, the base's day, are skipped, as the points took them in when sealed. "" takes
// every day.
func (t takenAnswers) of(id, after string) map[string][]answered {
	session := unique.Make(id)
	answers := make(map[string][]answered, len(t))
	for date, d := range t {
		if date > after {
			answers[date] = d.of(session)
		}
	}
	return answers
}

// With none of its own, the day's slice is shared, as nothing changes a given answer in place.
func (d *dayAnswers) of(session unique.Handle[string]) []answered {
	first := slices.Index(d.sessions, session)
	if first < 0 {
		return d.answers
	}
	own := slices.Clone(d.answers)
	for i := first; i < len(own); i++ {
		if d.sessions[i] == session {
			own[i].ours = true
			own[i].sum = own[i].summed()
		}
	}
	return own
}
