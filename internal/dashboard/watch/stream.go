package watch

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	rejoinAfter = time.Second
	rejoinMost  = 30 * time.Second
)

// A stream that ends sooner than this counts as a failure to open. It's rejoinMost, so
// a router that keeps ending the stream is soon asked for it no more often than that,
// whether it ends it sooner or later.
const steadyAfter = rejoinMost

// As the stream opens, the router tells at once of the requests in flight, if there
// are any. If none is told of by joinFor, there were none.
const joinFor = time.Second

// gen moves on each time the stream opens or closes, so what an earlier one sends is
// dropped. absent is set for the router absentOf, from before the stream.
type streaming struct {
	gen                      int
	cancel                   context.CancelFunc
	events                   <-chan router.StreamEvent
	openedAt                 time.Time
	open, opening, rejoining bool
	fails                    int
	absent                   bool
	absentOf                 router.Health
}

type streamOpenedMsg struct {
	gen    int
	events <-chan router.StreamEvent
	err    error
}

// The events are those already waiting behind the first. ended means the stream ended
// after them.
type streamHeardMsg struct {
	gen    int
	events []router.StreamEvent
	ended  bool
}

type rejoinMsg struct {
	gen int
}

// joinFor has passed since the stream opened again.
type joinedMsg struct {
	gen int
}

func (m Model) wantsStream() bool {
	return m.showsStream() && m.answering() && !m.stream.absent
}

func (m Model) showsStream() bool {
	switch m.shownView() {
	case dashboard.SessionPage, dashboard.Sessions, dashboard.Log:
		return true
	case dashboard.Overview:
		return m.sections.Has(dashboard.SectionRouting) || m.sections.Has(dashboard.SectionSessions)
	}
	return m.detailsSessions()
}

func (m Model) tune() (Model, tea.Cmd) {
	held := m.stream.open || m.stream.opening || m.stream.rejoining
	switch wanted := m.wantsStream(); {
	case wanted && !held:
		return m.openStream()
	case !wanted && held:
		return m.closeStream(), nil
	}
	return m, nil
}

func (m Model) openStream() (Model, tea.Cmd) {
	ctx, cancel := context.WithCancel(m.ctx)
	m.stream.gen++
	m.stream.cancel, m.stream.opening = cancel, true
	gen, source := m.stream.gen, m.cfg.Source
	open := func() tea.Msg {
		events, err := source.Stream(ctx)
		return streamOpenedMsg{gen: gen, events: events, err: err}
	}
	return m, open
}

// The requests told of are kept, for the stream's first look to settle as it opens
// again.
func (m Model) closeStream() Model {
	m.stream.end()
	m.stream = streaming{gen: m.stream.gen + 1, absent: m.stream.absent, absentOf: m.stream.absentOf}
	m.traffic = m.traffic.closed()
	return m
}

func (s streaming) end() {
	if s.cancel != nil {
		s.cancel()
	}
}

// A read of the tail is due as the stream opens, for the requests that ended while it
// was closed: only the ledger tells of them. If it can't open, the router is gone, and
// what it told of requests in flight goes too. A router from before the stream isn't
// asked again until another answers.
func (m Model) opened(msg streamOpenedMsg) (Model, tea.Cmd) {
	if msg.gen != m.stream.gen {
		return m, nil
	}
	m.stream.opening = false
	switch {
	case msg.err == nil:
		m.stream.open, m.stream.events, m.stream.openedAt = true, msg.events, m.now()
		m.traffic, m.tail = m.traffic.reopened(), m.tail.streamOpened()
		logger.Debug("reading the router's request stream")
		return m, tea.Batch(m.listen(), m.awaitJoin())
	case errors.Is(msg.err, router.ErrNoStream):
		m.traffic = m.traffic.afresh()
		m.stream.end()
		m.stream.cancel, m.stream.absent, m.stream.absentOf = nil, true, m.news.router
		logger.Info("the router is from before GET /stream: the sessions are drawn as each look reads them")
		return m, nil
	default:
		m.traffic = m.traffic.afresh()
		m.stream.end()
		m.stream.fails++
		logger.Debug("couldn't open the router's request stream", "error", msg.err, "fails", m.stream.fails)
		return m.rejoinIn(rejoinWait(m.stream.fails))
	}
}

// No request awaits the first look if awaiting is nil.
func (m Model) awaitJoin() tea.Cmd {
	if m.traffic.awaiting == nil {
		return nil
	}
	return m.after(joinFor, joinedMsg{gen: m.stream.gen})
}

// The message can come once the stream has closed, or opened again.
func (m Model) joinedBy(msg joinedMsg) Model {
	if msg.gen == m.stream.gen && m.stream.open {
		m.traffic = m.traffic.settled()
	}
	return m
}

func (m Model) listen() tea.Cmd {
	gen, events := m.stream.gen, m.stream.events
	wait := func() tea.Msg { return hear(gen, events) }
	if m.cfg.Await != nil {
		return m.cfg.Await(wait)
	}
	return wait
}

func hear(gen int, events <-chan router.StreamEvent) streamHeardMsg {
	e, ok := <-events
	if !ok {
		return streamHeardMsg{gen: gen, ended: true}
	}
	heard := streamHeardMsg{gen: gen, events: []router.StreamEvent{e}}
	for {
		select {
		case e, ok := <-events:
			if !ok {
				heard.ended = true
				return heard
			}
			heard.events = append(heard.events, e)
		default:
			return heard
		}
	}
}

// A router ends its stream as it restarts. What it told is kept until the stream opens
// again, and its first look says what's still in flight.
func (m Model) heard(msg streamHeardMsg) (Model, tea.Cmd) {
	if msg.gen != m.stream.gen || !m.stream.open {
		return m, nil
	}
	now := m.now()
	m = m.told(msg.events, now)
	if !msg.ended {
		return m, m.listen()
	}
	lasted := now.Sub(m.stream.openedAt)
	if lasted < steadyAfter {
		m.stream.fails++
	} else {
		m.stream.fails = 0
	}
	logger.Debug("the router's request stream ended: asking for it again", "lasted", lasted, "fails", m.stream.fails)
	m.stream.end()
	m.stream.open, m.stream.events = false, nil
	m.traffic = m.traffic.unheard()
	return m.rejoinIn(rejoinWait(m.stream.fails))
}

// The requests told of as the stream opens were in flight already, so they brighten
// nothing. Before the rest, what the stream had told is kept for compared, unless a
// held message has kept it since the page was last built.
func (m Model) told(events []router.StreamEvent, now time.Time) Model {
	if n := joined(events); n > 0 {
		m, events = m.took(events[:n], now), events[n:]
	}
	if m.toldBefore == nil && m.numbering(events) {
		m.toldBefore = &toldSoFar{traffic: m.traffic, traces: m.traces}
	}
	return m.took(events, now)
}

type toldSoFar struct {
	traffic traffic
	traces  views.Traces
}

// joined counts the events that lead with a request in flight: the stream opens with
// one for each.
func joined(events []router.StreamEvent) int {
	if n := slices.IndexFunc(events, func(e router.StreamEvent) bool { return e.Kind != router.StreamInFlight }); n >= 0 {
		return n
	}
	return len(events)
}

func (m Model) took(events []router.StreamEvent, now time.Time) Model {
	m.traffic = m.traffic.took(events, m.limitHeld(now), now)
	m.traces = m.traces.Told(m.traffic.sentOf(events), now)
	return m
}

// Only a request sent, which the traces count, or a session moved, which changes who
// sits where, can change a number. The dashboard's tests hold the traffic to that.
func (m Model) numbering(events []router.StreamEvent) bool {
	return slices.ContainsFunc(events, func(e router.StreamEvent) bool {
		_, sent := sentAt(e)
		return sent || e.Kind == router.StreamMoved
	}) && dashboard.Frame{View: m.view, Sections: m.sections, Session: m.session.frame()}.StreamNumbered()
}

func (m Model) rejoinIn(wait time.Duration) (Model, tea.Cmd) {
	m.stream.rejoining, m.stream.cancel = true, nil
	return m, m.after(wait, rejoinMsg{gen: m.stream.gen})
}

// tune asks for the stream, if it's still wanted.
func (m Model) rejoined(msg rejoinMsg) Model {
	if msg.gen == m.stream.gen {
		m.stream.rejoining = false
	}
	return m
}

func rejoinWait(fails int) time.Duration {
	wait := rejoinAfter
	for i := 1; i < fails && wait < rejoinMost; i++ {
		wait *= 2
	}
	return min(wait, rejoinMost)
}

// Another router, as one restarted is, may have the stream the last lacked, and is
// asked for it at once, not when the last one's wait ends. The requests told of went
// with the last router.
func (m Model) answeredAgain(from router.Health) Model {
	switch {
	case m.stream.absent && !from.Same(m.stream.absentOf):
		m.stream.absent = false
	case m.stream.rejoining && m.news.another(from):
		m.stream.rejoining, m.stream.fails = false, 0
		m.stream.gen++
		m.traffic = m.traffic.afresh()
	}
	return m
}

// The moment is worked out only if asked for.
func (m Model) limitHeld(now time.Time) func(id string) bool {
	look := sync.OnceValue(func() status.Moment { return m.moment(now) })
	return func(id string) bool {
		a, ok := look().Account(id)
		return ok && a.LimitHolds
	}
}
