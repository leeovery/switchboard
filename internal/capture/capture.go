// Package capture is the visual capture harness: named fixtures of the real
// dashboard and the scenarios behind the README's demos, with every seam faked,
// so nothing dials the router, reads the real install or runs a process.
package capture

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

// Fixture is a named moment of the dashboard, or of setup's screen.
type Fixture struct {
	Name     string
	Size     watch.Size
	Printout bool
	now      time.Time
	router   source
	keys     []tea.KeyPressMsg
	before   earlier
	// An unset view is the Overview. log is the Log's columns kept shown.
	view dashboard.View
	log  dashboard.LogTicks
	// Empty windows prints every one.
	by         dashboard.By
	windows    []string
	theme      theme.Theme
	picked     picked
	colourless bool
	// A zero scale keeps the frames' usual.
	scale float64
	// nil draws at drawnPrices.
	prices *ledger.Table
	// loading leaves the last key's reads under way.
	loading bool
	// A printout reads none of records, accounts, removed or moved.
	records  *records
	accounts config.Accounts
	removed  status.RemovedAccounts
	moved    status.MovedAccounts
	// The zero pool shows none, as before pools.
	pool     status.ShownPool
	nerdFont bool
	setup    *setupShown
}

func (f Fixture) InTheme(t theme.Theme) Fixture {
	f.theme = t
	return f
}

func (f Fixture) WithoutColour() Fixture {
	f.colourless = true
	return f
}

func Names() []string {
	return local().names()
}

func ByName(name string) (Fixture, error) {
	return local().named(name)
}

var local = sync.OnceValue(func() fixtureSet { return setOf(makers(), worldsNow) })

// fixtureSet builds each fixture on first use, as the worlds' year takes a
// while.
type fixtureSet map[string]func() Fixture

type maker interface {
	called() string
	made(worlds func() accountWorlds) Fixture
}

func makers() []maker {
	var all []maker
	for _, p := range printouts {
		all = append(all, p)
	}
	for _, p := range pages {
		all = append(all, p)
	}
	for _, s := range setupScreens {
		all = append(all, s)
	}
	return all
}

func setOf(all []maker, worlds func() accountWorlds) fixtureSet {
	set := make(fixtureSet, len(all))
	for _, m := range all {
		if _, ok := set[m.called()]; ok {
			panic(fmt.Sprintf("capture: two fixtures named %q", m.called()))
		}
		set[m.called()] = sync.OnceValue(func() Fixture { return m.made(worlds) })
	}
	return set
}

func (s fixtureSet) names() []string {
	return slices.Sorted(maps.Keys(s))
}

// The fixture's keys and windows are the caller's own to change.
func (s fixtureSet) named(name string) (Fixture, error) {
	if name == "" {
		return Fixture{}, fmt.Errorf("name a fixture (available: %s)", strings.Join(s.names(), ", "))
	}
	build, ok := s[name]
	if !ok {
		return Fixture{}, fmt.Errorf("unknown fixture %q (available: %s)", name, strings.Join(s.names(), ", "))
	}
	f := build()
	f.keys, f.windows, f.before.keys = slices.Clone(f.keys), slices.Clone(f.windows), slices.Clone(f.before.keys)
	return f, nil
}

type earlier struct {
	by   time.Duration
	keys []tea.KeyPressMsg
}

// localMoment is in time.Local itself: the ledger and views split days in it,
// so worlds are placed wall clock by wall clock, and days fall right across
// summer time.
func localMoment() time.Time {
	return time.Date(2026, time.October, 1, 14, 42, 7, 0, time.Local)
}

var worldsNow = sync.OnceValue(func() accountWorlds { return newAccountWorlds(localMoment()) })

const FramesTheme = "nord"

func framesTheme() theme.Theme {
	t, _ := theme.Builtin(FramesTheme)
	return t
}

// A printout is named after the frame it draws.
type printout struct {
	name    string
	size    watch.Size
	world   func(accountWorlds) accountWorld
	by      dashboard.By
	windows []string
}

var printouts = []printout{
	{name: "usage-160", size: watch.Size{Width: 160, Height: 13}, world: accountWorlds.auto},
	{name: "usage-120", size: watch.Size{Width: 120, Height: 36}, world: accountWorlds.auto},
	{name: "usage-80", size: watch.Size{Width: 80, Height: 38}, world: accountWorlds.auto},
	{name: "usage-52", size: watch.Size{Width: 52, Height: 38}, world: accountWorlds.auto},
	{name: "usage-5h-160", size: watch.Size{Width: 160, Height: 13}, world: accountWorlds.auto, windows: []string{sessionKey}},
	{name: "usage-5h-52", size: watch.Size{Width: 52, Height: 16}, world: accountWorlds.auto, windows: []string{sessionKey}},
	{name: "usage-by-account-160", size: watch.Size{Width: 160, Height: 31}, world: accountWorlds.auto, by: dashboard.ByAccount},
	{name: "usage-by-account-52", size: watch.Size{Width: 52, Height: 38}, world: accountWorlds.auto, by: dashboard.ByAccount},
	{name: "usage-one-account-160", size: watch.Size{Width: 160, Height: 7}, world: accountWorlds.alone},
	{name: "usage-ultra-160", size: watch.Size{Width: 160, Height: 13}, world: accountWorlds.ultra},
	{name: "usage-mixed-160", size: watch.Size{Width: 160, Height: 13}, world: accountWorlds.mixed},
	{name: "usage-mixed-52", size: watch.Size{Width: 52, Height: 30}, world: accountWorlds.mixed},
	{name: "usage-mixed-by-account-160", size: watch.Size{Width: 160, Height: 31}, world: accountWorlds.mixed, by: dashboard.ByAccount},
	{name: "usage-token-160", size: watch.Size{Width: 160, Height: 17}, world: accountWorlds.tokensUp},
	{name: "usage-fable-160", size: watch.Size{Width: 160, Height: 13}, world: accountWorlds.fable},
	{name: "usage-fable-52", size: watch.Size{Width: 52, Height: 46}, world: accountWorlds.fable},
	{name: "usage-fable-by-account-160", size: watch.Size{Width: 160, Height: 37}, world: accountWorlds.fable, by: dashboard.ByAccount},
}

func (p printout) called() string {
	return p.name
}

func (p printout) made(worlds func() accountWorlds) Fixture {
	return p.fixture(worlds())
}

func (p printout) fixture(worlds accountWorlds) Fixture {
	return Fixture{
		Name: p.name, Size: p.size, Printout: true, now: worlds.now, router: routerOf(p.world(worlds), worlds.now),
		by: p.by, windows: p.windows, theme: framesTheme(),
	}
}

// page is a fixture the watch draws. gone stops the router answering goneFor
// before the moment; with goneFor zero, only a key's read finds it gone.
type page struct {
	name     string
	size     watch.Size
	world    func(accountWorlds) accountWorld
	keys     []tea.KeyPressMsg
	before   earlier
	gone     bool
	goneFor  time.Duration
	view     dashboard.View
	log      dashboard.LogTicks
	scale    float64
	loading  bool
	looked   *looked
	pool     status.ShownPool
	nerdFont bool
	picked   picked
}

// picked is what's saved of the themes. The frames' theme is fixed unless it says otherwise.
type picked int

const (
	oneFixed picked = iota
	// The frames' theme for dark, and another for light.
	aPair
	// The theme for dark, and the starter for light.
	aPairWithDay
	// The dashboard opens on the starter, asking.
	noneYet
)

func (p picked) choice(t theme.Theme) theme.Choice {
	switch p {
	case aPair:
		return theme.Choice{Light: "nord-light", Dark: t.Slug}
	case aPairWithDay:
		return theme.Choice{Light: theme.StarterLight, Dark: t.Slug}
	case noneYet:
		return theme.Choice{}
	default:
		return theme.One(t.Slug)
	}
}

// looked is a page's moment as a later look has it: at the earlier one, the
// router listed what listed gives, and no limit had yet moved a session.
type looked struct {
	after  time.Duration
	listed func(now time.Time) []status.Session
}

func (p page) called() string {
	return p.name
}

func (p page) made(worlds func() accountWorlds) Fixture {
	return p.fixture(worlds())
}

func (p page) fixture(worlds accountWorlds) Fixture {
	w, now := p.world(worlds), worlds.now
	if p.looked != nil {
		now = now.Add(p.looked.after)
	}
	router := routerOf(w, now)
	if p.looked != nil {
		was := router
		was.sessions, was.stream = routedInTerminals(p.looked.listed(now.Add(-p.before.by))), nil
		was.doc.Events = slices.DeleteFunc(slices.Clone(was.doc.Events), func(e status.Event) bool { return e.Kind == status.EventLimit })
		router = was.then(now, router)
	}
	if p.gone {
		router = router.goneAt(now.Add(-p.goneFor))
	}
	return Fixture{
		Name: p.name, Size: p.size, now: now, router: router, keys: slices.Clone(p.keys), before: p.before,
		theme: framesTheme(), records: w.records(), accounts: w.accounts, removed: removedOf(w.gone), moved: movedOf(w.gone, p.pool.ID), view: p.view, log: p.log, scale: p.scale, loading: p.loading,
		pool: p.pool, nerdFont: p.nerdFont, picked: p.picked,
	}
}

// Each page is named after its frame, but the page- ones: no frame draws those,
// which are to judge by eye.
var pages = []page{
	{name: "overview-default-160", size: wide(37), world: accountWorlds.auto},
	{name: "overview-pinned-160", size: wide(37), world: accountWorlds.pinned},
	{name: "overview-bad-hour-160", size: wide(37), world: accountWorlds.badHour},
	{name: "overview-lapsed-160", size: wide(37), world: accountWorlds.lapsed},
	{name: "overview-lapsed-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.lapsed},
	{name: "overview-by-account-160", size: wide(42), world: accountWorlds.auto, keys: keysOf("b")},
	{name: "overview-fable-160", size: wide(37), world: accountWorlds.fable},
	{name: "overview-fable-by-account-160", size: wide(42), world: accountWorlds.fable, keys: keysOf("b")},
	{name: "overview-fable-phone-52", size: watch.Size{Width: 52, Height: 66}, world: accountWorlds.fable},
	{name: "overview-fable-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.fable},
	{name: "overview-fable-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.fable},
	{name: "overview-fable-116x44", size: watch.Size{Width: 116, Height: 44}, world: accountWorlds.fable},
	{name: "overview-model-nearing-160", size: wide(37), world: accountWorlds.fableNearing},
	{name: "overview-fable-week-limit-160", size: wide(37), world: accountWorlds.fableWeekLimit},
	{name: "overview-usage-alone-160", size: wide(37), world: accountWorlds.auto, keys: keysOf("r", "c", "l")},
	{name: "overview-everything-160x39", size: wide(39), world: accountWorlds.auto, keys: keysOf("s")},
	{name: "overview-six-accounts-160", size: wide(41), world: manyAccounts(6)},
	{name: "overview-six-running-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.sixRunning, keys: keysOf("s")},
	{name: "overview-ten-accounts-160", size: wide(53), world: manyAccounts(10)},
	{name: "overview-default-216", size: broad(70), world: accountWorlds.auto},
	{name: "overview-sessions-216", size: broad(70), world: accountWorlds.auto, keys: keysOf("s")},
	{name: "overview-everything-216x106", size: broad(106), world: accountWorlds.auto, keys: keysOf("s")},
	{name: "overview-phone-52", size: watch.Size{Width: 52, Height: 66}, world: accountWorlds.auto},
	{name: "overview-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto},
	{name: "overview-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto},
	{name: "overview-138x15", size: watch.Size{Width: 138, Height: 15}, world: accountWorlds.auto},
	{name: "overview-ultra-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.ultra},
	{name: "overview-ultra-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.ultra},
	{name: "overview-mixed-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.mixed},
	{name: "overview-mixed-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.mixed, keys: keysOf("s")},
	{name: "overview-mixed-by-account-160", size: wide(42), world: accountWorlds.mixed, keys: keysOf("b")},
	{name: "overview-acme-160", size: wide(37), world: accountWorlds.acme, pool: acmePool},
	{name: "overview-default-pool-160", size: wide(37), world: accountWorlds.auto, pool: defaultPool},
	{name: "overview-acme-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.acme, pool: acmePool},
	{name: "empty-pool-160", size: wide(37), world: accountWorlds.noAccounts, pool: emptyPool},
	{name: "themes-160", size: wide(37), world: accountWorlds.auto, picked: aPair, keys: keysOf("t")},
	{name: "themes-52x41", size: watch.Size{Width: 52, Height: 41}, world: accountWorlds.auto, picked: aPair, keys: keysOf("t")},
	{name: "themes-fixed-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: keysOf("t")},
	{name: "themes-first-160", size: wide(37), world: accountWorlds.auto, picked: noneYet},
	{name: "themes-first-52x41", size: watch.Size{Width: 52, Height: 41}, world: accountWorlds.auto, picked: noneYet},
	{name: "routing-auto-160", size: wide(37), world: accountWorlds.auto, keys: keysOf("p")},
	{name: "routing-two-160", size: wide(37), world: accountWorlds.auto, keys: slices.Concat(keysOf("p"), tickBelow(2), tickBelow(1))},
	{name: "routing-move-160", size: wide(37), world: accountWorlds.auto, keys: slices.Concat(keysOf("p"), tickBelow(2), keysOf("m"))},
	{name: "routing-limit-160", size: wide(37), world: accountWorlds.limit, keys: slices.Concat(keysOf("p"), tickBelow(3))},
	{name: "routing-mixed-160", size: wide(37), world: accountWorlds.mixed, keys: keysOf("p")},
	{name: "page-routing", size: watch.Size{Width: 160, Height: 40}, world: accountWorlds.auto, keys: slices.Concat(keysOf("p"), tickBelow(2), tickBelow(1), keysOf("m"))},
	{name: "page-routing-phone", size: watch.Size{Width: 52, Height: 36}, world: accountWorlds.auto, keys: slices.Concat(keysOf("p"), tickBelow(2), keysOf("m"))},
	{name: "page-routing-160x16", size: wide(16), world: accountWorlds.auto, keys: keysOf("p")},
	{name: "page-not-answering", size: wide(37), world: accountWorlds.auto, keys: keysOf("R"), gone: true},
	{name: "page-help-scrolled", size: wide(16), world: accountWorlds.auto, keys: keysOf("?", "j", "j", "j")},
	{name: "log-events-160", size: wide(37), world: accountWorlds.auto, keys: toLog("]")},
	{name: "log-requests-160", size: wide(37), world: accountWorlds.auto, keys: toLog()},
	{name: "log-not-live-160", size: wide(37), world: accountWorlds.notLive, keys: toLog(), gone: true, goneFor: notLiveGone},
	{name: "log-requests-phone-52", size: watch.Size{Width: 52, Height: 33}, world: accountWorlds.auto, keys: toLog()},
	{name: "log-requests-90x40", size: watch.Size{Width: 90, Height: 40}, world: accountWorlds.auto, keys: toLog()},
	{name: "log-requests-long-names-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.longNames, keys: toLog()},
	{name: "log-event-details-160", size: wide(37), world: accountWorlds.auto, keys: slices.Concat(toLog("]"), repeated(upKey, 5), []tea.KeyPressMsg{enterKey})},
	{
		name: "log-request-details-160", size: wide(37), world: accountWorlds.auto, keys: []tea.KeyPressMsg{enterKey},
		before: earlier{by: 9*time.Minute + 26*time.Second, keys: slices.Concat(toLog(), repeated(upKey, 30), []tea.KeyPressMsg{downKey})},
	},
	{name: "log-request-broken-160", size: wide(37), world: accountWorlds.auto, keys: slices.Concat(toLog(), repeated(upKey, 7), []tea.KeyPressMsg{enterKey})},
	{name: "log-events-filter-160", size: wide(37), world: accountWorlds.auto, keys: toLog("]", "f")},
	{name: "log-events-lapsed-160", size: wide(37), world: accountWorlds.lapsed, keys: toLog("]")},
	{name: "log-event-details-lapsed-160", size: wide(37), world: accountWorlds.lapsed, keys: slices.Concat(toLog("]"), repeated(upKey, 8), []tea.KeyPressMsg{enterKey})},
	{
		name: "log-requests-filter-160", size: wide(37), world: accountWorlds.auto,
		keys: slices.Concat(toLog("f"), []tea.KeyPressMsg{rightKey}, repeated(downKey, 12)),
	},
	{
		name: "log-requests-filtered-160", size: wide(37), world: accountWorlds.auto, keys: append(toLog("/", "d", "2", "8", "c"), enterKey),
		log: dashboard.LogTicks{}.Toggled(dashboard.LogWorth),
	},
	{name: "page-log-find", size: wide(37), world: accountWorlds.auto, keys: toLog("/", "s", "w")},
	{name: "page-log-help", size: wide(37), world: accountWorlds.auto, keys: toLog("?")},
	{name: "session-moved-160", size: wide(37), world: accountWorlds.auto, keys: toSession("d28c"), scale: storyScale},
	{name: "session-quiet-160", size: wide(37), world: accountWorlds.auto, keys: toSession("9c2e"), scale: storyScale},
	{name: "session-ended-160", size: wide(37), world: accountWorlds.auto, keys: toSession("b9c4"), scale: storyScale},
	{name: "session-resumed-160", size: wide(37), world: accountWorlds.resumed, keys: toSession("f41a"), scale: storyScale},
	{name: "session-fable-used-160", size: wide(37), world: accountWorlds.fable, keys: toSession("d28c"), scale: storyScale},
	{name: "session-fable-unused-160", size: wide(37), world: accountWorlds.resumedFable, keys: toSession("f41a"), scale: storyScale},
	{name: "session-turn-opened-160", size: wide(37), world: accountWorlds.auto, keys: toSession("d28c", downKey, enterKey), scale: storyScale},
	{name: "session-phone-52", size: watch.Size{Width: 52, Height: 32}, world: accountWorlds.auto, keys: toSession("d28c"), scale: storyScale},
	{name: "session-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto, keys: toSession("d28c"), scale: storyScale},
	{name: "session-138x15", size: watch.Size{Width: 138, Height: 15}, world: accountWorlds.auto, keys: toSession("d28c"), scale: storyScale},
	{name: "routing-session-160", size: wide(37), world: accountWorlds.auto, keys: toSession("9c2e", slices.Concat(keysOf("p"), tickBelow(3))...), scale: storyScale},
	{name: "session-mixed-160", size: wide(37), world: accountWorlds.mixed, keys: toSession("d28c"), scale: storyScale},
	{name: "session-mixed-ultra-160", size: wide(37), world: accountWorlds.mixed, keys: toSession("9c2e"), scale: storyScale},
	{name: "page-session-loading", size: wide(37), world: accountWorlds.auto, keys: toSession("d28c"), scale: storyScale, loading: true},
	{name: "accounts-compare-160", size: wide(37), world: accountWorlds.auto, keys: toAccounts()},
	{name: "accounts-compare-month-160", size: wide(37), world: accountWorlds.auto, keys: toAccounts("+")},
	{name: "accounts-compare-12-months-160", size: wide(37), world: accountWorlds.auto, keys: toAccounts("+", "+", "+")},
	{name: "accounts-compare-12-months-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toAccounts("+", "+", "+")},
	{name: "accounts-compare-week-of-14-sep-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toAccounts("<", "<")},
	{name: "accounts-compare-plan-unknown-160", size: wide(37), world: accountWorlds.sidesPlanUnknown, keys: toAccounts()},
	{name: "accounts-compare-ten-160", size: wide(37), world: manyAccounts(10), keys: toAccounts()},
	{name: "accounts-compare-bad-hour-160", size: wide(37), world: accountWorlds.badHour, keys: toAccounts()},
	{name: "accounts-detail-all-160", size: wide(37), world: accountWorlds.auto, keys: toAccounts("]")},
	{name: "accounts-detail-work-160", size: wide(37), world: accountWorlds.auto, keys: toDetail(downKey)},
	{name: "accounts-detail-fable-used-160", size: wide(37), world: accountWorlds.fable, keys: toDetail(downKey)},
	{name: "accounts-detail-fable-unused-160", size: wide(37), world: accountWorlds.fable, keys: toDetail(downKey, downKey)},
	{name: "accounts-detail-12-months-160", size: wide(37), world: accountWorlds.auto, keys: toDetail(append(keysOf("+", "+", "+"), downKey)...)},
	{name: "accounts-detail-limit-160", size: wide(37), world: accountWorlds.badHour, keys: toDetail(downKey, downKey)},
	{name: "accounts-detail-mixed-160", size: wide(37), world: accountWorlds.mixed, keys: toDetail(downKey)},
	{name: "accounts-detail-token-160", size: wide(37), world: accountWorlds.tokensEnding, keys: toDetail(downKey)},
	{name: "accounts-compare-token-160", size: wide(37), world: accountWorlds.tokensEnding, keys: toAccounts()},
	{
		name: "accounts-detail-sessions-160", size: wide(37), world: accountWorlds.auto, view: dashboard.Accounts,
		keys: slices.Concat(keysOf("]"), repeated(downKey, 3), []tea.KeyPressMsg{rightKey, downKey}),
	},
	{
		name: "page-detail-list-focus", size: wide(53), world: accountWorlds.auto, view: dashboard.Accounts,
		keys: slices.Concat(keysOf("]"), repeated(downKey, 3)),
	},
	{
		name: "page-detail-sessions-focus", size: wide(37), world: accountWorlds.auto, view: dashboard.Accounts,
		keys: slices.Concat(keysOf("]"), repeated(downKey, 3), []tea.KeyPressMsg{rightKey, downKey}),
	},
	{name: "accounts-detail-one-160", size: wide(37), world: accountWorlds.oneLately, keys: toAccounts()},
	{name: "accounts-phone-compare-52", size: watch.Size{Width: 52, Height: 48}, world: accountWorlds.auto, keys: toAccounts()},
	{name: "accounts-phone-detail-52", size: watch.Size{Width: 52, Height: 41}, world: accountWorlds.auto, keys: toDetail(downKey)},
	{name: "accounts-phone-compare-plan-unknown-52", size: watch.Size{Width: 52, Height: 48}, world: accountWorlds.sidesPlanUnknown, keys: toAccounts()},
	{name: "accounts-phone-detail-plan-unknown-52", size: watch.Size{Width: 52, Height: 41}, world: accountWorlds.sidesPlanUnknown, keys: toDetail()},
	{name: "accounts-compare-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts()},
	{name: "accounts-compare-last-week-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts("<")},
	{name: "accounts-detail-138x30", size: watch.Size{Width: 138, Height: 30}, world: accountWorlds.auto, keys: toDetail(downKey)},
	{name: "accounts-detail-104x58", size: watch.Size{Width: 104, Height: 58}, world: accountWorlds.auto, keys: toDetail(downKey)},
	{name: "accounts-detail-all-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toAccounts("]")},
	{name: "accounts-detail-work-12-weeks-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toDetail(append(keysOf("+", "+"), downKey)...)},
	{name: "accounts-detail-tue-29-sep-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toDetail(append(keysOf("-", "<", "<"), downKey)...)},
	{name: "accounts-detail-tue-29-sep-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toDetail(append(keysOf("-", "<", "<"), downKey)...)},
	{name: "accounts-detail-tue-29-sep-52x41", size: watch.Size{Width: 52, Height: 41}, world: accountWorlds.auto, keys: toDetail(append(keysOf("-", "<", "<"), downKey)...)},
	{name: "accounts-detail-all-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts("]")},
	{name: "accounts-tokens-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toAccounts("]", "]")},
	{name: "accounts-tokens-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts("]", "]")},
	{name: "accounts-tokens-by-asker-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toAccounts("]", "]", "v", "v", "v")},
	{name: "accounts-tokens-by-asker-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts("]", "]", "v", "v", "v")},
	{name: "accounts-tokens-by-asker-12-months-to-1-oct-2025-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts("]", "]", "v", "v", "v", "+", "+", "+", "<")},
	{name: "accounts-tokens-30-days-to-1-sep-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toAccounts("]", "]", "+", "<")},
	{name: "accounts-tokens-removed-160", size: wide(46), world: accountWorlds.removedTeam, keys: toAccounts("]", "]", "+", "+")},
	{name: "accounts-tokens-moved-160", size: wide(46), world: accountWorlds.movedTeam, keys: toAccounts("]", "]", "+", "+"), pool: defaultPool},
	{name: "accounts-compare-removed-160", size: wide(55), world: accountWorlds.removedTeam, keys: toAccounts("+", "+")},
	{name: "accounts-compare-moved-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.movedTeam, keys: slices.Concat(toAccounts("+", "+"), repeated(keysOf("j")[0], 41)), pool: defaultPool},
	{name: "projects-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toProjects()},
	{name: "projects-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto, keys: toProjects()},
	{name: "projects-104x58", size: watch.Size{Width: 104, Height: 58}, world: accountWorlds.auto, keys: toProjects()},
	{name: "projects-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toProjects()},
	{name: "projects-sessions-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: append(toProjects(), rightKey)},
	{name: "projects-108x24", size: watch.Size{Width: 108, Height: 24}, world: accountWorlds.auto, keys: toProjects()},
	{name: "projects-yesterday-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toProjects("-", "<")},
	{name: "projects-last-week-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toProjects("<")},
	{name: "projects-12-months-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toProjects("+", "+", "+")},
	{name: "projects-many-114x40", size: watch.Size{Width: 114, Height: 40}, world: accountWorlds.manyProjects, keys: toProjects()},
	{name: "sessions-switchboard-160", size: wide(37), world: accountWorlds.scene, keys: toSessions()},
	{name: "sessions-switchboard-fable-160", size: wide(37), world: accountWorlds.sceneFable, keys: toSessions()},
	{name: "sessions-switchboard-fable-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.sceneFable, keys: toSessions()},
	{name: "sessions-list-160", size: wide(37), world: accountWorlds.scene, keys: toSessions("]")},
	{name: "sessions-list-nerd-font-160", size: wide(37), world: accountWorlds.scene, keys: toSessions("]"), nerdFont: true},
	{name: "sessions-switchboard-mixed-160", size: wide(37), world: accountWorlds.mixed, keys: toSessions()},
	{name: "sessions-phone-52", size: phone(33), world: accountWorlds.scene, keys: toSessions()},
	{name: "sessions-list-phone-52", size: phone(33), world: accountWorlds.scene, keys: toSessions("]")},
	{name: "sessions-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.scene, keys: toSessions()},
	{name: "sessions-list-90x40", size: watch.Size{Width: 90, Height: 40}, world: accountWorlds.scene, keys: toSessions("]")},
	{name: "sessions-switchboard-long-names-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.longNames, keys: toSessions()},
	{name: "sessions-list-long-names-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.longNames, keys: toSessions("]")},
	{name: "sessions-list-30-days-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.scene, keys: toSessions("]", "+")},
	{name: "sessions-list-30-days-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.scene, keys: toSessions("]", "+")},
	{
		name: "sessions-list-30-days-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.scene,
		keys: append(toSessions("]", "+"), slices.Repeat(keysOf("j"), toTuesday22)...),
	},
	{name: "sessions-list-sizable-200", size: watch.Size{Width: 200, Height: 37}, world: accountWorlds.sizableValues, keys: toSessions("]")},
	{name: "sessions-list-last-week-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.scene, keys: toSessions("]", "<")},
	{
		name: "sessions-ten-accounts-160", size: wide(37), world: accountWorlds.ten, before: lookedAway(time.Minute), keys: cameBack,
		looked: &looked{listed: inTheFramesOrder(tenSessions)},
	},
	{
		name: "sessions-one-account-160", size: wide(37), world: accountWorlds.aloneOnWork, before: lookedAway(time.Minute), keys: cameBack,
		looked: &looked{listed: inTheFramesOrder(onWork)},
	},
	{
		name: "sessions-pinned-160", size: wide(37), world: accountWorlds.pinnedAtTheLimit, before: lookedAway(time.Minute), keys: cameBack,
		looked: &looked{listed: inTheFramesOrder(sceneSessions)},
	},
	{
		name: "sessions-refused-160", size: wide(37), world: accountWorlds.refusedAt, before: lookedAway(refusedAfter), keys: cameBack,
		looked: &looked{after: refusedAfter, listed: inTheFramesOrder(sceneSessions)},
	},
	{
		name: "sessions-moved-160", size: wide(37), world: accountWorlds.movedAt, before: lookedAway(movedAfter), keys: cameBack,
		looked: &looked{after: movedAfter, listed: inTheFramesOrder(sceneSessions)},
	},
	{
		name: "sessions-moved-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.movedAt, before: lookedAway(movedAfter), keys: cameBack,
		looked: &looked{after: movedAfter, listed: inTheFramesOrder(sceneSessions)},
	},
	{name: "page-sessions-120x30", size: watch.Size{Width: 120, Height: 30}, world: accountWorlds.scene, keys: toSessions()},
	{name: "page-sessions-chosen", size: wide(37), world: accountWorlds.scene, keys: append(toSessions(), repeated(downKey, 4)...)},
	{name: "page-sessions-short", size: wide(14), world: accountWorlds.scene, keys: append(toSessions(), repeated(downKey, 6)...)},
	{name: "page-sessions-not-answering", size: wide(37), world: accountWorlds.scene, keys: toSessions("R"), gone: true},
	{name: "runway-week-160", size: wide(37), world: accountWorlds.auto, keys: toRunway()},
	{name: "runway-stepped-back-160", size: wide(37), world: accountWorlds.auto, keys: append(toRunway(), leftKey, leftKey)},
	{name: "runway-reserve-recorded-160", size: wide(37), world: accountWorlds.reserveRecorded, keys: append(toRunway(), leftKey, leftKey)},
	{name: "runway-ten-accounts-160", size: wide(37), world: manyAccounts(10), keys: toRunway()},
	{name: "runway-mixed-160", size: wide(37), world: accountWorlds.mixed, keys: toRunway()},
	{name: "runway-ultra-160", size: wide(37), world: accountWorlds.ultra, keys: toRunway()},
	{name: "runway-learning-160", size: wide(37), world: accountWorlds.learning, keys: toRunway()},
	{name: "runway-lapsed-160", size: wide(37), world: accountWorlds.lapsed, keys: toRunway()},
	{name: "runway-lapsed-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.lapsed, keys: toRunway()},
	{name: "runway-phone-52", size: phone(33), world: accountWorlds.auto, keys: toRunway()},
	{name: "runway-collapsed-160", size: wide(37), world: accountWorlds.auto, keys: toRunway("a")},
	{name: "runway-collapsed-108x43", size: watch.Size{Width: 108, Height: 43}, world: accountWorlds.auto, keys: toRunway("a")},
	{name: "runway-phone-collapsed-52", size: phone(33), world: accountWorlds.auto, keys: toRunway("a")},
	{name: "runway-138x15", size: watch.Size{Width: 138, Height: 15}, world: accountWorlds.auto, keys: toRunway()},
	{name: "runway-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toRunway()},
	{name: "runway-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto, keys: toRunway()},
	{name: "runway-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toRunway()},
	{name: "runway-added-160", size: wide(37), world: accountWorlds.added, keys: toRunway()},
	{name: "runway-added-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.added, keys: toRunway()},
	{name: "runway-past-the-view-160", size: wide(37), world: accountWorlds.pastTheView, keys: toRunway()},
	{name: "graphs-160x37", size: wide(37), world: accountWorlds.auto, keys: toGraphs()},
	{name: "graphs-lapsed-160x37", size: wide(37), world: accountWorlds.lapsed, keys: toGraphs()},
	{name: "graphs-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto, keys: toGraphs()},
	{name: "graphs-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toGraphs()},
	{name: "graphs-phone-52", size: phone(63), world: accountWorlds.auto, keys: toGraphs()},
	{name: "graphs-four-73x61", size: watch.Size{Width: 73, Height: 61}, world: manyAccounts(4), keys: toGraphs()},
	{name: "graphs-sections-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toGraphs("o", "g", "h")},
	{name: "graphs-sections-180x53", size: watch.Size{Width: 180, Height: 53}, world: accountWorlds.auto, keys: toGraphs("o", "g", "h")},
	{name: "graphs-glance-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto, keys: toGraphs("g")},
	{name: "graphs-glance-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toGraphs("g")},
	{name: "graphs-pool-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toGraphs("o")},
	{name: "graphs-mixed-160x37", size: wide(37), world: accountWorlds.mixed, keys: toGraphs()},
	{name: "graphs-ultra-160x37", size: wide(37), world: accountWorlds.ultra, keys: toGraphs()},
	{name: "graphs-glance-mixed-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.mixed, keys: toGraphs("g")},
	{name: "graphs-glance-ultra-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.ultra, keys: toGraphs("g")},
	{name: "trends-year-173x53", size: watch.Size{Width: 173, Height: 53}, world: accountWorlds.auto, keys: toTrendsFoot()},
	{name: "trends-year-108x44", size: watch.Size{Width: 108, Height: 44}, world: accountWorlds.auto, keys: append(toGraphs(everyTrend...), slices.Repeat(keysOf("j"), toYear108)...)},
	{name: "trends-year-73x61", size: watch.Size{Width: 73, Height: 61}, world: accountWorlds.auto, keys: toTrendsFoot()},
}

// everyTrend shows the sections of Trends that start hidden.
var everyTrend = []string{"o", "g", "h", "y", "m", "d"}

func toTrendsFoot() []tea.KeyPressMsg {
	return append(toGraphs(everyTrend...), repeated(tea.KeyPressMsg{Code: tea.KeyPgDown}, 6)...)
}

// toYear108 scrolls Trends to YEAR's heading, as the design's frame is.
const toYear108 = 59

// lookedAway leaves Sessions for Runway, so its stream closes.
func lookedAway(by time.Duration) earlier {
	return earlier{by: by, keys: append(toSessions(), tabKey)}
}

var cameBack = []tea.KeyPressMsg{{Code: tea.KeyTab, Mod: tea.ModShift}}

// toTuesday22 scrolls the List to Tuesday 22 September's ended sessions, as the
// design's frame is. A day's rule is no row of its own.
const toTuesday22 = 51

func keysOf(text ...string) []tea.KeyPressMsg {
	var keys []tea.KeyPressMsg
	for _, t := range text {
		keys = append(keys, tea.KeyPressMsg{Code: []rune(t)[0], Text: t})
	}
	return keys
}

func toAccounts(text ...string) []tea.KeyPressMsg {
	return append([]tea.KeyPressMsg{{Code: tea.KeyTab}}, keysOf(text...)...)
}

func toProjects(text ...string) []tea.KeyPressMsg {
	return append(repeated(tabKey, 2), keysOf(text...)...)
}

func toDetail(then ...tea.KeyPressMsg) []tea.KeyPressMsg {
	return append(toAccounts("]"), then...)
}

func toSessions(text ...string) []tea.KeyPressMsg {
	return append(repeated(tabKey, 3), keysOf(text...)...)
}

func toRunway(text ...string) []tea.KeyPressMsg {
	return append(repeated(tabKey, 4), keysOf(text...)...)
}

func toGraphs(text ...string) []tea.KeyPressMsg {
	return append(repeated(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, 2), keysOf(text...)...)
}

func toLog(text ...string) []tea.KeyPressMsg {
	return append([]tea.KeyPressMsg{{Code: tea.KeyTab, Mod: tea.ModShift}}, keysOf(text...)...)
}

// toSession goes through the Log: the Overview's SESSIONS has no room at the
// frames' size, and never shows an ended session.
func toSession(id string, then ...tea.KeyPressMsg) []tea.KeyPressMsg {
	keys := append(toLog("/"), keysOf(strings.Split(id, "")...)...)
	return slices.Concat(keys, []tea.KeyPressMsg{enterKey, upKey}, keysOf("s"), then)
}

var (
	tabKey   = tea.KeyPressMsg{Code: tea.KeyTab}
	upKey    = tea.KeyPressMsg{Code: tea.KeyUp}
	downKey  = tea.KeyPressMsg{Code: tea.KeyDown}
	leftKey  = tea.KeyPressMsg{Code: tea.KeyLeft}
	rightKey = tea.KeyPressMsg{Code: tea.KeyRight}
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
	spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
)

func tickBelow(n int) []tea.KeyPressMsg {
	return append(repeated(downKey, n), spaceKey)
}

func repeated(key tea.KeyPressMsg, n int) []tea.KeyPressMsg {
	return slices.Repeat([]tea.KeyPressMsg{key}, n)
}

func wide(height int) watch.Size {
	return watch.Size{Width: 160, Height: height}
}

func phone(height int) watch.Size {
	return watch.Size{Width: 52, Height: height}
}

func broad(height int) watch.Size {
	return watch.Size{Width: 216, Height: height}
}

func manyAccounts(n int) func(accountWorlds) accountWorld {
	return func(a accountWorlds) accountWorld { return a.many(n) }
}
