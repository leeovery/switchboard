package views

import (
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

type SessionNamed struct {
	// The whole id is given back where it starts none of the sessions, as one they don't hold. ""
	// where it starts several.
	ID string
	// In the order they first came.
	Several []string
}

func NamedAmong(given string, ids []string) SessionNamed {
	return namedAmong(given, ids, func(id string) string { return id }, prose.Clean)
}

func NamedRouted(given string, sessions []status.Session, now time.Time, n status.Namer) SessionNamed {
	return namedAmong(given, sessions,
		func(s status.Session) string { return s.ID },
		func(s status.Session) string { return s.Line(now, n) })
}

func Routed(running []status.Session, id string) *status.Session {
	i := slices.IndexFunc(running, func(s status.Session) bool { return s.ID == id })
	if i < 0 {
		return nil
	}
	return &running[i]
}

// It holds the lines of one session at most while reading.
func NamedLines(lines iter.Seq[ledger.Held], given string) (SessionNamed, []ledger.Held) {
	h := lineHold{sessionNaming: newSessionNaming(given)}
	for l := range lines {
		h.add(l)
	}
	if id, ok := h.named(); ok {
		return SessionNamed{ID: id}, h.held
	}
	several := make([]string, len(h.ids))
	for i, id := range h.ids {
		several[i] = prose.Clean(id)
	}
	return SessionNamed{Several: several}, nil
}

func namedAmong[S any](given string, sessions []S, id, line func(S) string) SessionNamed {
	n := newSessionNaming(given)
	var matched []S
	for _, s := range sessions {
		if n.note(id(s)) {
			matched = append(matched, s)
		}
	}
	if named, ok := n.named(); ok {
		return SessionNamed{ID: named}
	}
	several := make([]string, len(matched))
	for i, s := range matched {
		several[i] = line(s)
	}
	return SessionNamed{Several: several}
}

type sessionNaming struct {
	given string
	seen  map[string]bool
	ids   []string
}

func newSessionNaming(given string) *sessionNaming {
	return &sessionNaming{given: given, seen: make(map[string]bool)}
}

func (n *sessionNaming) note(id string) bool {
	if n.seen[id] || !startedBy(id, n.given) {
		return false
	}
	n.seen[id] = true
	n.ids = append(n.ids, id)
	return true
}

func startedBy(id, given string) bool {
	return strings.HasPrefix(id, given)
}

func (n *sessionNaming) named() (string, bool) {
	switch {
	case n.seen[n.given] || len(n.ids) == 0:
		return n.given, true
	case len(n.ids) == 1:
		return n.ids[0], true
	}
	return "", false
}

type lineHold struct {
	*sessionNaming
	holding string
	held    []ledger.Held
}

func (h *lineHold) add(l ledger.Held) {
	h.note(l.Session)
	if id, _ := h.named(); id != h.holding {
		h.holding, h.held = id, nil
	}
	if l.Session == h.holding {
		h.held = append(h.held, l)
	}
}
