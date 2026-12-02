package watch

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// The swarmed install: the busy install, with a script running Claude Code
// headless on one account for the last two hours, a session of one request
// each, swarmSessions of them, half within the last hour, so running.
const (
	swarmSessions = 12000
	swarmSpan     = 2 * time.Hour
	swarmAccount  = "client"
	swarmDir      = 99
)

// swarmSession is the id of the swarm's ith session.
func swarmSession(i int) string {
	r := rand.New(rand.NewPCG(uint64(i), 11))
	return fmt.Sprintf("%08x-%04x-4%03x-9%03x-%012x", r.Uint32(), r.Uint32()&0xffff, r.Uint32()&0xfff, r.Uint32()&0xfff, r.Uint64()&0xffffffffffff)
}

// swarmAt is when the swarm's ith session sent its one request.
func swarmAt(now time.Time, i int) time.Time {
	return now.Add(-swarmSpan + time.Duration(i+1)*swarmSpan/swarmSessions)
}

// newSwarmWorld is the busy world, its today's ledger and events gaining the
// swarm's requests and its sessions' starts, as the router leaves it: every
// day that has ended summarised, and its digest and head built.
func newSwarmWorld(tb testing.TB, now time.Time) busyWorld {
	tb.Helper()
	w := writeBusyWorld(tb, now, unpooled)
	date := now.Format(time.DateOnly)
	appendTo(tb, filepath.Join(ledger.Dir(w.state), "requests-"+date+".jsonl"), swarmLines(now))
	appendTo(tb, filepath.Join(ledger.Dir(w.state), "events-"+date+".jsonl"), swarmEvents(tb, now))
	l := w.ledger(ledger.Digesting(views.Digests{}))
	l.SummariseEnded(now)
	l.DigestEnded(tb.Context(), now)
	return w
}

func appendTo(tb testing.TB, path string, data []byte) {
	tb.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(data); err != nil {
		tb.Fatal(err)
	}
}

// swarmLines are the swarm's requests' lines, one a session.
func swarmLines(now time.Time) []byte {
	r := rand.New(rand.NewPCG(99, 1))
	var day bytes.Buffer
	for i := range swarmSessions {
		at := swarmAt(now, i)
		fifth := float64(at.Hour()%5*60+at.Minute()) / 300
		fmt.Fprintf(&day, busyLine, at.UTC().Format("2006-01-02T15:04:05.000Z"), r.Uint64(), swarmSession(i), swarmDir, swarmAccount, status.ReasonNew, "",
			r.IntN(5000), r.IntN(9000), swarmSession(i)+"-0", r.IntN(9000), 1, r.Uint64(),
			r.IntN(100), r.IntN(2000), r.IntN(4000), r.IntN(2000), r.IntN(800),
			fifth, at.Truncate(5*time.Hour).Add(5*time.Hour).Unix(), 0.5, now.AddDate(0, 0, 3).Unix())
	}
	return day.Bytes()
}

// swarmEvents are the router's events of the swarm's sessions starting.
func swarmEvents(tb testing.TB, now time.Time) []byte {
	tb.Helper()
	var day bytes.Buffer
	run := now.Add(-24 * time.Hour).UTC()
	for i := range swarmSessions {
		e := status.Event{ID: 10000 + i, At: swarmAt(now, i).UTC(), Kind: status.EventStarted, Session: swarmSession(i), Account: swarmAccount,
			Model: "claude-opus-5-5", Dir: fmt.Sprintf("~/Code/project-%d", swarmDir), Reason: status.ReasonNew}
		data, err := events.Marshal(events.Line{Event: e, Run: run})
		if err != nil {
			tb.Fatal(err)
		}
		day.Write(append(data, '\n'))
	}
	return day.Bytes()
}

// swarmRunning are the sessions the router lists at the swarmed world's
// now: the busy world's, and every one of the swarm's, as the router keeps
// them for a week.
func (w busyWorld) swarmRunning() []status.Session {
	sessions := w.running()
	for i := range swarmSessions {
		at := swarmAt(w.now, i).UTC()
		sessions = append(sessions, status.Session{ID: swarmSession(i), Assignments: []status.Assignment{{Dir: fmt.Sprintf("~/Code/project-%d", swarmDir),
			Model: "claude-opus-5-5", Family: "opus", Account: swarmAccount, Reason: status.ReasonNew, AssignedAt: at, LastSeen: at}}})
	}
	return sessions
}

// swarmHarness is the swarmed world's harness, the router listing the
// swarm's sessions.
func (w busyWorld) swarmHarness(tb testing.TB) *harness {
	tb.Helper()
	return w.harnessListing(tb, views.PoolRead{}, w.swarmRunning())
}

// swarmLook has the model take in a look at the router's document, the
// swarm's sessions listed.
func (h *harness) swarmLook(w busyWorld, running []status.Session) {
	h.t.Helper()
	h.deliver(fetchedMsg{doc: busyDocument(), sessions: running, listed: true})
}

// swarmSent has the request stream tell of a request of one of the swarm's
// sessions sent, a tenth of a second on.
func (h *harness) swarmSent(n int) {
	h.t.Helper()
	h.clock.now = h.clock.now.Add(time.Second / 10)
	h.hear(router.StreamEvent{At: h.clock.now, Kind: router.StreamSent, Request: fmt.Sprintf("swarm-%06d", n), Attempt: 1,
		Session: swarmSession(swarmSessions - 1 - n%100), Model: "claude-opus-5-5", Account: swarmAccount})
}

// swarmBetween is how many requests the swarm tells between two redraws in
// its benchmarks, several a second.
const swarmBetween = 10

// swarmSending has the request stream tell of a request of one of the
// swarm's sessions sent at each turn of b's loop, as swarmSent does, the
// screen drawn after each, as Bubble Tea draws it after every message. Every
// swarmBetween turns the model and the clock go back to how they stood
// before the first: none of the requests ends, so what each turn costs would
// otherwise grow with b.N as they pile up, and the clock, moving on with no
// input, would take a dashboard not calm into calm on a long run.
func (h *harness) swarmSending(b *testing.B) {
	on, at := h.model, h.clock.now
	n := 0
	for b.Loop() {
		if n++; n%swarmBetween == 0 {
			h.model, h.clock.now = on, at
		}
		h.swarmSent(n)
		_ = h.model.View()
	}
}

// onTab is the swarmed world's harness on the tab given, its first look
// taken and everything it starts delivered.
func (w busyWorld) onTab(tb testing.TB, view dashboard.View, list bool) *harness {
	tb.Helper()
	h := w.swarmHarness(tb)
	h.model.view = view
	if list {
		h.model.sessionsTab.shown.Shown = dashboard.SessionsList
	}
	h.deliver(h.update(nudgeMsg{})...)
	h.settled()
	return h
}

// BenchmarkTheSwarmedDashboard times the dashboard on the swarmed world:
// the dashboard started, each tab opened and settled, a look on each, and
// a request sent on each that reads the request stream, and on Sessions'
// Switchboard while calm.
func BenchmarkTheSwarmedDashboard(b *testing.B) {
	w := newSwarmWorld(b, start)
	running := w.swarmRunning()
	b.Run("started", func(b *testing.B) {
		for b.Loop() {
			_ = w.swarmHarness(b)
		}
	})
	tabs := []struct {
		name string
		view dashboard.View
		list bool
	}{
		{"Overview", dashboard.Overview, false},
		{"Accounts", dashboard.Accounts, false},
		{"Projects", dashboard.Projects, false},
		{"Sessions' Switchboard", dashboard.Sessions, false},
		{"Sessions' List", dashboard.Sessions, true},
		{"Runway", dashboard.Runway, false},
		{"Graphs", dashboard.Graphs, false},
		{"Log", dashboard.Log, false},
	}
	for _, tab := range tabs {
		b.Run("opening "+tab.name, func(b *testing.B) {
			h := w.swarmHarness(b)
			on := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = on, nil, nil
				h.model.view = tab.view
				if tab.list {
					h.model.sessionsTab.shown.Shown = dashboard.SessionsList
				}
				h.deliver(h.update(nudgeMsg{})...)
				h.settled()
			}
		})
	}
	for _, tab := range tabs {
		b.Run("a look on "+tab.name, func(b *testing.B) {
			h := w.onTab(b, tab.view, tab.list)
			for b.Loop() {
				h.swarmLook(w, running)
			}
		})
		b.Run("a request sent on "+tab.name, func(b *testing.B) {
			h := w.onTab(b, tab.view, tab.list)
			if !h.model.wantsStream() {
				b.Skipf("%s doesn't read the request stream", tab.name)
			}
			h.swarmLook(w, running)
			h.swarmSending(b)
		})
	}
	// While calm, each turn times a telling held, and its share of the one
	// screen kept for every swarmBetween, as heldStill keeps it once a
	// redraw; never the redraw itself, which builds Sessions as a request
	// sent outside calm does.
	b.Run("a request sent on Sessions' Switchboard while calm", func(b *testing.B) {
		h := w.onTab(b, dashboard.Sessions, false)
		h.swarmLook(w, running)
		h.leftUntil(h.model.touched.Add(calmAfter))
		h.settled()
		h.swarmSending(b)
	})
	b.Run("a frame on Sessions' Switchboard", func(b *testing.B) {
		h := w.onTab(b, dashboard.Sessions, false)
		for b.Loop() {
			h.deliver(h.update(frameMsg{gen: h.model.frames})...)
		}
	})
	b.Run("a frame on Sessions' lanes", func(b *testing.B) {
		h := w.onTab(b, dashboard.Sessions, false)
		h.deliver(h.update(tea.WindowSizeMsg{Width: 71, Height: 42})...)
		h.settled()
		for b.Loop() {
			h.deliver(h.update(frameMsg{gen: h.model.frames})...)
		}
	})
	b.Run("a resize on Sessions' Switchboard", func(b *testing.B) {
		h := w.onTab(b, dashboard.Sessions, false)
		widths := []int{170, 160}
		n := 0
		for b.Loop() {
			n++
			h.deliver(h.update(tea.WindowSizeMsg{Width: widths[n%2], Height: 37})...)
		}
	})
}
