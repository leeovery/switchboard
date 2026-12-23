package capture

import (
	"net/http"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	id9C2E = "9c2e47b1-0d5a-4e83-b6f2-8a1c3e9d0f57"
	id2B6D = "2b6d8e03-a4c7-4f19-9d2b-6e05c1a8f374"
	idA8F1 = "a8f1c5d9-3b72-4e06-8f4a-d17b2e9c6a05"
	idE0C4 = "e0c4a917-6f2b-4d58-a3e1-0b9d7c4f2e68"
	id3D7A = "3d7a2c6e-8b14-4f90-b7d3-5e2a9f0c1b46"
	id5B19 = "5b19f0a4-c3d8-4e27-9a6b-1f8e4d2c7a03"
	idB9C4 = "b9c4d2a7-5e18-4f63-a0b9-e7c3f1d8256a"
	idF41A = "f41a8c3e-2b97-4d05-9e6a-0f4d1b7c8e29"
)

func clockAt(now time.Time, days, hour, minute, second int) time.Time {
	y, m, d := now.Date()
	return clockOn(time.Date(y, m, d+days, 0, 0, 0, 0, time.UTC), hour, minute, second, now.Location())
}

const workReserve = 0.05

// The router tells of a session's start as its first successful answer comes.
const startedAfter = 700 * time.Millisecond

// routerRun is when the router that tells the frames' events started.
func routerRun(now time.Time) time.Time {
	return clockAt(now, -1, 16, 50, 0)
}

const (
	reasonCapped  = status.ReasonMovedOff + "work " + status.WhyReserve
	reasonLimited = status.ReasonMovedOff + "personal " + status.WhyLimit
	reasonRefused = status.ReasonMovedOff + "work " + status.WhyRefused
	reasonLapsed  = status.ReasonMovedOff + "personal " + status.WhySubscriptionEnded
)

func rescoredUnderPressure(idle time.Duration, account string) string {
	return status.PassingOver(status.Rescored(idle), account)
}

// The run's first limit is personal's of yesterday.
const todaysLimit = personalLimit + 1

const eventsKept = 50

// The week gone's events are the router run before's.
func lastRun(now time.Time) time.Time {
	return clockAt(now, -6, 9, 0, 0)
}

func routerEvents(now time.Time) []events.Line {
	return slices.Concat(loggedBy(lastRun(now), ofTheRun(happenings{now}.weekGone())), logged(autoEvents(now), now))
}

func logged(told []status.Event, now time.Time) []events.Line {
	return loggedBy(routerRun(now), told)
}

func loggedBy(run time.Time, told []status.Event) []events.Line {
	lines := make([]events.Line, len(told))
	for i, e := range told {
		lines[i] = events.Line{Event: e, Run: run}
	}
	return lines
}

func autoEvents(now time.Time) []status.Event {
	return ofTheRun(happenings{now}.auto())
}

func ofTheRun(happened []status.Event) []status.Event {
	told := slices.Clone(happened)
	slices.SortStableFunc(told, func(a, b status.Event) int { return a.At.Compare(b.At) })
	for i := range told {
		told[i].ID = i + 1
		if told[i].ForcedBy == forced {
			told[i] = countedIn(told[i], told[:i])
		}
	}
	return told
}

func countedIn(move status.Event, before []status.Event) status.Event {
	move.ForcedBy = 0
	for _, by := range slices.Backward(before) {
		if !forces(by.Kind) || by.Account != move.From {
			continue
		}
		move.ForcedBy = by.ID
		if by.Kind == status.EventLimit {
			move.Limit = by.ID
		}
		break
	}
	return move
}

func forces(kind string) bool {
	return kind == status.EventCap || kind == status.EventLimit || kind == status.EventRefused || kind == status.EventHeld
}

// told is oldest first; what's returned is newest first.
func toldAt(told []status.Event, at time.Time) []status.Event {
	var given []status.Event
	for _, e := range slices.Backward(told) {
		if len(given) == eventsKept {
			break
		}
		if !e.At.After(at) {
			given = append(given, e)
		}
	}
	return given
}

// happenings' events are unnumbered, and forced moves uncounted, till ofTheRun.
type happenings struct {
	now time.Time
}

func (h happenings) at(days, hour, minute, second int) time.Time {
	return clockAt(h.now, days, hour, minute, second)
}

func (h happenings) today(hour, minute, second int) time.Time {
	return h.at(0, hour, minute, second)
}

func (h happenings) started(at time.Time, session, account, reason string) status.Event {
	return status.Event{
		Kind: status.EventStarted, At: at.Add(startedAfter), Account: account, Session: session, Model: opus, Dir: dirOf(session), Project: dirOf(session),
		Reason: reason,
	}
}

func dirOf(id string) string {
	if id == id9C2E {
		return quietDir
	}
	for _, s := range trafficSessions {
		if s.id == id {
			return s.dir
		}
	}
	return ""
}

func (h happenings) primed(at time.Time, account string, resets time.Time) status.Event {
	return status.Event{Kind: status.EventPrimed, At: at, Account: account, Windows: []string{fiveHourKey}, Until: resets}
}

func (h happenings) moved(at time.Time, session, from, to, reason string) status.Event {
	return status.Event{
		Kind: status.EventMoved, At: at, Session: session, Model: opus, Dir: dirOf(session), Project: dirOf(session), From: from, To: to,
		Reason: reason,
	}
}

func (h happenings) forcedOff(at time.Time, session, from, to, reason string) status.Event {
	e := h.moved(at, session, from, to, reason)
	e.ForcedBy = forced
	return e
}

func (h happenings) pinned(at time.Time, accounts ...string) status.Event {
	return status.Event{Kind: status.EventPin, At: at, Account: accounts[0], Accounts: accounts, By: "dashboard"}
}

func (h happenings) yesterday() []status.Event {
	return []status.Event{
		h.started(h.at(-1, 16, 55, 20), id8A2C, "personal", status.ReasonNew),
		{Kind: status.EventRoom, At: h.at(-1, 17, 10, 0), Account: "work", Windows: []string{fiveHourKey}},
		{Kind: status.EventPin, At: h.at(-1, 17, 20, 15), Account: "personal", Accounts: []string{"personal"}, By: "cli"},
		{Kind: status.EventAuto, At: h.at(-1, 18, 2, 40), Accounts: []string{"personal"}, By: "dashboard"},
		{Kind: status.EventLimit, At: h.at(-1, 19, 12, 40), Account: "personal", Windows: []string{fiveHourKey}, Until: h.at(-1, 23, 58, 0), Count: 1,
			To: "side", Limit: personalLimit},
		h.forcedOff(h.at(-1, 19, 12, 52), id8A2C, "personal", "side", reasonLimited),
		h.started(h.at(-1, 23, 47, 30), id5E7D, "side", status.ReasonNew),
		{Kind: status.EventRoom, At: h.at(-1, 23, 58, 40), Account: "personal", Windows: []string{fiveHourKey}},
	}
}

func (h happenings) morning(personalPrimed status.Event) []status.Event {
	return []status.Event{
		h.primed(h.today(7, 5, 12), "work", h.today(12, 5, 0)),
		h.started(h.today(7, 58, 30), id2B6D, "work", status.ReasonNew),
		h.started(h.today(8, 31, 2), idA8F1, "side", status.ReasonNew),
		h.primed(h.today(8, 47, 0), "side", h.today(13, 47, 0)),
		h.started(h.today(9, 12, 40), idE0C4, "work", status.ReasonNew),
		h.started(h.today(9, 40, 5), id3D7A, "work", status.ReasonNew),
		h.started(h.today(10, 2, 18), id5B19, "personal", status.ReasonNew),
		personalPrimed,
		h.started(h.today(11, 55, 31), id9C2E, "personal", status.ReasonNew),
		h.started(h.today(12, 2, 10), idD28C, "work", status.ReasonNew),
		h.primed(h.today(12, 10, 0), "work", h.today(17, 10, 0)),
		h.started(h.today(12, 47, 12), id41E0, "personal", status.ReasonNew),
		h.moved(h.today(13, 22, 40), idDB8A, "personal", "work", rescoredUnderPressure(21*time.Hour+15*time.Minute, "personal")),
		h.primed(h.today(13, 50, 0), "side", h.today(18, 50, 0)),
	}
}

func (h happenings) personalPrimed() status.Event {
	return h.primed(h.today(11, 30, 2), "personal", h.today(16, 30, 0))
}

func (h happenings) personalPrimedToItsLimit() status.Event {
	return h.primed(h.today(10, 54, 0), "personal", h.today(15, 54, 0))
}

func (h happenings) personalsLimit() []status.Event {
	at := h.today(14, 12, 0)
	return []status.Event{
		{Kind: status.EventLimit, At: at, Account: "personal", Windows: []string{fiveHourKey}, Until: h.today(15, 54, 0), Count: 2, To: "side",
			Limit: todaysLimit},
		h.forcedOff(at, id41E0, "personal", "side", reasonLimited),
		h.forcedOff(at, id9C2E, "personal", "side", reasonLimited),
	}
}

func (h happenings) worksCap() []status.Event {
	return []status.Event{
		{Kind: status.EventCap, At: h.today(14, 31, 3), Account: "work", Windows: []string{fiveHourKey}, Until: h.today(17, 10, 0),
			Reserve: workReserve, Count: 3, To: "side"},
		h.forcedOff(h.today(14, 31, 13), idD28C, "work", "side", reasonCapped),
		h.forcedOff(h.today(14, 31, 20), id7F3A, "work", "side", reasonCapped),
		h.forcedOff(h.today(14, 31, 40), idDB8A, "work", "side", reasonCapped),
	}
}

var forcedWhy = map[string]string{status.EventCap: status.WhyReserve, status.EventLimit: status.WhyLimit, status.EventRefused: status.WhyRefused}

func (h happenings) forcing(e status.Event, to string, sessions ...string) []status.Event {
	e.Count, e.To = len(sessions), to
	told := []status.Event{e}
	for i, s := range sessions {
		at := e.At.Add(time.Duration(i+1) * 10 * time.Second)
		told = append(told, h.forcedOff(at, s, e.Account, to, status.ReasonMovedOff+e.Account+" "+forcedWhy[e.Kind]))
	}
	return told
}

// weekGone's pressures are all the 5-hour's, the only window the router tells
// pressure of. Each hold lifts before Runway's lanes begin, a day before now,
// but work's yesterday, which is as the readings have it.
func (h happenings) weekGone() []status.Event {
	week, fiveHour := []string{weekKey}, []string{fiveHourKey}
	at := func(days, hour, minute int) time.Time { return h.at(days, hour, minute, 0) }
	held := func(kind string, from time.Time, account string, windows []string, until time.Time) status.Event {
		return status.Event{Kind: kind, At: from, Account: account, Windows: windows, Until: until}
	}
	capped := func(from, until time.Time) status.Event {
		e := held(status.EventCap, from, "work", fiveHour, until)
		e.Reserve = workReserve
		return e
	}
	room := func(from time.Time, account string, windows []string) status.Event {
		return status.Event{Kind: status.EventRoom, At: from, Account: account, Windows: windows}
	}
	pressure := func(from time.Time, account string, until time.Time) status.Event {
		return status.Event{Kind: status.EventPressure, At: from, Account: account, Windows: fiveHour, Until: until}
	}
	moved := func(e status.Event, to string, n int) []status.Event {
		return h.forcing(e, to, sessionIDs(e.At.Format(time.DateTime), e.Account, n)...)
	}
	return slices.Concat(
		[]status.Event{pressure(at(-5, 19, 40), "personal", at(-5, 23, 10))},
		moved(held(status.EventLimit, at(-5, 23, 12), "personal", week, at(-4, 2, 0)), "side", 2),
		[]status.Event{room(at(-4, 2, 0), "personal", week), pressure(at(-4, 11, 10), "side", at(-4, 15, 30))},
		moved(held(status.EventLimit, at(-4, 15, 26), "side", week, at(-3, 10, 0)), "work", 2),
		[]status.Event{room(at(-3, 10, 0), "side", week)},
		moved(status.Event{Kind: status.EventRefused, At: at(-3, 14, 5), Account: "work", Status: 401}, "personal", 1),
		moved(capped(at(-3, 16, 48), at(-3, 17, 35)), "personal", 2),
		[]status.Event{room(at(-3, 17, 35), "work", fiveHour)},
		moved(held(status.EventLimit, at(-3, 22, 18), "personal", fiveHour, at(-3, 23, 40)), "side", 2),
		[]status.Event{room(at(-3, 23, 40), "personal", fiveHour)},
		moved(held(status.EventLimit, at(-2, 10, 31), "side", fiveHour, at(-2, 11, 45)), "work", 3),
		[]status.Event{room(at(-2, 11, 45), "side", fiveHour)},
		moved(held(status.EventLimit, at(-2, 16, 2), "personal", fiveHour, at(-2, 18, 20)), "work", 1),
		[]status.Event{room(at(-2, 18, 20), "personal", fiveHour)},
		moved(capped(at(-2, 21, 15), at(-2, 22, 50)), "personal", 2),
		[]status.Event{room(at(-2, 22, 50), "work", fiveHour)},
		moved(held(status.EventLimit, at(-1, 8, 40), "side", fiveHour, at(-1, 10, 5)), "personal", 2),
		[]status.Event{room(at(-1, 10, 5), "side", fiveHour)},
		h.b9c4Capped(capped(at(-1, 14, 58), at(-1, 17, 10))),
		[]status.Event{held(status.EventLimit, at(-1, 15, 2), "work", fiveHour, at(-1, 17, 10))},
	)
}

func (h happenings) b9c4Capped(e status.Event) []status.Event {
	e.Count, e.To = 1, "side"
	lines := endedPlan(h.now).lines()
	moved := lines[slices.IndexFunc(lines, func(l ledger.Line) bool { return l.From != "" })]
	return []status.Event{e, h.forcedOff(moved.At, idB9C4, "work", "side", reasonCapped)}
}

func (h happenings) pressures() []status.Event {
	return []status.Event{
		{Kind: status.EventPressure, At: h.at(-1, 21, 40, 0), Account: "side", Windows: []string{fiveHourKey}, Until: h.at(-1, 23, 50, 0)},
		{Kind: status.EventPressure, At: h.today(13, 4, 0), Account: "personal", Windows: []string{fiveHourKey}, Until: h.today(13, 50, 0)},
	}
}

func (h happenings) auto() []status.Event {
	return slices.Concat(
		h.yesterday(), h.morning(h.personalPrimed()), h.pressures(),
		[]status.Event{h.started(h.today(14, 12, 30), id7F3A, "work", status.ReasonNew)},
		h.worksCap(),
		[]status.Event{h.started(h.today(14, 41, 11), idC61B, "side", status.ReasonNew)},
	)
}

// pinnedToPersonal has work's cap move its sessions to side, as the frame does,
// though a router would send them to personal, the pinned account.
func (h happenings) pinnedToPersonal() []status.Event {
	return slices.Concat(
		h.yesterday(), h.morning(h.personalPrimed()),
		[]status.Event{h.started(h.today(13, 55, 30), id7F3A, "work", status.ReasonNew), h.pinned(h.today(14, 2, 0), "personal")},
		h.worksCap(),
		[]status.Event{h.started(h.today(14, 41, 11), idC61B, "personal", status.ReasonGlobalPin)},
	)
}

func (h happenings) atPersonalsLimit() []status.Event {
	return slices.Concat(
		h.yesterday(), h.morning(h.personalPrimedToItsLimit()), h.personalsLimit(),
		[]status.Event{h.started(h.today(14, 12, 30), id7F3A, "work", status.ReasonNew)},
		h.worksCap(),
		[]status.Event{h.started(h.today(14, 41, 11), idC61B, "side", status.ReasonNew)},
	)
}

func (h happenings) lapsed(refusal status.Refusal) []status.Event {
	refused, lapsed, lifted := h.today(14, 20, 0), h.today(13, 41, 0), h.today(8, 24, 30)
	return slices.Concat(
		h.yesterday(), h.morning(h.personalPrimed()),
		[]status.Event{
			{Kind: status.EventHeld, At: h.today(8, 5, 0), Account: "side", Reason: prose.TokenRefused, Status: http.StatusUnauthorized, Until: lifted},
			{Kind: status.EventRoom, At: lifted, Account: "side", Reason: prose.TokenRefused},
			{Kind: status.EventHeld, At: lapsed, Account: "personal", Reason: prose.SubscriptionLapsed, Status: http.StatusForbidden, Count: 2, To: "side"},
			h.forcedOff(h.today(13, 41, 12), id41E0, "personal", "side", reasonLapsed),
			h.forcedOff(h.today(13, 42, 30), id9C2E, "personal", "side", reasonLapsed),
			{Kind: status.EventRefused, At: refused, Account: "work", Until: refusal.Until, Status: refusal.Status, Count: 2, To: "side"},
			h.forcedOff(refused, idD28C, "work", "side", reasonRefused),
			h.forcedOff(h.today(14, 20, 41), idDB8A, "work", "side", reasonRefused),
			h.started(h.today(14, 41, 11), idC61B, "side", status.ReasonNew),
		},
	)
}

// badHour starts 7f3a before personal's limit, and tells nothing of work's cap
// at 14:15, as the frame's LATELY has it.
func (h happenings) badHour(refusal status.Refusal) []status.Event {
	refused := h.today(14, 20, 0)
	return slices.Concat(
		h.yesterday(), h.morning(h.personalPrimedToItsLimit()),
		[]status.Event{
			h.pinned(h.today(13, 40, 0), "personal", "side"),
			h.started(h.today(13, 55, 30), id7F3A, "side", status.ReasonGlobalPin),
		},
		h.personalsLimit(),
		[]status.Event{
			{Kind: status.EventRefused, At: refused, Account: "work", Until: refusal.Until, Status: refusal.Status, Count: 2, To: "side"},
			h.forcedOff(refused, idD28C, "work", "side", reasonRefused),
			h.forcedOff(h.today(14, 20, 41), idDB8A, "work", "side", reasonRefused),
			h.started(h.today(14, 41, 11), idC61B, "side", status.ReasonGlobalPin),
		},
	)
}
