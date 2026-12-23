package capture

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
)

// Friday 25 September, six days before the frames' moment.
func verifiedFrom(now time.Time) time.Time {
	return dayStart(now, today-6)
}

// As the router's refusedFor.
const refusalHolds = 10 * time.Minute

// unreported is when each account's answers stopped carrying a 5-hour window,
// as a verified Ultra account's do.
type unreported map[string]time.Time

func (u unreported) retired(id string, at time.Time) bool {
	from, ok := u[id]
	return ok && !at.Before(from)
}

func (u unreported) history(h history) history {
	return slices.DeleteFunc(slices.Clone(h), func(r readings.Reading) bool {
		return r.Key == sessionKey && u.retired(r.Account, r.At)
	})
}

// As the router forgets a window it retires.
func (u unreported) forgotten(id string, h history, at time.Time) history {
	if !u.retired(id, at) {
		return h
	}
	return slices.DeleteFunc(slices.Clone(h), func(r readings.Reading) bool { return r.Key == sessionKey })
}

func (u unreported) events(told []status.Event, written []ledger.Line) []status.Event {
	var kept []status.Event
	for _, e := range told {
		e.Reason = u.reason(e.Reason, e.At)
		if !u.retired(e.Account, e.At) || !slices.Contains(e.Windows, sessionKey) {
			kept = append(kept, e)
			continue
		}
		if e.Kind == status.EventCap || e.Kind == status.EventLimit {
			kept = append(kept, refusedInstead(e, written))
		}
	}
	return kept
}

func refusedInstead(e status.Event, written []ledger.Line) status.Event {
	at := e.At
	refused := ledger.Tried{Account: e.Account, Why: status.WhyRefused}
	if i := slices.IndexFunc(written, func(l ledger.Line) bool { return !l.At.Before(e.At) && slices.Contains(l.Tried, refused) }); i >= 0 {
		at = written[i].At
	}
	return status.Event{
		Kind: status.EventRefused, At: at, Account: e.Account, Until: at.Add(refusalHolds), Status: http.StatusUnauthorized,
		Count: e.Count, To: e.To,
	}
}

// Every cap and limit the worlds tell of is on the 5-hour, so a move at a
// reserve or limit becomes one off a refused token.
func (u unreported) reason(reason string, at time.Time) string {
	off, ok := strings.CutPrefix(reason, status.ReasonMovedOff)
	if !ok {
		return reason
	}
	for id := range u {
		if !u.retired(id, at) {
			continue
		}
		if why, ok := strings.CutPrefix(off, id+" "); ok && (why == status.WhyReserve || why == status.WhyLimit) {
			return status.ReasonMovedOff + id + " " + status.WhyRefused
		}
	}
	return reason
}

// The first move off such an account is the request the upstream refused, tried
// there first. Those after it, while the router holds the account, don't try
// it.
func (u unreported) lines(lines []ledger.Line) []ledger.Line {
	held := make(map[string]time.Time)
	for i, l := range lines {
		if u.retired(l.Account, l.At) {
			lines[i].Limits = withoutFiveHour(l.Limits)
		}
		if lines[i].Reason = u.reason(l.Reason, l.At); lines[i].Reason == l.Reason {
			continue
		}
		tried := slices.DeleteFunc(slices.Clone(l.Tried), func(t ledger.Tried) bool { return t.Account == l.From })
		if until, ok := held[l.From]; !ok || !l.At.Before(until) {
			tried, held[l.From] = slices.Insert(tried, 0, ledger.Tried{Account: l.From, Why: status.WhyRefused}), l.At.Add(refusalHolds)
		}
		lines[i].Tried, lines[i].Attempts = tried, len(tried)+1
	}
	return lines
}

// The anthropic-ratelimit-unified-* headers, as a line keeps them.
func withoutFiveHour(limits map[string]string) map[string]string {
	if limits == nil {
		return nil
	}
	kept := maps.Clone(limits)
	maps.DeleteFunc(kept, func(name, _ string) bool { return strings.HasPrefix(name, fiveHourKey+"-") })
	return kept
}

func (u unreported) routed(sessions []status.Session) []status.Session {
	for _, s := range sessions {
		for i, a := range s.Assignments {
			s.Assignments[i].Reason = u.reason(a.Reason, a.AssignedAt)
		}
	}
	return sessions
}

// verified is the auto world with the accounts given verified Ultra, and the
// rest on Max. From verifiedFrom nothing holds their 5-hour windows, and each
// cap or limit on one is told as their token refused.
func (a accountWorlds) verified(name string, ids ...string) accountWorld {
	return a.kept(name, func() accountWorld {
		u := make(unreported, len(ids))
		for _, id := range ids {
			u[id] = verifiedFrom(a.now)
		}
		w := a.autoOf(a.today().three(true))
		written := u.lines(sessionsLines(a.now))
		w.unreported, w.history = u, u.history(w.history)
		w.events, w.ownEvents = ofTheRun(u.events(happenings{a.now}.auto(), written)), true
		w.routed = func(now time.Time) []status.Session { return u.routed(routedSessions(now)) }
		w.lines = func(time.Time) []ledger.Line { return slices.Clone(written) }
		for i, acct := range w.accounts {
			w.accounts[i].Plan = config.PlanMax
			if _, ok := u[acct.ID]; ok {
				w.accounts[i].Plan = config.PlanUltra
			}
		}
		return w
	})
}

// ultra has work's cap at 14:31:03 told as its token refused, met by d28c's
// request at 14:31:13, till 14:41:13.
func (a accountWorlds) ultra() accountWorld {
	return a.verified("ultra", three...)
}

func (a accountWorlds) mixed() accountWorld {
	return a.verified("mixed", "work", "personal")
}
