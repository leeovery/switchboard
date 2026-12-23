// Package statustest builds status documents for tests at the moments views
// have got them wrong at.
package statustest

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

var Built = time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)

const day = 24 * time.Hour

type HardMoment struct {
	Name string
	Doc  status.Document
	Now  time.Time
	// Want is judged by a policy like Claude's: the 5-hour window started by a
	// request and judged for pressure, the week every model's.
	Want Facts
}

type Facts struct {
	Next     string
	Accounts map[string]AccountFacts
}

type AccountFacts struct {
	Routing                                            status.RoutingKind
	Held, CapHolds, Idle, OutOfQuota, CanRise, Pressed bool
	LimitHolds                                         bool
	LimitSince, CapSince, RefusedSince                 time.Time
	LimitMoved                                         int
	Back                                               time.Time
	Windows                                            map[string]WindowFacts
}

func (a AccountFacts) String() string {
	return fmt.Sprintf("{Routing:%d Held:%v CapHolds:%v Idle:%v OutOfQuota:%v CanRise:%v Pressed:%v LimitHolds:%v LimitSince:%s CapSince:%s RefusedSince:%s LimitMoved:%d Back:%s}",
		a.Routing, a.Held, a.CapHolds, a.Idle, a.OutOfQuota, a.CanRise, a.Pressed, a.LimitHolds,
		sinceBuilt(a.LimitSince), sinceBuilt(a.CapSince), sinceBuilt(a.RefusedSince), a.LimitMoved, sinceBuilt(a.Back))
}

type WindowFacts struct {
	Kind                   status.WindowKind
	Stale                  status.StaleCause
	At                     time.Time
	Used                   float64
	Next                   time.Time
	ResetSinceRead, Lapsed bool
	Held, WithAccount      bool
	Since                  time.Time
	Capped, CappedAsRead   bool
	RunsOut, RunsOutAhead  bool
	Out                    time.Time
}

func (w WindowFacts) String() string {
	return fmt.Sprintf("{Kind:%d Stale:%d At:%s Used:%v Next:%s ResetSinceRead:%v Lapsed:%v Held:%v WithAccount:%v Since:%s Capped:%v CappedAsRead:%v RunsOut:%v RunsOutAhead:%v Out:%s}",
		w.Kind, w.Stale, sinceBuilt(w.At), w.Used, sinceBuilt(w.Next), w.ResetSinceRead, w.Lapsed, w.Held, w.WithAccount, sinceBuilt(w.Since),
		w.Capped, w.CappedAsRead, w.RunsOut, w.RunsOutAhead, sinceBuilt(w.Out))
}

func sinceBuilt(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	d := t.Sub(Built)
	if d < 0 {
		return "built" + d.String()
	}
	return "built+" + d.String()
}

func FactsOf(m status.Moment) Facts {
	f := Facts{Next: m.Next, Accounts: make(map[string]AccountFacts, len(m.Accounts))}
	for _, a := range m.Accounts {
		af := AccountFacts{
			Routing: a.Routing.Kind, Held: a.Held, CapHolds: a.CapHolds, Idle: a.Idle,
			OutOfQuota: a.OutOfQuota, CanRise: a.CanRise, Pressed: a.Pressure.Under, LimitHolds: a.LimitHolds,
			LimitSince: a.LimitSince, CapSince: a.CapSince, RefusedSince: a.RefusedSince, LimitMoved: a.LimitMoved,
			Back:    a.Back,
			Windows: make(map[string]WindowFacts, len(a.Windows)),
		}
		for _, w := range a.Windows {
			af.Windows[w.Key] = WindowFacts{
				Kind: w.Kind, Stale: w.Stale, At: w.At, Used: w.Used, Next: w.Next, ResetSinceRead: w.ResetSinceRead, Lapsed: w.Lapsed,
				Held: w.Held, WithAccount: w.WithAccount, Since: w.Since, Capped: w.Capped, CappedAsRead: w.CappedAsRead,
				RunsOut: w.RunsOut, RunsOutAhead: w.RunsOutAhead, Out: w.Out.At,
			}
		}
		f.Accounts[a.ID] = af
	}
	return f
}

// HardMoments are of accounts work and side, or one alone.
func HardMoments(policy score.Policy) []HardMoment {
	side := readAt("side", windowIn("5h", 0.1, 4*time.Hour), windowIn("7d", 0.2, 5*day))
	sideOpen := AccountFacts{Routing: status.RoutingNext, CanRise: true, Windows: map[string]WindowFacts{
		"5h": {Kind: status.WindowOpen, At: Built.Add(4 * time.Hour), Used: 0.1, Next: Built.Add(4 * time.Hour)},
		"7d": {Kind: status.WindowOpen, At: Built.Add(5 * day), Used: 0.2, Next: Built.Add(5 * day)},
	}}
	limitedWork := with(readAt("work", spentIn("5h", 1, 40*time.Minute), windowIn("7d", 0.6, 3*day)), func(a *status.Account) {
		a.Limit = status.Limit{ID: 4, Windows: []string{"5h"}, Until: Built.Add(40 * time.Minute)}
	})
	limitedWorkEvents := []status.Event{{
		ID: 9, At: Built.Add(-20 * time.Minute), Kind: status.EventLimit, Account: "work",
		Windows: []string{"5h"}, Until: Built.Add(40 * time.Minute), Limit: 4,
	}}
	limited := Router(policy, nil, Routed{Account: limitedWork}, Routed{Account: side})
	limited.Events = limitedWorkEvents
	workLimited := AccountFacts{
		Routing: status.RoutingLimited, Held: true, OutOfQuota: true, LimitHolds: true, LimitSince: Built.Add(-20 * time.Minute),
		Back: Built.Add(40 * time.Minute),
		Windows: map[string]WindowFacts{
			"5h": {
				Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 1, Next: Built.Add(40 * time.Minute),
				Held: true, Since: Built.Add(-20 * time.Minute),
			},
			"7d": {
				Kind: status.WindowRunsOut, At: Built.Add(64 * time.Hour), Used: 0.6, Next: Built.Add(3 * day),
				RunsOut: true, RunsOutAhead: true, Out: Built.Add(64 * time.Hour),
			},
		},
	}
	// Set from the command line, as the routing card won't pin a limited account.
	pinnedToLimited := Router(policy, []string{"work"}, Routed{Account: limitedWork}, Routed{Account: side})
	pinnedToLimited.Pin.Since, pinnedToLimited.Events = Built.Add(-5*time.Minute), limitedWorkEvents
	weekOut := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.3, 3*time.Hour), spentIn("7d", 1, time.Hour)), func(a *status.Account) {
			a.Limit = status.Limit{ID: 6, Windows: []string{"7d"}, Until: Built.Add(time.Hour)}
		})},
		Routed{Account: side},
	)
	weekOut.Events = []status.Event{{
		ID: 10, At: Built.Add(-2 * day), Kind: status.EventLimit, Account: "work",
		Windows: []string{"7d"}, Until: Built.Add(time.Hour), Limit: 6,
	}}
	fableOut := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.4, 3*day), spentIn("7d_oi", 1, 2*day)), func(a *status.Account) {
			a.Limit = status.Limit{ID: 7, Windows: []string{"7d_oi"}, Until: Built.Add(2 * day)}
		})},
		Routed{Account: side},
	)
	fableOut.Events = []status.Event{{
		ID: 11, At: Built.Add(-3 * time.Hour), Kind: status.EventLimit, Account: "work",
		Windows: []string{"7d_oi"}, Until: Built.Add(2 * day), Limit: 7,
	}}
	weekLimited := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.3, 3*time.Hour), spentIn("7d", 1, 2*day), windowIn("7d_oi", 0.4, 2*day)), func(a *status.Account) {
			a.Limit = status.Limit{ID: 10, Windows: []string{"7d"}, Until: Built.Add(2 * day)}
		})},
		Routed{Account: side},
	)
	weekLimited.Events = []status.Event{{
		ID: 27, At: Built.Add(-day), Kind: status.EventLimit, Account: "work",
		Windows: []string{"7d"}, Until: Built.Add(2 * day), Limit: 10,
	}}
	weekCapped := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.92, 2*day), windowIn("7d_oi", 0.4, 2*day)), reserving)},
		Routed{Account: side},
	)
	unnamed := func(pinned []string, change func(*status.Account), other status.Account) status.Document {
		return Router(policy, pinned,
			Routed{Account: with(readAt("work", windowIn("5h", 0.5, 3*time.Hour), windowIn("7d", 0.6, 3*day)), func(a *status.Account) {
				a.Limit = status.Limit{ID: 5, Until: Built.Add(40 * time.Minute)}
				change(a)
			})},
			Routed{Account: other},
		)
	}
	unchanged := func(*status.Account) {}
	tokenRefused := func(a *status.Account) {
		a.Refused = status.Refusal{Until: Built.Add(time.Hour), Status: 401}
	}
	// The API's message, cut to the 60 characters kept.
	subscriptionEnded := func(a *status.Account) {
		a.Error, a.RefusedRead = "HTTP 403 · OAuth authentication is currently not allowed for this organ", quota.SubscriptionEnded
	}
	workUnnamed := AccountFacts{
		Routing: status.RoutingLimited, Held: true, OutOfQuota: true, LimitHolds: true, Back: Built.Add(40 * time.Minute),
		Windows: map[string]WindowFacts{
			"5h": {
				Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 0.5, Next: Built.Add(3 * time.Hour),
				Held: true, RunsOutAhead: true, Out: Built.Add(2 * time.Hour),
			},
			"7d": {
				Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 0.6, Next: Built.Add(3 * day),
				Held: true, RunsOutAhead: true, Out: Built.Add(64 * time.Hour),
			},
		},
	}
	// The first session moved as the limit was reached, and each after at its next
	// request.
	limitReached := Built.Add(-30 * time.Second)
	limitMoving := func(sessions ...string) status.Document {
		doc := unnamed(nil, unchanged, side)
		doc.Events = []status.Event{{
			ID: 12, At: limitReached, Kind: status.EventLimit, Account: "work", To: "side",
			Until: Built.Add(40 * time.Minute), Count: len(sessions), Limit: 5,
		}}
		for i, session := range sessions {
			doc.Events = slices.Insert(doc.Events, 0, status.Event{
				ID: 13 + i, At: limitReached.Add(time.Duration(i) * 20 * time.Second), Kind: status.EventMoved,
				Session: session, Model: "claude-opus-5-5", From: "work", To: "side", Reason: "moved: work hit its limit", Limit: 12, ForcedBy: 12,
			})
		}
		return doc
	}
	workMoving := func(moved int) AccountFacts {
		f := workUnnamed
		f.LimitSince, f.LimitMoved, f.Windows = limitReached, moved, maps.Clone(workUnnamed.Windows)
		for key, w := range f.Windows {
			w.Since = limitReached
			f.Windows[key] = w
		}
		return f
	}
	cappedWork := with(readAt("work", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.92, time.Hour)), reserving)
	workCapped := AccountFacts{Routing: status.RoutingCapped, CapHolds: true, OutOfQuota: true, Back: Built.Add(time.Hour), Windows: map[string]WindowFacts{
		"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
		"7d": {Kind: status.WindowCapped, At: Built.Add(time.Hour), Used: 0.92, Next: Built.Add(time.Hour), Capped: true, CappedAsRead: true},
	}}
	capped := func(pinned []string) status.Document {
		return Router(policy, pinned, Routed{Account: cappedWork}, Routed{Account: side})
	}
	everyCapped := Router(policy, nil,
		Routed{Account: cappedWork},
		Routed{Account: with(readAt("side", windowIn("5h", 0.95, 4*time.Hour), windowIn("7d", 0.2, 5*day)), reserving)},
	)
	lapsed := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.5, -time.Hour), windowIn("7d", 0.3, 3*day)), readEarlier(Built.Add(-6*time.Hour)))},
		Routed{Account: side},
	)
	lapsed.Prime = status.Prime{Day: "08:00-22:00", Window: "5h", Slots: []status.Slot{
		{Account: "work", At: "13:30", Next: Built.Add(18 * time.Minute)},
		{Account: "side", At: "16:00", Next: Built.Add(5 * time.Hour)},
	}}
	// Refused, lifted early as the token was replaced, then the new token refused.
	refusedAgain := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.5, 2*day)), func(a *status.Account) {
			a.Refused = status.Refusal{Until: Built.Add(40 * time.Minute), Status: 401}
		})},
		Routed{Account: side},
	)
	refusedAgain.Events = []status.Event{
		{ID: 22, At: Built.Add(-20 * time.Minute), Kind: status.EventRefused, Account: "work", Until: Built.Add(40 * time.Minute), Status: 401},
		{ID: 21, At: Built.Add(-50 * time.Minute), Kind: status.EventRefused, Account: "work", Until: Built.Add(-35 * time.Minute), Status: 401},
	}
	// Reset by hand: the use dropped and the reset kept.
	restarted := Router(policy, nil,
		Routed{Account: readAt("work",
			quota.Window{Key: "5h", Label: labels["5h"], Utilization: 0.1, ResetsAt: Built.Add(3 * time.Hour), RestartedAt: Built.Add(-time.Hour)},
			windowIn("7d", 0.4, 3*day),
		)},
		Routed{Account: side},
	)
	// A fifth's reserve caps below the 90% a warning's posted at.
	cappedSession := with(readAt("work", windowIn("5h", 0.85, 2*time.Hour), windowIn("7d", 0.4, 3*day)), reservingAFifth)
	workSessionCapped := AccountFacts{Routing: status.RoutingCapped, CapHolds: true, OutOfQuota: true, Back: Built.Add(2 * time.Hour), Windows: map[string]WindowFacts{
		"5h": {Kind: status.WindowCapped, At: Built.Add(2 * time.Hour), Used: 0.85, Next: Built.Add(2 * time.Hour), Capped: true, CappedAsRead: true},
		"7d": {Kind: status.WindowOpen, At: Built.Add(3 * day), Used: 0.4, Next: Built.Add(3 * day)},
	}}
	// side's run-out is projected from when it was read, not from now.
	unanswered := Router(policy, nil,
		Routed{Account: cappedSession},
		Routed{Account: readAt("side", windowIn("5h", 0.85, 2*time.Hour), windowIn("7d", 0.2, 5*day)), Rate: 1.2},
	)
	unanswered.Events = []status.Event{{
		ID: 23, At: Built.Add(-30 * time.Minute), Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Until: Built.Add(2 * time.Hour), Reserve: 0.2,
	}}
	unansweredWork := workSessionCapped
	unansweredWork.CapSince = Built.Add(-30 * time.Minute)
	// Back once the later, the cap, lifts. A fifth's reserve keeps both windows
	// short of the 90% warning.
	limitAndCap := Router(policy, nil,
		Routed{Account: with(readAt("work", windowIn("5h", 0.5, 3*time.Hour), windowIn("7d", 0.85, 70*time.Minute)), func(a *status.Account) {
			reservingAFifth(a)
			a.Limit = status.Limit{ID: 8, Until: Built.Add(40 * time.Minute)}
		})},
		Routed{Account: side},
	)
	limitAndCap.Events = []status.Event{{
		ID: 24, At: Built.Add(-20 * time.Minute), Kind: status.EventLimit, Account: "work", Until: Built.Add(40 * time.Minute), Limit: 8,
	}}
	// The session's cap joined the Fable week's later, holding every request.
	fableCapped := func(began time.Duration) status.Document {
		doc := Router(policy, nil,
			Routed{Account: with(readAt("work", windowIn("5h", 0.95, 2*time.Hour), windowIn("7d", 0.4, 3*day), windowIn("7d_oi", 0.95, 3*day)), reserving)},
			Routed{Account: side},
		)
		doc.Events = []status.Event{{
			ID: 25, At: Built.Add(began), Kind: status.EventCap, Account: "work", Windows: []string{"7d_oi", "5h"},
			Joined: map[string]time.Time{"5h": Built.Add(-10 * time.Minute)}, Until: Built.Add(3 * day), Reserve: 0.1,
		}}
		return doc
	}
	workFableCapped := AccountFacts{
		Routing: status.RoutingCapped, CapHolds: true, OutOfQuota: true, CapSince: Built.Add(-10 * time.Minute), Back: Built.Add(2 * time.Hour),
		Windows: map[string]WindowFacts{
			"5h":    {Kind: status.WindowCapped, At: Built.Add(2 * time.Hour), Used: 0.95, Next: Built.Add(2 * time.Hour), Capped: true, CappedAsRead: true},
			"7d":    {Kind: status.WindowOpen, At: Built.Add(3 * day), Used: 0.4, Next: Built.Add(3 * day)},
			"7d_oi": {Kind: status.WindowCapped, At: Built.Add(3 * day), Used: 0.95, Next: Built.Add(3 * day), Capped: true, CappedAsRead: true},
		},
	}
	// An answer named both, so the session joined the Fable week's limit.
	fableSpent := Router(policy, nil,
		Routed{Account: with(readAt("work", spentIn("5h", 1, 40*time.Minute), windowIn("7d", 0.6, 3*day), spentIn("7d_oi", 1, 2*day)), func(a *status.Account) {
			a.Limit = status.Limit{ID: 9, Windows: []string{"7d_oi", "5h"}, Until: Built.Add(40 * time.Minute)}
		})},
		Routed{Account: side},
	)
	fableSpent.Events = []status.Event{{
		ID: 26, At: Built.Add(-day), Kind: status.EventLimit, Account: "work", Windows: []string{"7d_oi", "5h"},
		Joined: map[string]time.Time{"5h": Built.Add(-20 * time.Minute)}, Until: Built.Add(2 * day), Limit: 9,
	}}
	workFableSpent := AccountFacts{
		Routing: status.RoutingLimited, Held: true, OutOfQuota: true, LimitHolds: true, LimitSince: Built.Add(-20 * time.Minute), Back: Built.Add(40 * time.Minute),
		Windows: map[string]WindowFacts{
			"5h": {
				Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 1, Next: Built.Add(40 * time.Minute),
				Held: true, Since: Built.Add(-20 * time.Minute),
			},
			"7d": workLimited.Windows["7d"],
			"7d_oi": {
				Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 1, Next: Built.Add(2 * day),
				Held: true, Since: Built.Add(-day),
			},
		},
	}
	moments := []HardMoment{
		{
			Name: "just after a reset, before the reread",
			Doc: Router(policy, nil,
				Routed{Account: readAt("work", windowIn("5h", 0.8, time.Hour), windowIn("7d", 0.5, 2*day))},
				Routed{Account: readAt("side", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.7, 30*time.Minute))},
			),
			Now: Built.Add(time.Hour + 5*time.Second),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingIdle, Idle: true, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowNotStarted, ResetSinceRead: true, Lapsed: true},
					"7d": {Kind: status.WindowOpen, At: Built.Add(2 * day), Used: 0.5, Next: Built.Add(2 * day)},
				}},
				"side": {Routing: status.RoutingNext, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(30*time.Minute + 7*day), Next: Built.Add(30*time.Minute + 7*day), ResetSinceRead: true},
				}},
			}},
		},
		{
			Name: "a failed read after an earlier one",
			Doc: Router(policy, nil,
				Routed{Account: with(readAt("work", windowIn("5h", 0.7, 2*time.Hour), windowIn("7d", 0.4, 3*day)), func(a *status.Account) {
					a.FetchedAt, a.Error = Built.Add(-20*time.Minute), "HTTP 529 · Overloaded"
				}), Rate: 0.3},
				Routed{Account: side},
			),
			Now: Built.Add(5 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingPressed, CanRise: true, Pressed: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowStale, Stale: status.StaleFailed, At: Built.Add(-20 * time.Minute), Used: 0.7, Next: Built.Add(2 * time.Hour), Out: Built.Add(time.Hour)},
					"7d": {Kind: status.WindowStale, Stale: status.StaleFailed, At: Built.Add(-20 * time.Minute), Used: 0.4, Next: Built.Add(3 * day)},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "its token refused",
			Doc: Router(policy, nil,
				Routed{Account: with(readAt("work", windowIn("5h", 0.4, 2*time.Hour), windowIn("7d", 0.5, 2*day)), func(a *status.Account) {
					a.Refused = status.Refusal{Until: Built.Add(time.Hour), Status: 401}
				}), Rate: 0.4},
				Routed{Account: side},
			),
			Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingRefused, Back: Built.Add(time.Hour), Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built, Used: 0.4, Next: Built.Add(2 * time.Hour), Out: Built.Add(90 * time.Minute)},
					"7d": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built, Used: 0.5, Next: Built.Add(2 * day)},
				}},
				"side": sideOpen,
			}},
		},
		{
			// Refused, the account gets nothing till a read comes back clean.
			Name: "its subscription ended, its 5-hour reset since it was read",
			Doc: Router(policy, nil,
				Routed{Account: with(readAt("work", windowIn("5h", 0.7, 2*time.Minute), windowIn("7d", 0.4, 3*day)), func(a *status.Account) {
					a.FetchedAt, a.Error, a.RefusedRead = Built.Add(-20*time.Minute), "HTTP 403 · OAuth authentication is currently not allowed for this organ", quota.SubscriptionEnded
				})},
				Routed{Account: side},
			),
			Now: Built.Add(5 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingLapsed, Idle: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowNotStarted, ResetSinceRead: true, Lapsed: true},
					"7d": {Kind: status.WindowStale, Stale: status.StaleLapsed, At: Built.Add(-20 * time.Minute), Used: 0.4, Next: Built.Add(3 * day)},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "a stale document, built three hours before now",
			Doc: Router(policy, nil,
				Routed{Account: readAt("work", windowIn("5h", 0.4, 2*time.Hour), windowIn("7d", 0.6, 4*day))},
				Routed{Account: readAt("side", windowIn("5h", 0.1, 4*time.Hour), windowIn("7d", 0.3, 5*day))},
			),
			Now: Built.Add(3 * time.Hour),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingIdle, Idle: true, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowNotStarted, ResetSinceRead: true, Lapsed: true},
					"7d": {
						Kind: status.WindowRunsOut, At: Built.Add(2 * day), Used: 0.6, Next: Built.Add(4 * day),
						RunsOut: true, RunsOutAhead: true, Out: Built.Add(2 * day),
					},
				}},
				"side": {Routing: status.RoutingNext, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(4 * time.Hour), Used: 0.1, Next: Built.Add(4 * time.Hour)},
					"7d": {
						Kind: status.WindowRunsOut, At: Built.Add(112 * time.Hour), Used: 0.3, Next: Built.Add(5 * day),
						RunsOut: true, RunsOutAhead: true, Out: Built.Add(112 * time.Hour),
					},
				}},
			}},
		},
		{
			Name: "its session lapsed", Doc: lapsed, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "work", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingIdle, Idle: true, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowNotStarted, Lapsed: true},
					"7d": {Kind: status.WindowOpen, At: Built.Add(3 * day), Used: 0.3, Next: Built.Add(3 * day)},
				}},
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: sideOpen.Windows},
			}},
		},
		{
			Name: "a week at its reserve when built", Doc: capped(nil), Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workCapped, "side": sideOpen}},
		},
		{
			Name: "a week at its reserve when built, then reset", Doc: capped(nil), Now: Built.Add(time.Hour + time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingOpen, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(time.Hour + 7*day), Next: Built.Add(time.Hour + 7*day), ResetSinceRead: true, CappedAsRead: true},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "a week at its reserve when built, the global pin naming it", Doc: capped([]string{"work"}), Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "work", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingCappedPinned, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(time.Hour), Used: 0.92, Next: Built.Add(time.Hour)},
				}},
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: sideOpen.Windows},
			}},
		},
		{
			Name: "every account at its cap, none with room", Doc: everyCapped, Now: Built.Add(10 * time.Minute),
			Want: Facts{Accounts: map[string]AccountFacts{
				"work": workCapped,
				"side": {Routing: status.RoutingCapped, CapHolds: true, OutOfQuota: true, Back: Built.Add(4 * time.Hour), Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowCapped, At: Built.Add(4 * time.Hour), Used: 0.95, Next: Built.Add(4 * time.Hour), Capped: true, CappedAsRead: true},
					"7d": sideOpen.Windows["7d"],
				}},
			}},
		},
		{
			// side reaches its reserve before its reset but not its limit, and the pin
			// spends the reserve.
			Name: "the global pin naming both, the better under pressure only at its reserve",
			Doc: Router(policy, []string{"work", "side"},
				Routed{Account: readAt("work", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.3, 4*day))},
				Routed{Account: with(readAt("side", windowIn("5h", 0.4, 2*time.Hour), windowIn("7d", 0.3, 2*day)), reserving), Rate: 0.26},
			),
			Now: Built.Add(5 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingOpen, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(4 * day), Used: 0.3, Next: Built.Add(4 * day)},
				}},
				"side": {Routing: status.RoutingNext, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(2 * time.Hour), Used: 0.4, Next: Built.Add(2 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(2 * day), Used: 0.3, Next: Built.Add(2 * day)},
				}},
			}},
		},
		{
			Name: "a limit holding", Doc: limited, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workLimited, "side": sideOpen}},
		},
		{
			Name: "a limit holding, then lifted", Doc: limited, Now: Built.Add(41 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingIdle, Idle: true, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowNotStarted, ResetSinceRead: true, Lapsed: true},
					"7d": {
						Kind: status.WindowRunsOut, At: Built.Add(64 * time.Hour), Used: 0.6, Next: Built.Add(3 * day),
						RunsOut: true, RunsOutAhead: true, Out: Built.Add(64 * time.Hour),
					},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "a limit naming no window holding", Doc: unnamed(nil, unchanged, side), Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workUnnamed, "side": sideOpen}},
		},
		{
			Name: "a limit moving the session it refused, at once",
			Doc:  limitMoving("41e0b7c3"), Now: Built.Add(time.Second),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workMoving(1), "side": sideOpen}},
		},
		{
			Name: "a limit moving a second session, at its next request",
			Doc:  limitMoving("41e0b7c3", "9c2e5a1d"), Now: Built.Add(time.Second),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workMoving(2), "side": sideOpen}},
		},
		{
			Name: "the global pin's one account held back, new sessions going elsewhere",
			Doc:  unnamed([]string{"work"}, unchanged, side), Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workUnnamed, "side": sideOpen}},
		},
		{
			Name: "no account able to take a request",
			Doc:  unnamed(nil, unchanged, with(side, tokenRefused)), Now: Built.Add(10 * time.Minute),
			Want: Facts{Accounts: map[string]AccountFacts{
				"work": workUnnamed,
				"side": {Routing: status.RoutingRefused, Back: Built.Add(time.Hour), Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built, Used: 0.1, Next: Built.Add(4 * time.Hour)},
					"7d": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built, Used: 0.2, Next: Built.Add(5 * day)},
				}},
			}},
		},
		{
			// The token's refusal ends after the limit, and the windows are back then.
			Name: "its token refused, a limit naming no window holding",
			Doc:  unnamed(nil, tokenRefused, side),
			Now:  Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {
					Routing: status.RoutingLimited, Held: true, OutOfQuota: true, LimitHolds: true, Back: Built.Add(time.Hour),
					Windows: map[string]WindowFacts{
						"5h": {
							Kind: status.WindowLimited, At: Built.Add(time.Hour), Used: 0.5, Next: Built.Add(3 * time.Hour),
							Held: true, Out: Built.Add(2 * time.Hour),
						},
						"7d": {
							Kind: status.WindowLimited, At: Built.Add(time.Hour), Used: 0.6, Next: Built.Add(3 * day),
							Held: true, Out: Built.Add(64 * time.Hour),
						},
					},
				},
				"side": sideOpen,
			}},
		},
		{
			// Only a clean read lifts the hold, so when work's back isn't known.
			Name: "its subscription ended, a limit naming no window holding",
			Doc:  unnamed(nil, subscriptionEnded, side),
			Now:  Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {
					Routing: status.RoutingLapsed, Held: true, OutOfQuota: true, LimitHolds: true,
					Windows: map[string]WindowFacts{
						"5h": {Kind: status.WindowLimited, Used: 0.5, Next: Built.Add(3 * time.Hour), Held: true, Out: Built.Add(2 * time.Hour)},
						"7d": {Kind: status.WindowLimited, Used: 0.6, Next: Built.Add(3 * day), Held: true, Out: Built.Add(64 * time.Hour)},
					},
				},
				"side": sideOpen,
			}},
		},
		{
			Name: "one account without a token, another not read yet",
			Doc: Router(policy, nil,
				Routed{ID: "work", Label: "work"},
				Routed{ID: "side", Label: "side", TokenSet: true},
			),
			Now: Built.Add(time.Minute),
			Want: Facts{Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingTokenless, Windows: map[string]WindowFacts{}},
				"side": {Routing: status.RoutingUnread, Windows: map[string]WindowFacts{}},
			}},
		},
		{
			Name: "its first read failed, nothing read before",
			Doc: Router(policy, nil,
				Routed{ID: "work", Label: "work", TokenSet: true, Error: "HTTP 529 · Overloaded"},
				Routed{Account: side},
			),
			Now: Built.Add(time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingUnreadable, Windows: map[string]WindowFacts{}},
				"side": sideOpen,
			}},
		},
		{
			Name: "its first read refused, its subscription ended, nothing read before",
			Doc: Router(policy, nil,
				Routed{ID: "work", Label: "work", TokenSet: true, Error: "HTTP 403 · OAuth authentication is currently not allowed for this organ", RefusedRead: quota.SubscriptionEnded},
				Routed{Account: side},
			),
			Now: Built.Add(time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingLapsed, Windows: map[string]WindowFacts{}},
				"side": sideOpen,
			}},
		},
		{
			Name: "its token refused before anything was read",
			Doc: Router(policy, nil,
				Routed{ID: "work", Label: "work", TokenSet: true, Refused: status.Refusal{Until: Built.Add(time.Hour), Status: 401}},
				Routed{Account: side},
			),
			Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingRefused, Back: Built.Add(time.Hour), Windows: map[string]WindowFacts{}},
				"side": sideOpen,
			}},
		},
		{
			Name: "its read refused its token",
			Doc: Router(policy, nil,
				Routed{Account: with(readAt("work", windowIn("5h", 0.4, 2*time.Hour), windowIn("7d", 0.5, 2*day)), func(a *status.Account) {
					a.FetchedAt, a.Error, a.RefusedRead = Built.Add(-20*time.Minute), "HTTP 401 · Invalid bearer token", quota.TokenRefused
				})},
				Routed{Account: side},
			),
			Now: Built.Add(5 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingRefused, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built.Add(-20 * time.Minute), Used: 0.4, Next: Built.Add(2 * time.Hour)},
					"7d": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built.Add(-20 * time.Minute), Used: 0.5, Next: Built.Add(2 * day)},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "probed, of several accounts",
			Doc: Probed(policy,
				readAt("work", windowIn("5h", 0.3, 3*time.Hour), windowIn("7d", 0.5, 2*day)),
				readAt("side", windowIn("5h", 0.6, time.Hour), windowIn("7d", 0.05, 6*day)),
			),
			Now: Built.Add(time.Minute),
			Want: Facts{Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingOpen, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(2 * day), Used: 0.5, Next: Built.Add(2 * day)},
				}},
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(time.Hour), Used: 0.6, Next: Built.Add(time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(6 * day), Used: 0.05, Next: Built.Add(6 * day)},
				}},
			}},
		},
		{
			Name: "probed, of one account, with no room",
			Doc:  Probed(policy, readAt("work", windowIn("5h", 0.3, 3*time.Hour), spentIn("7d", 1, 2*day))),
			Now:  Built.Add(time.Minute),
			Want: Facts{Next: "work", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingLimited, Held: true, OutOfQuota: true, Back: Built.Add(2 * day), Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 0.3, Next: Built.Add(3 * time.Hour), Held: true, WithAccount: true},
					"7d": {Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 1, Next: Built.Add(2 * day), Held: true},
				}},
			}},
		},
		{
			Name: "probed, one of several at its limit",
			Doc:  Probed(policy, readAt("work", spentIn("5h", 1, 40*time.Minute), windowIn("7d", 0.6, 3*day)), side),
			Now:  Built.Add(time.Minute),
			Want: Facts{Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingLimited, Held: true, OutOfQuota: true, Back: Built.Add(40 * time.Minute), Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 1, Next: Built.Add(40 * time.Minute), Held: true},
					"7d": workLimited.Windows["7d"],
				}},
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: sideOpen.Windows},
			}},
		},
		{
			Name: "a week at its limit, reset since read, before the reread", Doc: weekOut, Now: Built.Add(time.Hour + 5*time.Second),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingOpen, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(time.Hour + 7*day), Next: Built.Add(time.Hour + 7*day), ResetSinceRead: true},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "a model's own window at its limit, its account open to the rest", Doc: fableOut, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "work", Accounts: map[string]AccountFacts{
				"work": {
					Routing: status.RoutingModelLimited, Held: true, CanRise: true, LimitHolds: true, LimitSince: Built.Add(-3 * time.Hour),
					Windows: map[string]WindowFacts{
						"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.3, Next: Built.Add(3 * time.Hour)},
						"7d": {Kind: status.WindowOpen, At: Built.Add(3 * day), Used: 0.4, Next: Built.Add(3 * day)},
						"7d_oi": {
							Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 1, Next: Built.Add(2 * day),
							Held: true, Since: Built.Add(-3 * time.Hour),
						},
					},
				},
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: sideOpen.Windows},
			}},
		},
		{
			// The week's limit holds windows that read as having room.
			Name: "a week at its limit, its session and a model's own week held with it", Doc: weekLimited, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {
					Routing: status.RoutingLimited, Held: true, OutOfQuota: true, LimitHolds: true, LimitSince: Built.Add(-day), Back: Built.Add(2 * day),
					Windows: map[string]WindowFacts{
						"5h": {
							Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 0.3, Next: Built.Add(3 * time.Hour),
							Held: true, WithAccount: true, Since: Built.Add(-day),
						},
						"7d": {Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 1, Next: Built.Add(2 * day), Held: true, Since: Built.Add(-day)},
						"7d_oi": {
							Kind: status.WindowLimited, At: Built.Add(2 * day), Used: 0.4, Next: Built.Add(2 * day),
							Held: true, WithAccount: true, Since: Built.Add(-day),
						},
					},
				},
				"side": sideOpen,
			}},
		},
		{
			// The week's cap holds windows that read as having room.
			Name: "a week at its cap, its session and a model's own week held with it", Doc: weekCapped, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {
					Routing: status.RoutingCapped, CapHolds: true, OutOfQuota: true, Back: Built.Add(2 * day),
					Windows: map[string]WindowFacts{
						"5h":    {Kind: status.WindowCapped, At: Built.Add(2 * day), Used: 0.3, Next: Built.Add(3 * time.Hour), WithAccount: true},
						"7d":    {Kind: status.WindowCapped, At: Built.Add(2 * day), Used: 0.92, Next: Built.Add(2 * day), Capped: true, CappedAsRead: true},
						"7d_oi": {Kind: status.WindowCapped, At: Built.Add(2 * day), Used: 0.4, Next: Built.Add(2 * day), WithAccount: true},
					},
				},
				"side": sideOpen,
			}},
		},
		{
			Name: "the global pin set from the command line to an account at its limit", Doc: pinnedToLimited, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workLimited, "side": sideOpen}},
		},
		{
			Name: "its token refused again, after a refusal lifted early", Doc: refusedAgain, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingRefused, RefusedSince: Built.Add(-20 * time.Minute), Back: Built.Add(40 * time.Minute), Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built, Used: 0.3, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowStale, Stale: status.StaleRefused, At: Built, Used: 0.5, Next: Built.Add(2 * day)},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "a 5-hour window restarted by hand", Doc: restarted, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "work", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingNext, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(3 * time.Hour), Used: 0.1, Next: Built.Add(3 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(3 * day), Used: 0.4, Next: Built.Add(3 * day)},
				}},
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: sideOpen.Windows},
			}},
		},
		{
			// Probing tells of no event.
			Name: "probed, one of several at its cap", Doc: Probed(policy, cappedSession, side), Now: Built.Add(time.Minute),
			Want: Facts{Accounts: map[string]AccountFacts{
				"work": workSessionCapped,
				"side": {Routing: status.RoutingOpen, CanRise: true, Windows: sideOpen.Windows},
			}},
		},
		{
			// The last document's run-outs stay put as now moves on, so side's is past.
			Name: "the router not answering for 10 minutes", Doc: unanswered, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": unansweredWork,
				"side": {Routing: status.RoutingPressed, CanRise: true, Pressed: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(2 * time.Hour), Used: 0.85, Next: Built.Add(2 * time.Hour)},
					"7d": sideOpen.Windows["7d"],
				}},
			}},
		},
		{
			Name: "a limit and the cap holding at once, the cap the later", Doc: limitAndCap, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {
					Routing: status.RoutingLimited, Held: true, CapHolds: true, OutOfQuota: true, LimitHolds: true, LimitSince: Built.Add(-20 * time.Minute),
					Back: Built.Add(70 * time.Minute),
					Windows: map[string]WindowFacts{
						"5h": {
							Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 0.5, Next: Built.Add(3 * time.Hour),
							Held: true, Since: Built.Add(-20 * time.Minute), RunsOutAhead: true, Out: Built.Add(72 * time.Minute),
						},
						"7d": {
							Kind: status.WindowLimited, At: Built.Add(40 * time.Minute), Used: 0.85, Next: Built.Add(70 * time.Minute),
							Held: true, Since: Built.Add(-20 * time.Minute), Capped: true, CappedAsRead: true,
						},
					},
				},
				"side": sideOpen,
			}},
		},
		{
			Name: "the global pin naming one account, a pool of one",
			Doc: Router(policy, []string{"side"},
				Routed{Account: readAt("work", windowIn("5h", 0.4, 2*time.Hour), windowIn("7d", 0.5, 2*day))},
				Routed{Account: side},
			),
			Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{
				"work": {Routing: status.RoutingOpen, CanRise: true, Windows: map[string]WindowFacts{
					"5h": {Kind: status.WindowOpen, At: Built.Add(2 * time.Hour), Used: 0.4, Next: Built.Add(2 * time.Hour)},
					"7d": {Kind: status.WindowOpen, At: Built.Add(2 * day), Used: 0.5, Next: Built.Add(2 * day)},
				}},
				"side": sideOpen,
			}},
		},
		{
			Name: "a model's own week at its cap since the day before, the session joining it", Doc: fableCapped(-day), Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workFableCapped, "side": sideOpen}},
		},
		{
			Name: "a model's own week at its cap since the session's period began, the session joining it", Doc: fableCapped(-time.Hour), Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workFableCapped, "side": sideOpen}},
		},
		{
			Name: "a model's own week at its limit since the day before, the session joining it", Doc: fableSpent, Now: Built.Add(10 * time.Minute),
			Want: Facts{Next: "side", Accounts: map[string]AccountFacts{"work": workFableSpent, "side": sideOpen}},
		},
	}
	for i := range moments {
		moments[i].Doc = moments[i].Doc.WorkedOut(policy)
	}
	return moments
}

// Rate is the session's use over the last half hour, 0 if not known.
type Routed struct {
	status.Account
	Rate float64
}

// trails works Rate back into two readings, half an hour apart.
func (r Routed) trails(policy score.Policy, gen time.Time) map[string][]score.Reading {
	session, ok := r.Window(policy.Pressure)
	if !ok || r.Rate == 0 {
		return nil
	}
	from := gen.Add(-score.Recent)
	return map[string][]score.Reading{session.Key: {
		{At: from, Utilization: max(session.Utilization-r.Rate*score.Recent.Hours(), 0)},
		{At: r.FetchedAt, Utilization: session.Utilization},
	}}
}

// Router builds a document as the router does, before it's worked out.
func Router(policy score.Policy, pinned []string, accounts ...Routed) status.Document {
	gen := Built
	doc := status.Document{GeneratedAt: gen, Source: status.SourceRouter, Router: status.Health{Healthy: true}}
	if len(pinned) > 0 {
		doc.Pin = status.Pin{Accounts: pinned, Since: gen.Add(-time.Hour)}
	}
	for _, r := range accounts {
		a := r.AsOf(policy, gen)
		if a.TokenSet {
			trails := r.trails(policy, gen)
			a.Pressure = status.PressureFrom(policy, status.Pressing{
				ID: a.ID, Reserve: a.Reserve, Latest: r.Windows, Trails: trails, Spent: slices.Contains(pinned, a.ID), Shut: a.Shut(gen, policy),
			}, gen)
			a.Rates = status.RatesOf(r.Windows, trails, nil, gen)
		}
		doc.Accounts = append(doc.Accounts, a)
	}
	doc.Best, doc.Primary = status.Best(policy, doc.Accounts, pinned, gen), status.PrimaryOf(doc.Accounts)
	return doc
}

// Probed builds a document as probing does, before it's worked out.
func Probed(policy score.Policy, accounts ...status.Account) status.Document {
	doc := status.Document{GeneratedAt: Built, Source: status.SourceProbe, Fallback: status.Fallback{Router: status.RouterNotRunning}}
	for _, a := range accounts {
		doc.Accounts = append(doc.Accounts, a.AsOf(policy, Built))
	}
	doc.Best, doc.Primary = status.ProbedBest(policy, doc.Accounts, Built), status.PrimaryOf(doc.Accounts)
	return doc
}

var labels = map[string]string{"5h": "Session", "7d": "Week", "7d_oi": "Fable week"}

func windowIn(key string, used float64, resetsIn time.Duration) quota.Window {
	return quota.Window{Key: key, Label: labels[key], Utilization: used, ResetsAt: Built.Add(resetsIn)}
}

func spentIn(key string, used float64, resetsIn time.Duration) quota.Window {
	w := windowIn(key, used, resetsIn)
	w.Status = quota.StatusRejected
	return w
}

func readAt(id string, windows ...quota.Window) status.Account {
	return status.Account{ID: id, Label: id, TokenSet: true, FetchedAt: Built, Windows: windows}
}

func with(a status.Account, change func(*status.Account)) status.Account {
	change(&a)
	return a
}

func reserving(a *status.Account) {
	a.Reserve = 0.1
}

func reservingAFifth(a *status.Account) {
	a.Reserve = 0.2
}

func readEarlier(at time.Time) func(*status.Account) {
	return func(a *status.Account) {
		a.FetchedAt = at
	}
}
