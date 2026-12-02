package watch

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

// leftUntil moves the clock on to at, nothing given, and has the tick armed
// last come then, as one comes late after the Mac sleeps: a tick reads the
// wall clock, so the dashboard stands as one ticking all the while would,
// without a test paying for every second between.
func (h *harness) leftUntil(at time.Time) {
	h.t.Helper()
	tick := h.lastTick()
	tick.fired = true
	h.clock.now = at
	h.deliver(tick.msg)
}

// lookMovingWork has the router answer with work's session used as given,
// the rest as tenOnAShortScreen has them, and ticks until the dashboard
// looks, so work's bar, on screen, eases to it: it returns when it looked.
func lookMovingWork(h *harness, used float64) time.Time {
	h.t.Helper()
	h.startRouter(tenWith(func(a *status.Account) { a.Windows[0].Utilization = used }, "work"))
	seen := h.tickUntilAsked()
	if _, ok := h.model.ease.eased(h.model.frame(seen), h.model.doc, seen)[dashboard.Ref{Account: "work", Window: "5h"}]; !ok {
		h.t.Fatalf("at %s work's session bar isn't easing, want the look to have moved it", seen.Format(time.StampMilli))
	}
	return seen
}

// framesKeepComing reports whether a frame is armed, and, fired, arms the
// next while what moves still moves.
func framesKeepComing(h *harness) bool {
	h.t.Helper()
	tm, ok := h.pendingFrame()
	if !ok {
		return false
	}
	h.fire(tm)
	_, ok = h.pendingFrame()
	return ok
}

// Calm starts once calmAfter passes without input: a bar a look moves then
// eases on the ticks' redraws alone, no frame armed for it, unless
// --no-calm keeps the dashboard out of calm.
func TestFramesStopOnceCalm(t *testing.T) {
	tests := []struct {
		name      string
		idle      time.Duration
		neverCalm bool
		frames    bool
	}{
		{name: "under 10 minutes since the start", idle: calmAfter - 30*time.Second, frames: true},
		{name: "10 minutes without input", idle: calmAfter},
		{name: "hours without input", idle: 2 * time.Hour},
		{name: "hours without input, never calm", idle: 2 * time.Hour, neverCalm: true, frames: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := tenOnAShortScreen(t, tenWith(nil))
			h.model.cfg.NeverCalm = tt.neverCalm
			h.leftUntil(start.Add(tt.idle))
			seen := lookMovingWork(h, 0.75)
			if tt.frames && seen.Sub(start) >= calmAfter && !tt.neverCalm {
				t.Fatalf("the look came at %s, 10 minutes or more after the last input", seen.Format(time.StampMilli))
			}
			if got := framesKeepComing(h); got != tt.frames {
				t.Errorf("frames keep coming %v after the last input: %t, want %t", seen.Sub(start), got, tt.frames)
			}
		})
	}
}

// Any input ends calm at once: it does what it always does, frames come
// again in the same Update for what moves, and the 10 minutes count afresh
// from it.
func TestAnyInputEndsCalm(t *testing.T) {
	keyB := func(h *harness) tea.Msg { return tea.KeyPressMsg{Code: 'b', Text: "b"} }
	byWindow := func(h *harness) string {
		if h.model.by == dashboard.ByWindow {
			return "the windows still grouped by window, want b to group them by account"
		}
		return ""
	}
	tests := []struct {
		name string
		// before sets the page up, before the dashboard is left alone.
		before func(h *harness)
		input  func(h *harness) tea.Msg
		// did says what the input failed to do, "" where it did it.
		did func(h *harness) string
	}{
		{name: "a key", input: keyB, did: byWindow},
		{
			name: "a click",
			input: func(h *harness) tea.Msg {
				i := slices.IndexFunc(h.targets(), func(t dashboard.Target) bool { return t.On == dashboard.OnKey && t.Key == "b" })
				if i < 0 {
					h.t.Fatalf("the key line has no target for b among %+v", h.targets())
				}
				target := h.targets()[i]
				return tea.MouseClickMsg{X: target.X, Y: target.Y, Button: tea.MouseLeft}
			},
			did: byWindow,
		},
		{
			name: "the wheel",
			before: func(h *harness) {
				h.wheel(tea.MouseWheelDown, 10, h.overTheView())
				if h.model.scroll == 0 {
					h.t.Fatal("the wheel down left USAGE at its top, want it scrolled")
				}
			},
			input: func(h *harness) tea.Msg {
				return tea.MouseWheelMsg{X: 10, Y: h.overTheView(), Button: tea.MouseWheelUp}
			},
			did: func(h *harness) string {
				if h.model.scroll != 0 {
					return "USAGE still scrolled, want the wheel up to take it back to its top"
				}
				return ""
			},
		},
		{
			name:  "a resize",
			input: func(h *harness) tea.Msg { return tea.WindowSizeMsg{Width: 150, Height: 17} },
			did: func(h *harness) string {
				if h.model.size.Width != 150 {
					return "the screen still drawn 160 wide, want it drawn at the terminal's new 150"
				}
				return ""
			},
		},
		// A paste does nothing outside the Log's find but end calm; nor do a
		// button let go and a drag, which the dashboard takes no action on.
		{name: "a paste", input: func(h *harness) tea.Msg { return tea.PasteMsg{Content: "work"} }},
		{name: "a button let go", input: func(h *harness) tea.Msg { return tea.MouseReleaseMsg{X: 10, Y: 5, Button: tea.MouseLeft} }},
		{name: "a drag", input: func(h *harness) tea.Msg { return tea.MouseMotionMsg{X: 10, Y: 5, Button: tea.MouseLeft} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := tenOnAShortScreen(t, tenWith(nil))
			if tt.before != nil {
				tt.before(h)
			}
			h.leftUntil(start.Add(calmAfter))
			lookMovingWork(h, 0.75)
			if _, ok := h.pendingFrame(); ok {
				t.Fatal("a frame is armed while calm")
			}

			given := h.clock.now
			h.deliver(h.update(tt.input(h))...)
			if tt.did != nil {
				if missed := tt.did(h); missed != "" {
					t.Error(missed)
				}
			}
			if _, ok := h.pendingFrame(); !ok {
				t.Errorf("no frame armed as %s ended calm, work's bar still easing", tt.name)
			}

			h.settle()
			h.leftUntil(given.Add(calmAfter - 30*time.Second))
			lookMovingWork(h, 0.25)
			if _, ok := h.pendingFrame(); !ok {
				t.Errorf("no frame armed under 10 minutes after %s", tt.name)
			}
			h.settle()
			h.leftUntil(given.Add(calmAfter))
			lookMovingWork(h, 0.75)
			if _, ok := h.pendingFrame(); ok {
				t.Errorf("a frame armed 10 minutes after %s, nothing given since", tt.name)
			}
		})
	}
}

// While calm, the tick each second still redraws: the clock moves on on
// screen.
func TestTheTickRedrawsWhileCalm(t *testing.T) {
	h := tenOnAShortScreen(t, tenWith(nil))
	h.leftUntil(start.Add(calmAfter))
	if !h.model.calm(h.clock.now) {
		t.Fatal("the dashboard isn't calm 10 minutes after the last input")
	}
	before := h.view()
	tick := h.lastTick()
	h.fire(tick)
	if after := h.view(); after == before || !strings.Contains(after, tick.due.Format("15:04:05")) {
		t.Errorf("after a tick at %s the screen is\n%s\nwant the clock moved on to it", tick.due.Format("15:04:05"), after)
	}
}

// A pool started afresh with nothing given, as a change to the config starts
// it at a read, keeps when input last came: the dashboard stays calm.
func TestAPoolStartedAfreshStaysCalm(t *testing.T) {
	h, _, pools := pooledHarness(t, acmeAccounts)
	h.start()
	h.leftUntil(start.Add(calmAfter))
	turns := h.model.poolTurns
	pools.changeConfig(func(p *poolTurns) {
		p.accounts = slices.Clone(p.accounts)
		p.accounts[1].Label = "Personal 2"
	})
	h.tickUntilAsked()
	if h.model.poolTurns != turns+1 {
		t.Fatal("an account relabelled, the pool shown didn't start afresh at the next read")
	}
	if !h.model.calm(h.clock.now) {
		t.Error("the pool shown started afresh with nothing given, the dashboard is no longer calm")
	}
}

// A request travelling a cord on Sessions, the motion drawn frame by frame,
// draws no frame while calm, whatever the stream tells, nor is drawn till
// the next tick; a key, even one Sessions takes no action on, ends calm,
// draws it and arms a frame for it in the same Update.
func TestARequestTravellingWhileCalmDrawsFramesOnlyOnceAKeyEndsCalm(t *testing.T) {
	h := settledOnSessions(t)
	h.leftUntil(start.Add(calmAfter))
	h.settle()
	h.hear(told(router.StreamSent, "r1", "work", h.sinceStart()))
	if h.model.shown.moving.Smooth || d28cAsking(h) {
		t.Fatal("calm, d28c's request sent is drawn before the next tick")
	}
	h.noFrame("calm, d28c's request sent")

	h.press("z")
	if !h.model.shown.moving.Smooth || !d28cAsking(h) {
		t.Errorf("a key pressed, the screen is\n%s\nwant d28c asking, its pulse travelling", h.view())
	}
	if due := h.frameDue("a key pressed while d28c's pulse travels"); !due.Equal(h.clock.now.Add(frameEvery)) {
		t.Errorf("a key pressed, a frame is armed for %s, want one frameEvery on, %s", due.Format(time.StampMilli), h.clock.now.Add(frameEvery).Format(time.StampMilli))
	}
}

// d28cAsking reports whether the screen draws d28c's row asking, a request
// of its sent.
func d28cAsking(h *harness) bool {
	h.t.Helper()
	for line := range strings.Lines(h.view()) {
		if strings.HasPrefix(line, "d28c") {
			return strings.Contains(line, "asking")
		}
	}
	h.t.Fatalf("the screen draws no row of d28c:\n%s", h.view())
	return false
}

// What the request stream tells while calm is taken in at once, the watch
// listening on, but neither builds Sessions nor draws till the next tick,
// which draws it: a swarm's requests cost a redraw a second. Outside calm,
// and with --no-calm, it's drawn at once.
func TestARequestToldWhileCalmIsDrawnAtTheNextTick(t *testing.T) {
	tests := []struct {
		name      string
		idle      time.Duration
		neverCalm bool
		held      bool
	}{
		{name: "under 10 minutes since the start", idle: calmAfter - 30*time.Second},
		{name: "calm", idle: calmAfter, held: true},
		{name: "hours without input, never calm", idle: 2 * time.Hour, neverCalm: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := settledOnSessions(t)
			h.model.cfg.NeverCalm = tt.neverCalm
			h.leftUntil(start.Add(tt.idle))
			h.settle()
			before, calls := h.view(), h.model.sessionsTab.shown.Calls
			h.hear(told(router.StreamSent, "r1", "work", h.sinceStart()))
			if !h.listening() {
				t.Fatal("d28c's request sent, the watch no longer listens to the stream")
			}
			if !tt.held {
				if !d28cAsking(h) {
					t.Errorf("d28c's request sent, the screen is\n%s\nwant d28c asking at once", h.view())
				}
				return
			}
			if h.view() != before || !reflect.DeepEqual(h.model.sessionsTab.shown.Calls, calls) {
				t.Errorf("calm, d28c's request sent, the screen is\n%s\nwant it as it was, Sessions built of it only at the next tick", h.view())
			}
			h.fire(h.lastTick())
			if !d28cAsking(h) {
				t.Errorf("the tick after d28c's request was sent, the screen is\n%s\nwant d28c asking", h.view())
			}
		})
	}
}

// The tick that draws what the stream told while calm brightens every number
// it changed since the page was last drawn, however many tellings changed
// them: work's rate, changed by the first, as well as side's, by the second.
func TestNumbersTheStreamChangedWhileCalmBrightenAtTheNextTick(t *testing.T) {
	h := streamingOn(t, dashboard.Sections{})
	h.settle()
	h.leftUntil(start.Add(calmAfter))
	sideRate := dashboard.Number{Kind: dashboard.NumberRate, Account: "side"}
	before := h.view()
	h.hear(told(router.StreamSent, "r1", "work", h.sinceStart()))
	h.hear(alter(told(router.StreamSent, "r2", "side", h.sinceStart()), func(e *router.StreamEvent) { e.Session = id7F3A }))
	if h.view() != before || len(h.brightened()) > 0 {
		t.Fatalf("calm, two requests sent, the screen is\n%s\nbrightening %v, want it as it was till the next tick", h.view(), h.brightened())
	}

	h.fire(h.lastTick())
	for _, n := range []dashboard.Number{workRate, sideRate} {
		if got := h.brightened()[n]; got != 1 {
			t.Errorf("the tick after, %+v, %q, is %v bright, want 1", n, h.drawnNumber(n), got)
		}
	}
}

// A stream that ends while calm is asked for again as ever: the watch never
// goes without it for want of a redraw.
func TestAStreamEndedWhileCalmIsAskedForAgain(t *testing.T) {
	h := settledOnSessions(t)
	h.leftUntil(start.Add(calmAfter))
	h.settle()
	h.endStream()
	rejoin, ok := h.pendingRejoin()
	if !ok {
		t.Fatal("calm, the stream ended, no rejoin was armed")
	}
	h.fire(rejoin)
	if h.opened() != 2 || !h.listening() {
		t.Errorf("the rejoin opened the stream %d times in all, the watch listening: %t, want twice, listening", h.opened(), h.listening())
	}
}
