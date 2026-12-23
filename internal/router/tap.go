package router

import (
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

const (
	// If the counting falls this far behind, it gives the answer up, rather
	// than hold the body back.
	tapMost = 4 << 20
	// How often the counting takes what has passed, while the body flows.
	countEvery = 100 * time.Millisecond
)

// A copy of the answer's body is counted on its own goroutine, and the body
// never waits for that. Waking a goroutine can cost the one passing the body a
// signal to another thread, so it's woken only once it has run out, and at the
// end. In between it takes what's kept on a timer.
type tap struct {
	body  io.ReadCloser
	nudge chan struct{}
	// ended hands over the request's done event. told closes once the counting
	// has published it.
	ended chan StreamEvent
	told  chan struct{}

	// Only the goroutine that reads the body touches these two. broke is set if
	// a read failed before the end.
	firstAt time.Time
	broke   bool
	// Only the counting touches these two until told closes. tokens is nil if
	// none came or the answer was given up.
	reply  ledger.Reply
	tokens *quota.Tokens

	mu sync.Mutex
	// What has passed since the counting last took it.
	kept []byte
	// waiting: the counting has taken everything and sleeps. stopped: it gets
	// no more of the body. lost: it fell behind and gave up.
	waiting, stopped, lost bool
}

// The reverse proxy uses the body of an answer that switches protocols as the
// connection itself, so it can't be wrapped.
func (p *proxy) count(ex *exchange, resp *http.Response) {
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return
	}
	t := &tap{body: resp.Body, nudge: make(chan struct{}, 1), ended: make(chan StreamEvent, 1), told: make(chan struct{})}
	resp.Body, ex.tap = t, t
	// The reverse proxy only reads the header after ModifyResponse, so the
	// counting can read it alongside.
	go t.count(p.stream, p.provider, ex.event(StreamFirst), resp.Header)
}

func (t *tap) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	if n > 0 {
		if t.firstAt.IsZero() {
			t.firstAt = time.Now()
		}
		t.pass(p[:n])
	}
	if err != nil && !errors.Is(err, io.EOF) {
		t.broke = true
	}
	return n, err
}

func (t *tap) Close() error {
	t.stop()
	return t.body.Close()
}

func (t *tap) pass(piece []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.stopped:
	case len(t.kept)+len(piece) > tapMost:
		t.lost = true
		t.halt()
	default:
		t.kept = append(t.kept, piece...)
		if t.waiting {
			t.waiting = false
			t.wake()
		}
	}
}

func (t *tap) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.halt()
}

// t.mu must be held.
func (t *tap) halt() {
	if !t.stopped {
		t.stopped = true
		t.wake()
	}
}

// It never blocks: a wake already waiting is enough.
func (t *tap) wake() {
	select {
	case t.nudge <- struct{}{}:
	default:
	}
}

// done is the last buffer taken, now finished with. The two buffers swap, so
// keeping a copy seldom allocates.
func (t *tap) take(done []byte) ([]byte, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	kept := t.kept
	t.kept = done[:0]
	t.waiting = len(kept) == 0 && !t.stopped
	return kept, t.stopped
}

func (t *tap) gaveUp() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lost
}

// Nil if no byte passed.
func (t *tap) firstMS(started time.Time) *int64 {
	if t.firstAt.IsZero() {
		return nil
	}
	return new(t.firstAt.Sub(started).Milliseconds())
}

// It waits until the counting has published done, so a request's end is told of
// before its handler returns, even as the router stops. It must be called once
// the body has passed.
func (t *tap) end(done StreamEvent) {
	t.stop()
	t.ended <- done
	<-t.told
}

// If the counting gave up, it read only part of the body, so there are no
// counts, and the ledger keeps what the header alone gives.
func (t *tap) count(s *stream, provider Provider, first StreamEvent, h http.Header) {
	defer close(t.told)
	passed := &passed{tap: t, first: func() { s.publish(first) }}
	chars := 0
	tokens, reply, err := tally(provider, h, passed, func(n int) {
		chars = n
		s.progressed(first.Request, n)
	})
	if err != nil {
		logger.Debug("can't count an answer", "id", first.Request, "error", err)
	}
	_, _ = io.Copy(io.Discard, passed)
	done := <-t.ended
	if t.gaveUp() {
		_, reply = countOf(provider, h, http.NoBody, func(int) {})
	} else {
		done.Chars, done.Tokens = chars, tokens
	}
	t.reply, t.tokens = reply, done.Tokens
	s.publish(done)
}

// A body that can't be decoded is left unread and only the header is read, and
// it returns why. tokens is nil if none came.
func tally(provider Provider, h http.Header, body io.Reader, chars func(int)) (*quota.Tokens, ledger.Reply, error) {
	decoded, err := decode(body, h.Get("Content-Encoding"))
	if err != nil {
		decoded = http.NoBody
	}
	tokens, reply := countOf(provider, h, decoded, chars)
	return tokens, reply, err
}

func countOf(provider Provider, h http.Header, body io.Reader, chars func(int)) (tokens *quota.Tokens, reply ledger.Reply) {
	// This runs on every answer, so a fault in it must cost only that answer's
	// counts, never the router.
	defer func() {
		if v := recover(); v != nil {
			logger.Error("counting an answer failed", "panic", v, "stack", string(debug.Stack()))
			tokens, reply = nil, ledger.Reply{}
		}
	}()
	return provider.Count(h, body, chars)
}

func decode(body io.Reader, encoding string) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "identity":
		return body, nil
	case "gzip", "x-gzip":
		r, err := gzip.NewReader(body)
		if err != nil {
			return nil, fmt.Errorf("read its gzip header: %w", err)
		}
		return r, nil
	case "deflate":
		r, err := zlib.NewReader(body)
		if err != nil {
			return nil, fmt.Errorf("read its deflate header: %w", err)
		}
		return r, nil
	}
	return nil, fmt.Errorf("it's encoded as %q, which can't be decoded", encoding)
}

// Reads the kept copy, waiting for more. first is called at the first byte.
type passed struct {
	tap   *tap
	first func()
	began bool
	// taken is the buffer to give back at the next take, and piece what's still
	// unread of it.
	taken, piece  []byte
	flowing, last bool
	gathering     *time.Timer
}

func (p *passed) Read(b []byte) (int, error) {
	for len(p.piece) == 0 {
		if p.last {
			return 0, io.EOF
		}
		if p.flowing {
			p.gather()
		}
		p.taken, p.last = p.tap.take(p.taken)
		p.piece, p.flowing = p.taken, len(p.taken) > 0
		if !p.flowing && !p.last {
			<-p.tap.nudge
		}
	}
	if !p.began {
		p.began = true
		p.first()
	}
	n := copy(b, p.piece)
	p.piece = p.piece[n:]
	return n, nil
}

func (p *passed) gather() {
	if p.gathering == nil {
		p.gathering = time.NewTimer(countEvery)
	} else {
		p.gathering.Reset(countEvery)
	}
	select {
	case <-p.tap.nudge:
	case <-p.gathering.C:
	}
}
