package router

import (
	"cmp"
	"time"

	"github.com/leeovery/switchboard/internal/notify"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

type windowOf struct {
	account, key string
}

// A quota isn't known until the account has been read or a limit has barred it,
// so the first look at one calls for nothing. A refused read is known as it
// starts.
type lookout struct {
	room bool
	// The share of a window's limit to warn at, 0 for none.
	warning float64
	short   ranOut
	levels  map[windowOf]float64
	// The reset each window was last warned ahead of.
	warned map[windowOf]time.Time
}

func newLookout(room bool, warning float64) *lookout {
	return &lookout{
		room:    room,
		warning: warning,
		short:   make(ranOut),
		levels:  make(map[windowOf]float64),
		warned:  make(map[windowOf]time.Time),
	}
}

func (l *lookout) look(accounts standings) []notify.Notice {
	var due []notify.Notice
	for _, s := range accounts {
		if _, again := l.short.roomAgain(s); again && l.room {
			due = append(due, notify.RoomAgain(s.ID, s.led(s.Title())))
		}
		for _, w := range l.passed(s) {
			due = append(due, notify.Warning(s.ID, s.led(s.Title()), status.NameOfWindow(w.Key, w.Label), w.Utilization))
		}
	}
	return due
}

type ranOut map[string]shortOf

// cause is the latest refused read's, "" for none.
type shortOf struct {
	windows []string
	cause   string
}

// The token's refusal lifting isn't told as room again, or a revoked token
// would be told each time the router tried it again. A refused read counts even
// if the quota isn't known, as the first read can be the one refused.
func (r ranOut) roomAgain(s standing) (shortOf, bool) {
	held, ran := r[s.ID]
	cause, _ := status.RefusedRead(s.RefusedRead).Said()
	switch {
	case cause == "" && !s.known:
		return shortOf{}, false
	case cause != "" || !s.quota:
		r[s.ID] = held.with(s, cause)
		return shortOf{}, false
	case s.refused || !ran:
		return shortOf{}, false
	}
	delete(r, s.ID)
	return held, true
}

// lifts are the holds that ended while the router was down, as their accounts'
// tokens changed.
func (r ranOut) liftedUntold(lifts map[string]quota.ReadRefusal) {
	for id, refused := range lifts {
		cause, _ := status.RefusedRead(refused).Said()
		held := r[id]
		held.cause = cmp.Or(held.cause, cause)
		r[id] = held
	}
}

func (h shortOf) with(s standing, cause string) shortOf {
	h.windows = withEach(h.windows, s.held...)
	h.cause = cmp.Or(cause, h.cause)
	return h
}

func (l *lookout) passed(s standing) []quota.Window {
	var passed []quota.Window
	for _, w := range s.Windows {
		id := windowOf{account: s.ID, key: w.Key}
		before, seen := l.levels[id]
		l.levels[id] = w.Utilization
		if !seen || !notify.Passed(before, w.Utilization, l.warning) || l.warnedIn(id, w) {
			continue
		}
		l.warned[id] = w.ResetsAt
		passed = append(passed, w)
	}
	return passed
}

func (l *lookout) warnedIn(id windowOf, w quota.Window) bool {
	reset, ok := l.warned[id]
	return ok && reset.Equal(w.ResetsAt)
}
