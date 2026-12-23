package capture

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// accountWorld is a frame's accounts at its moment. history makes both the
// document and the records; the other fields are what readings don't hold.
type accountWorld struct {
	accounts   config.Accounts
	history    history
	pin        status.Pin
	limits     map[string]status.Limit
	refused    map[string]status.Refusal
	stale      map[string]time.Time
	failed     map[string]failedRead
	sessions   map[string]int
	best       string
	routed     func(now time.Time) []status.Session
	events     []status.Event
	stream     []router.StreamEvent
	traffic    bool
	lines      func(now time.Time) []ledger.Line
	fresh      bool
	tokenLeft  map[string]time.Duration
	unreported unreported
	ownEvents  bool
	learning   bool
	records    func() *records
	gone       []goneAccount
}

func (w accountWorld) document(now time.Time) status.Document {
	at := w.read(now)
	doc := status.Document{
		GeneratedAt: at.UTC(), Source: status.SourceRouter, Pin: w.pin, Router: status.Health{Healthy: true}, Events: toldAt(w.events, at),
	}
	var open []status.Account
	held := w.history.byAccount()
	rises := make(map[string][]rise, len(w.accounts))
	for _, a := range w.accounts {
		st, took := w.account(a, held[a.ID], at)
		doc.Accounts = append(doc.Accounts, st)
		doc.Sessions += st.Sessions
		if !st.Shut(at, claude.Policy()) {
			open = append(open, st)
		}
		rises[a.ID] = took.weekRises
	}
	doc.Best = cmp.Or(w.best, status.Best(claude.Policy(), open, w.pin.Accounts, at))
	doc.Primary = status.PrimaryOf(doc.Accounts)
	doc.Demand = w.demand(rises, at)
	return doc.WorkedOut(claude.Policy())
}

// demand is the last day's rises in Pro weeks: every world's pool has had room
// for a new session all day.
func (w accountWorld) demand(rises map[string][]rise, at time.Time) *status.Demand {
	plans := make([]string, len(w.accounts))
	for i, a := range w.accounts {
		plans[i] = a.Plan
	}
	from := at.Add(-quota.Day)
	var risen []rise
	sizes, _ := ledger.Pricing.Sizes(plans)
	for i, size := range sizes {
		for _, r := range rises[w.accounts[i].ID] {
			if r.at.After(from) {
				risen = append(risen, rise{at: r.at, by: r.by * float64(size)})
			}
		}
	}
	slices.SortStableFunc(risen, func(a, b rise) int { return a.at.Compare(b.at) })
	day := forecast.Day{}.Open(true, from)
	for _, r := range risen {
		day = day.Rose(r.by, r.at)
	}
	rate, over, _ := day.Rate(at)
	if w.learning {
		return &status.Demand{Day: rate, Hours: over.Hours(), Hold: firstDayHold, Learning: true}
	}
	return &status.Demand{Day: rate, Hours: over.Hours(), Hold: worldsHold}
}

// The worlds' sessions stay on their accounts for days.
var worldsHold = []status.HoldPoint{
	{Hours: 1, Share: 1}, {Hours: 3, Share: .99}, {Hours: 6, Share: .97}, {Hours: 12, Share: .93}, {Hours: 24, Share: .85}, {Hours: 48, Share: .7},
}

// firstDayHold is what a router gives with under a day of answers.
var firstDayHold = []status.HoldPoint{
	{Hours: 1, Share: 1}, {Hours: 3, Share: 1}, {Hours: 6, Share: 1}, {Hours: 12, Share: 1}, {Hours: 24, Share: 1}, {Hours: 48, Share: 1},
}

// Rejected is how the provider reports extra usage that isn't turned on.
var extraOff = quota.ExtraUsage{Status: quota.StatusRejected}

const tokenAge = 97 * 24 * time.Hour

func (w accountWorld) account(a config.Account, h history, at time.Time) (status.Account, takenUp) {
	read := w.readAt(a.ID, at)
	st := status.Configured(a).WithTokenTaken(w.tokenTaken(a.ID, at))
	st.TokenSet, st.FetchedAt = true, read.UTC()
	held := w.unreported.forgotten(a.ID, h.before(read), read)
	latest := held.windows(claude.WindowLabel)
	st.Windows, st.Extra = latest, extraOff
	st = st.AsOf(claude.Policy(), at)
	st.Limit, st.Refused, st.Sessions = w.limits[a.ID], w.refused[a.ID], w.sessions[a.ID]
	st.Error, st.RefusedRead = w.failed[a.ID].error, w.failed[a.ID].refused
	took := held.takenUp()
	st.Rates = status.RatesOf(latest, took.trails, took.fastAt(at), at)
	st.Pressure = pressureOf(st, latest, took.trails, w.pin.Has(a.ID), at)
	return st, took
}

func (w accountWorld) tokenTaken(id string, at time.Time) time.Time {
	if left, ok := w.tokenLeft[id]; ok {
		return at.Add(left - claude.SetupTokenLifetime)
	}
	return at.Add(-tokenAge)
}

func (w accountWorld) read(now time.Time) time.Time {
	if w.fresh {
		return now
	}
	return now.Add(-readAgo)
}

func (w accountWorld) readAt(id string, at time.Time) time.Time {
	if stale, ok := w.stale[id]; ok {
		return stale
	}
	return at
}

func (w accountWorld) trails(doc status.Document, now time.Time) []trail {
	held := w.history.byAccount()
	var trails []trail
	for _, a := range doc.Accounts {
		read := held[a.ID].before(w.readAt(a.ID, w.read(now)))
		for _, window := range a.Windows {
			start, _, ok := window.Span()
			if !ok || !window.ResetsAt.After(now) {
				continue
			}
			t := trail{account: a.ID, window: window.Key, start: start}
			for _, r := range read {
				if r.Key == window.Key && !r.At.Before(start) && !r.Window().ResetBy(start) {
					t.readings = append(t.readings, router.HistoryPoint{At: r.At, Utilization: r.Utilization})
				}
			}
			trails = append(trails, t)
		}
	}
	return trails
}

// takenUp is an account's windows as a router holds them that took up the
// readings history as it started.
type takenUp struct {
	trails    map[string][]score.Reading
	fast      map[string]forecast.Fast
	last      map[string]quota.Window
	weekRises []rise
}

type rise struct {
	at time.Time
	by float64
}

func (h history) takenUp() takenUp {
	t := takenUp{trails: make(map[string][]score.Reading), fast: make(map[string]forecast.Fast), last: make(map[string]quota.Window)}
	week := claude.Policy().Perishable
	for _, r := range h {
		kept := r.Window()
		risen, afresh := score.Risen(t.trails[r.Key], t.last[r.Key], kept)
		if afresh {
			t.fast[r.Key] = forecast.Fast{}
		}
		t.fast[r.Key] = t.fast[r.Key].Rose(risen, r.At)
		if r.Key == week && risen > 0 {
			t.weekRises = append(t.weekRises, rise{at: r.At, by: risen})
		}
		t.trails[r.Key], t.last[r.Key] = score.Noted(t.trails[r.Key], t.last[r.Key], kept, r.At), kept
	}
	return t
}

func (t takenUp) fastAt(at time.Time) map[string]float64 {
	rates := make(map[string]float64, len(t.fast))
	for key, f := range t.fast {
		if rate := f.Rate(at); rate >= router.FastLeast && !t.last[key].ResetBy(at) {
			rates[key] = rate
		}
	}
	return rates
}

func pressureOf(st status.Account, latest []quota.Window, trails map[string][]score.Reading, pinned bool, at time.Time) status.Pressure {
	return status.PressureFrom(claude.Policy(), status.Pressing{
		ID: st.ID, Reserve: st.Reserve, Latest: latest, Trails: trails, Spent: pinned, Shut: st.Shut(at, claude.Policy()),
	}, at)
}

// accountWorlds share the year's readings up to today's start. Each world is
// built on first use and kept.
type accountWorlds struct {
	now     time.Time
	year    year
	past    history
	traffic func() ([]filed, []events.Line)
	built   *builtWorlds
}

type builtWorlds struct {
	mu     sync.Mutex
	worlds map[string]func() accountWorld
}

func newAccountWorlds(now time.Time) accountWorlds {
	y := newYear(now)
	traffic := sync.OnceValues(func() ([]filed, []events.Line) {
		return filedOf(heldAsWritten(inTerminals(sessionsLines(now)))), routerEvents(now)
	})
	built := &builtWorlds{worlds: make(map[string]func() accountWorld)}
	return accountWorlds{now: now, year: y, past: y.readings().history(), traffic: traffic, built: built}
}

// Only the accounts are cloned for each caller: the rest of a kept world is
// shared, so not to be changed.
func (a accountWorlds) kept(name string, build func() accountWorld) accountWorld {
	a.built.mu.Lock()
	world, ok := a.built.worlds[name]
	if !ok {
		world = sync.OnceValue(func() accountWorld {
			w := build()
			w.records = sync.OnceValue(func() *records { return a.recordsOf(w) })
			return w
		})
		a.built.worlds[name] = world
	}
	a.built.mu.Unlock()
	w := world()
	w.accounts = slices.Clone(w.accounts)
	return w
}

type level struct {
	at  time.Time
	use float64
}

type todayOf struct {
	worlds accountWorlds
	read   readingsOf
	// Unset, every running Fable week reads 0%: reported but unused.
	fabled bool
}

func (t *todayOf) withFable() *todayOf {
	t.fabled = true
	return t
}

func (t *todayOf) at(hour, minute, second int) time.Time {
	return dayAt(t.worlds.now, today, hour, minute, second)
}

func (t *todayOf) path(w window, from level, to ...level) {
	for _, l := range to {
		t.read.rise(w, from.at, l.at, from.use, l.use, 0.01)
		from = l
	}
}

func (t *todayOf) session(id string, start time.Time, primed bool, to ...level) {
	w := window{account: id, key: sessionKey, resets: start.Add(sessionLength)}
	source := readings.FromAnswer
	if primed {
		source = readings.FromPrime
	}
	t.read.from(w, start, 0, source)
	t.path(w, level{start, 0}, to...)
}

// week rises slowly from where the year left it at 08:00 to just short of to's
// first level at 13:00. The Fable week reaches fable at the last level.
func (t *todayOf) week(id string, fable float64, to ...level) {
	week, fabled, used, fableUsed := t.worlds.year.soFar(id)
	t.path(week, level{t.at(8, 0, 0), hundredths(used)}, slices.Insert(to, 0, level{t.at(13, 0, 0), to[0].use - 0.01})...)
	if fable > hundredths(fableUsed) {
		t.read.at(fabled, to[len(to)-1].at, fable)
	}
}

func (t *todayOf) history(accounts config.Accounts) history {
	h := slices.Concat(t.worlds.past, t.read.history()).of(accounts.IDs())
	if t.fabled {
		return h
	}
	return slices.DeleteFunc(h, func(r readings.Reading) bool {
		return r.Key == modelKey && r.ResetsAt.After(t.worlds.now) && r.Utilization > 0
	})
}

func (a accountWorlds) today() *todayOf {
	return &todayOf{worlds: a}
}

// open is whether personal's readings are the auto world's too.
func (t *todayOf) three(open bool) *todayOf {
	t.work()
	if open {
		t.personal()
	}
	t.side(sidesFable)
	return t
}

func (t *todayOf) work() {
	t.session("work", t.at(7, 5, 0), true, level{t.at(11, 35, 0), .62})
	t.session("work", t.at(12, 10, 0), true, level{t.at(14, 31, 3), .95})
	t.week("work", .12, level{t.at(14, 31, 3), .34})
}

// personal's week, at 65% at 13:32:41 and 66% at 14:20, has the auto pool's
// forecast run out on Saturday at 05:45, before Sunday's 02:00 reset.
func (t *todayOf) personal(after ...level) {
	t.session("personal", t.at(6, 30, 0), false, level{t.at(11, 10, 0), .18})
	t.session("personal", t.at(11, 30, 0), true, slices.Concat([]level{{t.at(14, 40, 0), .39}}, after)...)
	t.week("personal", 0, level{t.at(13, 32, 41), .65}, level{t.at(14, 20, 0), .66})
}

// Only a fabled world shows sidesFable: history drops it from the rest.
const sidesFable = .04

// side is quiet until it takes work's sessions at 14:31.
func (t *todayOf) side(fable float64, after ...level) {
	t.session("side", t.at(0, 31, 0), false, level{t.at(0, 41, 0), .02})
	t.session("side", t.at(8, 47, 0), true, level{t.at(12, 47, 0), .20})
	t.session("side", t.at(13, 50, 0), true, slices.Concat(
		[]level{{t.at(14, 10, 0), .03}, {t.at(14, 31, 0), .03}, {t.at(14, 41, 30), .13}}, after,
	)...)
	t.week("side", fable, level{t.at(14, 40, 0), .78})
}

func (t *todayOf) limited() *todayOf {
	t.session("personal", t.at(5, 50, 0), false, level{t.at(10, 30, 0), .15})
	t.session("personal", t.at(10, 54, 0), true, level{t.at(14, 12, 0), 1})
	t.week("personal", 0, level{t.at(13, 32, 41), .65}, level{t.at(14, 20, 0), .66})
	return t
}

// autoSessions is the last hour's count: six on the three, and eight on the
// seven more of the frames of ten.
var autoSessions = map[string]int{"personal": 2, "side": 4, "client": 3, "lab": 2, "extra": 1, "studio": 2}

// framesChoice marks side ▲ in every auto frame. It's the frames' choice, not
// the scoring's, which would choose personal, or spare of six or ten.
const framesChoice = "side"

// auto is the world of most frames (DASHBOARD-OVERVIEW-SPEC.md, "The sample
// data"): work at its cap till 17:10; personal, the primary, and side open.
func (a accountWorlds) auto() accountWorld {
	return a.kept("auto", func() accountWorld { return a.autoOf(a.today().three(true)) })
}

// fable has work's and side's Fable weeks used, not personal's, so FABLE shows
// personal going without.
func (a accountWorlds) fable() accountWorld {
	return a.kept("fable", func() accountWorld { return a.autoOf(a.today().withFable().three(true)) })
}

func (a accountWorlds) autoOf(t *todayOf) accountWorld {
	accounts := firstAccounts(3)
	return accountWorld{
		accounts: accounts, history: t.history(accounts), sessions: autoSessions, best: framesChoice,
		routed: routedSessions, events: autoEvents(a.now), stream: inFlight(a.now), traffic: true,
	}
}

func (a accountWorlds) learning() accountWorld {
	return a.kept("learning", func() accountWorld {
		w := a.autoOf(a.today().three(true))
		w.learning = true
		return w
	})
}

// fableNearing has side's Fable week at 88%, on pace to run out before it
// resets.
func (a accountWorlds) fableNearing() accountWorld {
	return a.kept("fableNearing", func() accountWorld {
		t := a.today().withFable()
		t.work()
		t.personal()
		t.side(.88)
		return a.autoOf(t)
	})
}

const personalsFable = .09

// With personal's week spent, its 5-hour and Fable week read the limit too,
// with no allowance.
func (a accountWorlds) fableWeekLimit() accountWorld {
	return a.kept("fableWeekLimit", func() accountWorld {
		t := a.today().withFable()
		t.work()
		t.session("personal", t.at(6, 30, 0), false, level{t.at(11, 10, 0), .18})
		t.session("personal", t.at(11, 30, 0), true, level{t.at(14, 40, 0), .39})
		t.week("personal", personalsFable, level{t.at(13, 32, 41), .65}, level{t.at(14, 20, 0), 1})
		t.side(sidesFable)
		w := a.autoOf(t)
		week, _, _, _ := a.year.soFar("personal")
		w.limits = map[string]status.Limit{"personal": {ID: todaysLimit, Windows: []string{weekKey}, Until: week.resets.UTC()}}
		return w
	})
}

// side's plan isn't named, so worth against plans counts 2 of the 3 accounts.
func (a accountWorlds) sidesPlanUnknown() accountWorld {
	w := a.auto()
	w.accounts[2].Plan = ""
	return w
}

func (a accountWorlds) tokensEnding() accountWorld {
	w := a.auto()
	w.tokenLeft = map[string]time.Duration{"work": 21 * 24 * time.Hour, "personal": 5 * 24 * time.Hour}
	return w
}

func (a accountWorlds) tokensUp() accountWorld {
	w := a.auto()
	w.tokenLeft = map[string]time.Duration{"work": 21 * 24 * time.Hour, "personal": 3 * time.Hour, "side": -time.Hour}
	return w
}

func (a accountWorlds) pinned() accountWorld {
	return a.kept("pinned", func() accountWorld {
		accounts := firstAccounts(3)
		return accountWorld{
			accounts: accounts,
			history:  a.today().three(true).history(accounts),
			pin:      status.Pin{Accounts: []string{"personal"}, Since: dayAt(a.now, today, 14, 2, 0).UTC()},
			sessions: map[string]int{"personal": 3, "side": 3},
			events:   ofTheRun(happenings{a.now}.pinnedToPersonal()),
		}
	})
}

func (a accountWorlds) limit() accountWorld {
	return a.kept("limit", func() accountWorld {
		accounts := firstAccounts(3)
		return accountWorld{
			accounts: accounts,
			history:  a.today().three(false).limited().history(accounts),
			limits:   map[string]status.Limit{"personal": personalLimited(a.now)},
			sessions: map[string]int{"side": 6},
			routed:   routedPastPersonalsLimit,
			events:   ofTheRun(happenings{a.now}.atPersonalsLimit()),
		}
	})
}

func personalLimited(now time.Time) status.Limit {
	return status.Limit{ID: todaysLimit, Windows: []string{sessionKey}, Until: dayAt(now, today, 15, 54, 0).UTC()}
}

func (a accountWorlds) badHour() accountWorld {
	return a.kept("badHour", func() accountWorld {
		accounts := firstAccounts(3)
		t := a.today()
		t.session("work", t.at(7, 5, 0), true, level{t.at(11, 35, 0), .62})
		t.session("work", t.at(12, 10, 0), true, level{t.at(14, 15, 0), .95})
		t.week("work", .12, level{t.at(14, 15, 0), .34})
		t.limited()
		t.session("side", t.at(0, 31, 0), false, level{t.at(0, 41, 0), .02})
		t.session("side", t.at(8, 47, 0), true, level{t.at(12, 47, 0), .20})
		t.session("side", t.at(13, 50, 0), true, level{t.at(14, 10, 0), .03}, level{t.at(14, 31, 0), .03}, level{t.at(14, 41, 30), .13})
		t.week("side", .04, level{t.at(14, 40, 0), .78})
		refused := status.Refusal{Until: dayAt(a.now, today, 14, 51, 0).UTC(), Status: 401}
		return accountWorld{
			accounts: accounts,
			history:  t.history(accounts),
			pin:      status.Pin{Accounts: []string{"personal", "side"}, Since: dayAt(a.now, today, 13, 40, 0).UTC()},
			limits:   map[string]status.Limit{"personal": personalLimited(a.now)},
			refused:  map[string]status.Refusal{"work": refused},
			stale:    map[string]time.Time{"work": dayAt(a.now, today, 14, 20, 0)},
			sessions: map[string]int{"side": 6},
			events:   ofTheRun(happenings{a.now}.badHour(refused)),
		}
	})
}

func (a accountWorlds) lapsed() accountWorld {
	return a.kept("lapsed", func() accountWorld {
		accounts := firstAccounts(3)
		t := a.today()
		t.session("work", t.at(7, 5, 0), true, level{t.at(11, 35, 0), .62})
		t.session("work", t.at(12, 10, 0), true, level{t.at(14, 15, 0), .82})
		t.week("work", .12, level{t.at(14, 15, 0), .34})
		t.session("personal", t.at(6, 30, 0), false, level{t.at(11, 10, 0), .18})
		t.session("personal", t.at(11, 30, 0), true, level{t.at(13, 32, 41), .31})
		t.week("personal", 0, level{t.at(13, 32, 41), .65})
		t.side(sidesFable)
		refused := status.Refusal{Until: dayAt(a.now, today, 14, 51, 0).UTC(), Status: 401}
		return accountWorld{
			accounts: accounts,
			history:  t.history(accounts),
			refused:  map[string]status.Refusal{"work": refused},
			stale:    map[string]time.Time{"work": dayAt(a.now, today, 14, 20, 0), "personal": dayAt(a.now, today, 13, 35, 0)},
			failed:   map[string]failedRead{"personal": subscriptionEnded},
			sessions: map[string]int{"side": 6},
			best:     "side",
			events:   ofTheRun(happenings{a.now}.lapsed(refused)),
		}
	})
}

// work kept a 30% reserve the week from 23 September, so Runway stepped back
// draws its cap from 70%, as each reading recorded, not by today's 5%.
func (a accountWorlds) reserveRecorded() accountWorld {
	return a.kept("reserveRecorded", func() accountWorld {
		w := a.autoOf(a.today().three(true))
		from, to := dayStart(a.now, thisWeek-5), dayStart(a.now, thisWeek)
		for i, r := range w.history {
			if r.Account == "work" && !r.At.Before(from) && r.At.Before(to) {
				w.history[i].Reserve = new(0.3)
			}
		}
		return w
	})
}

type failedRead struct {
	error   string
	refused quota.ReadRefusal
}

// The API's message is cut to the 60 characters kept.
var subscriptionEnded = failedRead{
	error:   "HTTP 403 · OAuth authentication is currently not allowed for this organ",
	refused: quota.SubscriptionEnded,
}

// many is the auto world's three and n-3 more: client slowing since 14:10, so it
// lasts to its 17:40 reset; lab running out about 16:05; team at its 5-hour
// limit from 13:58 to 15:30.
func (a accountWorlds) many(n int) accountWorld {
	return a.kept(fmt.Sprint("many ", n), func() accountWorld {
		accounts := firstAccounts(n)
		t := a.today().three(true)
		t.session("client", t.at(7, 35, 0), false, level{t.at(11, 35, 0), .30})
		t.session("client", t.at(12, 40, 0), false, level{t.at(14, 10, 0), .48}, level{t.at(14, 40, 0), .52})
		t.week("client", .08, level{t.at(14, 39, 51), .47})
		t.session("spare", t.at(14, 35, 0), false, level{t.at(14, 41, 0), .04})
		t.week("spare", 0, level{t.at(14, 41, 0), .05})
		t.session("lab", t.at(6, 50, 0), false, level{t.at(10, 50, 0), .40})
		t.session("lab", t.at(11, 55, 0), false, level{t.at(14, 10, 24), .60}, level{t.at(14, 41, 0), .71})
		t.week("lab", .21, level{t.at(14, 41, 1), .58})
		t.session("team", t.at(5, 25, 0), false, level{t.at(9, 25, 0), .50})
		t.session("team", t.at(10, 30, 0), false, level{t.at(13, 58, 0), 1})
		t.week("team", .30, level{t.at(13, 58, 0), .83})
		t.session("extra", t.at(7, 50, 0), false, level{t.at(11, 50, 0), .20})
		t.session("extra", t.at(12, 55, 0), false, level{t.at(14, 20, 0), .22})
		t.week("extra", 0, level{t.at(14, 20, 0), .12})
		t.session("ops", t.at(14, 10, 0), false, level{t.at(14, 40, 0), .06})
		t.week("ops", .02, level{t.at(14, 40, 0), .29})
		t.session("studio", t.at(6, 15, 0), false, level{t.at(10, 15, 0), .30})
		t.session("studio", t.at(11, 20, 0), false, level{t.at(14, 41, 59), .33})
		t.week("studio", .10, level{t.at(14, 41, 59), .41})
		w := accountWorld{accounts: accounts, history: t.history(accounts), sessions: autoSessions, best: framesChoice, events: autoEvents(a.now), traffic: true}
		if n > slices.IndexFunc(tenAccounts, func(a config.Account) bool { return a.ID == "team" }) {
			w.limits = map[string]status.Limit{"team": {ID: todaysLimit, Windows: []string{sessionKey}, Until: dayAt(a.now, today, 15, 30, 0).UTC()}}
		}
		return w
	})
}

// one is work alone under pressure: from 44% at 14:10:30 to 58% at 14:41 has it
// reach its cap about 16:05, before its 17:10 reset.
func (a accountWorlds) one() accountWorld {
	return a.kept("one", func() accountWorld {
		accounts := firstAccounts(1)
		t := a.today()
		t.session("work", t.at(7, 5, 0), true, level{t.at(11, 35, 0), .62})
		t.session("work", t.at(12, 10, 0), true, level{t.at(14, 10, 30), .44}, level{t.at(14, 41, 0), .58})
		t.week("work", 0, level{t.at(14, 40, 0), .34})
		return accountWorld{accounts: accounts, history: t.history(accounts), sessions: map[string]int{"work": 5}}
	})
}

// alone has six sessions, as usage's frame counts them; the dashboard's frames
// of work alone have five or three.
func (a accountWorlds) alone() accountWorld {
	w := a.one()
	w.sessions = map[string]int{"work": 6}
	return w
}

// oneLately lists no sessions, as Accounts' frame draws no SESSIONS.
func (a accountWorlds) oneLately() accountWorld {
	return a.kept("oneLately", func() accountWorld {
		w, h := a.one(), happenings{a.now}
		pressed := h.today(14, 38, 0)
		w.sessions = map[string]int{"work": 3}
		w.events = ofTheRun([]status.Event{
			h.primed(h.today(12, 10, 0), "work", h.today(17, 10, 0)),
			h.started(h.today(14, 12, 30), id7F3A, "work", status.ReasonNew),
			{
				Kind: status.EventPressure, At: pressed, Account: "work", Windows: []string{fiveHourKey},
				Until: w.document(a.now).Accounts[0].Pressure.RunsOut, Since: pressed.Add(-score.Recent),
			},
		})
		return w
	})
}
