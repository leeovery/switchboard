package watch

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// One session run every day for five weeks: about 300,000 requests in 3,000 turns,
// the median turn of 7 requests and the newest, the largest, of 2,000. Some 20,000
// more name no prompt, so a page counts them in its totals and in no turn.
const (
	bigDays     = 35
	bigTurns    = 3000
	bigNoPrompt = 20_000
	bigAgent    = 40
	bigBand     = 233
)

var bigLargest = []int{2000, 1850, 1700, 1600, 1500}

func bigSizes() []int {
	sizes := slices.Clone(bigLargest[1:])
	for r := range bigBand {
		sizes = append(sizes, 1450-r*990/(bigBand-1))
	}
	tail := bigTurns - len(bigLargest) - bigBand
	fall := math.Log(100.0/7) / float64(bigTurns/2-len(bigLargest)-bigBand)
	for r := range tail {
		sizes = append(sizes, max(1, int(math.Round(100*math.Exp(-fall*float64(r))))))
	}
	rand.New(rand.NewPCG(5, 8)).Shuffle(len(sizes), func(i, j int) { sizes[i], sizes[j] = sizes[j], sizes[i] })
	return append(sizes, bigLargest[0])
}

const bigID = "b16b16b1-0000-4000-8000-000000000001"

// The big session's ledger as the router leaves it: the days before the last three
// compressed, and each day that has ended summarised and digested.
type bigWorld struct {
	busyWorld
	newest   int
	requests int
}

// turn is numbered from 1, 0 if the request names no prompt.
type bigRequest struct {
	id    uint64
	at    time.Time
	turn  int
	class string
	agent string
}

func newBigWorld(tb testing.TB, now time.Time) bigWorld {
	tb.Helper()
	var w bigWorld
	w.state, w.now = tb.TempDir(), now
	requests := bigRequests(now)
	w.newest, w.requests = bigTurns, len(requests)
	dir := ledger.Dir(w.state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		tb.Fatal(err)
	}
	days := map[string]*bytes.Buffer{}
	r := rand.New(rand.NewPCG(1, 3))
	for _, q := range requests {
		date := q.at.Format(time.DateOnly)
		if days[date] == nil {
			days[date] = new(bytes.Buffer)
		}
		days[date].WriteString(q.line(r))
	}
	recent := dayfile.DayStart(now, -2).Format(time.DateOnly)
	for date, lines := range days {
		writeDay(tb, dir, "requests-"+date+".jsonl", lines.Bytes(), date < recent)
	}
	l := w.ledger(ledger.Digesting(views.Digests{}))
	l.SummariseEnded(now)
	l.DigestEnded(tb.Context(), now)
	return w
}

func bigRequests(now time.Time) []bigRequest {
	var requests []bigRequest
	sizes := bigSizes()
	prompted := 0
	for _, s := range sizes {
		prompted += s
	}
	every := prompted / bigNoPrompt
	g := 0
	for t, size := range sizes {
		for k := range size {
			requests = append(requests, bigRequest{turn: t + 1, class: bigClass(g, k), agent: bigAgentOf(t+1, k, bigClass(g, k))})
			g++
			if g%every == 0 && len(requests) < prompted+bigNoPrompt {
				requests = append(requests, bigRequest{class: "auxiliary"})
			}
		}
	}
	working := bigWorking(now)
	n, w := len(requests), len(working)
	for k, span := range working {
		from, to := k*n/w, (k+1)*n/w
		step := span.To.Sub(span.From) / time.Duration(to-from)
		for i := from; i < to; i++ {
			requests[i].id = uint64(i + 1)
			requests[i].at = span.From.Add(step * time.Duration(i-from+1))
		}
	}
	return requests
}

// Three stretches of four hours a day, with a night between, so its story folds
// three times a day.
func bigWorking(now time.Time) []ledger.Span {
	gaps := []time.Duration{90 * time.Minute, 90 * time.Minute, 9 * time.Hour}
	var spans []ledger.Span
	to := now
	for i := range bigDays * len(gaps) {
		from := to.Add(-4 * time.Hour)
		spans = append(spans, ledger.Span{From: from, To: to})
		to = from.Add(-gaps[i%len(gaps)])
	}
	slices.Reverse(spans)
	return spans
}

func bigClass(g, k int) string {
	switch {
	case k == 0 || g%50 < 3:
		return ledger.ClassMain
	case g%512 == 0:
		return "compaction"
	case g%50 < 13:
		return "auxiliary"
	}
	return "subagent"
}

func bigAgentOf(turn, k int, class string) string {
	if class != "subagent" {
		return ""
	}
	return fmt.Sprintf("a%04d-%02d", turn, k/bigAgent)
}

const bigLine = `{"at":"%s","request":"%s","kind":"message","session":"` + bigID + `","dir":"~/Code/project-big","model":"claude-opus-5-5",` +
	`"account":"work","reason":"sticky","status":200,"attempts":1,"first_ms":%d,"total_ms":%d,"agent":"claude-cli/2.1.300 (external, cli)",` +
	`"prompt":"%s","class":"%s"%s,"shape":{"bytes":%d,"messages":%d,"system":3,"tools":31,"max_tokens":32000,"stream":true},` +
	`"answer":{"id":"req_011C%016x","model":"claude-opus-5-5","stop":"tool_use","blocks":{"text":1,"tool_use":2},"tools":["Bash","Read","Edit"]},` +
	`"usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d,"service_tier":"standard"},` +
	`"limits":{"status":"allowed","5h-utilization":"%.2f","5h-reset":"%d","5h-status":"allowed","7d-utilization":"%.2f","7d-reset":"%d","7d-status":"allowed"}}` + "\n"

func (q bigRequest) line(r *rand.Rand) string {
	agent := ""
	if q.agent != "" {
		agent = fmt.Sprintf(`,"agent_id":%q`, q.agent)
	}
	session, week := q.at.Truncate(5*time.Hour), q.at.Truncate(7*24*time.Hour)
	return fmt.Sprintf(bigLine, q.at.UTC().Format("2006-01-02T15:04:05.000Z"), q.request(), r.IntN(5000), r.IntN(20000),
		q.prompt(), q.class, agent, r.IntN(900000), r.IntN(400), r.Uint64(),
		r.IntN(100), r.IntN(20000), r.IntN(400000), r.IntN(8000),
		float64(q.at.Sub(session))/float64(5*time.Hour), session.Add(5*time.Hour).Unix(),
		float64(q.at.Sub(week))/float64(7*24*time.Hour), week.Add(7*24*time.Hour).Unix())
}

func (q bigRequest) request() string {
	return fmt.Sprintf("%016x", q.id)
}

func (q bigRequest) prompt() string {
	if q.turn == 0 {
		return ""
	}
	return fmt.Sprintf("big-%04d", q.turn)
}

func (w bigWorld) running(now time.Time) []status.Session {
	return []status.Session{{ID: bigID, Assignments: []status.Assignment{{Dir: "~/Code/project-big", Model: "claude-opus-5-5", Family: "opus",
		Account: "work", Reason: status.ReasonSticky, AssignedAt: w.now.Add(-time.Hour).UTC(), LastSeen: now.UTC()}}}}
}

func (w bigWorld) onProjects(tb testing.TB) *harness {
	tb.Helper()
	h := w.harnessListing(tb, views.PoolRead{}, w.running(w.now))
	h.firstShown(dashboard.Projects, func(m Model) bool { return m.projects.shown.Page != nil })
	return h
}

func (w bigWorld) onPage(tb testing.TB) *harness {
	tb.Helper()
	h := w.onProjects(tb)
	h.openPage(bigID)
	h.settle()
	return h
}

func (w bigWorld) onLargest(tb testing.TB) *harness {
	tb.Helper()
	h := w.onPage(tb)
	h.keys(enterKey)
	h.settle()
	if got := len(h.shownPage().Requests); got < bigLargest[0] {
		tb.Fatalf("the largest turn opened %d requests, want %d", got, bigLargest[0])
	}
	return h
}

func wheelOver(button tea.MouseButton) tea.MouseWheelMsg {
	return tea.MouseWheelMsg{X: 10, Y: 30, Button: button}
}

// The screen is drawn after each notch, as Bubble Tea draws it after every
// message.
func (h *harness) notched(b *testing.B) {
	n := 0
	for b.Loop() {
		button := tea.MouseWheelDown
		if n%40 >= 20 {
			button = tea.MouseWheelUp
		}
		n++
		h.timers = nil
		h.deliver(h.update(wheelOver(button))...)
		_ = h.model.View()
	}
}

// 1.6 requests a second, each done 20 seconds after it's sent.
type busy struct {
	w      bigWorld
	h      *harness
	sent   []bigRequest
	next   uint64
	second int
}

func (w bigWorld) busyOn(h *harness) *busy {
	return &busy{w: w, h: h, next: uint64(w.requests) + 1}
}

func (b *busy) told(kind string, q bigRequest) router.StreamEvent {
	e := router.StreamEvent{At: b.h.clock.now, Kind: kind, Request: q.request(), Attempt: 1, Session: bigID, Model: "claude-opus-5-5",
		Account: "work", Prompt: q.prompt(), Class: q.class, AgentID: q.agent}
	if kind == router.StreamDone {
		e.Status, e.Chars = 200, 900
	}
	return e
}

func (b *busy) send() {
	q := bigRequest{id: b.next, turn: b.w.newest, class: "subagent", agent: fmt.Sprintf("a%04d-live-%d", b.w.newest, b.next%4)}
	b.next++
	q.at = b.h.clock.now
	b.sent = append(b.sent, q)
	b.h.hear(b.told(router.StreamSent, q), b.told(router.StreamFirst, q))
}

// The router is looked at every fifth second, and a second asks for up to 30
// frames.
func (b *busy) on(tb testing.TB) {
	h := b.h
	second := h.clock.now
	b.second++
	h.deliver(tickMsg{chain: h.model.chain})
	_ = h.model.View()
	var done []bigRequest
	for len(b.sent) > 0 && !b.sent[0].at.After(h.clock.now.Add(-20*time.Second)) {
		done, b.sent = append(done, b.sent[0]), b.sent[1:]
	}
	if len(done) > 0 {
		b.filed(tb, done)
		events := make([]router.StreamEvent, len(done))
		for i, q := range done {
			events[i] = b.told(router.StreamDone, q)
		}
		h.hear(events...)
		_ = h.model.View()
	}
	sends := 1
	if b.second%5 < 3 {
		sends = 2
	}
	for range sends {
		b.send()
		_ = h.model.View()
	}
	if b.second%5 == 0 {
		h.deliver(fetchedMsg{doc: busyDocument(), sessions: b.w.running(h.clock.now), listed: true})
		_ = h.model.View()
	}
	for tm, ok := h.pendingFrame(); ok && tm.due.Before(second.Add(time.Second)); tm, ok = h.pendingFrame() {
		h.fire(tm)
		_ = h.model.View()
	}
	h.timers = slices.DeleteFunc(h.timers, func(tm *timer) bool {
		_, frame := tm.msg.(frameMsg)
		return tm.fired || !frame
	})
	h.clock.now = second.Add(time.Second)
}

// A minute has as many requests in flight as stay so.
func (b *busy) warm(tb testing.TB) {
	for range 60 {
		b.on(tb)
	}
}

func (b *busy) filed(tb testing.TB, done []bigRequest) {
	tb.Helper()
	now := b.h.clock.now
	f, err := os.OpenFile(filepath.Join(ledger.Dir(b.w.state), "requests-"+now.Format(time.DateOnly)+".jsonl"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	r := rand.New(rand.NewPCG(b.next, 9))
	for _, q := range done {
		q.at = now
		if _, err := f.WriteString(q.line(r)); err != nil {
			tb.Fatal(err)
		}
	}
}

// Each step is drawn after, as Bubble Tea does. The harness has no colour, so no
// number brightens and no second asks for frames: a frame is timed alone, and runs
// 30 a second while anything on the page moves.
func BenchmarkTheBigSessionsPage(b *testing.B) {
	w := newBigWorld(b, start)
	b.Run("opening the page", func(b *testing.B) {
		h := w.onProjects(b)
		on := h.model
		for b.Loop() {
			h.model, h.timers, h.waits = on, nil, nil
			h.openPage(bigID)
			_ = h.model.View()
		}
	})
	b.Run("a notch over its turns", func(b *testing.B) {
		w.onPage(b).notched(b)
	})
	b.Run("opening its largest turn", func(b *testing.B) {
		h := w.onPage(b)
		on := h.model
		for b.Loop() {
			h.model, h.timers = on, nil
			h.keys(enterKey)
			_ = h.model.View()
		}
		if got := len(h.shownPage().Requests); got < bigLargest[0] {
			b.Fatalf("the largest turn opened %d requests, want %d", got, bigLargest[0])
		}
	})
	b.Run("a notch over its largest turn's requests", func(b *testing.B) {
		w.onLargest(b).notched(b)
	})
	b.Run("a tick, busy", func(b *testing.B) {
		busy := w.busyOn(w.onLargest(b))
		busy.warm(b)
		h := busy.h
		for b.Loop() {
			h.clock.now = h.clock.now.Add(time.Second)
			h.timers = nil
			h.deliver(tickMsg{chain: h.model.chain})
			_ = h.model.View()
		}
	})
	b.Run("a frame, busy", func(b *testing.B) {
		busy := w.busyOn(w.onLargest(b))
		busy.warm(b)
		h := busy.h
		for b.Loop() {
			h.clock.now = h.clock.now.Add(frameEvery)
			h.timers = nil
			h.deliver(frameMsg{gen: h.model.frames})
			_ = h.model.View()
		}
	})
	b.Run("a request of it sent, busy", func(b *testing.B) {
		busy := w.busyOn(w.onLargest(b))
		busy.warm(b)
		h := busy.h
		for b.Loop() {
			h.clock.now = h.clock.now.Add(time.Second / 10)
			h.timers = nil
			busy.send()
			_ = h.model.View()
		}
	})
	for _, on := range []struct {
		name   string
		harned func(testing.TB) *harness
	}{{"with no turn open", w.onPage}, {"with its largest turn open", w.onLargest}} {
		b.Run("a second of it busy "+on.name, func(b *testing.B) {
			busy := w.busyOn(on.harned(b))
			busy.warm(b)
			for b.Loop() {
				busy.on(b)
			}
		})
	}
}
