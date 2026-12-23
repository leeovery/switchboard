package watch

import (
	"cmp"
	"flag"
	"fmt"
	"maps"
	"os"
	"reflect"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/views"
)

// Hours of the simulated clock take minutes of the real one.
var (
	soakFor     = flag.Duration("soak", 0, "run the dashboard soak for this long on the simulated clock, as 12h: none skips it")
	soakOn      = flag.String("soak.on", "rounds", "what the soak shows: overview, accounts, projects, sessions, runway, trends (YEAR, BY MONTH and MODELS BY DAY shown), log, events (the Log's, paged back), session (a session's page), rounds, each in turn, turning (the Overview, a phone turned every ten seconds) or stepping (a tab on every half minute)")
	soakDays    = flag.Int("soak.days", 9, "how many days the soak's world has run as it starts, its long session in each")
	soakEvery   = flag.Duration("soak.every", 20*time.Minute, "how long the rounds stay on each station")
	soakFrames  = flag.Bool("soak.frames", true, "fire the frames the model arms: false lets them lapse, for a faster soak")
	soakProfile = flag.String("soak.profile", "", "where the soak writes its heap profile as it ends: none writes none")
)

// The evening, so the soak crosses midnight three hours in.
var soakStart = soakAt(21, 0)

// In the machine's zone, as the ledger's days are, so the soak's midnight is the one
// its days turn at in any zone.
func soakAt(hour, minute int) time.Time {
	return time.Date(start.Year(), start.Month(), start.Day(), hour, minute, 0, 0, time.Local)
}

// Reports, and fails nothing: the live heap after each hour, the collector having run,
// and what the Updates and commands took.
func TestTheDashboardsLiveHeapOverASoak(t *testing.T) {
	if *soakFor <= 0 {
		t.Skip("the soak runs only as -soak asks")
	}
	began := time.Now()
	s := newSoak(t, soakSetup{start: soakStart, days: *soakDays, pace: ownersPace, frames: *soakFrames})
	s.plan(*soakOn)
	t.Logf("soak on %s from %s for %s, %d days at %d requests a day behind it, written in %.1fs", *soakOn, soakStart.Format(time.DateTime), *soakFor,
		*soakDays, ownersPace.rate, time.Since(began).Seconds())
	s.report(0, time.Now())
	for hour := 1; time.Duration(hour-1)*time.Hour < *soakFor; hour++ {
		began := time.Now()
		s.runUntil(soakStart.Add(min(time.Duration(hour)*time.Hour, *soakFor)))
		s.report(hour, began)
	}
	if *soakProfile != "" {
		s.profile(*soakProfile)
	}
}

// The world runs between timers, a step of its pace at a time. Frames lapse unless
// frames is set. guard can be nil.
type soak struct {
	t        *testing.T
	w        *soakWorld
	h        *harness
	frames   bool
	follower *ledger.Follower
	guard    soakGuard
	timers   []*timer
	waits    []soakWait
	// closed counts the streams whose ends have been heard, and told the streams the
	// requests in flight have been told to.
	closed, told, heard int
	schedule            []soakAction
	updates, commands   timings
}

// whole has the Log read each past day whole, for a twin to hold another soak's Log
// to.
type soakSetup struct {
	start  time.Time
	days   int
	pace   soakPace
	frames bool
	guard  soakGuard
	whole  bool
}

// stream is the order it was opened in.
type soakWait struct {
	wait   tea.Cmd
	stream int
}

type soakAction struct {
	at time.Time
	do func()
}

func newSoak(t *testing.T, setup soakSetup) *soak {
	t.Helper()
	w := newSoakWorld(t, setup.start, setup.days, setup.pace)
	s := &soak{t: t, w: w, frames: setup.frames, guard: setup.guard, updates: make(timings), commands: make(timings)}
	h := routedHarness(t, w.document(setup.start))
	h.clock.now = setup.start
	h.source.health = router.Health{OK: true, StartedAt: soakRun}
	follower, history, filed := w.readers(h.clock.Now)
	var read views.Ledger = follower
	if s.guard != nil {
		read = s.guard.reads(s, follower)
	}
	configured := make(config.Accounts, len(busyAccounts))
	for i, a := range busyAccounts {
		configured[i] = config.Account{ID: a}
	}
	cfg := h.model.cfg
	cfg.Ledger, cfg.Readings, cfg.Events, cfg.Accounts = read, history, filed, configured
	cfg.After, cfg.Await, cfg.readsWhole = s.arm, s.await, setup.whole
	h.model = New(t.Context(), cfg)
	s.h, s.follower = h, follower
	s.stands()
	s.resized(tea.WindowSizeMsg{Width: 160, Height: 37})
	s.deliver(s.run(h.model.Init())...)
	return s
}

func (s *soak) arm(d time.Duration, msg tea.Msg) tea.Cmd {
	s.timers = append(s.timers, &timer{delay: d, due: s.h.clock.now.Add(d), msg: msg})
	return nil
}

// Held until the world tells the stream something, or it ends.
func (s *soak) await(wait tea.Cmd) tea.Cmd {
	s.waits = append(s.waits, soakWait{wait: wait, stream: len(s.h.source.streams) - 1})
	return nil
}

// Fails if the messages cycle.
func (s *soak) deliver(msgs ...tea.Msg) {
	d := delivery{h: s.h}
	for len(msgs) > 0 {
		d.took(msgs[0])
		was, began := s.h.model, time.Now()
		next, cmd := s.h.model.Update(msgs[0])
		s.updates.add(msgs[0], time.Since(began))
		s.h.model = next.(Model)
		if s.guard != nil {
			s.guard.took(msgs[0], was)
		}
		msgs = append(msgs[1:], s.run(cmd)...)
	}
}

// Told once each command has run, so it can tell whose the reads were.
type commandedGuard interface {
	ran(msg tea.Msg)
}

func (s *soak) run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	began := time.Now()
	msg := cmd()
	if g, ok := s.guard.(commandedGuard); ok {
		if _, batch := msg.(tea.BatchMsg); !batch {
			g.ran(msg)
		}
	}
	switch msg := msg.(type) {
	case nil:
		return nil
	case tea.BatchMsg:
		var msgs []tea.Msg
		for _, c := range msg {
			msgs = append(msgs, s.run(c)...)
		}
		return msgs
	default:
		s.commands.add(msg, time.Since(began))
		return []tea.Msg{msg}
	}
}

func (s *soak) runUntil(until time.Time) {
	for {
		next := s.w.at.Add(s.w.pace.step)
		tm := s.due()
		switch {
		case tm != nil && !tm.due.After(next) && !tm.due.After(until):
			s.fire(tm)
		case !next.After(until):
			s.step(next)
		default:
			return
		}
	}
}

func (s *soak) due() *timer {
	var soonest *timer
	for _, tm := range s.timers {
		if soonest == nil || tm.due.Before(soonest.due) {
			soonest = tm
		}
	}
	return soonest
}

func (s *soak) fire(tm *timer) {
	s.timers = slices.DeleteFunc(s.timers, func(o *timer) bool { return o == tm })
	if _, frame := tm.msg.(frameMsg); frame && !s.frames {
		return
	}
	s.h.clock.now = later(tm.due, s.h.clock.now)
	s.deliver(tm.msg)
}

// The clock never goes back.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (s *soak) step(at time.Time) {
	was := s.w.at
	s.h.clock.now = later(at, s.h.clock.now)
	for len(s.schedule) > 0 && !s.schedule[0].at.After(at) {
		s.schedule[0].do()
		s.schedule = s.schedule[1:]
	}
	told := s.w.advance(was, at)
	s.w.flush()
	s.stands()
	s.ends()
	s.tell(told)
}

func (s *soak) stands() {
	doc := s.w.document(s.h.clock.now)
	s.h.source.router, s.h.source.sessions = &doc, s.w.listed(s.h.clock.now)
}

// The router's client closes a stream once its context ends. The model drops what the
// wait then gives.
func (s *soak) ends() {
	streams := s.h.source.streams
	for ; s.closed < len(streams)-1; s.closed++ {
		close(streams[s.closed])
	}
	if last := len(streams) - 1; last >= s.closed && s.h.source.contexts[last].Err() != nil {
		close(streams[last])
		s.closed++
	}
	var ended []soakWait
	s.waits = slices.DeleteFunc(s.waits, func(w soakWait) bool {
		if w.stream < s.closed {
			ended = append(ended, w)
			return true
		}
		return false
	})
	for _, w := range ended {
		s.deliver(s.run(w.wait)...)
	}
}

// As many at a time as the channel holds. What the model doesn't listen to, it never
// hears.
func (s *soak) tell(events []router.StreamEvent) {
	last := len(s.h.source.streams) - 1
	if last < s.closed {
		return
	}
	if s.told <= last {
		s.told = last + 1
		events = append(s.w.inFlight(s.h.clock.now), events...)
	}
	for chunk := range slices.Chunk(events, cap(s.h.source.streams[last])) {
		i := slices.IndexFunc(s.waits, func(w soakWait) bool { return w.stream == last })
		if i < 0 {
			return
		}
		wait := s.waits[i]
		s.waits = slices.Delete(s.waits, i, i+1)
		for _, e := range chunk {
			s.h.source.streams[last] <- e
		}
		s.heard += len(chunk)
		s.deliver(s.run(wait.wait)...)
	}
}

var (
	soakTabs = map[string]dashboard.View{
		"overview": dashboard.Overview, "accounts": dashboard.Accounts, "projects": dashboard.Projects,
		"sessions": dashboard.Sessions, "runway": dashboard.Runway, "trends": dashboard.Graphs, "log": dashboard.Log, "events": dashboard.Log,
	}
	soakRounds = []string{"overview", "log", "runway", "sessions", "session", "accounts", "trends", "events"}
)

// soakSide and soakUpright are a phone's, as measured in Blink through Mosh and tmux.
var (
	soakWide    = tea.WindowSizeMsg{Width: 160, Height: 37}
	soakSide    = tea.WindowSizeMsg{Width: 134, Height: 31}
	soakUpright = tea.WindowSizeMsg{Width: 58, Height: 44}
)

func (s *soak) plan(on string) {
	end := soakStart.Add(*soakFor)
	switch on {
	case "turning":
		s.show("overview")
		for i, at := 0, soakStart.Add(10*time.Second); at.Before(end); i, at = i+1, at.Add(10*time.Second) {
			size := []tea.WindowSizeMsg{soakUpright, soakSide, soakWide}[i%3]
			s.schedule = append(s.schedule, soakAction{at: at, do: func() { s.resized(size) }})
		}
		return
	case "stepping":
		for at := soakStart.Add(30 * time.Second); at.Before(end); at = at.Add(30 * time.Second) {
			s.schedule = append(s.schedule, soakAction{at: at, do: func() { s.keyed(tea.KeyPressMsg{Code: tea.KeyTab}) }})
		}
		return
	}
	if on != "rounds" {
		s.show(on)
		for at := soakStart.Add(10 * time.Minute); on == "events" && at.Before(end); at = at.Add(10 * time.Minute) {
			s.schedule = append(s.schedule, soakAction{at: at, do: s.pagedBack})
		}
		return
	}
	for i, at := 0, soakStart; at.Before(end); i, at = i+1, at.Add(*soakEvery) {
		station := soakRounds[i%len(soakRounds)]
		s.schedule = append(s.schedule, soakAction{at: at, do: func() { s.show(station) }})
		if i%3 != 2 {
			continue
		}
		turning, stepping := at.Add(*soakEvery/4), at.Add(*soakEvery/2)
		for turn := range 8 {
			size := []tea.WindowSizeMsg{soakUpright, soakSide}[turn%2]
			s.schedule = append(s.schedule, soakAction{at: turning.Add(time.Duration(turn) * 2 * time.Second), do: func() { s.resized(size) }})
		}
		s.schedule = append(s.schedule, soakAction{at: turning.Add(20 * time.Second), do: func() { s.resized(soakWide) }})
		for step := range len(dashboard.Views()) {
			s.schedule = append(s.schedule, soakAction{at: stepping.Add(time.Duration(step) * time.Second), do: func() { s.keyed(tea.KeyPressMsg{Code: tea.KeyTab}) }})
		}
	}
	slices.SortStableFunc(s.schedule, func(a, b soakAction) int { return a.at.Compare(b.at) })
	s.schedule[0].do()
	s.schedule = s.schedule[1:]
}

func (s *soak) show(station string) {
	if station == "session" {
		next, cmd := s.h.model.openSession(s.w.longest())
		s.h.model = next
		s.deliver(s.run(cmd)...)
		return
	}
	tab, ok := soakTabs[station]
	if !ok {
		s.t.Fatalf("no station %q to soak on", station)
	}
	if s.h.model.session != nil {
		s.keyed(tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	s.stepTo(tab)
	switch {
	case tab == dashboard.Overview && !s.h.model.sections.Has(dashboard.SectionSessions):
		s.typed("s", "b")
	case station == "trends":
		for _, section := range []dashboard.GraphsSection{dashboard.GraphsYear, dashboard.GraphsMonths, dashboard.GraphsModels} {
			if !s.h.model.graphs.Has(section) {
				s.typed(section.Key())
			}
		}
	case station == "events":
		if s.h.model.log.page.Shown != dashboard.LogEvents {
			s.typed("]")
		}
		s.pagedBack()
	case station == "log" && s.h.model.log.page.Shown == dashboard.LogEvents:
		s.typed("[")
	}
}

// Whichever way passes fewer tabs, as each tab passed reads what it shows.
func (s *soak) stepTo(tab dashboard.View) {
	tabs := dashboard.Views()
	ahead := (slices.Index(tabs, tab) - slices.Index(tabs, s.h.model.view) + len(tabs)) % len(tabs)
	key := tea.KeyPressMsg{Code: tea.KeyTab}
	if ahead > len(tabs)/2 {
		key, ahead = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, len(tabs)-ahead
	}
	for range ahead {
		s.keyed(key)
	}
}

// For the Log to read back the days before.
func (s *soak) pagedBack() {
	for range 20 {
		s.keyed(tea.KeyPressMsg{Code: tea.KeyPgUp})
	}
}

func (s *soak) typed(keys ...string) {
	for _, k := range keys {
		s.keyed(tea.KeyPressMsg{Code: []rune(k)[0], Text: k})
	}
}

func (s *soak) keyed(key tea.KeyPressMsg) {
	s.deliver(key)
}

func (s *soak) resized(size tea.WindowSizeMsg) {
	s.deliver(size)
}

func (s *soak) report(hour int, began time.Time) {
	runtime.GC()
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	m := s.h.model
	s.t.Logf("hour %2d %s on %-8s took %6.1fs: heap %7.1f MB, in use %7.1f MB, %9d objects, %d goroutines; sent %d (%d the long session's), filed %d, told %d",
		hour, s.h.clock.now.Format("Jan 2 15:04"), m.shownView(), time.Since(began).Seconds(), mb(mem.HeapAlloc), mb(mem.HeapInuse), mem.HeapObjects,
		runtime.NumGoroutine(), s.w.sent, s.w.longSent(), s.w.filed, s.heard)
	s.t.Logf("        traffic: %d requests, %d lines, %d seats, %d calls, %d moves; log: %d lines read, %d days, from %s, %d days' totals",
		len(m.traffic.requests), len(m.traffic.lines), len(m.traffic.seen), len(m.traffic.calls), len(m.traffic.moves),
		m.log.read.Len(), held(m.log.read, "days"), m.log.from.Date, len(m.log.totals))
	store := m.held.Holding()
	open := 0
	for _, n := range store.Open {
		open += n
	}
	s.t.Logf("        store: %d sessions on %s, %d requests open, %d keys; its last feed gained %d, folded %d, read %d whole",
		len(store.Open), store.Day, open, store.Keys, store.Gained, store.Folded, store.Read)
	s.t.Logf("        held: %s", heldOf(m))
	s.t.Logf("        updates: %s", s.updates)
	s.t.Logf("        commands: %s", s.commands)
	s.updates, s.commands = make(timings), make(timings)
	s.h.source.asked = nil
}

// field is a map or a slice, unexported or not.
func held(v any, field string) int {
	return reflect.ValueOf(v).FieldByName(field).Len()
}

func (s *soak) profile(path string) {
	runtime.GC()
	file, err := os.Create(path)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := pprof.WriteHeapProfile(file); err != nil {
		s.t.Fatal(err)
	}
	s.t.Logf("heap profile written to %s", path)
}

func mb(n uint64) float64 {
	return float64(n) / (1 << 20)
}

// By the kind of message.
type timings map[string]*timing

type timing struct {
	n          int
	total, top time.Duration
}

func (t timings) add(msg tea.Msg, d time.Duration) {
	kind := strings.TrimPrefix(fmt.Sprintf("%T", msg), "watch.")
	if t[kind] == nil {
		t[kind] = &timing{}
	}
	k := t[kind]
	k.n, k.total, k.top = k.n+1, k.total+d, max(k.top, d)
}

func (t timings) String() string {
	kinds := slices.SortedFunc(maps.Keys(t), func(a, b string) int { return cmp.Compare(t[b].total, t[a].total) })
	var words []string
	for _, kind := range kinds[:min(8, len(kinds))] {
		k := t[kind]
		words = append(words, fmt.Sprintf("%s %d×, %.1fs, mean %.1fms, most %.0fms", kind, k.n, k.total.Seconds(), float64(k.total)/float64(k.n)/1e6,
			float64(k.top)/1e6))
	}
	return strings.Join(words, "; ")
}
