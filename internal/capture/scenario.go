package capture

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

// Scenario is a scripted stretch of the router's life, played in real time. It
// plays the same every time: only its cues and the orders keys give set what
// the router does.
type Scenario struct {
	Name string
	Size watch.Size
	// The world starts from after its moment.
	worlds     func() accountWorlds
	world      func(accountWorlds) accountWorld
	from       time.Duration
	cues       []cue
	theme      theme.Theme
	colourless bool
}

func (s Scenario) InTheme(t theme.Theme) Scenario {
	s.theme = t
	return s
}

func (s Scenario) WithoutColour() Scenario {
	s.colourless = true
	return s
}

func ScenarioNames() []string {
	var names []string
	for _, s := range scenarios() {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	return names
}

func ScenarioNamed(name string) (Scenario, error) {
	if name == "" {
		return Scenario{}, fmt.Errorf("name a scenario (available: %s)", strings.Join(ScenarioNames(), ", "))
	}
	all := scenarios()
	i := slices.IndexFunc(all, func(s Scenario) bool { return s.Name == name })
	if i < 0 {
		return Scenario{}, fmt.Errorf("unknown scenario %q (available: %s)", name, strings.Join(ScenarioNames(), ", "))
	}
	return all[i], nil
}

// base is a scenario's world as it starts, built before the clock does, as a
// year of readings takes a while. Its records are read in place, never copied.
type base struct {
	world    accountWorld
	records  *records
	start    time.Time
	current  history
	latest   map[windowOf]readings.Reading
	listed   []status.Session
	pins     map[string]ownPin
	stream   []router.StreamEvent
	best     string
	cues     []cue
	sessions int
	events   int
	limits   int
	requests uint64
	tells    int
}

type windowOf struct {
	account, key string
}

type ownPin struct {
	account string
	at      time.Time
}

func (s Scenario) based() *base {
	worlds := s.worlds()
	w, start := s.world(worlds), worlds.now.Add(s.from)
	doc := w.document(start)
	b := &base{
		world: w, records: w.records(), start: start, best: doc.Best, sessions: doc.Sessions,
		stream: slices.DeleteFunc(slices.Clone(w.stream), func(e router.StreamEvent) bool { return e.At.After(start) }),
	}
	b.current, b.latest = windowsAsTheyRun(w.history)
	if w.routed != nil {
		b.listed = routedInTerminals(w.routed(start))
	}
	b.pins = make(map[string]ownPin)
	for _, l := range b.listed {
		if i := slices.IndexFunc(l.Assignments, func(a status.Assignment) bool { return a.Pinned }); i >= 0 {
			b.pins[l.ID] = ownPin{account: l.Pin, at: l.Assignments[i].PinnedAt}
		}
	}
	for _, e := range w.events {
		b.events = max(b.events, e.ID)
		if e.Kind == status.EventLimit {
			b.limits = max(b.limits, e.Limit)
		}
	}
	for _, l := range w.limits {
		b.limits = max(b.limits, l.ID)
	}
	for _, e := range b.stream {
		b.requests = max(b.requests, requestNumber(e.Request))
	}
	for _, f := range b.records.lines {
		b.requests = max(b.requests, requestNumber(f.Request))
	}
	b.cues = slices.Concat(landings(b.stream, start), s.cues)
	b.tells = len(b.played(nil, time.Time{}).told)
	return b
}

// windowsAsTheyRun keeps each window's readings since its last reset, which are
// all a document reads of it, and its last reading.
func windowsAsTheyRun(h history) (history, map[windowOf]readings.Reading) {
	latest := make(map[windowOf]readings.Reading)
	for _, r := range h {
		latest[windowOf{account: r.Account, key: r.Key}] = r
	}
	var running history
	for _, r := range h {
		if r.ResetsAt.Equal(latest[windowOf{account: r.Account, key: r.Key}].ResetsAt) {
			running = append(running, r)
		}
	}
	return running, latest
}

func requestNumber(id string) uint64 {
	n, err := strconv.ParseUint(id, 16, 64)
	if err != nil {
		return 0
	}
	return n
}

const landWithin = 3 * time.Second

func landings(told []router.StreamEvent, start time.Time) []cue {
	flights := flying(told, start)
	var cues []cue
	for i, f := range flights {
		ends := landWithin * time.Duration(i+1) / time.Duration(len(flights))
		cues = append(cues, cue{play: func(r *playing, at time.Time) { r.land(f, at.Add(ends)) }})
	}
	return cues
}

type cue struct {
	at   time.Duration
	play func(r *playing, at time.Time)
}

func offset(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

func asks(seconds float64, session, model string, a answer) cue {
	return cue{at: offset(seconds), play: func(r *playing, at time.Time) { r.ask(at, session, model, a) }}
}

func starts(seconds float64, session, model, dir string, a answer) cue {
	return cue{at: offset(seconds), play: func(r *playing, at time.Time) { r.start(at, session, model, dir, a) }}
}

func reaches(seconds float64, session, model string, a answer) cue {
	return cue{at: offset(seconds), play: func(r *playing, at time.Time) { r.reach(at, session, model, a) }}
}

type answer struct {
	wait, streams time.Duration
	chars         int
}

var (
	brief   = answer{wait: 700 * time.Millisecond, streams: 1500 * time.Millisecond, chars: 2600}
	steady  = answer{wait: 900 * time.Millisecond, streams: 2600 * time.Millisecond, chars: 4200}
	long    = answer{wait: 1100 * time.Millisecond, streams: 4 * time.Second, chars: 6400}
	lengthy = answer{wait: 400 * time.Millisecond, streams: 14 * time.Second, chars: 12800}
)

// The router tells of progress at most every progressEvery. refuseAfter and
// retryAfter match the frames at personal's limit: 41e0 is still on personal
// 178ms after it goes out, and on side 620ms after.
const (
	progressEvery = 250 * time.Millisecond
	refuseAfter   = 300 * time.Millisecond
	retryAfter    = 540 * time.Millisecond
)

const charsPerToken = 4

type order struct {
	at   time.Time
	give func(w *world)
}

type playing struct {
	world    world
	told     []router.StreamEvent
	agenda   []happening
	requests uint64
	queued   int
}

type happening struct {
	at  time.Time
	seq int
	do  func(r *playing, at time.Time)
}

// played plays the scenario until the moment given, or to its end where that's
// zero.
func (b *base) played(orders []order, until time.Time) playing {
	r := playing{world: b.startingOut(), told: append(make([]router.StreamEvent, 0, b.tells), b.stream...)}
	for _, c := range b.cues {
		r.after(b.start.Add(c.at), c.play)
	}
	for _, o := range orders {
		r.after(o.at, func(r *playing, _ time.Time) { o.give(&r.world) })
	}
	for len(r.agenda) > 0 && (until.IsZero() || !r.agenda[0].at.After(until)) {
		h := r.agenda[0]
		r.agenda = r.agenda[1:]
		h.do(&r, h.at)
	}
	return r
}

func (r *playing) after(at time.Time, do func(r *playing, at time.Time)) {
	r.queued++
	h := happening{at: at, seq: r.queued, do: do}
	i, _ := slices.BinarySearchFunc(r.agenda, h, func(a, b happening) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.seq, b.seq))
	})
	r.agenda = slices.Insert(r.agenda, i, h)
}

func (r *playing) tell(e router.StreamEvent) {
	r.told = append(r.told, e)
}

func (r *playing) request(session, model, account string) request {
	r.requests++
	return request{id: fmt.Sprintf("%08x", r.world.base.requests+r.requests), session: session, model: model, account: account}
}

func (r *playing) seat(session, model, does string) *status.Assignment {
	a := r.world.seat(session, model)
	if a == nil {
		panic(fmt.Sprintf(does+", which no account has", status.ShortID(session), model))
	}
	return a
}

// The router tells of the move before the request first goes upstream.
func (r *playing) ask(at time.Time, session, model string, a answer) {
	on := *r.seat(session, model, "a scenario asks of %s's %s")
	to, reason := r.world.routed(session, on, at)
	req := r.request(session, model, to)
	if to != on.Account {
		r.world.move(session, model, to, at, reason)
		moved := req.moved(on.Account, reason, at)
		moved.Attempt = 0
		r.tell(moved)
	}
	r.world.seen(session, model, at)
	r.tell(req.told(router.StreamSent, at))
	r.respond(req, 1, at, a)
}

func (r *playing) start(at time.Time, session, model, dir string, a answer) {
	to, reason := r.world.destination(at), status.ReasonNew
	if _, pinned := r.world.pinned(at); pinned {
		reason = status.ReasonGlobalPin
	}
	req := r.request(session, model, to)
	r.world.seated(to, session, model, dir, reason, at)
	r.tell(req.told(router.StreamSent, at))
	r.respond(req, 1, at, a)
	r.after(at.Add(a.wait), func(r *playing, at time.Time) {
		r.world.tell(status.Event{At: at, Kind: status.EventStarted, Account: to, Session: session, Model: model, Reason: reason})
	})
}

func (r *playing) reach(at time.Time, session, model string, a answer) {
	from := r.seat(session, model, "a scenario has %s's %s reach a limit").Account
	req := r.request(session, model, from)
	r.world.seen(session, model, at)
	r.tell(req.told(router.StreamSent, at))
	r.after(at.Add(refuseAfter), func(r *playing, at time.Time) {
		limited := req.told(router.StreamLimited, at)
		limited.Status = 429
		r.tell(limited)
		r.world.limit(from, at)
		r.after(at.Add(retryAfter), func(r *playing, at time.Time) {
			reason := r.world.movedOff(from, at)
			again := req
			again.account = r.world.destination(at)
			r.world.move(session, model, again.account, at, reason)
			r.tell(again.moved(from, reason, at))
			r.tell(again.attempt(router.StreamSent, at, 2))
			r.respond(again, 2, at, a)
		})
	})
}

func (r *playing) land(f router.StreamEvent, ends time.Time) {
	req := request{id: f.Request, session: f.Session, model: f.Model, account: f.Account}
	if f.FirstAt.IsZero() {
		wait := ends.Sub(f.At) / 3
		r.respond(req, f.Attempt, f.At, answer{wait: wait, streams: ends.Sub(f.At) - wait, chars: brief.chars})
		return
	}
	r.streams(req, f.Attempt, f.At, ends.Sub(f.At), f.Chars, brief.chars)
}

func (r *playing) respond(req request, attempt int, at time.Time, a answer) {
	first := at.Add(a.wait)
	r.after(first, func(r *playing, at time.Time) {
		r.tell(req.attempt(router.StreamFirst, at, attempt))
		r.world.answered(req.account, a.chars, at)
	})
	r.streams(req, attempt, first, a.streams, 0, a.chars)
}

func (r *playing) streams(req request, attempt int, from time.Time, d time.Duration, had, chars int) {
	done := from.Add(d)
	for t := from.Add(progressEvery); t.Before(done); t = t.Add(progressEvery) {
		sofar := had + int(int64(chars)*int64(t.Sub(from))/int64(d))
		r.after(t, func(r *playing, at time.Time) {
			e := req.attempt(router.StreamProgress, at, attempt)
			e.Chars = sofar
			r.tell(e)
		})
	}
	r.after(done, func(r *playing, at time.Time) {
		e := req.attempt(router.StreamDone, at, attempt)
		e.Status, e.Chars, e.Tokens = 200, had+chars, &quota.Tokens{Output: (had + chars) / charsPerToken}
		r.tell(e)
	})
}

func (q request) attempt(kind string, at time.Time, attempt int) router.StreamEvent {
	e := q.told(kind, at)
	e.Attempt = attempt
	return e
}

func (q request) moved(from, reason string, at time.Time) router.StreamEvent {
	e := q.told(router.StreamMoved, at)
	e.From, e.To, e.Reason = from, q.account, reason
	return e
}

// flying gives the requests in flight at at, as the router gives a reader
// joining its stream then, the first sent first.
func flying(told []router.StreamEvent, at time.Time) []router.StreamEvent {
	flights := make(map[string]router.StreamEvent)
	for _, e := range told {
		if e.At.After(at) {
			break
		}
		f, ok := flights[e.Request]
		switch {
		case e.Kind == router.StreamSent:
			e.Kind, e.SentAt = router.StreamInFlight, e.At
			flights[e.Request] = e
		case e.Kind == router.StreamDone:
			delete(flights, e.Request)
		case !ok:
		case e.Kind == router.StreamFirst:
			f.FirstAt, f.Account = e.At, e.Account
			flights[e.Request] = f
		case e.Kind == router.StreamProgress:
			f.Chars = e.Chars
			flights[e.Request] = f
		case e.Kind == router.StreamLimited, e.Kind == router.StreamThrottled, e.Kind == router.StreamRefused:
			f.Verdict, f.Status = e.Kind, e.Status
			flights[e.Request] = f
		}
	}
	inFlight := make([]router.StreamEvent, 0, len(flights))
	for _, f := range flights {
		f.At = at.UTC()
		inFlight = append(inFlight, f)
	}
	slices.SortFunc(inFlight, func(a, b router.StreamEvent) int {
		return cmp.Or(a.SentAt.Compare(b.SentAt), cmp.Compare(a.Request, b.Request))
	})
	return inFlight
}
