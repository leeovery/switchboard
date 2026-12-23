package router

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	// The stream opens with one for each request in flight.
	StreamInFlight = "inflight"
	StreamSent     = "sent"
	StreamFirst    = "first"
	// The characters of text, thinking and tools' input streamed so far.
	StreamProgress = "progress"
	StreamDone     = "done"
	// A 429 at the account's limit, but not one from before the limit was reset
	// by hand, which is sent again on the account.
	StreamLimited = "limited"
	// A 429 that's sent again on the account.
	StreamThrottled = "throttled"
	// A 401 or 403, but not a 401 to a token replaced since, which is sent
	// again on the new one.
	StreamRefused = "refused"
	// The account is the one moved to. Never for the client's quota check.
	StreamMoved = "moved"
)

const (
	// A reader this many events behind is dropped, to reconnect.
	readerLag     = 256
	progressEvery = 250 * time.Millisecond
	// A reader that takes longer is cut off.
	streamWriteWait = 10 * time.Second
	// The longest a restart waits for the readers to write what they've been
	// told. Every request waits at the proxy's socket meanwhile, so it's short.
	streamEndWait = 500 * time.Millisecond
)

// StreamEvent is one line of GET /stream. What a kind has no use for is left
// out.
type StreamEvent struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// Request is unique while the router runs. Attempt is zero until it first
	// goes upstream.
	Request string `json:"request"`
	Attempt int    `json:"attempt,omitzero"`
	// "" if the request doesn't say. Session and Model are cut to 200 bytes.
	Session string `json:"session,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Project string `json:"project,omitempty"`
	Model   string `json:"model,omitempty"`
	// "" in a config from before pools.
	Pool string `json:"pool,omitempty"`
	// The one the request last went out on, or once the client has an answer,
	// the one that gave it. For a move, the one moved to.
	Account string `json:"account,omitempty"`
	// As the request ledger gives them, "" if the request carries none.
	Prompt  string `json:"prompt,omitempty"`
	Class   string `json:"class,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
	// Check is the client's quota check. Count is a count of tokens, which
	// spends no quota.
	Check bool `json:"check,omitzero"`
	Count bool `json:"count,omitzero"`
	// For a request in flight. FirstAt is zero until the answer begins.
	SentAt  time.Time `json:"sent_at,omitzero"`
	FirstAt time.Time `json:"first_at,omitzero"`
	// Zero too if the answer couldn't be counted.
	Chars int `json:"chars,omitzero"`
	// For a request in flight, how its last answer was held against the
	// account: StreamLimited, StreamThrottled or StreamRefused, with that
	// answer's Status. "" if it wasn't.
	Verdict string `json:"verdict,omitempty"`
	// What the client was answered, once the request is done: zero if the
	// client went first.
	Status int `json:"status,omitzero"`
	// Nil if none came or they couldn't be counted.
	Tokens *quota.Tokens `json:"tokens,omitempty"`
	Broken bool          `json:"broken,omitzero"`
	From   string        `json:"from,omitempty"`
	To     string        `json:"to,omitempty"`
	Reason string        `json:"reason,omitempty"`
}

// Telling of an event never waits for a reader. Progress is told only while
// there are readers, by a goroutine that sleeps while no answer streams. It's
// safe for concurrent use.
type stream struct {
	now func() time.Time

	mu      sync.Mutex
	flying  map[string]*flight
	readers map[*streamReader]struct{}
	// Closed to stop the pacer as the last reader leaves. Nil if there are no
	// readers.
	pacing chan struct{}
	idle   bool
	stir   chan struct{}
	ended  bool
}

// told is the Chars last told of. of has the session and model in full, which
// the event may cut.
type flight struct {
	StreamEvent
	told int
	of   key
}

// events closes once the reader is dropped. left closes only in leave, with the
// stream's lock held.
type streamReader struct {
	events chan StreamEvent
	left   chan struct{}
}

func newStream(now func() time.Time) *stream {
	return &stream{now: now, flying: make(map[string]*flight), readers: make(map[*streamReader]struct{})}
}

// For StreamSent use publishOf, which names the session and model in full.
func (s *stream) publish(e StreamEvent) {
	s.publishOf(e, key{})
}

func (s *stream) publishOf(e StreamEvent, of key) {
	s.mu.Lock()
	e.At = s.now().UTC()
	s.keep(e, of)
	behind := s.tell(e)
	s.mu.Unlock()
	noteBehind(behind)
}

// s.mu must be held.
func (s *stream) keep(e StreamEvent, of key) {
	f, ok := s.flying[e.Request]
	switch {
	case e.Kind == StreamSent:
		sent := &flight{StreamEvent: e, of: of}
		sent.Kind, sent.SentAt = StreamInFlight, e.At
		s.flying[e.Request] = sent
	case e.Kind == StreamDone:
		delete(s.flying, e.Request)
	case !ok:
	case e.Kind == StreamFirst:
		f.FirstAt, f.Account = e.At, e.Account
	case e.Kind == StreamLimited, e.Kind == StreamThrottled, e.Kind == StreamRefused:
		f.Verdict, f.Status = e.Kind, e.Status
	}
}

// Drops any reader too far behind, and returns how many. s.mu must be held.
func (s *stream) tell(e StreamEvent) (behind int) {
	for r := range s.readers {
		select {
		case r.events <- e:
		default:
			s.drop(r)
			behind++
		}
	}
	return behind
}

func noteBehind(readers int) {
	if readers > 0 {
		logger.Info("dropped a reader of the request stream, as it fell behind", "readers", readers, "events", readerLag)
	}
}

func (s *stream) progressed(request string, chars int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.flying[request]
	if !ok || f.Chars == chars {
		return
	}
	f.Chars = chars
	if s.idle {
		s.idle = false
		select {
		case s.stir <- struct{}{}:
		default:
		}
	}
}

// The requests in flight, first sent first, and a reader for every event after
// them. Once the stream has ended the reader's events are closed.
func (s *stream) join() ([]StreamEvent, *streamReader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &streamReader{events: make(chan StreamEvent, readerLag), left: make(chan struct{})}
	if s.ended {
		close(r.events)
		return nil, r
	}
	at := s.now().UTC()
	inFlight := make([]StreamEvent, 0, len(s.flying))
	for _, f := range s.flying {
		e := f.StreamEvent
		e.At = at
		inFlight = append(inFlight, e)
	}
	slices.SortFunc(inFlight, func(a, b StreamEvent) int {
		return cmp.Or(a.SentAt.Compare(b.SentAt), cmp.Compare(a.Request, b.Request))
	})
	s.readers[r] = struct{}{}
	if s.pacing == nil {
		s.startPacing()
	}
	return inFlight, r
}

// By full session, pool and model. The client's quota checks are no session's
// work, so they're left out.
func (s *stream) doing() map[key]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	doing := make(map[key]string, len(s.flying))
	for _, f := range s.flying {
		switch {
		case f.Check:
		case !f.FirstAt.IsZero():
			doing[f.of] = status.Answering
		case doing[f.of] == "":
			doing[f.of] = status.Asking
		}
	}
	return doing
}

// The first reader has just been told how far each answer is, so progress goes
// from there. s.mu must be held.
func (s *stream) startPacing() {
	for _, f := range s.flying {
		f.told = f.Chars
	}
	s.pacing, s.stir, s.idle = make(chan struct{}), make(chan struct{}, 1), true
	go s.pace(s.pacing, s.stir)
}

// It can be called more than once.
func (s *stream) leave(r *streamReader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.readers[r]; ok {
		s.drop(r)
	}
	select {
	case <-r.left:
	default:
		close(r.left)
	}
}

// Each reader still writes what it has been told of before it leaves. It waits
// for them, as the control API's closing would cut them off.
func (s *stream) end(within time.Duration) {
	s.mu.Lock()
	s.ended = true
	leaving := make([]<-chan struct{}, 0, len(s.readers))
	for r := range s.readers {
		leaving = append(leaving, r.left)
		s.drop(r)
	}
	s.mu.Unlock()
	waited := time.NewTimer(within)
	defer waited.Stop()
	for _, left := range leaving {
		select {
		case <-left:
		case <-waited.C:
			return
		}
	}
}

// s.mu must be held.
func (s *stream) drop(r *streamReader) {
	delete(s.readers, r)
	close(r.events)
	if len(s.readers) == 0 {
		close(s.pacing)
		s.pacing, s.idle = nil, false
	}
}

func (s *stream) pace(stop, stir <-chan struct{}) {
	timer := time.NewTimer(progressEvery)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-stir:
		}
		for told := true; told; told = s.tellProgress(stop) {
			timer.Reset(progressEvery)
			select {
			case <-stop:
				return
			case <-timer.C:
			}
		}
	}
}

// It reports whether any answer had streamed more. If not, the pacer is marked
// idle, to be woken through stir. A pacer whose last reader has left tells
// nothing.
func (s *stream) tellProgress(stop <-chan struct{}) bool {
	s.mu.Lock()
	if s.pacing != stop {
		s.mu.Unlock()
		return false
	}
	at, told, behind := s.now().UTC(), false, 0
	for _, f := range s.flying {
		if f.Chars == f.told {
			continue
		}
		f.told, told = f.Chars, true
		e := f.StreamEvent
		e.At, e.Kind = at, StreamProgress
		e.SentAt, e.FirstAt, e.Verdict, e.Status = time.Time{}, time.Time{}, "", 0
		behind += s.tell(e)
	}
	s.idle = !told
	s.mu.Unlock()
	noteBehind(behind)
	return told
}

// It ends if the pool the reader asked for is now another, so the reader joins
// again and is told of that pool's requests.
func (r *Router) serveStream(w http.ResponseWriter, req *http.Request, rd poolRead) {
	inFlight, reader := r.stream.join()
	defer r.stream.leave(reader)
	w.Header().Set("Content-Type", "application/x-ndjson")
	if !writeEvents(w, routedIn(rd, inFlight)) {
		return
	}
	named := poolNamed(req)
	for {
		select {
		case <-req.Context().Done():
			return
		case <-rd.pools.replaced:
			var still bool
			if rd, still = r.following(rd, named); !still {
				logger.Debug("ended a reader's request stream, as the pool it asked for is another")
				return
			}
		case e, open := <-reader.events:
			if !open || !writeEvents(w, routedIn(rd, gather(e, reader.events))) {
				return
			}
		}
	}
}

// named is "" if the reader named no pool. It reports false once that name
// stands for another pool, or none.
func (r *Router) following(rd poolRead, named string) (poolRead, bool) {
	t := r.state.pools.current()
	if pool, err := t.asked(named); err != nil || pool != rd.pool {
		return poolRead{}, false
	}
	return r.state.poolReadOf(t, rd.pool), true
}

func routedIn(rd poolRead, events []StreamEvent) []StreamEvent {
	return slices.DeleteFunc(events, func(e StreamEvent) bool { return !rd.routes(e.Pool) })
}

func gather(e StreamEvent, events <-chan StreamEvent) []StreamEvent {
	gathered := []StreamEvent{e}
	for {
		select {
		case e, open := <-events:
			if !open {
				return gathered
			}
			gathered = append(gathered, e)
		default:
			return gathered
		}
	}
}

func writeEvents(w http.ResponseWriter, events []StreamEvent) bool {
	response := http.NewResponseController(w)
	_ = response.SetWriteDeadline(time.Now().Add(streamWriteWait))
	lines := json.NewEncoder(w)
	for _, e := range events {
		if lines.Encode(e) != nil {
			return false
		}
	}
	return response.Flush() == nil
}
