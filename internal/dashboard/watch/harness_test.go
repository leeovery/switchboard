package watch

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

// A Monday.
var start = time.Date(2026, 9, 28, 13, 12, 0, 0, time.FixedZone("UTC+1", 60*60))

// As Claude's windows are judged: the session and the week apply to every model.
var policy = score.Policy{Shared: []string{"5h", "7d"}, Perishable: "7d", Started: "5h", Pressure: "5h"}

const interval = 30 * time.Minute

var notifications = config.Notifications{Limits: true, Room: true, Warning: 0.9}

const day = 24 * time.Hour

// Drives a model as Bubble Tea would, on a clock the test moves. Each timer is
// held till the test fires it, and each wait on the request stream till the test
// has the stream tell something.
type harness struct {
	t        testing.TB
	model    Model
	clock    *fakeClock
	source   *fakeSource
	notifier *fakeNotifier
	timers   []*timer
	waits    []tea.Cmd
}

type timer struct {
	delay time.Duration
	due   time.Time
	msg   tea.Msg
	fired bool
}

// It hasn't started.
func newHarness(t testing.TB, doc status.Document) *harness {
	t.Helper()
	h := unsizedHarness(t, doc, Size{Width: 80, Height: 24})
	h.update(tea.WindowSizeMsg{Width: 150, Height: 50})
	return h
}

func unsizedHarness(t testing.TB, doc status.Document, size Size) *harness {
	t.Helper()
	h := &harness{t: t, clock: &fakeClock{now: start}, source: &fakeSource{doc: doc}, notifier: &fakeNotifier{}}
	h.model = New(t.Context(), h.config(size))
	return h
}

func (h *harness) config(size Size) Config {
	return Config{
		Source: h.source, Notifier: h.notifier, Notifications: notifications, Now: h.clock.Now, After: h.arm, Await: h.await,
		Interval: interval, Policy: policy, Size: size, Ledger: h.emptyLedger(), Prices: ledger.Pricing, Readings: readings.Empty{}, Events: events.Empty{},
		Family: claude.Provider{}.Family, WeekWindow: claude.WeekWindow,
	}
}

func (h *harness) arm(d time.Duration, msg tea.Msg) tea.Cmd {
	h.timers = append(h.timers, &timer{delay: d, due: h.clock.now.Add(d), msg: msg})
	return nil
}

func (h *harness) await(wait tea.Cmd) tea.Cmd {
	h.waits = append(h.waits, wait)
	return nil
}

func (h *harness) hear(events ...router.StreamEvent) {
	h.t.Helper()
	stream := h.source.lastStream(h.t)
	for _, e := range events {
		stream <- e
	}
	h.heard()
}

func (h *harness) endStream() {
	h.t.Helper()
	close(h.source.lastStream(h.t))
	h.heard()
}

func (h *harness) heard() {
	h.t.Helper()
	h.deliver(h.waited()...)
}

// Returns the Log's own reads undelivered, as reads still under way.
func (h *harness) hearHoldingReads(events ...router.StreamEvent) []tea.Msg {
	h.t.Helper()
	stream := h.source.lastStream(h.t)
	for _, e := range events {
		stream <- e
	}
	return h.holdingReads(h.waited()...)
}

func (h *harness) waited() []tea.Msg {
	h.t.Helper()
	if len(h.waits) == 0 {
		h.t.Fatal("the model isn't waiting on the request stream")
	}
	wait := h.waits[len(h.waits)-1]
	h.waits = h.waits[:len(h.waits)-1]
	return h.run(wait)
}

func (h *harness) listening() bool {
	return len(h.waits) > 0
}

func (h *harness) init() []tea.Msg {
	return h.run(h.model.Init())
}

func (h *harness) start() {
	h.t.Helper()
	h.deliver(h.init()...)
}

func (h *harness) update(msg tea.Msg) []tea.Msg {
	h.t.Helper()
	next, cmd := h.model.Update(msg)
	h.model = next.(Model)
	return h.run(cmd)
}

func (h *harness) deliver(msgs ...tea.Msg) {
	h.t.Helper()
	d := delivery{h: h}
	for len(msgs) > 0 {
		d.took(msgs[0])
		msgs = append(msgs[1:], h.update(msgs[0])...)
	}
}

// Far more than any test's delivery settles in, so it's a cycle: a read and a day
// let go each asking for the other, say.
const deliveringMost = 1000

type delivery struct {
	h     *harness
	n     int
	kinds map[string]int
}

func (d *delivery) took(msg tea.Msg) {
	d.h.t.Helper()
	if d.kinds == nil {
		d.kinds = make(map[string]int)
	}
	d.n++
	d.kinds[fmt.Sprintf("%T", msg)]++
	if d.n > deliveringMost {
		d.h.t.Fatalf("a delivery gave the model %d messages without settling, a cycle: %v", d.n, d.kinds)
	}
}

func (h *harness) holdingReads(msgs ...tea.Msg) []tea.Msg {
	h.t.Helper()
	return holdingBack[logReadMsg](h, msgs...)
}

func holdingBack[T tea.Msg](h *harness, msgs ...tea.Msg) []tea.Msg {
	h.t.Helper()
	var held []tea.Msg
	d := delivery{h: h}
	for ; len(msgs) > 0; msgs = msgs[1:] {
		if _, ok := msgs[0].(T); ok {
			held = append(held, msgs[0])
			continue
		}
		d.took(msgs[0])
		msgs = append(msgs, h.update(msgs[0])...)
	}
	return held
}

func (h *harness) run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case nil:
		return nil
	case tea.BatchMsg:
		var msgs []tea.Msg
		for _, c := range msg {
			msgs = append(msgs, h.run(c)...)
		}
		return msgs
	default:
		return []tea.Msg{msg}
	}
}

func (h *harness) press(key string) []tea.Msg {
	h.t.Helper()
	if key == "ctrl+c" {
		return h.update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	}
	return h.update(tea.KeyPressMsg{Code: []rune(key)[0], Text: key})
}

func (h *harness) read(doc status.Document) {
	h.t.Helper()
	h.source.doc = doc
	h.deliver(h.press("R")...)
}

func (h *harness) fire(tm *timer) {
	h.t.Helper()
	h.clock.now = tm.due
	tm.fired = true
	h.deliver(tm.msg)
}

// A wall clock can run a little behind the timers.
func (h *harness) fireBehind(tm *timer, lag time.Duration) {
	h.t.Helper()
	h.clock.now = tm.due.Add(-lag)
	tm.fired = true
	h.deliver(tm.msg)
}

func (h *harness) lastTick() *timer {
	h.t.Helper()
	for _, tm := range slices.Backward(h.timers) {
		if _, ok := tm.msg.(tickMsg); ok {
			return tm
		}
	}
	h.t.Fatal("no tick armed")
	return nil
}

func (h *harness) tickUntil(t time.Time) int {
	h.t.Helper()
	fired := 0
	for tick := h.lastTick(); !tick.due.After(t); tick = h.lastTick() {
		h.fire(tick)
		if fired++; fired > 100_000 {
			h.t.Fatalf("still ticking at %s, short of %s", h.clock.now.Format(time.StampMilli), t.Format(time.StampMilli))
		}
	}
	return fired
}

func (h *harness) refreshesUntil(t time.Time) []time.Time {
	h.t.Helper()
	var refreshed []time.Time
	for h.clock.now.Before(t) {
		asked := len(h.source.asked)
		h.fire(h.lastTick())
		for _, r := range h.source.asked[asked:] {
			if r == status.AfterReset() {
				refreshed = append(refreshed, h.clock.now)
			}
		}
	}
	return refreshed
}

func (h *harness) pending(msg tea.Msg) (*timer, bool) {
	for _, tm := range h.timers {
		if tm.msg == msg && !tm.fired {
			return tm, true
		}
	}
	return nil, false
}

func (h *harness) pendingFrame() (*timer, bool) {
	for _, tm := range h.timers {
		if _, ok := tm.msg.(frameMsg); ok && !tm.fired {
			return tm, true
		}
	}
	return nil, false
}

// The model takes it in and does nothing, as with many Bubble Tea passes on.
type nudgeMsg struct{}

// Moving the clock by hand moves nothing on screen till a message comes.
func (h *harness) redraw() {
	h.t.Helper()
	h.update(nudgeMsg{})
}

func (h *harness) settle() {
	h.t.Helper()
	for tm, ok := h.pendingFrame(); ok; tm, ok = h.pendingFrame() {
		h.fire(tm)
	}
}

func (h *harness) framesUntil(t time.Time) {
	h.t.Helper()
	for tm, ok := h.pendingFrame(); ok && !tm.due.After(t); tm, ok = h.pendingFrame() {
		h.fire(tm)
	}
}

func (h *harness) tickUntilRead() time.Time {
	h.t.Helper()
	reads := h.source.reads
	for range 100_000 {
		h.fire(h.lastTick())
		if h.source.reads > reads {
			return h.clock.now
		}
	}
	h.t.Fatal("no tick read the source")
	return time.Time{}
}

func (h *harness) tickUntilAsked() time.Time {
	h.t.Helper()
	asked := len(h.source.asked)
	for range 10_000 {
		h.fire(h.lastTick())
		if len(h.source.asked) > asked {
			return h.clock.now
		}
	}
	h.t.Fatal("no tick asked the source for a read")
	return time.Time{}
}

func (h *harness) view() string {
	return ansi.Strip(h.model.View().Content)
}

func (h *harness) keyLine() string {
	lines := strings.Split(h.view(), "\n")
	return strings.Join(gaps.Split(strings.TrimSpace(lines[len(lines)-1]), -1), " · ")
}

func (h *harness) listed() []string {
	var keys []string
	for _, group := range h.model.live(h.clock.now).KeyLine.Groups {
		keys = append(keys, listedKeys(group)...)
	}
	return keys
}

func (h *harness) grouped() [][]string {
	var groups [][]string
	for _, group := range h.model.live(h.clock.now).KeyLine.Groups {
		var keys []string
		for _, k := range group {
			keys = append(keys, k.Key+" "+k.Does)
		}
		groups = append(groups, keys)
	}
	return groups
}

func (h *harness) nextRead() string {
	return h.model.plan.due.In(start.Location()).Format("15:04")
}

var gaps = regexp.MustCompile(` {2,}`)

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

// A read gives the router's document while router is set, else probes, which gives
// doc, or err. Orders change the router's pin, or fail with refuse.
type fakeSource struct {
	doc        status.Document
	err        error
	router     *status.Document
	health     router.Health
	history    map[string]router.History
	historyErr error
	// Each as "<key> <step>".
	histories   []string
	sessions    []status.Session
	sessionsErr error
	listed      int
	// Probes even while the router answers, as --probe does.
	probing   bool
	refuse    error
	streams   []chan router.StreamEvent
	contexts  []context.Context
	streamErr error
	// Only the reads that probed or failed.
	reads int
	asked []status.Read
	// Such as "pin work,side", "move work" and "unpin", or for one session "pin
	// d28c5e17 to side".
	orders []string
}

func (s *fakeSource) Read(_ context.Context, r status.Read) (status.Document, router.Health, error) {
	s.asked = append(s.asked, r)
	switch {
	case s.router != nil && !s.probing:
		return *s.router, s.health, nil
	case !r.Probe:
		return status.Document{}, router.Health{}, status.ErrNoRouter
	}
	s.reads++
	return s.doc, router.Health{}, s.err
}

func (s *fakeSource) History(_ context.Context, window string, step time.Duration) (router.History, error) {
	s.histories = append(s.histories, window+" "+step.String())
	if s.historyErr != nil {
		return router.History{}, s.historyErr
	}
	return s.history[window], nil
}

func (s *fakeSource) RouterAnswers(context.Context) bool {
	return s.router != nil
}

func (s *fakeSource) Sessions(context.Context) ([]status.Session, error) {
	s.listed++
	if s.sessionsErr != nil {
		return nil, s.sessionsErr
	}
	return slices.Clone(s.sessions), nil
}

func (s *fakeSource) Stream(ctx context.Context) (<-chan router.StreamEvent, error) {
	if s.streamErr != nil {
		return nil, s.streamErr
	}
	stream := make(chan router.StreamEvent, 64)
	s.streams, s.contexts = append(s.streams, stream), append(s.contexts, ctx)
	return stream, nil
}

func (s *fakeSource) lastStream(t testing.TB) chan router.StreamEvent {
	t.Helper()
	if len(s.streams) == 0 {
		t.Fatal("the request stream was never opened")
	}
	return s.streams[len(s.streams)-1]
}

func (s *fakeSource) Pin(_ context.Context, accounts []string, move bool) error {
	verb := "pin"
	if move {
		verb = "move"
	}
	return s.order(verb+" "+strings.Join(accounts, ","), status.Pin{Accounts: accounts, Since: start.UTC(), Move: move})
}

func (s *fakeSource) Unpin(context.Context) error {
	return s.order("unpin", status.Pin{})
}

func (s *fakeSource) PinSession(_ context.Context, session, account string) error {
	return s.sessionOrder("pin "+session+" to "+account, session, account)
}

func (s *fakeSource) UnpinSession(_ context.Context, session string) error {
	return s.sessionOrder("unpin "+session, session, "")
}

func (s *fakeSource) sessionOrder(what, session, account string) error {
	s.orders = append(s.orders, what)
	if s.refuse != nil {
		return s.refuse
	}
	for i := range s.sessions {
		if s.sessions[i].ID == session {
			s.sessions[i].Pin = account
		}
	}
	return nil
}

func (s *fakeSource) order(what string, pin status.Pin) error {
	s.orders = append(s.orders, what)
	if s.refuse == nil && s.router != nil {
		s.router.Pin = pin
	}
	return s.refuse
}

func (s *fakeSource) looks() int {
	return countReads(s.asked, status.Read{})
}

func countReads(asked []status.Read, r status.Read) int {
	n := 0
	for _, a := range asked {
		if a == r {
			n++
		}
	}
	return n
}

type fakeNotifier struct {
	posted []string
	under  []context.Context
	err    error
	then   func()
}

func (n *fakeNotifier) Notify(ctx context.Context, message string) error {
	n.posted = append(n.posted, message)
	n.under = append(n.under, ctx)
	if n.then != nil {
		n.then()
	}
	return n.err
}

func (h *harness) emptyLedger() ledger.Empty {
	return ledger.NewEmpty(h.clock.Now, ledger.Caps{Shared: policy.Shared})
}

func window(key, label string, utilization float64, resetsIn time.Duration) quota.Window {
	return quota.Window{Key: key, Label: label, Utilization: utilization, ResetsAt: start.Add(resetsIn).UTC()}
}

func session(utilization float64, resetsIn time.Duration) quota.Window {
	return window("5h", "Session", utilization, resetsIn)
}

func week(utilization float64) quota.Window {
	return window("7d", "Week", utilization, 3*day)
}

func fableWeek(utilization float64) quota.Window {
	return window("7d_oi", "Fable week", utilization, 4*day)
}

func refused(w quota.Window) quota.Window {
	w.Status = quota.StatusRejected
	return w
}

func account(id, label string, windows ...quota.Window) status.Account {
	return status.Account{ID: id, Label: label, TokenSet: true, FetchedAt: start.UTC(), Windows: windows}
}

func reserving(a status.Account, reserve float64) status.Account {
	a.Reserve = reserve
	return a
}

func unreadable(id, label string) status.Account {
	return status.Account{ID: id, Label: label, TokenSet: true, Error: "HTTP 401 · Invalid bearer token", RefusedRead: quota.TokenRefused}
}

func partlyRead(id, label string) status.Account {
	return status.Account{
		ID: id, Label: label, TokenSet: true, FetchedAt: start.UTC(),
		Windows:  []quota.Window{session(0.25, 3*time.Hour), week(0.5)},
		Failures: []quota.Failure{{Label: "Fable", Window: "7d_oi", Error: "HTTP 529 · Overloaded"}},
	}
}

func document(accounts ...status.Account) status.Document {
	return status.Document{GeneratedAt: start.UTC(), Source: status.SourceProbe, Accounts: accounts}
}

func routerDocument(accounts ...status.Account) status.Document {
	return status.Document{GeneratedAt: start.UTC(), Source: status.SourceRouter, Router: status.Health{Healthy: true}, Accounts: accounts}
}

func forecastDocument(accounts ...status.Account) status.Document {
	doc := routerDocument(accounts...)
	doc.Demand = viewstest.DemandOf(accounts)
	return doc
}

// Their windows reset long after the interval, so nothing brings a read on early.
func three() []status.Account {
	return []status.Account{
		account("work", "Work", session(0.25, 3*time.Hour), week(0.5)),
		account("personal", "Personal", session(0.1, 4*time.Hour), week(0.2)),
		account("side", "Side", session(0.4, 2*time.Hour), week(0.6)),
	}
}

func probedWithoutTheRouter() status.Document {
	doc := document(three()...)
	doc.Fallback = status.Fallback{Router: status.RouterNotRunning}
	return doc
}

// It hasn't started. Once the router stops, the source probes instead.
func routedHarness(t testing.TB, doc status.Document) *harness {
	t.Helper()
	h := newHarness(t, probedWithoutTheRouter())
	h.source.router = &doc
	return h
}

func (h *harness) stopRouter() {
	h.source.router = nil
}

func (h *harness) startRouter(doc status.Document) {
	h.source.router = &doc
}

// Its windows reset long after the interval.
func calm() status.Document {
	return document(account("work", "Work", session(0.25, 3*time.Hour), week(0.5)))
}

func at(hour, minute, second int) time.Time {
	return time.Date(start.Year(), start.Month(), start.Day(), hour, minute, second, 0, start.Location())
}
