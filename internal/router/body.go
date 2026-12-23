package router

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
)

var errBodyLetGo = errors.New("the request's body is let go: it can't go out again")

// The length is only what the client's header says, so one past the limit sets
// no memory aside.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limited := http.MaxBytesReader(w, r.Body, maxBody)
	if r.ContentLength < 0 || r.ContentLength > maxBody {
		return io.ReadAll(limited)
	}
	body := make([]byte, r.ContentLength)
	n, err := io.ReadFull(limited, body)
	return body[:n], err
}

// A body can run to megabytes and an answer to minutes, so it's held only until
// its request can't go out again. It's safe for concurrent use.
type heldBody struct {
	bytes atomic.Pointer[[]byte]
}

func newHeldBody(body []byte) *heldBody {
	h := &heldBody{}
	h.bytes.Store(&body)
	return h
}

func (h *heldBody) open() (io.ReadCloser, error) {
	body := h.bytes.Load()
	if body == nil {
		return nil, errBodyLetGo
	}
	return &upload{rest: *body}, nil
}

// An upstream can answer before it has read the whole body, so uploads still
// read the bytes after this: they must never be cleared or used again.
func (h *heldBody) letGo() {
	h.bytes.Store(nil)
}

// The transport can keep one until the answer ends, so it drops its bytes once
// they're read or it's closed. It can be closed as it's read.
type upload struct {
	mu     sync.Mutex
	rest   []byte
	closed bool
}

// Closed early it never reads as ended, or a body cut short could pass for a
// whole one.
func (u *upload) Read(p []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.closed:
		return 0, http.ErrBodyReadAfterClose
	case len(u.rest) == 0:
		return 0, io.EOF
	}
	n := copy(p, u.rest)
	u.rest = u.rest[n:]
	if len(u.rest) == 0 {
		u.rest = nil
	}
	return n, nil
}

func (u *upload) Close() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.closed, u.rest = true, nil
	return nil
}
