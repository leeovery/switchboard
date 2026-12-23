package router

import (
	"net/http"
	"sync"
)

// It's safe for concurrent use.
type inFlight struct {
	mu sync.Mutex
	n  int
	// Closed while nothing is in flight.
	none chan struct{}
}

func newInFlight() *inFlight {
	none := make(chan struct{})
	close(none)
	return &inFlight{none: none}
}

func (f *inFlight) count(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !upgrades(r) {
			f.begin()
			defer f.end()
		}
		h.ServeHTTP(w, r)
	})
}

// An upgraded connection, such as a WebSocket, stays open as long as its
// session, even once the server closes, so it never counts as in flight.
func upgrades(r *http.Request) bool {
	return r.Header.Get("Upgrade") != ""
}

func (f *inFlight) begin() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.n == 0 {
		f.none = make(chan struct{})
	}
	f.n++
}

func (f *inFlight) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n--
	if f.n == 0 {
		close(f.none)
	}
}

func (f *inFlight) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

// Closed once nothing is in flight, so already closed if nothing is.
func (f *inFlight) quiet() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.none
}
