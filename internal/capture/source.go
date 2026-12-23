package capture

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

// source is the fixture's router as the watch reads it. Orders change nothing.
// A non-zero gone fails reads from then, by the clock, and turns has it stand
// as another router from a time.
type source struct {
	doc      status.Document
	health   router.Health
	sessions []status.Session
	trails   []trail
	stream   []router.StreamEvent
	now      time.Time
	gone     time.Time
	clock    func() time.Time
	joined   *atomic.Bool
	untold   *atomic.Bool
	turns    *turn
}

type turn struct {
	at   time.Time
	next source
}

var errGone = errors.New("the router stopped answering mid-read")

const routerPID = 41207

func routerOf(w accountWorld, now time.Time) source {
	doc := w.document(now)
	s := source{doc: doc, health: startedAt(routerRun(now)), trails: w.trails(doc, now), stream: w.stream, now: now}
	if w.routed != nil {
		s.sessions = routedInTerminals(w.routed(now))
	}
	return s
}

func (s source) then(at time.Time, next source) source {
	s.turns = &turn{at: at, next: next}
	return s
}

// The turned source's stream is opened afresh, so its first open tells all.
func (s source) standing() source {
	if s.turns == nil || s.clock == nil || s.clock().Before(s.turns.at) {
		return s
	}
	next := s.turns.next
	next.clock, next.untold = s.clock, s.untold
	return next
}

func (s source) goneAt(t time.Time) source {
	s.gone = t
	return s
}

func (s source) by(clock func() time.Time) source {
	s.clock, s.joined, s.untold = clock, new(atomic.Bool), new(atomic.Bool)
	if s.turns != nil {
		turned := *s.turns
		turned.next.joined = new(atomic.Bool)
		s.turns = &turned
	}
	return s
}

func (s source) isGone() bool {
	return !s.gone.IsZero() && !s.clock().Before(s.gone)
}

func startedAt(t time.Time) router.Health {
	return router.Health{OK: true, PID: routerPID, StartedAt: t}
}

func (s source) Read(context.Context, status.Read) (status.Document, router.Health, error) {
	s = s.standing()
	if s.isGone() {
		return status.Document{}, router.Health{}, errGone
	}
	return s.doc.WorkedOut(claude.Policy()), s.health, nil
}

func (s source) Pin(context.Context, []string, bool) error {
	return nil
}

func (s source) Unpin(context.Context) error {
	return nil
}

func (s source) PinSession(context.Context, string, string) error {
	return nil
}

func (s source) UnpinSession(context.Context, string) error {
	return nil
}

func (s source) RouterAnswers(context.Context) bool {
	s = s.standing()
	return s.doc.Source == status.SourceRouter && !s.isGone()
}

func (s source) Sessions(context.Context) ([]status.Session, error) {
	s = s.standing()
	return slices.Clone(s.sessions), nil
}

func (s source) History(_ context.Context, window string, step time.Duration) (router.History, error) {
	if step <= 0 {
		return router.History{}, fmt.Errorf("step %s isn't more than 0", step)
	}
	s = s.standing()
	h := router.History{Window: window, Step: step.String()}
	for _, a := range s.doc.Accounts {
		held := router.AccountHistory{ID: a.ID}
		if i := slices.IndexFunc(s.trails, func(t trail) bool { return t.account == a.ID && t.window == window }); i >= 0 {
			held = s.trails[i].history(step, s.now)
		}
		h.Accounts = append(h.Accounts, held)
	}
	return h, nil
}

// Stream stays open, as a router's does while nothing happens. A watch's first
// open tells all of it, and later ones only what's still in flight, so a move
// isn't told twice.
func (s source) Stream(context.Context) (<-chan router.StreamEvent, error) {
	s = s.standing()
	told := s.stream
	if s.joined != nil && s.joined.Swap(true) {
		told = flying(s.stream, s.clock())
	}
	events := make(chan router.StreamEvent, len(told))
	for _, e := range told {
		events <- e
	}
	if s.untold != nil {
		s.untold.Store(len(told) > 0)
	}
	return events, nil
}

// await takes in at once what the stream told, then holds the wait, so the
// capture never blocks.
func (s source) await(wait tea.Cmd) tea.Cmd {
	if s.untold == nil || !s.untold.Swap(false) {
		return nil
	}
	return wait
}

func (s source) telling(events ...router.StreamEvent) source {
	s.stream = events
	return s
}
