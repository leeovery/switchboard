package views

import (
	"reflect"
	"sync"
	"time"
)

// Hearing caches what a Stream told, so it's worked out once and not every
// frame. The zero value works, and it's safe for concurrent use.
type Hearing struct {
	mu       sync.Mutex
	live     bool
	requests map[string]Told
	seen     map[Seat]time.Time
	heard    *hearing
}

func (s Stream) HeardBy(h *Hearing) Stream {
	s.heard = h
	return s
}

func (s Stream) hearing() hearing {
	if s.heard == nil {
		return s.hear()
	}
	return s.heard.of(s)
}

func (h *Hearing) of(s Stream) hearing {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.heard == nil || h.live != s.Live || !sameMap(h.requests, s.Requests) || !sameMap(h.seen, s.Seen) {
		heard := s.hear()
		h.live, h.requests, h.seen, h.heard = s.Live, s.Requests, s.Seen, &heard
	}
	return *h.heard
}

// Maps are compared by identity: a Stream copies one before changing it.
func sameMap[K comparable, V any](a, b map[K]V) bool {
	return reflect.ValueOf(a).UnsafePointer() == reflect.ValueOf(b).UnsafePointer()
}
