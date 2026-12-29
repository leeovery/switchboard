package router

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	// Sessions told their pace aren't counted: LATELY reads the events kept but
	// leaves those out, so they'd push what it shows out of it.
	maxEvents = 50
	// They count towards this.
	maxWithPaced = 100
)

// recent is kept in memory only, so a restart starts the events afresh, with
// ids from 1.
type recent struct {
	state    *state
	sessions *sessions
	now      func() time.Time
	// Never call it with mu held, as what it tells of is heard here.
	judge func()
	nudge chan struct{}

	mu sync.Mutex
	// kept is oldest first, its ids consecutive.
	kept    []happening
	last    int
	files   *events.Writer
	started time.Time
	// The newest limit heard of, by account. It tells a limit whose event is no
	// longer kept from one not heard of yet.
	limits map[string]int
	// When each limit lifted early, by the limit's id. Events from different
	// goroutines aren't ordered, so the news of a limit can come after its
	// lift, and is then told as lifted.
	lifts map[int]time.Time
	caps  map[string]capped

	// Only run's goroutine touches what follows.
	short ranOut
	// told is the reset of the window each account was last told of as under
	// pressure in.
	under map[string]bool
	told  map[string]time.Time
}

func newRecent(state *state, sessions *sessions, now func() time.Time) *recent {
	return &recent{
		state:    state,
		sessions: sessions,
		now:      now,
		judge:    func() {},
		nudge:    make(chan struct{}, 1),
		limits:   make(map[string]int),
		lifts:    make(map[int]time.Time),
		caps:     make(map[string]capped),
		short:    make(ranOut),
		under:    make(map[string]bool),
		told:     make(map[string]time.Time),
	}
}

// moves and requests are the sessions the event moved and the refused requests
// that joined it. waits is what forced a move, until that's told. marked is set
// until the event is filed as it now stands.
type happening struct {
	status.Event
	moves    moves
	requests []refusedUntil
	waits    awaiting
	marked   bool
}

func (h *happening) mark() {
	h.marked = true
}

func (h *happening) changes(now time.Time) bool {
	return changesFrom(h.At, now)
}

func changesFrom(began, now time.Time) bool {
	return !now.After(began.AddDate(0, 0, events.ChangesFor))
}

func (h happening) event() status.Event {
	e := h.Event
	e.Windows, e.Accounts, e.Joined, e.Resets = slices.Clone(e.Windows), slices.Clone(e.Accounts), maps.Clone(e.Joined), maps.Clone(e.Resets)
	return e
}

func (r *recent) hear(e Event) {
	now := r.now().UTC()
	r.change(func() { r.take(e, now) })
	select {
	case r.nudge <- struct{}{}:
	default:
	}
}

// r.mu must be held.
func (r *recent) take(e Event, now time.Time) {
	switch e := e.(type) {
	case SessionStarted:
		r.add(status.Event{Kind: status.EventStarted, Account: e.Account, Session: bounded(e.Session), Model: bounded(e.Model), Dir: e.Dir, Project: e.Project, Reason: e.Reason,
			Pool: e.Pool}, now)
	case Paced:
		r.add(status.Event{
			Kind: status.EventPaced, Session: bounded(e.Session), Dir: e.Dir, Project: e.Project, Pool: e.Pool, Advice: e.Advice, Used: e.Used, ComeTo: e.ComeTo,
		}, now)
	case LimitReached:
		r.reached(e, now)
	case Moved:
		r.moved(e, now)
	case Refused:
		r.refused(e, now)
	case LimitLifted:
		r.limitLifted(e, now)
	case RefusalLifted:
		r.lifted(e, now)
	case ReadHeld:
		r.readHeld(e, now)
	case ForeignToken:
		r.add(status.Event{Kind: status.EventForeign, Account: e.Account}, now)
	case HealthChanged:
		r.add(status.Event{Kind: status.EventHealth, Reason: e.Reason}, now)
	case Primed:
		r.add(status.Event{Kind: status.EventPrimed, Account: e.Account, Windows: []string{e.Window}, Until: e.ResetsAt}, now)
	case RestartDue:
		r.add(status.Event{Kind: status.EventRestart, Reason: e.Reason}, now)
	case RestartHeld:
		r.add(status.Event{Kind: status.EventRestart, Reason: e.Reason, Held: e.Refusal}, now)
	case Pinned:
		r.add(status.Event{
			Kind: status.EventPin, Accounts: e.Accounts, Account: e.Account, Session: bounded(e.Session), Dir: e.Dir, Project: e.Project, Move: e.Move, Force: e.Force, By: string(e.By),
			Pool: e.Pool,
		}, now)
	case Unpinned:
		r.add(status.Event{
			Kind: status.EventAuto, Accounts: e.Accounts, Account: e.Account, Session: bounded(e.Session), Dir: e.Dir, Project: e.Project, Force: e.Force, By: string(e.By), Pool: e.Pool,
		}, now)
	}
}

func (r *recent) add(e status.Event, now time.Time) {
	r.keep(happening{Event: e}, now)
}

// r.mu must be held.
func (r *recent) keep(h happening, now time.Time) *happening {
	r.last++
	h.ID, h.At = r.last, now
	h.mark()
	r.kept = append(r.kept, h)
	r.kept = slices.Delete(r.kept, 0, oldestKept(r.kept))
	return &r.kept[len(r.kept)-1]
}

func oldestKept(told []happening) int {
	others := 0
	for i, h := range slices.Backward(told) {
		if h.Kind != status.EventPaced {
			others++
		}
		if others > maxEvents || len(told)-i > maxWithPaced {
			return i + 1
		}
	}
	return 0
}

// r.mu must be held.
func (r *recent) find(is func(h *happening) bool) (*happening, bool) {
	for i := range slices.Backward(r.kept) {
		if h := &r.kept[i]; is(h) {
			return h, true
		}
	}
	return nil, false
}

// r.mu must be held.
func (r *recent) byID(id int) (*happening, bool) {
	if len(r.kept) == 0 || id < r.kept[0].ID || id > r.last {
		return nil, false
	}
	return &r.kept[id-r.kept[0].ID], true
}

// The events are filed under r.mu, so an event's versions are filed in the
// order they're made.
func (r *recent) change(do func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	do()
	r.fileMarked()
}

// Nothing is marked to be filed, as the move to pools rewrites the files
// itself.
func (r *recent) pooled(first string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.kept {
		if h := &r.kept[i]; h.Pool == "" && status.KindNamesItsPool(h.Kind) {
			h.Pool = first
		}
	}
}

func (r *recent) fileTo(files *events.Writer, started time.Time) {
	r.change(func() { r.files, r.started = files, started.UTC() })
}

// r.mu must be held.
func (r *recent) fileMarked() {
	if r.files == nil {
		return
	}
	for i := range r.kept {
		if h := &r.kept[i]; h.marked {
			r.files.Note(events.Line{Event: h.event(), Run: r.started})
			h.marked = false
		}
	}
}

func (r *recent) events() []status.Event {
	events, _ := r.keptWithIDs()
	return events
}

func (r *recent) keptWithIDs() ([]status.Event, status.EventsKept) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var events []status.Event
	for _, h := range slices.Backward(r.kept) {
		events = append(events, h.event())
	}
	var kept status.EventsKept
	if len(r.kept) > 0 {
		kept = status.EventsKept{Oldest: r.kept[0].ID, Newest: r.kept[len(r.kept)-1].ID}
	}
	return events, kept
}

func (r *recent) newest() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

func (r *recent) run(ctx context.Context) {
	ticker := time.NewTicker(lookEvery)
	defer ticker.Stop()
	for {
		r.look()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.nudge:
		}
	}
}

func (r *recent) look() {
	r.judge()
	now := r.now()
	every := r.state.everyAccount()
	pin := every.pin(r.sessions.pinsNow(), r.state.accounts)
	// Read before the accounts: only moves heard by now can stop waiting for
	// what forced them.
	heard := r.newest()
	accounts := r.state.statuses(now, every, pin.Accounts)
	news := r.news(accounts, r.state.standings(now))
	r.change(func() {
		for _, e := range news {
			r.add(e, now.UTC())
			if e.Kind == status.EventRoom && e.Reason != "" {
				r.holdLifted(e.Account, now.UTC())
			}
		}
		r.capping(accounts, pin, now.UTC())
		r.unawaited(heard)
	})
}

func (r *recent) news(accounts []status.Account, standings standings) []status.Event {
	r.short.liftedUntold(r.state.liftsUntold())
	var news []status.Event
	for _, a := range accounts {
		if r.pressed(a) {
			p := a.Pressure
			news = append(news, status.Event{Kind: status.EventPressure, Account: a.ID, Windows: []string{p.Window}, Until: p.RunsOut, Since: p.Since})
		}
	}
	for _, s := range standings {
		if short, again := r.short.roomAgain(s); again {
			news = append(news, status.Event{Kind: status.EventRoom, Account: s.ID, Windows: short.windows, Reason: short.cause})
		}
	}
	return news
}

// It's told once a reset at most, so a rate hovering at the line can't fill the
// events kept. An account that's under pressure when it's first seen is no
// news.
func (r *recent) pressed(a status.Account) bool {
	if len(a.Windows) == 0 {
		delete(r.under, a.ID)
		return false
	}
	was, seen := r.under[a.ID]
	r.under[a.ID] = a.Pressure.Under
	if !a.Pressure.Under || was {
		return false
	}
	w, _ := a.Window(a.Pressure.Window)
	if r.told[a.ID].Equal(w.ResetsAt) {
		return false
	}
	r.told[a.ID] = w.ResetsAt
	return seen
}
