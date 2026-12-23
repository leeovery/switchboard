package capture

import (
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

const idB3E9 = "b3e94c07-6a1d-4f82-9e5b-0c7d2a8f6e31"

// scenarios are the README's demos. Each one's keys are its tape in demo/,
// timed against the cues. The themes, runway-week, phone and help tapes press
// theirs over routing's.
func scenarios() []Scenario {
	all := []Scenario{
		{Name: "routing", Size: wide(37), world: accountWorlds.auto, cues: routingCues},
		{Name: "dashboard", Size: wide(37), world: accountWorlds.busyOnWork, cues: dashboardCues},
		{Name: "repatch", Size: wide(37), world: accountWorlds.beforeTheLimit, from: repatchFrom, cues: repatchCues},
	}
	for i := range all {
		all[i].worlds, all[i].theme = worldsNow, framesTheme()
	}
	return all
}

// Cue times are set against demo/routing.tape: p at 9, space at 10.5, m at 12,
// enter at 14.5, hide at 27. 41e0's request at 17 and 9c2e's at 21 show the
// move. 9c2e asks clear of the look at 20, which a cue on it would race.
var routingCues = []cue{
	asks(1.2, idDB8A, opus, brief),
	starts(2.5, idB3E9, opus, "~/Code/cli", long),
	asks(3.4, idC61B, opus, brief),
	asks(4, id41E0, sonnet, brief),
	asks(4.6, id7F3A, sonnet, steady),
	asks(5.8, idD28C, opus, brief),
	asks(6.2, id9C2E, opus, brief),
	asks(7, idDB8A, opus, steady),
	asks(8, id41E0, sonnet, steady),
	asks(8.4, idB3E9, opus, brief),
	asks(9.6, idC61B, opus, steady),
	asks(10.2, id9C2E, opus, brief),
	asks(11, id7F3A, sonnet, brief),
	asks(12, id41E0, sonnet, brief),
	asks(12.6, idD28C, opus, steady),
	asks(14, id9C2E, opus, brief),
	asks(14.2, idDB8A, opus, brief),
	asks(15.6, idB3E9, opus, steady),
	asks(17, id41E0, sonnet, steady),
	asks(17.4, idC61B, opus, brief),
	asks(18.8, id7F3A, sonnet, brief),
	asks(21, id9C2E, opus, steady),
	asks(21.2, idD28C, opus, brief),
	asks(22.5, idDB8A, opus, steady),
	asks(23.8, idB3E9, opus, brief),
	asks(24.6, id41E0, sonnet, brief),
	asks(25.2, idC61B, opus, brief),
}

// busyOnWork has today's lines on work, so the trace and costs are drawn from
// the start.
func (a accountWorlds) busyOnWork() accountWorld {
	return a.kept("busyOnWork", func() accountWorld {
		w := a.aloneOnWork()
		w.events, w.lines = a.oneLately().events, onWorkLines
		return w
	})
}

func onWorkLines(now time.Time) []ledger.Line {
	lines := sessionsLines(now)
	for i := range lines {
		l := &lines[i]
		l.Account, l.From, l.Tried, l.Attempts = "work", "", nil, 1
		if l.Reason != status.ReasonNew && l.Reason != status.ReasonUnsessioned {
			l.Reason = status.ReasonSticky
		}
	}
	return lines
}

// Each of work's five sessions asks once its last request is answered.
// demo/dashboard.tape shift-tabs twice from 6, to Graphs, and at 11.3 to
// Runway.
var dashboardCues = []cue{
	asks(0.6, id41E0, opus, long),
	asks(1.6, id9C2E, opus, long),
	asks(2.6, idC61B, opus, long),
	asks(3.6, id7F3A, opus, long),
	asks(4.6, idD28C, opus, long),
	asks(5.8, id41E0, opus, long),
	asks(6.8, id9C2E, opus, long),
	asks(7.8, idC61B, opus, long),
	asks(8.8, id7F3A, opus, long),
	asks(9.8, idD28C, opus, long),
	asks(11, id41E0, opus, long),
	asks(12, id9C2E, opus, long),
	asks(13, idC61B, opus, long),
	asks(14.2, id7F3A, opus, steady),
	asks(15.2, idD28C, opus, steady),
	asks(16.4, id41E0, opus, steady),
	asks(17.6, id9C2E, opus, steady),
	asks(18.8, idC61B, opus, steady),
}

// The repatch scenario starts at 16:05:26, 15s before personal reaches its
// limit.
const (
	repatchLead = 15 * time.Second
	repatchFrom = refusedAfter - repatchLead
)

func (a accountWorlds) beforeTheLimit() accountWorld {
	return a.kept("beforeTheLimit", func() accountWorld {
		now, refused := a.now.Add(repatchFrom), ago(a.now.Add(refusedAfter), refusedFor)
		accounts := firstAccounts(3)
		return accountWorld{
			accounts: accounts, history: a.today().towardTheLimit(refused).history(accounts).before(now), sessions: autoSessions,
			best: framesChoice, routed: routedBeforeTheLimit, events: autoEvents(a.now), traffic: true, fresh: true,
		}
	})
}

func routedBeforeTheLimit(now time.Time) []status.Session {
	at := func(hour, minute, second int) time.Time { return clockAt(now, 0, hour, minute, second) }
	return []status.Session{
		{ID: idD28C, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/switchboard", reasonCapped, at(14, 31, 13), at(16, 5, 12), "")}},
		{ID: idDB8A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/infra", reasonCapped, at(14, 31, 40), at(16, 4, 55), "")}},
		{ID: id41E0, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/docs", status.ReasonNew, at(12, 47, 12), at(16, 4, 48), "")}},
		{ID: idC61B, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/mobile", status.ReasonNew, at(14, 41, 11), at(16, 4, 40), "")}},
		{ID: id7F3A, Assignments: []status.Assignment{assigned(opus, "side", "~/Code/api", reasonCapped, at(14, 31, 20), at(16, 3, 12), "")}},
		{ID: id9C2E, Assignments: []status.Assignment{assigned(opus, "personal", "~/Code/website", status.ReasonNew, at(11, 55, 31), at(15, 52, 30), "")}},
	}
}

// Timed against demo/repatch.tape, shown from 2 to 27: 41e0 reaches the limit
// at 14.5, and 9c2e asks at 21, after the look by 20 has hung 41e0's old cord.
var repatchCues = []cue{
	asks(1, idDB8A, opus, brief),
	asks(3, id7F3A, opus, brief),
	asks(4, idC61B, opus, lengthy),
	asks(7, idD28C, opus, brief),
	asks(9.5, idDB8A, opus, steady),
	asks(12, id7F3A, opus, brief),
	reaches(14.5, id41E0, opus, steady),
	asks(17, idD28C, opus, brief),
	asks(19, idDB8A, opus, brief),
	asks(21, id9C2E, opus, steady),
	asks(22.5, id7F3A, opus, steady),
	asks(23.5, idC61B, opus, brief),
}
