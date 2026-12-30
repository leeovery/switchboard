package capture

import (
	"context"
	"image/color"
	"iter"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/swipe"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func (s Scenario) Model() tea.Model {
	return s.begun(context.Background(), time.Now)
}

// begun builds the base before it starts the clock, so a year of readings that
// takes a while to build delays the first frame, not the cues.
func (s Scenario) begun(ctx context.Context, clock func() time.Time) live {
	b := s.based()
	began := clock()
	return s.play(ctx, b, func() time.Duration { return clock().Sub(began) }, waitFor, nil, nil)
}

// A nil after runs the timers on the clock, and a nil await runs the stream's
// waits as any command. The traces scale as a real run's do.
func (s Scenario) play(ctx context.Context, b *base, elapsed func() time.Duration, wait func(context.Context, time.Duration) bool, after func(time.Duration, tea.Msg) tea.Cmd, await func(tea.Cmd) tea.Cmd) live {
	now := func() time.Time { return b.start.Add(elapsed()) }
	t := &timeline{base: b, now: now, wait: wait}
	cfg := watch.Config{
		Source:     t,
		Notifier:   quiet{},
		Now:        now,
		After:      after,
		Await:      await,
		Interval:   interval,
		Policy:     claude.Policy(),
		WindowName: status.NameOfKey,
		Accounts:   b.world.accounts,
		WeekStarts: framesWeekStarts,
		WeekWindow: claude.WeekWindow,
		Family:     claude.Provider{}.Family,
		Size:       s.Size,
		Prices:     drawnPrices,
		LedgerKeep: framesKeep,
		Scrolling:  swipe.Natural,
	}
	cfg.Ledger, cfg.Readings, cfg.Events = t.readers()
	dressed(&cfg, s.theme, pickedFor(s.theme), s.colourless)
	return live{Model: watch.New(ctx, cfg), now: now, after: after, theme: s.theme, coloured: !s.colourless}
}

// The terminal is dark, so a pair would never show a theme that isn't.
func pickedFor(t theme.Theme) picked {
	if t.Mode() == theme.DarkMode {
		return aPairWithDay
	}
	return oneFixed
}

func waitFor(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(max(d, 0))
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// timeline is the router a scenario plays as, in real time. It's safe for
// concurrent use.
type timeline struct {
	base *base
	now  func() time.Time
	wait func(context.Context, time.Duration) bool

	mu     sync.Mutex
	orders []order
}

// moment reads the clock under mu, as give does, so a play as of then has every
// order given before it, and none after.
func (t *timeline) moment() (time.Time, []order) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now(), slices.Clone(t.orders)
}

func (t *timeline) playedNow() (playing, time.Time) {
	now, orders := t.moment()
	return t.base.played(orders, now), now
}

func (t *timeline) Read(context.Context, status.Read) (status.Document, router.Health, error) {
	p, now := t.playedNow()
	return p.world.document(now), startedAt(routerRun(t.base.start)), nil
}

func (t *timeline) Sessions(context.Context) ([]status.Session, error) {
	p, now := t.playedNow()
	return p.world.listing(now, p.told), nil
}

func (t *timeline) History(ctx context.Context, window string, step time.Duration) (router.History, error) {
	p, now := t.playedNow()
	w := p.world.accountsAt(now)
	doc := w.document(now)
	return source{doc: doc, trails: w.trails(doc, now), now: now}.History(ctx, window, step)
}

func (t *timeline) RouterAnswers(context.Context) bool {
	return true
}

func (t *timeline) Pin(_ context.Context, accounts []string, move bool) error {
	t.give(func(w *world, at time.Time) { w.setPin(accounts, move, at) })
	return nil
}

func (t *timeline) Unpin(context.Context) error {
	t.give(func(w *world, at time.Time) { w.unpin(at) })
	return nil
}

func (t *timeline) PinSession(_ context.Context, session, account string) error {
	t.give(func(w *world, at time.Time) { w.pinSession(session, account, at) })
	return nil
}

func (t *timeline) UnpinSession(_ context.Context, session string) error {
	t.give(func(w *world, at time.Time) { w.unpinSession(session, at) })
	return nil
}

func (t *timeline) give(change func(w *world, at time.Time)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.now()
	t.orders = append(t.orders, order{at: at, give: func(w *world) { change(w, at) }})
}

func (t *timeline) Stream(ctx context.Context) (<-chan router.StreamEvent, error) {
	joined, orders := t.moment()
	inFlight := flying(t.base.played(orders, time.Time{}).told, joined)
	events := make(chan router.StreamEvent, len(inFlight))
	for _, e := range inFlight {
		events <- e
	}
	go t.feed(ctx, events, joined)
	return events, nil
}

// feed replays the scenario with each look, so a request that a pin moves goes
// where the pin sends it.
func (t *timeline) feed(ctx context.Context, events chan<- router.StreamEvent, from time.Time) {
	defer close(events)
	for {
		now, orders := t.moment()
		told := t.base.played(orders, time.Time{}).told
		next := slices.IndexFunc(told, func(e router.StreamEvent) bool { return e.At.After(from) })
		if next < 0 {
			<-ctx.Done()
			return
		}
		if !t.wait(ctx, told[next].At.Sub(now)) {
			return
		}
		now, orders = t.moment()
		for _, e := range t.base.played(orders, time.Time{}).told {
			if !e.At.After(from) || e.At.After(now) {
				continue
			}
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
		from = now
	}
}

// A scenario's requests write no ledger lines or events files: they reach the
// dashboard by the stream, the readings and the document.
func (t *timeline) readers() (views.Ledger, views.Readings, views.Events) {
	ledger, _, events := t.base.records.readers(t.now)
	read := playedReadings{records: t.base.records, now: t.now, since: func() history {
		p, _ := t.playedNow()
		return p.world.readings.read
	}}
	return ledger, read, events
}

type playedReadings struct {
	heldReadings
	since func() history
}

func (p playedReadings) Between(from, to time.Time) iter.Seq[readings.Reading] {
	return func(yield func(readings.Reading) bool) {
		for r := range p.heldReadings.Between(from, to) {
			if !yield(r) {
				return
			}
		}
		now := p.now()
		for r := range p.since().Between(from, to) {
			if r.At.After(now) || !yield(r) {
				return
			}
		}
	}
}

func (p playedReadings) Tail(from, start, end time.Time) func() []readings.Reading {
	return readings.TailOf(p.Between, from, start, end)
}

// live draws the keys pressed lately over the key line, so a recording shows
// what was typed.
type live struct {
	watch.Model
	now      func() time.Time
	after    func(time.Duration, tea.Msg) tea.Cmd
	theme    theme.Theme
	coloured bool
	typed    typed
}

const typedFor = 1500 * time.Millisecond

type typed struct {
	keys []string
	last time.Time
}

const mostTyped = 4

type typedMsg struct{}

// In colour, Init answers the background query at once, as a tape's terminal
// would, so the first frame is drawn.
func (l live) Init() tea.Cmd {
	cmds := []tea.Cmd{l.Model.Init()}
	if l.coloured {
		cmds = append(cmds, func() tea.Msg { return tea.BackgroundColorMsg{Color: terminalBackground} })
	}
	return tea.Batch(cmds...)
}

func (l live) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var lapse tea.Cmd
	if key, ok := msg.(tea.KeyPressMsg); ok {
		l.typed = l.typed.pressed(keyName(key), l.now())
		lapse = l.wake(typedFor)
	}
	next, cmd := l.Model.Update(msg)
	l.Model = next.(watch.Model)
	return l, tea.Batch(cmd, lapse)
}

func (l live) wake(d time.Duration) tea.Cmd {
	if l.after != nil {
		return l.after(d, typedMsg{})
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return typedMsg{} })
}

func (l live) View() tea.View {
	v := l.Model.View()
	keys := l.typed.shown(l.now())
	if len(keys) == 0 || v.Content == "" {
		return v
	}
	lines := strings.Split(v.Content, "\n")
	last := len(lines) - 1
	lines[last] = l.keycaps(lines[last], keys, v.BackgroundColor)
	v.SetContent(strings.Join(lines, "\n"))
	return v
}

func (t typed) pressed(key string, now time.Time) typed {
	keys := []string{key}
	if now.Sub(t.last) < typedFor {
		keys = append(slices.Clone(t.keys), key)
	}
	return typed{keys: keys[max(len(keys)-mostTyped, 0):], last: now}
}

func (t typed) shown(now time.Time) []string {
	if now.Sub(t.last) >= typedFor {
		return nil
	}
	return t.keys
}

func keyName(key tea.KeyPressMsg) string {
	name := key.String()
	switch name {
	case "up":
		return "↑"
	case "down":
		return "↓"
	case "left":
		return "←"
	case "right":
		return "→"
	case "shift+tab":
		return "shift-tab"
	case "pgup":
		return "PgUp"
	case "pgdown":
		return "PgDn"
	}
	return name
}

// keycaps draws keys over the right of the last row, clearing the key line back
// to a two-space group break, so no group is cut part-way.
func (l live) keycaps(line string, keys []string, canvas color.Color) string {
	capStyle, gapStyle := lipgloss.NewStyle().Bold(true).Reverse(true), lipgloss.NewStyle()
	if t, ok := l.showing(canvas); ok {
		capStyle = lipgloss.NewStyle().Bold(true).Foreground(t.Colour(theme.Canvas)).Background(t.Colour(theme.AccentKey))
		gapStyle = lipgloss.NewStyle().Background(t.Colour(theme.Canvas))
	}
	var caps strings.Builder
	for _, key := range keys {
		caps.WriteString(capStyle.Render(" " + key + " "))
		caps.WriteString(gapStyle.Render(" "))
	}
	width, capsWidth := ansi.StringWidth(line), ansi.StringWidth(caps.String())
	keep := width - capsWidth
	if keep < 0 {
		return line
	}
	plain := ansi.Strip(line)
	for keep > 1 && ansi.Cut(plain, keep-2, keep) != "  " {
		keep--
	}
	return ansi.Truncate(line, keep, "") + ansi.ResetStyle + gapStyle.Render(strings.Repeat(" ", width-capsWidth-keep)) + caps.String()
}

// showing matches canvas to the scenario's theme, or to a built-in the
// themes are previewing.
func (l live) showing(canvas color.Color) (theme.Theme, bool) {
	if canvas == nil || !l.coloured {
		return theme.Theme{}, false
	}
	for _, t := range append([]theme.Theme{l.theme}, theme.Builtins()...) {
		if c := t.Colour(theme.Canvas); c != nil && rgbOf(c) == rgbOf(canvas) {
			return t, true
		}
	}
	return theme.Theme{}, false
}

func rgbOf(c color.Color) [3]uint32 {
	r, g, b, _ := c.RGBA()
	return [3]uint32{r >> 8, g >> 8, b >> 8}
}
