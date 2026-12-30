package capture

import (
	"cmp"
	"context"
	"image/color"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/swipe"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// The dashboard command's default.
const interval = 30 * time.Minute

// The frames pin the requests a minute that fill a trace's height, where the
// live page scales by its own rule.
const (
	framesTraceScale = 16
	storyScale       = 8
)

const framesKeep = 90 * 24 * time.Hour

const framesWeekStarts = time.Monday

func (f Fixture) Frame(size watch.Size) string {
	if f.Printout {
		return f.printout(size.Width)
	}
	lines := strings.Split(f.atMoment(size).View().Content, "\n")
	lines = lines[:min(len(lines), size.Height)]
	for len(lines) < size.Height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n") + "\n"
}

func (f Fixture) Model() tea.Model {
	return settled{f.atMoment(f.Size)}
}

func (f Fixture) atMoment(size watch.Size) tea.Model {
	if f.setup != nil {
		return f.settleSetup(size)
	}
	return f.settle(size)
}

func (f Fixture) watched() bool {
	return !f.Printout && f.setup == nil
}

// Timers never fire, so from the moment on only keys move anything. R reads
// again, to find the router gone or what the ledger has gained.
func (f Fixture) settle(size watch.Size) watch.Model {
	gone := f.router.gone
	read := !gone.IsZero() && gone.Before(f.now)
	clock := &clock{now: ago(f.now, readAgo+f.before.by)}
	if read {
		clock.now = ago(gone, readAgo)
	}
	m := watch.New(context.Background(), f.config(size, clock.read))
	m = deliver(m, run(m.Init())...)
	if !f.colourless {
		m = deliver(m, tea.BackgroundColorMsg{Color: terminalBackground})
	}
	if read {
		clock.now = gone
		m = deliver(m, keysOf("R")[0])
	}
	if len(f.before.keys) > 0 {
		clock.now = ago(f.now, f.before.by)
		m = pressed(deliver(m, reached{}), f.before.keys)
		clock.now = f.now
		m = deliver(m, keysOf("R")[0])
	}
	clock.now = f.now
	m = deliver(m, reached{})
	if f.loading && len(f.keys) > 0 {
		last := len(f.keys) - 1
		return underWay(pressed(m, f.keys[:last]), f.keys[last])
	}
	return pressed(m, f.keys)
}

// underWay presses key, but its reads never land: only the loading timers fire.
func underWay(m watch.Model, key tea.KeyPressMsg) watch.Model {
	next, cmd := m.Update(key)
	m = next.(watch.Model)
	for _, msg := range run(cmd) {
		if f, ok := msg.(fired); ok {
			m = deliver(m, f.msg)
		}
	}
	return m
}

func pressed(m watch.Model, keys []tea.KeyPressMsg) watch.Model {
	for _, key := range keys {
		m = deliver(m, key)
	}
	return m
}

func (f Fixture) config(size watch.Size, now func() time.Time) watch.Config {
	source := f.router.by(now)
	cfg := watch.Config{
		Source:     source,
		Notifier:   quiet{},
		Now:        now,
		After:      f.timers(),
		Await:      source.await,
		Interval:   interval,
		Policy:     claude.Policy(),
		WindowName: status.NameOfKey,
		Accounts:   f.accounts,
		Removed:    f.removed,
		Moved:      f.moved,
		WeekStarts: framesWeekStarts,
		WeekWindow: claude.WeekWindow,
		Family:     claude.Provider{}.Family,
		Size:       size,
		View:       f.view,
		Log:        f.log,
		Prices:     *cmp.Or(f.prices, &drawnPrices),
		TraceScale: cmp.Or(f.scale, framesTraceScale),
		LedgerKeep: framesKeep,
		Pool:       f.pool,
		Scrolling:  swipe.Natural,
		NerdFont:   f.nerdFont,
	}
	if f.pool.Turns() {
		cfg.Turn = turnNowhere
	}
	cfg.Ledger, cfg.Readings, cfg.Events = f.readers(now)
	dressed(&cfg, f.theme, f.picked, f.colourless)
	return cfg
}

func (f Fixture) readers(now func() time.Time) (views.Ledger, views.Readings, views.Events) {
	if f.records == nil {
		return ledger.NewEmpty(now, ledger.Caps{Shared: claude.SharedWindows()}), readings.Empty{}, events.Empty{}
	}
	return f.records.readers(now)
}

func dressed(cfg *watch.Config, t theme.Theme, p picked, colourless bool) {
	if colourless {
		return
	}
	listing := listing(t)
	cfg.Choice = p.choice(t)
	cfg.Pair = listing.Pair(cfg.Choice)
	// A theme's file may have a built-in's slug, which would be listed in its place.
	switch p {
	case oneFixed:
		cfg.Pair = theme.Pair{Light: t, Dark: t}
	case aPairWithDay:
		cfg.Pair.Dark = t
	}
	themes := &themes{listing: listing, prefs: theme.Prefs{Choice: cfg.Choice}}
	cfg.Themes, cfg.Prefs, cfg.AsksTheme = themes, themes, true
}

// Nord's canvas, as a tape's terminal reports it.
var terminalBackground = color.RGBA{R: 0x2E, G: 0x34, B: 0x40, A: 0xff}

// themes is never read from the themes directory, and its preferences are never
// written.
type themes struct {
	listing theme.Listing
	mu      sync.Mutex
	prefs   theme.Prefs
}

func (t *themes) List() theme.Listing {
	return t.listing
}

func (t *themes) Chosen() (theme.Choice, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.prefs.Choice, nil
}

func (t *themes) Update(change func(*theme.Prefs)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	change(&t.prefs)
	return nil
}

func listing(t theme.Theme) theme.Listing {
	var l theme.Listing
	for _, b := range theme.Builtins() {
		l.Entries = append(l.Entries, theme.Entry{Name: b.Slug, Slug: b.Slug, Theme: b})
	}
	if b, ok := theme.Builtin(t.Slug); !ok || b != t {
		l.Entries = append(l.Entries, theme.FileEntry(t))
	}
	return l
}

func deliver[M tea.Model](m M, msgs ...tea.Msg) M {
	for len(msgs) > 0 {
		next, cmd := m.Update(msgs[0])
		m = next.(M)
		msgs = append(msgs[1:], run(cmd)...)
	}
	return m
}

// With the model's timers held, no command waits.
func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case nil:
		return nil
	case tea.BatchMsg:
		var msgs []tea.Msg
		for _, c := range msg {
			msgs = append(msgs, run(c)...)
		}
		return msgs
	default:
		return []tea.Msg{msg}
	}
}

func held(time.Duration, tea.Msg) tea.Cmd {
	return nil
}

func (f Fixture) timers() func(time.Duration, tea.Msg) tea.Cmd {
	if f.loading {
		return loadingHeld
	}
	return held
}

func loadingHeld(d time.Duration, msg tea.Msg) tea.Cmd {
	if d != watch.LoadingAfter {
		return nil
	}
	return func() tea.Msg { return fired{msg: msg} }
}

type fired struct {
	msg tea.Msg
}

type clock struct {
	now time.Time
}

func (c *clock) read() time.Time {
	return c.now
}

type quiet struct{}

func (quiet) Notify(context.Context, string) error {
	return nil
}

// reached is a message the watch only redraws on, as it would on a tick.
type reached struct{}

// settled has taken its first read already, so Init starts nothing.
type settled struct {
	tea.Model
}

func (settled) Init() tea.Cmd {
	return nil
}

func (s settled) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := s.Model.Update(msg)
	return settled{next}, cmd
}
