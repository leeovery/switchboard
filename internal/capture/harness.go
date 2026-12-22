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

// interval is how often a watch reads in full when dashboard isn't told
// otherwise.
const interval = 30 * time.Minute

// framesTraceScale is the requests a minute that fill a trace's height in the
// frames, which pin it, where the live page scales as its rule says; and
// storyScale, a session's story's, which its frames pin at 8.
const (
	framesTraceScale = 16
	storyScale       = 8
)

// framesKeep is how long the frames' ledger keeps a day's lines: [ledger]
// keep at 90 days.
const framesKeep = 90 * 24 * time.Hour

// framesWeekStarts is the day the frames' calendar weeks start on, as their
// worlds' config sets it.
const framesWeekStarts = time.Monday

// Frame draws the fixture as a terminal of the given size shows it: a line
// for each of its rows, styled as the dashboard draws them, each ending in a
// newline. A printout is drawn as usage prints it instead.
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

// Model is the fixture as Bubble Tea runs it, full screen in a terminal of
// whatever size: brought to the fixture's moment, its first read taken, so
// starting it reads nothing more, and from there it takes keys as the
// dashboard, or setup's screen, does.
func (f Fixture) Model() tea.Model {
	return settled{f.atMoment(f.Size)}
}

// atMoment is the fixture's model on a terminal of the given size, brought to
// its moment: setup's screen, as settleSetup brings it there, or the
// dashboard's watch, as settle does.
func (f Fixture) atMoment(size watch.Size) tea.Model {
	if f.setup != nil {
		return f.settleSetup(size)
	}
	return f.settle(size)
}

// watched reports whether the dashboard's watch draws the fixture: neither a
// printout of usage nor setup's screen.
func (f Fixture) watched() bool {
	return !f.Printout && f.setup == nil
}

// settle builds the dashboard's watch model of the fixture, as watch.New
// builds it for dashboard, on a terminal of the given size, and brings it to
// the fixture's moment: its first read lands readAgo before, the terminal
// says what its background is, then the clock reads the moment, which the
// screen is drawn at, and the fixture's keys are pressed. A router that
// stops answering before the moment is read last readAgo before it goes,
// and found gone as it goes, by R. A fixture with keys pressed before its
// moment is read first readAgo before those, which are pressed then; then
// at its moment, read again, by R, so what its ledger has gained since is
// read. Its timers never fire, so nothing moves from there but what a key
// does; but a fixture of a page loading has its last key's reads still under
// way, as underWay has them.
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

// underWay is the model with key pressed, every read it asks for still under
// way, never landing, and what's shown having waited on them long enough to
// say it's loading, as loadingHeld fires its timers.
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

// pressed is the model with the keys given pressed, in turn.
func pressed(m watch.Model, keys []tea.KeyPressMsg) watch.Model {
	for _, key := range keys {
		m = deliver(m, key)
	}
	return m
}

// config configures the watch of the fixture on a terminal of the given size,
// by now's clock, as dashboard configures it, its seams the fixture's.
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
	dressed(&cfg, f.theme, f.colourless)
	return cfg
}

// readers are what the watch of the fixture reads the request ledger, the
// readings history and the router's events through, by now's clock: its
// world's records, or, of a printout, which has none, none.
func (f Fixture) readers(now func() time.Time) (views.Ledger, views.Readings, views.Events) {
	if f.records == nil {
		return ledger.NewEmpty(now, ledger.Caps{Shared: claude.SharedWindows()}), readings.Empty{}, events.Empty{}
	}
	return f.records.readers(now)
}

// dressed has the watch cfg configures drawn in t, as the one theme chosen,
// its themes a capture's; or, colourless, without colour, as NO_COLOR asks.
func dressed(cfg *watch.Config, t theme.Theme, colourless bool) {
	if colourless {
		return
	}
	cfg.Choice, cfg.Pair = theme.One(t.Slug), theme.Pair{Light: t, Dark: t}
	themes := &themes{listing: listing(t), prefs: theme.Prefs{Choice: cfg.Choice}}
	cfg.Themes, cfg.Prefs = themes, themes
}

// terminalBackground is what the terminal a tape runs says its background
// is: the frames' canvas, Nord's.
var terminalBackground = color.RGBA{R: 0x2E, G: 0x34, B: 0x40, A: 0xff}

// themes are a capture's themes, as the theme picker takes them: listed,
// never looked for in the themes directory, and the preferences, a choice
// made among them with them, kept for the capture alone, never written.
type themes struct {
	listing theme.Listing
	mu      sync.Mutex
	prefs   theme.Prefs
}

// List lists the capture's themes.
func (t *themes) List() theme.Listing {
	return t.listing
}

// Chosen is the choice kept for the capture.
func (t *themes) Chosen() theme.Choice {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.prefs.Choice
}

// Update changes the preferences kept for the capture, as a capture writes
// nothing.
func (t *themes) Update(change func(*theme.Prefs)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	change(&t.prefs)
	return nil
}

// listing lists the built-ins, and t where it isn't one, as when the
// capture tool is given a theme's file, as the themes directory lists a
// file: taking a built-in's slug, it's never to be picked.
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

// deliver gives the model each message, and each that the commands it
// returns send back, until none is left, as Bubble Tea would, but at once.
func deliver[M tea.Model](m M, msgs ...tea.Msg) M {
	for len(msgs) > 0 {
		next, cmd := m.Update(msgs[0])
		m = next.(M)
		msgs = append(msgs[1:], run(cmd)...)
	}
	return m
}

// run runs cmd, and every command it batches, returning what they send back.
// With the model's timers held, none of them waits.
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

// held is the watch's timers as a capture keeps them: none fires, so the
// clock never moves on from the moment drawn, and nothing redraws itself.
func held(time.Duration, tea.Msg) tea.Cmd {
	return nil
}

// timers are the watch's timers as the fixture keeps them: held, but of a
// page loading, as loadingHeld has them.
func (f Fixture) timers() func(time.Duration, tea.Msg) tea.Cmd {
	if f.loading {
		return loadingHeld
	}
	return held
}

// loadingHeld is the watch's timers as a fixture of a page loading keeps
// them: what's shown having waited watch.LoadingAfter fires at once, as
// fired, which underWay delivers, the watch taking in nothing of it
// otherwise; the rest are held.
func loadingHeld(d time.Duration, msg tea.Msg) tea.Cmd {
	if d != watch.LoadingAfter {
		return nil
	}
	return func() tea.Msg { return fired{msg: msg} }
}

// fired is a timer's message, as loadingHeld fires it.
type fired struct {
	msg tea.Msg
}

// clock is a fixture's clock, which stands still where it's set.
type clock struct {
	now time.Time
}

// read reads the clock.
func (c *clock) read() time.Time {
	return c.now
}

// quiet posts nothing: a capture never notifies.
type quiet struct{}

// Notify posts nothing.
func (quiet) Notify(context.Context, string) error {
	return nil
}

// reached is the clock reaching a fixture's moment: the watch takes it in as
// any message, doing nothing with it but drawing its screen there afresh,
// as a tick would.
type reached struct{}

// settled is a fixture's model brought to its moment, as Bubble Tea runs it:
// starting it reads nothing, its first read taken already.
type settled struct {
	tea.Model
}

// Init starts nothing.
func (settled) Init() tea.Cmd {
	return nil
}

// Update takes in a message as the fixture's model does.
func (s settled) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := s.Model.Update(msg)
	return settled{next}, cmd
}
