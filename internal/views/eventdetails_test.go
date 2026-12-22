package views_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

// itemsSaid says a section's items, "name: value" each.
func itemsSaid(items []views.DetailItem) []string {
	said := make([]string, len(items))
	for i, item := range items {
		said[i] = item.Name + ": " + item.Value.String()
	}
	return said
}

// detailsSaid says what an event's details card holds, as a moment wants
// it, its times as the card shows them beside the event's.
func detailsSaid(d views.EventDetails) viewstest.Details {
	said := viewstest.Details{Headline: d.Headline.String(), Happened: itemsSaid(d.Happened)}
	at := d.Row.At
	if d.KnownFrom != nil {
		said.KnownFrom = d.KnownFrom.Request
	}
	if th := d.Then; th != nil {
		said.Then = append(said.Then, "account: "+th.Account)
		for _, w := range th.Windows {
			said.Then = append(said.Then, w.Name+": "+prose.Percent(w.Use))
		}
		if !th.Resets.IsZero() {
			said.Then = append(said.Then, "resets: "+prose.Dated(at, th.Resets))
		}
		said.Then = append(said.Then, "sessions: "+strconv.Itoa(th.Sessions))
	}
	if f := d.Followed; f != nil {
		for _, m := range f.Moves {
			said.Followed = append(said.Followed, status.ShownID(m.Session)+": to "+m.To+" "+moveCostSaid(m.Move))
		}
		if f.Till != "" {
			said.Followed = append(said.Followed, "new sessions: "+strings.TrimSpace(f.Family+" "+f.Till))
		}
		if inAll := f.InAllSaid(); inAll != "" {
			said.Followed = append(said.Followed, "in all: "+inAll)
		}
		if m := f.Move; m != nil {
			said.Followed = append(said.Followed, "request: "+m.Request, "cached again: "+strconv.Itoa(m.Written), "the move: "+moveCostSaid(m))
		}
	}
	return said
}

// moveCostSaid says what a move came to, as its CostSaid says it: "none"
// where it says nothing, or no line tells of the move.
func moveCostSaid(m *views.EventMove) string {
	if m == nil || m.CostSaid() == "" {
		return "none"
	}
	return m.CostSaid()
}

// movedCost is what a move came to: none where no line tells of it.
func movedCost(m *views.EventMove) *ledger.Picodollars {
	if m == nil {
		return nil
	}
	return m.Cost
}

// At each hard moment that wants an event's details, its card holds them:
// its headline; WHAT HAPPENED's items, `known from` the request its answer
// first told of what the event tells; the account it befell as it stood
// then, its windows as the last answer on it read them, when what it tells
// of resets and its sessions in the hour before; and WHAT FOLLOWED, the
// moves it counted, each as its row says, where new sessions go, and what
// the moves cost in all.
func TestAnEventsDetailsAtEachHardMoment(t *testing.T) {
	for _, hm := range viewstest.EventMoments() {
		if len(hm.Details) == 0 {
			continue
		}
		t.Run(hm.Name, func(t *testing.T) {
			table := eventsOf(hm, eventsRead(hm, filedIn(t, hm)))
			read := logRead(hm.Now, hm.Lines...)
			for key, want := range hm.Details {
				d, ok := table.Details(views.EventKey{Run: time.Unix(0, key.Run), ID: key.ID}, read)
				if !ok {
					t.Fatalf("there are no details of event %d", key.ID)
				}
				if got := detailsSaid(d); !sameDetails(got, want) {
					t.Errorf("event %d's details are\n%s\nwant\n%s", key.ID, detailsText(got), detailsText(want))
				}
			}
		})
	}
}

// sameDetails reports whether two details say the same.
func sameDetails(a, b viewstest.Details) bool {
	return a.Headline == b.Headline && slices.Equal(a.Happened, b.Happened) && a.KnownFrom == b.KnownFrom &&
		slices.Equal(a.Then, b.Then) && slices.Equal(a.Followed, b.Followed)
}

// detailsText says details a section a line, for a failure to show.
func detailsText(d viewstest.Details) string {
	return strings.Join([]string{
		"headline " + d.Headline, "happened " + strings.Join(d.Happened, " | "), "known from " + d.KnownFrom,
		"then " + strings.Join(d.Then, " | "), "followed " + strings.Join(d.Followed, " | "),
	}, "\n")
}

// A limit's card follows the moves its own run counted: a router restarted
// gives its ids again, so the first run's move, counted in its limit with
// the same id, is none of the second's.
func TestALimitsCardFollowsTheMovesOfItsOwnRun(t *testing.T) {
	first, second := october(7, 8, 0), october(7, 12, 0)
	limit := func(at time.Time) status.Event {
		return status.Event{ID: 1, At: at, Kind: status.EventLimit, Account: "work", Count: 1, To: "side"}
	}
	move := func(at time.Time, session string) status.Event {
		return status.Event{ID: 2, At: at, Kind: status.EventMoved, Session: session, From: "work", To: "side", ForcedBy: 1}
	}
	read := views.ReadEvents(nil, now, now).
		Look(liveAt([]status.Event{move(october(7, 11, 1), older), limit(october(7, 11, 0))}, now), first).
		Look(liveAt([]status.Event{move(october(7, 12, 31), mover), limit(october(7, 12, 30))}, now), second)
	table := views.LogEvents(views.LogEventSources{From: now, Events: read, Now: now})
	d, _ := table.Details(views.EventKey{Run: second, ID: 1}, views.LogRead{})
	if d.Followed == nil || len(d.Followed.Moves) != 1 || d.Followed.Moves[0].Session != mover {
		t.Errorf("the second run's limit's card follows %+v, want its own run's move of %s alone", d.Followed, mover)
	}
}

// A limit in several windows lifts off each as it resets, and new sessions
// come back once those every model shares have, before a model's own.
func TestALimitsCardSaysWhenItLiftsOffEachWindow(t *testing.T) {
	at, sat := october(7, 14, 0), october(10, 14, 0)
	tests := []struct {
		name    string
		windows []string
		resets  map[string]time.Time
		joined  map[string]time.Time
		// happened are the card's items after its headline, till when it says
		// new sessions go elsewhere, and then when it says the account resets.
		happened []string
		till     string
		then     time.Time
	}{
		{
			name: "its session's, then its Fable week's", windows: []string{"5h", "7d_oi"}, resets: map[string]time.Time{"5h": october(7, 19, 0)},
			happened: []string{"its limit: its 5-hour and Fable week windows", "till: 19:00 · 5-hour", "and: Sat 14:00 · Fable week"},
			till:     "till 19:00", then: october(7, 19, 0),
		},
		{
			name: "its session's, then its weeks' together", windows: []string{"7d", "7d_oi", "5h"}, resets: map[string]time.Time{"5h": october(7, 19, 0)},
			happened: []string{"its limit: its week, Fable week and 5-hour windows", "till: 19:00 · 5-hour", "and: Sat 14:00 · week and Fable week"},
			till:     "till Sat 14:00", then: sat,
		},
		{
			name: "its Fable week's, which its session joined", windows: []string{"7d_oi", "5h"}, resets: map[string]time.Time{"5h": october(7, 19, 0)}, joined: map[string]time.Time{"5h": october(7, 15, 0)},
			happened: []string{"its limit: its Fable week window", "and: 5-hour · joined 15:00", "till: 19:00 · 5-hour", "and: Sat 14:00 · Fable week"},
			till:     "till 19:00", then: october(7, 19, 0),
		},
		{
			name: "its Fable week's alone", windows: []string{"7d_oi"},
			happened: []string{"its limit: its Fable week window", "till: Sat 14:00"},
			till:     "till Sat 14:00", then: sat,
		},
		{
			name: "filed before events kept resets", windows: []string{"5h", "7d_oi"},
			happened: []string{"its limit: its 5-hour and Fable week windows", "till: Sat 14:00"},
			till:     "till Sat 14:00", then: sat,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := status.Event{ID: 1, At: at, Kind: status.EventLimit, Account: "work", Windows: tt.windows, Until: sat, Resets: tt.resets, Joined: tt.joined}
			run := october(7, 8, 0)
			read := views.ReadEvents(nil, at, at).Look(liveAt([]status.Event{e}, at), run)
			d, ok := views.LogEvents(views.LogEventSources{From: at, Events: read, Now: at}).Details(views.EventKey{Run: run, ID: 1}, views.LogRead{})
			if !ok || d.Followed == nil || d.Then == nil {
				t.Fatalf("the limit's details are %+v, want what happened, how the account stood and what followed", d)
			}
			if got, want := itemsSaid(d.Happened), append([]string{"event: work reached its limit"}, tt.happened...); !slices.Equal(got, want) {
				t.Errorf("the card's items are %q, want %q", got, want)
			}
			if d.Followed.Till != tt.till || !d.Then.Resets.Equal(tt.then) {
				t.Errorf("new sessions go elsewhere %q, and the account resets %v; want %q, and %v", d.Followed.Till, d.Then.Resets, tt.till, tt.then)
			}
		})
	}
}

// Each kind's card says what happened as its headline, then the items the
// kind carries, worded as the Events table words them.
func TestEachKindsDetailsSayWhatHappened(t *testing.T) {
	at := october(7, 13, 0)
	tests := []struct {
		name     string
		event    status.Event
		headline string
		happened []string
	}{
		{name: "a session started", event: status.Event{Kind: status.EventStarted, Account: "side", Session: older, Model: opus, Reason: status.ReasonNew},
			headline: "0a1b started on side", happened: []string{"session: 0a1b", "model: opus-5-5"}},
		{name: "a session started, its event naming its directory", event: status.Event{Kind: status.EventStarted, Account: "side", Session: older, Model: opus, Dir: "~/Code/api", Reason: status.ReasonNew},
			headline: "api started on side", happened: []string{"session: 0a1b api", "model: opus-5-5"}},
		{name: "a session started passing an account over", event: status.Event{Kind: status.EventStarted, Account: "side", Session: older, Model: opus, Reason: status.PassingOver(status.ReasonNew, "personal")},
			headline: "0a1b started on side", happened: []string{"session: 0a1b", "model: opus-5-5", "why: personal came under pressure"}},
		{name: "a session moved", event: status.Event{Kind: status.EventMoved, Session: older, Model: opus, From: "work", To: "side", Reason: "moved: work is at its reserve"},
			headline: "work reached its cap", happened: []string{"session: 0a1b", "model: opus-5-5", "from: work", "to: side"}},
		{name: "a session moved for no reason given", event: status.Event{Kind: status.EventMoved, Session: older, From: "work", To: "side"},
			headline: "0a1b moved", happened: []string{"session: 0a1b", "from: work", "to: side"}},
		{name: "an account under pressure", event: status.Event{Kind: status.EventPressure, Account: "personal", Windows: []string{"5h"}, Until: october(7, 16, 5), Since: october(7, 12, 0)},
			headline: "personal came under pressure", happened: []string{"window: its 5-hour window", "runs out: 16:05", "rate since: 12:00"}},
		{name: "a cap", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: 0.05, Until: october(7, 17, 10)},
			headline: "work reached its cap", happened: []string{"its cap: 95% of its 5-hour window"}},
		{name: "a cap in two windows", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h", "7d"}, Reserve: 0.2},
			headline: "work reached its cap", happened: []string{"its cap: 80% of its 5-hour and week windows"}},
		{name: "a limit lifting the next day", event: status.Event{Kind: status.EventLimit, Account: "personal", Windows: []string{"5h"}, Until: october(8, 1, 15)},
			headline: "personal reached its limit", happened: []string{"its limit: its 5-hour window", "till: Thu 01:15"}},
		{name: "a limit a window joined after it began", event: status.Event{Kind: status.EventLimit, Account: "work", Windows: []string{"7d_oi", "5h"}, Until: october(12, 21, 0), Joined: map[string]time.Time{"5h": october(7, 14, 0)}},
			headline: "work reached its limit", happened: []string{"its limit: its Fable week window", "and: 5-hour · joined 14:00", "till: Mon 21:00"}},
		{name: "a cap a window joined after it began", event: status.Event{Kind: status.EventCap, Account: "work", Windows: []string{"5h", "7d"}, Reserve: 0.1, Joined: map[string]time.Time{"7d": october(8, 9, 30)}},
			headline: "work reached its cap", happened: []string{"its cap: 90% of its 5-hour window", "and: week · joined Thu 09:30"}},
		{name: "a token refused", event: status.Event{Kind: status.EventRefused, Account: "work", Status: 401, Until: october(7, 14, 0)},
			headline: "work's token refused", happened: []string{"answer: 401", "till: 14:00"}},
		{name: "a family refused alone", event: status.Event{Kind: status.EventRefused, Account: "work", Status: 403, Family: "opus", Until: october(7, 14, 0)},
			headline: "work's opus requests refused", happened: []string{"answer: 403", "family: opus", "till: 14:00"}},
		{name: "a refusal of no answer given", event: status.Event{Kind: status.EventRefused, Account: "work", Until: october(7, 14, 0)},
			headline: "work's token refused", happened: []string{"till: 14:00"}},
		{name: "a hold, its subscription ended", event: status.Event{Kind: status.EventHeld, Account: "work", Reason: "subscription lapsed", Status: 403},
			headline: "work held", happened: []string{"why: subscription lapsed", "answer: 403"}},
		{name: "a hold of no answer given", event: status.Event{Kind: status.EventHeld, Account: "work", Reason: "token refused"},
			headline: "work held", happened: []string{"why: token refused"}},
		{name: "a hold lifted", event: status.Event{Kind: status.EventHeld, Account: "work", Reason: "subscription lapsed", Status: 403, Until: october(7, 14, 0)},
			headline: "work held", happened: []string{"why: subscription lapsed", "answer: 403", "lifted: 14:00"}},
		{name: "a token another subscription's", event: status.Event{Kind: status.EventForeign, Account: "work"},
			headline: "work's token is another subscription's"},
		{name: "a prime", event: status.Event{Kind: status.EventPrimed, Account: "side", Windows: []string{"5h"}, Until: october(7, 18, 0)},
			headline: "side primed", happened: []string{"window: its 5-hour window"}},
		{name: "room again", event: status.Event{Kind: status.EventRoom, Account: "work", Windows: []string{"5h"}},
			headline: "work open again", happened: []string{"window: its 5-hour window"}},
		{name: "room again as a hold lifts", event: status.Event{Kind: status.EventRoom, Account: "work", Reason: "subscription lapsed"},
			headline: "work open again", happened: []string{"hold: lifted (subscription lapsed)"}},
		{name: "the global pin of three, moving running sessions, with force", event: status.Event{Kind: status.EventPin, Account: "work", Accounts: []string{"work", "side", "personal"}, Move: true, Force: true, By: "cli"},
			headline: "pin set by hand", happened: []string{"accounts: work, side, personal", "goes: new and running sessions", "own pins: every session's cleared", "set from: the command line"}},
		{name: "a session's own pin", event: status.Event{Kind: status.EventPin, Account: "side", Session: older, By: "dashboard"},
			headline: "0a1b pinned to side", happened: []string{"session: 0a1b", "accounts: side", "set from: the dashboard"}},
		{name: "the global pin cleared", event: status.Event{Kind: status.EventAuto, Accounts: []string{"personal"}, By: "dashboard"},
			headline: "new sessions back to the router's choice", happened: []string{"from: personal", "set from: the dashboard"}},
		{name: "a pool's pin the router dropped as the pools changed", event: status.Event{Kind: status.EventAuto, Accounts: []string{"personal"}, By: "router"},
			headline: "new sessions back to the router's choice", happened: []string{"from: personal", "cleared by: the router, as the pools changed"}},
		{name: "a session's own pin cleared", event: status.Event{Kind: status.EventAuto, Account: "side", Session: older},
			headline: "0a1b back to the router's choice", happened: []string{"session: 0a1b", "from: side"}},
		{name: "a restart falling due", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForUpgrade},
			headline: "restart due", happened: []string{"why: switchboard upgraded"}},
		{name: "a restart held, its binary refusing to start", event: status.Event{Kind: status.EventRestart, Reason: status.RestartForUpgrade, Held: "invalid config /test/config.toml:\naccount work: its label is longer than 100 characters"},
			headline: "restart put off", happened: []string{"why: switchboard upgraded", "put off: invalid config /test/config.toml: account work: its label is longer than 100 characters"}},
		{name: "the router unhealthy", event: status.Event{Kind: status.EventHealth, Reason: "most requests failing"},
			headline: "the router turned unhealthy", happened: []string{"why: most requests failing"}},
		{name: "the router well again", event: status.Event{Kind: status.EventHealth},
			headline: "the router is healthy again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.event.ID, tt.event.At = 1, at
			run := october(7, 8, 0)
			read := views.ReadEvents(nil, at, at).Look(liveAt([]status.Event{tt.event}, at), run)
			table := views.LogEvents(views.LogEventSources{From: at, Events: read, Now: at})
			d, ok := table.Details(views.EventKey{Run: run, ID: 1}, views.LogRead{})
			if !ok {
				t.Fatal("there are no details of the event")
			}
			want := append([]string{"event: " + tt.headline}, tt.happened...)
			if got := itemsSaid(d.Happened); d.Headline.String() != tt.headline || !slices.Equal(got, want) {
				t.Errorf("the card's headline is %q, its items %q; want %q, %q", d.Headline, got, tt.headline, want)
			}
		})
	}
}

// A hold's card says when it lifted: as the router ended it, else as the
// first room again of its account after it that names a hold lifting told
// it, from whatever run, a newer hold of its account between leaving the
// older unlifted; and where no event tells its lift, that it holds till a
// read comes back clean only while the account is held now and it's the
// account's last hold, and nothing of when otherwise. One told late says
// when it began. Its times a week or more from its own carry their date,
// WHAT FOLLOWED's till among them.
func TestAHoldsCardSaysWhenItLifted(t *testing.T) {
	at, run, now := october(7, 13, 0), october(7, 8, 0), october(7, 15, 0)
	before := october(6, 8, 0)
	held := status.Event{ID: 1, At: at, Kind: status.EventHeld, Account: "work", Reason: "subscription lapsed", Status: 403}
	ended, endedLate, late, filedHold := held, held, held, held
	filedHold.At = october(7, 7, 0)
	ended.Until = october(7, 14, 0)
	endedLate.Until = october(15, 9, 0)
	late.Since = at.Add(-10 * 24 * time.Hour)
	newer := held
	newer.ID, newer.At = 2, october(7, 13, 10)
	room := func(account, reason string) status.Event {
		return status.Event{ID: 3, At: october(7, 13, 30), Kind: status.EventRoom, Account: account, Reason: reason}
	}
	tests := []struct {
		name string
		// filed are the events of the run before, and live those of the
		// run now, the hold the card is of its first.
		filed   []events.Line
		live    []status.Event
		key     views.EventKey
		heldNow bool
		want    []string
		// row is what the hold's row says after its cause and status, its
		// till WHAT FOLLOWED's after its ", ".
		row string
	}{
		{name: "ended by the router", live: []status.Event{ended}, want: []string{"lifted: 14:00"}, row: ", till 14:00"},
		{name: "ended by the router over a week on", live: []status.Event{endedLate}, want: []string{"lifted: 15 Oct 09:00"}, row: ", till 15 Oct 09:00"},
		{name: "lifted as room again told, the router never ending it", live: []status.Event{held, room("work", "subscription lapsed")}, want: []string{"lifted: 13:30"}, row: ", till 13:30"},
		{
			name: "lifted as room again of a later run told", filed: []events.Line{{Event: filedHold, Run: before}}, live: []status.Event{room("work", "subscription lapsed")},
			key: views.EventKey{Run: before, ID: 1}, want: []string{"lifted: 13:30"}, row: ", till 13:30",
		},
		{name: "a newer hold before room again", live: []status.Event{held, newer, room("work", "subscription lapsed")}},
		{name: "a newer hold, held now", live: []status.Event{held, newer}, heldNow: true},
		{name: "the newer hold, held now", live: []status.Event{held, newer}, key: views.EventKey{Run: run, ID: 2}, heldNow: true, want: []string{"till: a read comes back clean"}},
		{name: "room again of another account, held now", live: []status.Event{held, room("side", "token refused")}, heldNow: true, want: []string{"till: a read comes back clean"}},
		{name: "room again naming no hold, held no longer", live: []status.Event{held, room("work", "")}},
		{name: "never lifted, held now", live: []status.Event{held}, heldNow: true, want: []string{"till: a read comes back clean"}},
		{name: "never lifted, held no longer", live: []status.Event{held}},
		{name: "told late, held now", live: []status.Event{late}, heldNow: true, want: []string{"held since: 27 Sep 13:00", "till: a read comes back clean"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var files views.Events
			if tt.filed != nil {
				files = filedLines(tt.filed)
			}
			read := views.ReadEvents(files, at, at).Look(liveAt(tt.live, now), run)
			heldNow := func(id string) bool { return tt.heldNow && id == "work" }
			table := views.LogEvents(views.LogEventSources{From: at, Events: read, HeldNow: heldNow, Now: now})
			key := tt.key
			if key.ID == 0 {
				key = views.EventKey{Run: run, ID: 1}
			}
			d, ok := table.Details(key, views.LogRead{})
			if !ok {
				t.Fatal("there are no details of the hold")
			}
			want := append([]string{"event: work held", "why: subscription lapsed", "answer: 403"}, tt.want...)
			if got := itemsSaid(d.Happened); !slices.Equal(got, want) {
				t.Errorf("the card's items are %q, want %q", got, want)
			}
			if got, want := d.Row.Line.What.String(), "subscription lapsed (403)"+tt.row; got != want {
				t.Errorf("the hold's row says %q, want %q", got, want)
			}
			if got, want := d.Followed.Till, strings.TrimPrefix(tt.row, ", "); got != want {
				t.Errorf("WHAT FOLLOWED says new sessions go elsewhere %q, want %q", got, want)
			}
		})
	}
}

// A card of a pin set with force, where there are several pools, says it
// cleared the own pins of its pool's sessions alone, naming it.
func TestAForcedPinsCardNamesThePoolWhereThereAreSeveral(t *testing.T) {
	at, run := october(7, 13, 0), october(7, 8, 0)
	pin := status.Event{ID: 1, At: at, Kind: status.EventPin, Account: "side", Accounts: []string{"side"}, Pool: "q7mt", Force: true, By: "cli"}
	read := views.ReadEvents(nil, at, at).Look(liveAt([]status.Event{pin}, at), run)
	acme := func(id string) string { return map[string]string{"q7mt": "Acme"}[id] }
	table := views.LogEvents(views.LogEventSources{From: at, Events: read, PoolNamed: acme, Now: at})
	d, ok := table.Details(views.EventKey{Run: run, ID: 1}, views.LogRead{})
	if !ok {
		t.Fatal("there are no details of the event")
	}
	if got, want := itemsSaid(d.Happened), "own pins: pool Acme's sessions' cleared"; !slices.Contains(got, want) {
		t.Errorf("the card's items are %q, want %q among them", got, want)
	}
}

// A card counts the sessions on its account in the hour before as a day's
// summary counts them: a count of tokens toward its session, a quota check,
// sent under an id never used again, toward none.
func TestAnEventsSessionsCountNoQuotaCheck(t *testing.T) {
	at, run := october(7, 13, 0), october(7, 8, 0)
	cap := status.Event{ID: 1, At: at, Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: 0.05}
	count := line(mover, haiku, "work", "sticky", october(7, 12, 40), smallUsage)
	count.Kind = ledger.KindCount
	check := line(quiet, haiku, "work", "new", october(7, 12, 50), smallUsage)
	check.Kind = ledger.KindCheck
	read := views.ReadEvents(nil, at, at).Look(liveAt([]status.Event{cap}, at), run)
	table := views.LogEvents(views.LogEventSources{From: at, Events: read, Now: at})
	lines := logRead(at, line(older, opus, "work", "sticky", october(7, 12, 30), smallUsage), count, check)
	d, ok := table.Details(views.EventKey{Run: run, ID: 1}, lines)
	if !ok || d.Then == nil {
		t.Fatal("there's no account as it stood then on the cap's card")
	}
	if d.Then.Sessions != 2 {
		t.Errorf("the cap's card counts %d sessions on work, want 2: older's and mover's, not the check's", d.Then.Sessions)
	}
}

// A cap's card says its use as its row has it, of the one rule of a cap's
// use: its figure, and the use its level is drawn by.
func TestACapsCardSaysItsUseAsItsRowHasIt(t *testing.T) {
	for _, reserve := range []float64{0.05, 0.2, 0.375} {
		at, run := october(7, 13, 0), october(7, 8, 0)
		cap := status.Event{ID: 1, At: at, Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: reserve}
		read := views.ReadEvents(nil, at, at).Look(liveAt([]status.Event{cap}, at), run)
		d, _ := views.LogEvents(views.LogEventSources{From: at, Events: read, Now: at}).Details(views.EventKey{Run: run, ID: 1}, views.LogRead{})
		i := slices.IndexFunc(d.Happened, func(it views.DetailItem) bool { return it.Name == "its cap" })
		if i < 0 || len(d.Happened[i].Value) == 0 {
			t.Fatalf("a cap at a reserve of %v has no use on its card", reserve)
		}
		if p := d.Happened[i].Value[0]; p.Kind != views.DetailUse || p.Use != d.Row.Use || p.Text != prose.Percent(d.Row.Use) {
			t.Errorf("a cap at a reserve of %v says its use on its card as %q, %v; want %s, %v, as its row has it", reserve, p.Text, p.Use, prose.Percent(d.Row.Use), d.Row.Use)
		}
	}
}

// The accounts an event's items name are marked as accounts, by their ids,
// so a card names them as the document does: those its headline names, a
// move's from and to, and a pin's.
func TestAnEventsItemsMarkTheAccountsTheyName(t *testing.T) {
	moved := status.Event{Kind: status.EventMoved, Session: older, From: "work", To: "side", Reason: "moved: work is at its reserve"}
	tests := []struct {
		name  string
		event status.Event
		item  string
		want  []string
	}{
		{name: "a headline", event: moved, item: "event", want: []string{"work"}},
		{name: "a move's from", event: moved, item: "from", want: []string{"work"}},
		{name: "a move's to", event: moved, item: "to", want: []string{"side"}},
		{name: "a session's own pin", event: status.Event{Kind: status.EventPin, Account: "side", Session: older}, item: "accounts", want: []string{"side"}},
		{name: "the global pin", event: status.Event{Kind: status.EventPin, Accounts: []string{"work", "side"}}, item: "accounts", want: []string{"work", "side"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at, run := october(7, 13, 0), october(7, 8, 0)
			tt.event.ID, tt.event.At = 1, at
			read := views.ReadEvents(nil, at, at).Look(liveAt([]status.Event{tt.event}, at), run)
			d, _ := views.LogEvents(views.LogEventSources{From: at, Events: read, Now: at}).Details(views.EventKey{Run: run, ID: 1}, views.LogRead{})
			i := slices.IndexFunc(d.Happened, func(it views.DetailItem) bool { return it.Name == tt.item })
			if i < 0 {
				t.Fatalf("the card has no %s item", tt.item)
			}
			var got []string
			for _, p := range d.Happened[i].Value {
				if p.Kind == views.DetailAccount {
					got = append(got, p.Text)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s, %q, marks the accounts %q, want %q", tt.item, d.Happened[i].Value, got, tt.want)
			}
		})
	}
}
