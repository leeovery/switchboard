package views_test

import (
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var zone = time.FixedZone("UTC+1", 60*60)

func at(hour, minute int) time.Time {
	return time.Date(2026, 10, 7, hour, minute, 0, 0, zone)
}

func rowLine(telling *views.Telling, e status.Event, now time.Time) views.EventLine {
	return telling.Row(events.Held{Event: e}, now).EventLine
}

func windowNames(key string) string {
	return map[string]string{"5h": "5-hour", "7d": "Week", "7d_oi": "Fable week", "1d_odd": "Odd\x1bday"}[key]
}

func TestEachKindOfEventIsToldInTheLogsWords(t *testing.T) {
	now := at(16, 0)
	tests := []struct {
		name                string
		event               status.Event
		kind, account, what string
	}{
		{name: "a session started", event: status.Event{Kind: status.EventStarted, Account: "work", Session: "s1", Reason: status.ReasonNew},
			kind: "started", account: "work"},
		{name: "a session moved off an account at its cap", event: status.Event{Kind: status.EventMoved, From: "work", To: "side", Reason: "moved: work is at its reserve"},
			kind: "moved", account: "work → side", what: "work reached its cap"},
		{name: "a session moved off an account at its limit", event: status.Event{Kind: status.EventMoved, From: "personal", To: "side", Reason: "moved: personal hit its limit"},
			kind: "moved", account: "personal → side", what: "personal reached its limit"},
		{name: "a session moved by pin", event: status.Event{Kind: status.EventMoved, From: "work", To: "side", Reason: status.ReasonMovedByPin},
			kind: "moved", account: "work → side", what: "pinned to side"},
		{name: "a session rescored", event: status.Event{Kind: status.EventMoved, From: "side", To: "work", Reason: status.Rescored(15 * time.Hour)},
			kind: "moved", account: "side → work", what: "rescored after 15h idle"},
		{name: "an account under pressure", event: status.Event{Kind: status.EventPressure, Account: "personal", Windows: []string{"5h"}, Until: at(15, 5)},
			kind: "pressure", account: "personal", what: "its 5-hour to run out at 15:05"},
		{name: "an account under pressure, not saying when it runs out", event: status.Event{Kind: status.EventPressure, Account: "personal", Windows: []string{"5h"}},
			kind: "pressure", account: "personal", what: "under pressure"},
		{name: "a cap moving sessions to one account", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: 0.05, Count: 3, To: "side"},
			kind: "cap", account: "work", what: "95% of its 5-hour window: its 3 sessions move to side as their next requests come"},
		{name: "a cap moving a session", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"7d"}, Reserve: 0.2, Count: 1, To: "side"},
			kind: "cap", account: "work", what: "80% of its week window: its session moves to side as its next request comes"},
		{name: "a cap in two windows, moving sessions to several", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h", "7d"}, Reserve: 0.1, Count: 2},
			kind: "cap", account: "work", what: "90% of its 5-hour and week windows: its 2 sessions move to other accounts as their next requests come"},
		{name: "a cap in a window named with what a terminal would act on", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"1d_odd"}, Reserve: 0.1},
			kind: "cap", account: "work", what: "90% of its Odd day window"},
		{name: "a cap moving none", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: 0.1},
			kind: "cap", account: "work", what: "90% of its 5-hour window"},
		{name: "a limit moving a session", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"5h"}, Until: at(23, 58), Count: 1, To: "side"},
			kind: "limit", account: "personal", what: "its 5-hour window, till 23:58: its session moves to side"},
		{name: "a limit in a model's own week, lifting another day", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"7d_oi"}, Until: at(23, 58).AddDate(0, 0, 3)},
			kind: "limit", account: "personal", what: "its Fable week window, till Sat 23:58"},
		{name: "a limit a window joined after it began, named by those it began with", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"7d_oi", "5h"}, Until: at(23, 58).AddDate(0, 0, 3), Joined: map[string]time.Time{"5h": at(14, 0)}},
			kind: "limit", account: "personal", what: "its Fable week window, till Sat 23:58"},
		{name: "a limit lifting off one window sooner than the others", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"7d_oi", "5h", "7d"}, Until: at(14, 0).AddDate(0, 0, 3), Resets: map[string]time.Time{"5h": at(19, 0)}, Count: 1, To: "side"},
			kind: "limit", account: "personal", what: "its Fable week and week windows, till Sat 14:00, and its 5-hour window, till 19:00: its session moves to side"},
		{name: "a limit lifting off its Fable week after those every model shares", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"5h", "7d", "7d_oi"}, Until: at(14, 0).AddDate(0, 0, 3), Resets: map[string]time.Time{"5h": at(19, 0), "7d": at(14, 0).AddDate(0, 0, 1)}},
			kind: "limit", account: "personal", what: "its week window, till Thu 14:00, and its 5-hour window, till 19:00, and its Fable week window, till Sat 14:00"},
		{name: "a limit lifting off its session before its Fable week", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"7d_oi", "5h"}, Until: at(14, 0).AddDate(0, 0, 3), Resets: map[string]time.Time{"5h": at(19, 0)}},
			kind: "limit", account: "personal", what: "its 5-hour window, till 19:00, and its Fable week window, till Sat 14:00"},
		{name: "a limit a window joined after it began, lifting off those it began with sooner", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"5h", "7d_oi"}, Until: at(14, 0).AddDate(0, 0, 3), Resets: map[string]time.Time{"5h": at(19, 0)}, Joined: map[string]time.Time{"7d_oi": at(15, 0)}},
			kind: "limit", account: "personal", what: "its 5-hour window, till 19:00"},
		{name: "a cap a window joined after it began, named by those it began with", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h", "7d"}, Reserve: 0.1, Joined: map[string]time.Time{"7d": at(14, 0)}},
			kind: "cap", account: "work", what: "90% of its 5-hour window"},
		{name: "a limit naming no window, moving sessions to several", event: status.Event{Kind: status.EventLimit, Account: "personal", Count: 4},
			kind: "limit", account: "personal", what: "its limit: its 4 sessions move to other accounts"},
		{name: "a limit moving one session to several", event: status.Event{Kind: status.EventLimit, Account: "personal", Count: 1},
			kind: "limit", account: "personal", what: "its limit: its session moves to another account"},
		{name: "a token refused", event: status.Event{Kind: status.EventRefused, Account: "work", Status: 401, Until: at(14, 0), Count: 2, To: "side"},
			kind: "refused", account: "work", what: "its token refused (401), till 14:00: its 2 sessions move to side"},
		{name: "a request refused alone", event: status.Event{Kind: status.EventRefused, Account: "work", Status: 403, Family: "opus", Until: at(14, 0)},
			kind: "refused", account: "work", what: "its opus requests refused (403), till 14:00"},
		{name: "a hold, its subscription ended, moving sessions", event: status.Event{Kind: status.EventHeld, Account: "work", Reason: "subscription lapsed", Status: 403, Count: 2, To: "side"},
			kind: "held", account: "work", what: "subscription lapsed (403): its 2 sessions move to side as their next requests come"},
		{name: "a hold, its token refused", event: status.Event{Kind: status.EventHeld, Account: "work", Reason: "token refused", Status: 401},
			kind: "held", account: "work", what: "token refused (401)"},
		{name: "a hold giving no answer", event: status.Event{Kind: status.EventHeld, Account: "work", Reason: "token refused"},
			kind: "held", account: "work", what: "token refused"},
		{name: "a token another subscription's", event: status.Event{Kind: status.EventForeign, Account: "work"},
			kind: "foreign", account: "work", what: "its token is another subscription's"},
		{name: "a prime", event: status.Event{Kind: status.EventPrimed, Account: "side", Windows: []string{"5h"}, Until: at(12, 5)},
			kind: "primed", account: "side", what: "its 5-hour window started, resets at 12:05"},
		{name: "room again, told as open", event: status.Event{Kind: status.EventRoom, Account: "work", Windows: []string{"5h"}},
			kind: "open", account: "work", what: "its 5-hour window reset"},
		{name: "room again, naming no window", event: status.Event{Kind: status.EventRoom, Account: "work"},
			kind: "open", account: "work"},
		{name: "room again as a hold lifts", event: status.Event{Kind: status.EventRoom, Account: "work", Reason: "subscription lapsed"},
			kind: "open", account: "work", what: "hold lifted (subscription lapsed)"},
		{name: "room again as a hold lifts and a window resets", event: status.Event{Kind: status.EventRoom, Account: "work", Reason: "token refused", Windows: []string{"5h"}},
			kind: "open", account: "work", what: "hold lifted (token refused), its 5-hour window reset"},
		{name: "the global pin, from the command line", event: status.Event{Kind: status.EventPin, Account: "work", Accounts: []string{"work", "side"}, By: "cli"},
			kind: "pin", account: "work, side", what: "new sessions go there, set from the command line"},
		{name: "the global pin, moving running sessions", event: status.Event{Kind: status.EventPin, Account: "side", Accounts: []string{"side"}, Move: true, By: "dashboard"},
			kind: "pin", account: "side", what: "new and running sessions go there, set from the dashboard"},
		{name: "the global pin, not saying who set it", event: status.Event{Kind: status.EventPin, Account: "side", Accounts: []string{"side"}},
			kind: "pin", account: "side", what: "new sessions go there"},
		{name: "the global pin, clearing every session's own", event: status.Event{Kind: status.EventPin, Account: "side", Accounts: []string{"side"}, Move: true, Force: true, By: "cli"},
			kind: "pin", account: "side", what: "new and running sessions go there, every session's own pin cleared too, set from the command line"},
		{name: "a session's own pin", event: status.Event{Kind: status.EventPin, Account: "side", Session: "s1", By: "dashboard"},
			kind: "pin", account: "side", what: "this session goes there, set from the dashboard"},
		{name: "the global pin cleared", event: status.Event{Kind: status.EventAuto, Accounts: []string{"personal"}, By: "dashboard"},
			kind: "auto", what: "new sessions back from personal to the router's choice, set from the dashboard"},
		{name: "the global pin of several cleared", event: status.Event{Kind: status.EventAuto, Accounts: []string{"work", "side", "personal"}, By: "cli"},
			kind: "auto", what: "new sessions back from work, side and personal to the router's choice, set from the command line"},
		{name: "the global pin cleared with every session's own", event: status.Event{Kind: status.EventAuto, Accounts: []string{"personal"}, Force: true, By: "dashboard"},
			kind: "auto", what: "new sessions back from personal to the router's choice, every session's own pin cleared too, set from the dashboard"},
		{name: "a session's own pin cleared", event: status.Event{Kind: status.EventAuto, Account: "side", Session: "s1", By: "cli"},
			kind: "auto", what: "this session back from side to the router's choice, set from the command line"},
		{name: "a pool's pin the router dropped as the pools changed", event: status.Event{Kind: status.EventAuto, Accounts: []string{"personal"}, By: "router"},
			kind: "auto", what: "new sessions back from personal to the router's choice, cleared by the router, as the pools changed"},
		{name: "a pin set by one this release doesn't know", event: status.Event{Kind: status.EventAuto, Accounts: []string{"personal"}, By: "agent"},
			kind: "auto", what: "new sessions back from personal to the router's choice"},
		{name: "a restart for the config", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForConfig},
			kind: "restart", what: "due: the config changed"},
		{name: "a restart for an upgrade", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForUpgrade},
			kind: "restart", what: "due: switchboard upgraded"},
		{name: "a restart for the time zone", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForZone},
			kind: "restart", what: "due: the time zone changed"},
		{name: "a restart for a reason the Log has no words for", event: status.Event{Kind: status.EventRestart, Reason: "the moon\x1b[2Jrose"},
			kind: "restart", what: "due: the moon [2Jrose"},
		{name: "a restart held, its binary refusing to start, saying why", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForUpgrade, Held: "invalid config /test/config.toml:\naccount work: its label is longer than 100 characters"},
			kind: "restart", what: "put off: invalid config /test/config.toml: account work: its label is longer than 100 characters"},
		{name: "a restart held for nothing to be read, as due", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForUpgrade, Held: "\x1b"},
			kind: "restart", what: "due: switchboard upgraded"},
		{name: "the router unhealthy", event: status.Event{Kind: status.EventHealth, Reason: "most requests failing"},
			kind: "health", what: "unhealthy: most requests failing"},
		{name: "the router healthy again", event: status.Event{Kind: status.EventHealth},
			kind: "health", what: "healthy again"},
		{name: "a session told to ease off", event: status.Event{Kind: status.EventPaced, Session: "s1", Advice: pace.AdviceEase, Used: 0.0095, ComeTo: 0.0078},
			kind: "paced", what: "told to ease off, from 0.95% to 0.78% of an account an hour"},
		{name: "a session told there's room", event: status.Event{Kind: status.EventPaced, Session: "s1", Advice: pace.AdviceRoom, Used: 0.006, ComeTo: 0.0088},
			kind: "paced", what: "told there's room, from 0.60% to 0.88% of an account an hour"},
		{name: "a kind from a later router", event: status.Event{Kind: "eclipse", Account: "work", Reason: "it went dark"},
			kind: "eclipse", account: "work", what: "it went dark"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.event.At = at(13, 0)

			got := rowLine(views.NewTelling(windowNames), tt.event, now)
			if got.Kind != tt.kind || got.Account.String() != tt.account || got.What.String() != tt.what {
				t.Errorf("an event %+v is told as %q, %q, %q; want %q, %q, %q",
					tt.event, got.Kind, got.Account.String(), got.What.String(), tt.kind, tt.account, tt.what)
			}
		})
	}
}

func TestAForcedPinNamesThePoolWhoseOwnPinsItClearedWhereThereAreSeveral(t *testing.T) {
	acme := func(id string) string { return map[string]string{"q7mt": "Acme"}[id] }
	pin := status.Event{At: at(13, 0), Kind: status.EventPin, Account: "side", Accounts: []string{"side"}, Pool: "q7mt", Force: true, By: "cli"}
	auto := status.Event{At: at(13, 0), Kind: status.EventAuto, Accounts: []string{"side"}, Pool: "q7mt", Force: true, By: "dashboard"}
	unforced := pin
	unforced.Force = false
	tests := []struct {
		name  string
		event status.Event
		pools func(id string) string
		want  string
	}{
		{name: "a pin, of several pools", event: pin, pools: acme, want: "new sessions go there, the own pins of pool Acme's sessions cleared too, set from the command line"},
		{name: "a pin cleared, of several pools", event: auto, pools: acme, want: "new sessions back from side to the router's choice, the own pins of pool Acme's sessions cleared too, set from the dashboard"},
		{name: "a pin without force, of several pools", event: unforced, pools: acme, want: "new sessions go there, set from the command line"},
		{name: "a pin, of one pool or none", event: pin, want: "new sessions go there, every session's own pin cleared too, set from the command line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rowLine(views.NewTelling(windowNames).NamingPools(tt.pools), tt.event, now).What.String(); got != tt.want {
				t.Errorf("an event %+v is told as %q, want %q", tt.event, got, tt.want)
			}
		})
	}
}

func TestAnEventsAccountsAreNamedApart(t *testing.T) {
	e := status.Event{At: at(13, 0), Kind: status.EventLimit, Account: "personal", Windows: []string{"5h"}, Count: 2, To: "side"}

	got := rowLine(views.NewTelling(windowNames), e, at(16, 0))
	if want := (status.Words{{Text: "personal", Kind: status.PartAccount}}); !slices.Equal(got.Account, want) {
		t.Errorf("a limit's account is %+v, want %+v", got.Account, want)
	}
	if !slices.Contains(got.What, status.Part{Text: "side", Kind: status.PartAccount}) {
		t.Errorf("a limit's words are %+v, want side named apart, as an account", got.What)
	}
	move := status.Event{At: at(13, 0), Kind: status.EventMoved, From: "work", To: "side", Reason: status.ReasonMovedByPin}
	want := status.Words{{Text: "work", Kind: status.PartAccount}, {Text: " → "}, {Text: "side", Kind: status.PartAccount}}
	if got := rowLine(views.NewTelling(windowNames), move, at(16, 0)); !slices.Equal(got.Account, want) {
		t.Errorf("a move's account is %+v, want %+v", got.Account, want)
	}
}

func TestAMovePassingOverAnAccountUnderPressureSaysWhenItRunsOut(t *testing.T) {
	now := at(16, 0)
	move := status.Event{At: at(14, 0), Kind: status.EventMoved, From: "personal", To: "side", Reason: "new, personal under pressure"}
	telling := views.NewTelling(windowNames)

	if got, want := rowLine(telling, move, now).What.String(), "personal came under pressure"; got != want {
		t.Errorf("before personal's pressure is told, a move passing it over says %q, want %q", got, want)
	}
	rowLine(telling, status.Event{At: at(13, 0), Kind: status.EventPressure, Account: "personal", Windows: []string{"5h"}, Until: at(15, 10)}, now)
	rowLine(telling, status.Event{At: at(13, 5), Kind: status.EventPressure, Account: "work", Windows: []string{"5h"}, Until: at(17, 0)}, now)
	if got, want := rowLine(telling, move, now).What.String(), "personal came under pressure, its 5-hour to run out at 15:10"; got != want {
		t.Errorf("once personal's pressure is told, a move passing it over says %q, want %q", got, want)
	}
	move.At = at(15, 10)
	if got, want := rowLine(telling, move, now).What.String(), "personal came under pressure"; got != want {
		t.Errorf("a move passing personal over as its pressure's run-out comes says %q, want %q, the time gone stale", got, want)
	}
}

func TestATellingsZeroValueNamesAWindowAsNameOfKeyDoes(t *testing.T) {
	var telling views.Telling
	for key, want := range map[string]string{
		"5h": "its 5-hour to run out at 15:10", "7d": "its week to run out at 15:10",
		"Five\x1bh": "its Five h to run out at 15:10", "Fiveh": "its fiveh to run out at 15:10",
	} {
		pressure := status.Event{At: at(13, 0), Kind: status.EventPressure, Account: "personal", Windows: []string{key}, Until: at(15, 10)}
		if got := rowLine(&telling, pressure, at(16, 0)).What.String(); got != want {
			t.Errorf("a zero Telling tells a pressure event of window %q as %q, want %q, as status.NameOfKey names it, put as a sentence has it", key, got, want)
		}
	}
	move := status.Event{At: at(14, 0), Kind: status.EventMoved, From: "personal", To: "side", Reason: "new, personal under pressure"}
	if got, want := rowLine(&telling, move, at(16, 0)).What.String(), "personal came under pressure, its 5-hour to run out at 15:10"; got != want {
		t.Errorf("a zero Telling tells a move passing personal over as %q, want %q", got, want)
	}
}

func TestATimeOnAnotherDayThanItsEventsIsToldWithItsWeekdayAsDatedSaysIt(t *testing.T) {
	now := at(23, 30)
	nextDay := func(hour, minute int) time.Time { return at(hour, minute).AddDate(0, 0, 1) }
	tests := []struct {
		name  string
		event status.Event
		what  string
	}{
		{name: "a limit lifting after midnight", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"5h"}, Until: nextDay(1, 15)},
			what: "its 5-hour window, till Thu 01:15"},
		{name: "a limit lifting before midnight", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"5h"}, Until: at(23, 58)},
			what: "its 5-hour window, till 23:58"},
		{name: "a token refused till after midnight", event: status.Event{Kind: status.EventRefused, Account: "work", Status: 401, Until: nextDay(0, 5)},
			what: "its token refused (401), till Thu 00:05"},
		{name: "an account under pressure, to run out after midnight", event: status.Event{Kind: status.EventPressure, Account: "personal", Windows: []string{"5h"}, Until: nextDay(0, 40)},
			what: "its 5-hour to run out at Thu 00:40"},
		{name: "a prime, resetting after midnight", event: status.Event{Kind: status.EventPrimed, Account: "side", Windows: []string{"5h"}, Until: nextDay(3, 30)},
			what: "its 5-hour window started, resets at Thu 03:30"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.event.At = at(22, 30)

			if got := rowLine(views.NewTelling(windowNames), tt.event, now).What.String(); got != tt.what {
				t.Errorf("an event at 22:30 is told as %q, want %q", got, tt.what)
			}
		})
	}

	telling := views.NewTelling(windowNames)
	rowLine(telling, status.Event{At: at(22, 20), Kind: status.EventPressure, Account: "personal", Windows: []string{"5h"}, Until: nextDay(1, 10)}, now)
	move := status.Event{At: at(22, 40), Kind: status.EventMoved, From: "personal", To: "side", Reason: "new, personal under pressure"}
	if got, want := rowLine(telling, move, now).What.String(), "personal came under pressure, its 5-hour to run out at Thu 01:10"; got != want {
		t.Errorf("a move at 22:40 passing personal over says %q, want %q", got, want)
	}
}

func TestAnEventsTimesAreShownInNowsTimeZone(t *testing.T) {
	e := status.Event{At: at(13, 0), Kind: status.EventLimit, Account: "work", Windows: []string{"5h"}, Until: at(18, 0)}

	got := rowLine(views.NewTelling(windowNames), e, time.Date(2026, 10, 7, 16, 0, 0, 0, time.UTC)).What.String()
	if want := "its 5-hour window, till 17:00"; got != want {
		t.Errorf("a limit lifting at 18:00 an hour east of UTC, told in UTC, says %q, want %q", got, want)
	}
}
