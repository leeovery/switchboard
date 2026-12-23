package watch

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// How long a pulse takes along a cord, how often a shimmer steps, and how long a cord
// let go takes to fade.
const (
	pulseFor    = 540 * time.Millisecond
	shimmerStep = 80 * time.Millisecond
	looseFor    = 3 * time.Second
)

// The router lists the sessions of the last IdleHour, so one it lists after this has
// been seen since, and its own listing says so.
const seenFor = views.IdleHour

// Earlier models share traffic's maps and moves, and views.Hearing knows a change by a
// new map. So a pointer method changes them in place only on a copy its caller has made,
// as took makes for every event. Copying every request for each batch is cheap: they're those in flight or
// awaiting a line, tens, not the hour's.
type traffic struct {
	requests            map[string]views.Told
	lines               map[string]ledger.Line
	seen                map[views.Seat]time.Time
	calls               map[callKey]call
	moves               []move
	placed              map[seat]string
	live                bool
	awaiting            map[string]bool
	due                 dues
	changes, rowChanges int
	heard               *views.Hearing
}

// Zero if nothing is yet to end.
type dues struct {
	requests, seen, calls, moves time.Time
}

type seat struct {
	session, model string
}

type callKey struct {
	request, account string
}

// at is when it began what it's doing, and ended is zero while it's in flight. brought
// is set if a move brought it there, and it then shows only from shows.
type call struct {
	seat    seat
	doing   dashboard.Doing
	at      time.Time
	limited bool
	ended   time.Time
	brought bool
	shows   time.Time
}

// listed is set once the router's listing shows the move done. held is set if a limit
// moved it, and its cord hangs as the limit's stub, not loose. shows is at once, or
// once the refusal that moved it has bounced back along its cord.
type move struct {
	seat         seat
	from, to     string
	at           time.Time
	reason       string
	listed, held bool
	request      string
	shows        time.Time
}

// held says whether a limit holds the account back.
func (t traffic) took(events []router.StreamEvent, held func(account string) bool, now time.Time) traffic {
	t.requests, t.calls, t.moves = cloned(t.requests), cloned(t.calls), slices.Clone(t.moves)
	t.awaiting = maps.Clone(t.awaiting)
	for _, e := range events {
		t.join(e)
		t.tell(e)
		t.hear(e, held)
	}
	t.moves = shownDone(t.moves, t.placed)
	t.due = t.dues()
	if reached(t.due.seen, now) {
		t.seen = maps.Clone(t.seen)
	}
	t.tidy(now)
	return t
}

func cloned[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return make(map[K]V)
	}
	return maps.Clone(m)
}

// Claude Code's quota check isn't drawn. A request sent or done on one account has
// left every other.
func (t *traffic) hear(e router.StreamEvent, held func(account string) bool) {
	if e.Check || e.Session == "" {
		return
	}
	switch e.Kind {
	case router.StreamInFlight:
		t.inFlight(e)
	case router.StreamSent:
		t.outOn(e.Request, e.Account, e.At)
		t.sent(e)
	case router.StreamFirst:
		t.told(e, func(c *call) { c.first(e) })
	case router.StreamDone:
		t.outOn(e.Request, e.Account, e.At)
		t.told(e, func(c *call) { c.end(e) })
	case router.StreamLimited, router.StreamRefused:
		t.told(e, func(c *call) { c.doing, c.at, c.limited = dashboard.Refused, e.At, e.Kind == router.StreamLimited })
	case router.StreamThrottled:
		t.told(e, func(c *call) { c.doing, c.at = dashboard.Throttled, e.At })
	case router.StreamMoved:
		t.moved(e, held)
	}
}

// Quota checks and token counts are kept here, as the views tell them apart. A request
// sent again awaits a new answer, so what the last one said goes. A request in flight
// as the stream opens keeps when it was first sent, if that was told before.
func (t *traffic) tell(e router.StreamEvent) {
	if e.Kind == router.StreamMoved {
		return
	}
	before, had := t.requests[e.Request]
	r := before
	if another(r, e) {
		r = views.Told{}
	}
	r.Request, r.Heard, r.Account = e.Request, e.At, cmp.Or(e.Account, r.Account)
	r.Session, r.Dir, r.Model = cmp.Or(e.Session, r.Session), cmp.Or(e.Dir, r.Dir), cmp.Or(e.Model, r.Model)
	r.Prompt, r.Class, r.AgentID = cmp.Or(e.Prompt, r.Prompt), cmp.Or(e.Class, r.Class), cmp.Or(e.AgentID, r.AgentID)
	r.Check, r.Count = r.Check || e.Check, r.Count || e.Count
	switch e.Kind {
	case router.StreamInFlight:
		r.First, r.Chars, r.Verdict, r.Status, r.Broken, r.Ended, r.Lost = e.FirstAt, e.Chars, verdictOf(e.Verdict), e.Status, false, time.Time{}, false
		if r.Sent.IsZero() || e.SentAt.Before(r.Sent) {
			r.Sent = e.SentAt
		}
	case router.StreamSent:
		r.First, r.Chars, r.Verdict, r.Status, r.Broken, r.Lost = time.Time{}, 0, 0, 0, false, false
		if r.Sent.IsZero() {
			r.Sent = e.At
		}
	case router.StreamFirst:
		r.First = e.At
	case router.StreamProgress:
		r.Chars = max(r.Chars, e.Chars)
	case router.StreamDone:
		r.Ended, r.Status, r.Broken, r.Chars = e.At, e.Status, e.Broken, max(r.Chars, e.Chars)
	case router.StreamLimited, router.StreamThrottled, router.StreamRefused:
		r.Verdict, r.Status = verdictOf(e.Kind), e.Status
	}
	t.requests[e.Request] = r
	t.changed(!had || !before.SameRow(r))
}

func (t *traffic) changed(row bool) {
	t.changes++
	if row {
		t.rowChanges++
	}
}

// A request's id is unique only while its router runs. Nothing is told of a request
// once it has ended, and of a lost one only that it's in flight still, so anything
// else under the id is another run's request.
func another(r views.Told, e router.StreamEvent) bool {
	return !r.Ended.IsZero() || r.Lost && e.Kind != router.StreamInFlight
}

func verdictOf(kind string) views.Verdict {
	switch kind {
	case router.StreamLimited:
		return views.VerdictLimited
	case router.StreamThrottled:
		return views.VerdictThrottled
	case router.StreamRefused:
		return views.VerdictRefused
	}
	return 0
}

func key(e router.StreamEvent) callKey {
	return callKey{request: e.Request, account: e.Account}
}

func seatTold(e router.StreamEvent) seat {
	return seat{session: e.Session, model: e.Model}
}

func (t *traffic) inFlight(e router.StreamEvent) {
	c := call{seat: seatTold(e), doing: dashboard.Asking, at: e.SentAt}
	if !e.FirstAt.IsZero() {
		c.doing, c.at = dashboard.Streaming, e.FirstAt
	}
	t.calls[key(e)] = c
}

// If a move brought it, it asks from when the move shows.
func (t *traffic) sent(e router.StreamEvent) {
	k := key(e)
	before := t.calls[k]
	c := call{seat: seatTold(e), doing: dashboard.Asking, at: e.At, brought: before.brought, shows: before.shows}
	if c.brought {
		c.at = score.Later(e.At, c.shows)
	}
	t.calls[k] = c
}

// A call left doing nothing is dropped.
func (t *traffic) told(e router.StreamEvent, change func(*call)) {
	k := key(e)
	c := t.calls[k]
	c.seat = seatTold(e)
	change(&c)
	if c.doing == 0 {
		delete(t.calls, k)
		return
	}
	t.calls[k] = c
}

// A request is out on one account at a time. It can leave one with no move told of it,
// as when its session moves for another request or by a pin, so its calls elsewhere
// are ended here.
func (t *traffic) outOn(request, account string, at time.Time) {
	for k, c := range t.calls {
		if k.request == request && k.account != account && c.ended.IsZero() {
			c.ended = c.done(at)
			t.calls[k] = c
		}
	}
}

// The router taps the answer it passes on, so a refusal has a first byte too, and
// stays refused.
func (c *call) first(e router.StreamEvent) {
	if c.doing != dashboard.Refused {
		c.doing, c.at, c.brought = dashboard.Streaming, e.At, false
	}
}

// A refused call lasts until its refusal has bounced back along the cord.
func (c call) done(at time.Time) time.Time {
	if c.doing == dashboard.Refused {
		return score.Later(at, c.at.Add(pulseFor))
	}
	return at
}

func (c *call) end(e router.StreamEvent) {
	c.ended = c.done(e.At)
	switch {
	case c.doing == dashboard.Refused:
	case e.Status >= 200 && e.Status < 300:
		c.doing, c.at = dashboard.Answered, e.At
	default:
		c.doing = 0
	}
}

// The call where the request went is put in already ended, and the request going out
// there replaces it. If it never does, the call is gone with the one it left.
func (t *traffic) moved(e router.StreamEvent, held func(account string) bool) {
	left := t.calls[callKey{request: e.Request, account: e.From}]
	shows := left.done(e.At)
	t.moves = append(t.moves, move{seat: seatTold(e), from: e.From, to: e.To, at: e.At, reason: e.Reason, held: left.limited || held(e.From), request: e.Request, shows: shows})
	t.outOn(e.Request, e.To, e.At)
	t.calls[callKey{request: e.Request, account: e.To}] = call{seat: seatTold(e), brought: true, shows: shows, ended: shows}
}

func (t traffic) showing(now time.Time) (time.Time, bool) {
	var next time.Time
	for _, m := range t.moves {
		if m.shows.After(now) && (next.IsZero() || m.shows.Before(next)) {
			next = m.shows
		}
	}
	return next, !next.IsZero()
}

// Only the maps something is due to leave are copied, so a tick with nothing due
// copies none.
func (t traffic) tidied(now time.Time) traffic {
	if reached(t.due.requests, now) {
		t.requests = maps.Clone(t.requests)
	}
	if reached(t.due.seen, now) {
		t.seen = maps.Clone(t.seen)
	}
	if reached(t.due.calls, now) {
		t.calls = maps.Clone(t.calls)
	}
	if reached(t.due.moves, now) {
		t.moves = slices.Clone(t.moves)
	}
	t.tidy(now)
	return t
}

// Changes the maps and moves that are due, which must be t's own copies.
func (t *traffic) tidy(now time.Time) {
	if reached(t.due.requests, now) {
		n := len(t.requests)
		maps.DeleteFunc(t.requests, func(_ string, r views.Told) bool { return reached(t.goes(r), now) })
		if len(t.requests) < n {
			t.changed(true)
		}
		t.due.requests = soonest(maps.Values(t.requests), t.goes)
	}
	if reached(t.due.seen, now) {
		n := len(t.seen)
		maps.DeleteFunc(t.seen, func(_ views.Seat, at time.Time) bool { return reached(seenGoes(at), now) })
		if len(t.seen) < n {
			t.changed(true)
		}
		t.due.seen = soonest(maps.Values(t.seen), seenGoes)
	}
	if reached(t.due.calls, now) {
		maps.DeleteFunc(t.calls, func(_ callKey, c call) bool { return c.over(now) })
		t.due.calls = soonest(maps.Values(t.calls), call.goes)
	}
	if reached(t.due.moves, now) {
		t.moves = slices.DeleteFunc(t.moves, func(m move) bool { return m.over(now) })
		t.due.moves = soonest(slices.Values(t.moves), move.goes)
	}
}

func (t traffic) dues() dues {
	return dues{
		requests: soonest(maps.Values(t.requests), t.goes),
		seen:     soonest(maps.Values(t.seen), seenGoes),
		calls:    soonest(maps.Values(t.calls), call.goes),
		moves:    soonest(slices.Values(t.moves), move.goes),
	}
}

// A request in flight never goes by the clock. After it ends it goes by seenFor, line
// or no line: one cut off may never have a line, and a reader keeping a request may
// never read back to it. letGo lets it go sooner.
func (t traffic) goes(r views.Told) time.Time {
	if r.InFlight() {
		return time.Time{}
	}
	return r.Heard.Add(seenFor)
}

// false also if the line is another request's under the same id.
func (t traffic) lineOf(r views.Told) (ledger.Line, bool) {
	l, ok := t.lines[r.Request]
	return l, ok && r.FiledAs(&l)
}

func seenGoes(at time.Time) time.Time {
	return at.Add(seenFor)
}

// The router writes a line moments after it tells of the end, so a read can find the
// line before the stream tells of the end. The line is held until then, for letGo.
func (t traffic) lined(lines ...[]ledger.Held) traffic {
	held := false
	for _, read := range lines {
		for i := range read {
			l := &read[i].Line
			if r, ok := t.requests[l.Request]; ok && r.FiledAs(l) {
				if !held {
					t.lines, held = cloned(t.lines), true
				}
				t.lines[l.Request] = *l
			}
		}
	}
	if held {
		t.due = t.dues()
	}
	return t
}

// kept says whether a reader still shows the request's row without its line. Such a
// request stays until its time is up. The seat keeps when it was last seen.
func (t traffic) letGo(kept func(views.Told) bool) traffic {
	var gone, stale []string
	for id := range t.lines {
		r, ok := t.requests[id]
		switch _, read := t.lineOf(r); {
		case !ok || !read:
			stale = append(stale, id)
		case !r.InFlight() && !kept(r):
			gone = append(gone, id)
		}
	}
	if len(gone)+len(stale) == 0 {
		return t
	}
	t.lines = maps.Clone(t.lines)
	for _, id := range stale {
		delete(t.lines, id)
	}
	if len(gone) == 0 {
		return t
	}
	t.requests, t.seen = maps.Clone(t.requests), cloned(t.seen)
	for _, id := range gone {
		if seat, ok := t.requests[id].Seat(); ok {
			t.seen[seat] = score.Later(t.seen[seat], t.requests[id].Heard)
		}
		delete(t.requests, id)
		delete(t.lines, id)
	}
	t.changed(true)
	t.due = t.dues()
	return t
}

func (t traffic) holdsLines() bool {
	return len(t.lines) > 0
}

func (t traffic) awaitsLines() bool {
	for _, r := range t.requests {
		if _, read := t.lineOf(r); !read && !r.InFlight() {
			return true
		}
	}
	return false
}

// Zero if none goes yet.
func soonest[T any](all iter.Seq[T], goes func(T) time.Time) time.Time {
	var first time.Time
	for v := range all {
		if at := goes(v); !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	return first
}

func reached(at, now time.Time) bool {
	return !at.IsZero() && !now.Before(at)
}

func (c call) over(now time.Time) bool {
	return reached(c.goes(), now)
}

// Zero while it's in flight. An answered call lasts until its pulse is home.
func (c call) goes() time.Time {
	if c.ended.IsZero() || c.doing != dashboard.Answered {
		return c.ended
	}
	return c.ended.Add(pulseFor)
}

func (c call) shown(now time.Time) bool {
	return !c.over(now) && (!c.brought || !now.Before(c.shows))
}

// The views read a move for seenFor, though its cord is long gone, as it tells why the
// model is where it is until the model has a later line.
func (m move) over(now time.Time) bool {
	return reached(m.goes(), now)
}

func (m move) goes() time.Time {
	return m.at.Add(seenFor)
}

func (m move) showsAt(now time.Time) bool {
	return !now.Before(m.shows) && !m.over(now)
}

func (t traffic) at(now time.Time) dashboard.Traffic {
	rows := make(map[dashboard.Plug][]keyedCall)
	for k, c := range t.calls {
		if c.shown(now) {
			p := dashboard.Plug{Session: c.seat.session, Account: k.account}
			rows[p] = append(rows[p], keyedCall{request: k.request, call: c})
		}
	}
	var drawn dashboard.Traffic
	for p, calls := range rows {
		if drawn.Calls == nil {
			drawn.Calls = make(map[dashboard.Plug]dashboard.Call, len(rows))
		}
		drawn.Calls[p] = onRow(calls, now)
	}
	for _, m := range t.moves {
		if l, ok := m.loose(now); ok {
			drawn.Loose = append(drawn.Loose, l)
		}
	}
	return drawn
}

type keyedCall struct {
	request string
	call    call
}

// One cord draws every request the session has on the account. It shows the busiest,
// or if they tie, the last to begin, and the pulse that began last. The request's id
// settles a tie in time, so the drawing is steady.
func onRow(calls []keyedCall, now time.Time) dashboard.Call {
	slices.SortFunc(calls, func(a, b keyedCall) int {
		return cmp.Or(a.call.at.Compare(b.call.at), cmp.Compare(a.request, b.request))
	})
	var row dashboard.Call
	for _, k := range calls {
		d := k.call.drawn(now)
		if !row.Doing.Busier(d.Doing) {
			row.Doing, row.Shimmer = d.Doing, d.Shimmer
		}
		if d.Pulsing {
			row.Pulse, row.Pulsing = d.Pulse, true
		}
	}
	return row
}

func (c call) drawn(now time.Time) dashboard.Call {
	d := dashboard.Call{Doing: c.doing}
	switch elapsed := now.Sub(c.at); c.doing {
	case dashboard.Streaming:
		d.Shimmer = steps(c.at, now, shimmerStep)
	case dashboard.Asking, dashboard.Answered, dashboard.Refused:
		d.Pulsing = elapsed < pulseFor
		d.Pulse = dashboard.Pulse{Along: progress(elapsed, pulseFor), Back: c.doing != dashboard.Asking, Red: c.doing == dashboard.Refused}
	}
	return d
}

// Counted on the clock's own steps, so every cord's shimmer moves together.
func steps(from, to time.Time, step time.Duration) int {
	return max(int(to.UnixNano()/int64(step)-from.UnixNano()/int64(step)), 0)
}

// false if a limit moved it, if it's yet to show, or once it has faded.
func (m move) loose(now time.Time) (dashboard.Loose, bool) {
	fade := progress(now.Sub(m.shows), looseFor)
	if m.held || now.Before(m.shows) || fade >= 1 {
		return dashboard.Loose{}, false
	}
	return dashboard.Loose{Session: m.seat.session, From: m.from, Fade: fade}, true
}

func (t traffic) listedAs(sessions []status.Session) traffic {
	t.placed = make(map[seat]string)
	for _, s := range sessions {
		for _, a := range s.Assignments {
			t.placed[seat{session: s.ID, model: a.Model}] = a.Account
		}
	}
	t.moves = shownDone(slices.Clone(t.moves), t.placed)
	return t
}

// A listing shows only where a seat went last, so an earlier move of a seat is done if
// a later one is.
func shownDone(moves []move, placed map[seat]string) []move {
	done := make(map[seat]bool)
	for i := len(moves) - 1; i >= 0; i-- {
		if m := &moves[i]; done[m.seat] || placed[m.seat] == m.to {
			m.listed, done[m.seat] = true, true
		}
	}
	return moves
}

// What the stream told, once its router is gone. Requests in flight are lost, as the
// stream tells afresh of any that aren't. The rest still holds: the moves until a
// listing shows them done.
func (t traffic) afresh() traffic {
	requests := make(map[string]views.Told, len(t.requests))
	lost := false
	for id, r := range t.requests {
		r.Lost = r.Ended.IsZero()
		lost = lost || r.Lost != t.requests[id].Lost
		requests[id] = r
	}
	forgot := traffic{requests: requests, lines: t.lines, seen: t.seen, moves: t.moves, placed: t.placed, changes: t.changes, rowChanges: t.rowChanges, heard: t.heard}
	if lost {
		forgot.changed(true)
	}
	forgot.due = forgot.dues()
	return forgot
}

// Not live, so the views go by the router's listing. What was told is kept, for the
// stream's first look to settle.
func (t traffic) unheard() traffic {
	t.live = false
	return t
}

// Nothing tells of what each seat is doing until the stream opens again.
func (t traffic) closed() traffic {
	t.calls = nil
	return t.unheard()
}

// The calls go, as the stream tells of those in flight as it opens. The requests that
// were in flight await that first look, and the traffic isn't live until it has
// settled them.
func (t traffic) reopened() traffic {
	t.calls, t.awaiting = nil, nil
	for id, r := range t.requests {
		if !r.InFlight() {
			continue
		}
		if t.awaiting == nil {
			t.awaiting = make(map[string]bool)
		}
		t.awaiting[id] = true
	}
	t.live = t.awaiting == nil
	return t
}

// The router tells of every request in flight before anything else, so any other event
// settles those still awaited. Changes t's awaiting, which must be its own copy.
func (t *traffic) join(e router.StreamEvent) {
	switch {
	case t.awaiting == nil:
	case e.Kind == router.StreamInFlight:
		delete(t.awaiting, e.Request)
		if len(t.awaiting) == 0 {
			t.settle()
		}
	default:
		t.settle()
	}
}

// A request the first look didn't tell of ended while the stream was closed, so it's
// lost. Changes t's requests, which must be its own copy.
func (t *traffic) settle() {
	for id := range t.awaiting {
		if r, ok := t.requests[id]; ok && r.InFlight() {
			r.Lost = true
			t.requests[id] = r
			t.changed(true)
		}
	}
	t.awaiting, t.live = nil, true
}

func (t traffic) settled() traffic {
	if t.awaiting == nil {
		return t
	}
	t.requests = maps.Clone(t.requests)
	t.settle()
	t.due.requests = t.dues().requests
	return t
}

// The moves are only those showing, so a frame never puts a session on an account its
// cords don't.
func (t traffic) stream(now time.Time) views.Stream {
	s := views.Stream{Live: t.live, Requests: t.requests, Seen: t.seen}.HeardBy(t.heard)
	for _, m := range t.moves {
		if m.showsAt(now) {
			s.Moves = append(s.Moves, views.Moved{
				Request: m.request, Session: m.seat.session, Model: m.seat.model, From: m.from, To: m.to, Reason: m.reason, At: m.at, Listed: m.listed,
			})
		}
	}
	return s
}

// Each request once, in the order they went.
func (t traffic) sentOf(events []router.StreamEvent) []views.Told {
	var sent []views.Told
	told := make(map[string]bool)
	for _, e := range events {
		if _, ok := sentAt(e); ok && !told[e.Request] {
			told[e.Request] = true
			sent = append(sent, t.requests[e.Request])
		}
	}
	return sent
}

// false for a quota check or a token count, which spend no quota.
func sentAt(e router.StreamEvent) (time.Time, bool) {
	switch {
	case e.Check, e.Count:
		return time.Time{}, false
	case e.Kind == router.StreamSent:
		return e.At, true
	case e.Kind == router.StreamInFlight:
		return e.SentAt, true
	}
	return time.Time{}, false
}
