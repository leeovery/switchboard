package router

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/notify"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// In characters: about what a banner shows before it cuts a message short.
const maxMessage = 100

// quota is whether an account has room for a request of any model, and means
// nothing until known is set. held are the windows that leave it none. pool is
// its pool's label, "" until there's a second pool, and in its pool's id.
type standing struct {
	status.Account
	yearOf                string
	quota, known, refused bool
	held                  []string
	in, pool              string
}

func (s standing) led(said string) string {
	return prose.PoolLed(s.pool, said)
}

func (s standing) windowName(key string) string {
	if w, ok := s.Window(key); ok {
		return status.InProse(status.NameOfWindow(key, w.Label))
	}
	return status.InProse(status.NameOfKey(key))
}

type standings []standing

func (ss standings) of(id string) (standing, bool) {
	i := slices.IndexFunc(ss, func(s standing) bool { return s.ID == id })
	if i < 0 {
		return standing{}, false
	}
	return ss[i], true
}

func (ss standings) title(id string) string {
	if s, ok := ss.of(id); ok {
		return s.Title()
	}
	return id
}

// A quota that isn't known might leave room. Another pool's room can't serve
// these sessions, so it doesn't count. If the account has left the standings
// its pool is unknown, and every account counts.
func (ss standings) fullBut(id string) bool {
	limited, found := ss.of(id)
	return !slices.ContainsFunc(ss, func(s standing) bool {
		inPool := !found || config.SamePool(s.in, limited.in)
		return s.ID != id && inPool && !s.refused && (s.quota || !s.known)
	})
}

func byID(id string) string {
	return id
}

// Each limit gets one notification, however many requests reach it, and
// whatever order the news of it and of its moves comes in.
type limitNotices struct {
	gathering map[int]*gathering
	// heard is the newest limit heard of, by account. early is the moves of
	// limits not heard of yet, by limit.
	heard map[string]int
	early map[int]earlyMoves
}

func newLimitNotices() *limitNotices {
	return &limitNotices{gathering: make(map[int]*gathering), heard: make(map[string]int), early: make(map[int]earlyMoves)}
}

type earlyMoves struct {
	since time.Time
	moves []Moved
}

type gathering struct {
	*limitMoves
	due time.Time
}

func (l *limitNotices) reached(e LimitReached, now time.Time) {
	l.forget(now)
	if g, ok := l.gathering[e.Limit]; ok {
		g.join(e)
		return
	}
	// Its notification has already gone.
	if e.Limit <= l.heard[e.Account] {
		return
	}
	l.heard[e.Account] = e.Limit
	g := &gathering{limitMoves: newLimitMoves(e), due: now.Add(gatherFor)}
	for _, m := range l.early[e.Limit].moves {
		g.add(m.Session, m.To)
	}
	delete(l.early, e.Limit)
	l.gathering[e.Limit] = g
}

// It reports false if no limit forced the move, or that limit's notification
// has gone.
func (l *limitNotices) moved(e Moved, now time.Time) bool {
	l.forget(now)
	switch g, ok := l.gathering[e.Limit]; {
	case e.Limit == 0:
		return false
	case ok:
		g.add(e.Session, e.To)
	case e.Limit > l.heard[e.From]:
		early := l.early[e.Limit]
		if len(early.moves) == 0 {
			early.since = now
		}
		early.moves = append(early.moves, e)
		l.early[e.Limit] = early
	default:
		return false
	}
	return true
}

// A limit's own event may never come: a full queue drops it.
func (l *limitNotices) forget(now time.Time) {
	maps.DeleteFunc(l.early, func(limit int, early earlyMoves) bool {
		if now.Sub(early.since) <= gatherFor {
			return false
		}
		logger.Debug("moves dropped: their limit wasn't heard of in time", "limit", limit, "moves", len(early.moves))
		return true
	})
}

func (l *limitNotices) next() (time.Time, bool) {
	var first time.Time
	found := false
	for _, g := range l.gathering {
		if !found || g.due.Before(first) {
			first, found = g.due, true
		}
	}
	return first, found
}

func (l *limitNotices) due(now time.Time) []*gathering {
	return l.remove(func(g *gathering) bool { return !g.due.After(now) })
}

func (l *limitNotices) all() []*gathering {
	return l.remove(func(*gathering) bool { return true })
}

func (l *limitNotices) remove(which func(g *gathering) bool) []*gathering {
	var removed []*gathering
	for id, g := range l.gathering {
		if which(g) {
			removed = append(removed, g)
			delete(l.gathering, id)
		}
	}
	slices.SortFunc(removed, func(a, b *gathering) int {
		return cmp.Or(a.due.Compare(b.due), cmp.Compare(a.Account, b.Account), cmp.Compare(a.Limit, b.Limit))
	})
	return removed
}

func (g *gathering) notice(accounts standings, shared func(key string) bool, now time.Time) notify.Notice {
	limited, _ := accounts.of(g.Account)
	text := limitText{moved: len(g.sessions), to: g.to, full: accounts.fullBut(g.Account)}
	for _, key := range g.Windows {
		text.windows = append(text.windows, limited.windowName(key))
	}
	if back := g.asLimit().Back(shared); back.After(now) {
		text.back = prose.Clock(now, back)
	}
	message := func() string { return limited.led(accounts.title(g.Account) + " " + text.say(accounts.title)) }
	if utf8.RuneCountInString(message()) > maxMessage {
		text.back = ""
	}
	return notify.Notice{Account: g.Account, News: text.say(byID), Message: message()}
}

type limitText struct {
	windows []string
	// "" leaves it unsaid.
	back  string
	moved int
	to    []string
	full  bool
}

// Such as "hit its 5-hour limit, back at Mon 21:00 — 3 sessions moved to 1 ·
// one".
func (t limitText) say(name func(id string) string) string {
	var b strings.Builder
	b.WriteString("hit its " + prose.ListOf(t.windows, "limit"))
	if t.back != "" {
		b.WriteString(", back at " + t.back)
	}
	switch {
	case t.moved > 0:
		to := make([]string, len(t.to))
		for i, id := range t.to {
			to[i] = name(id)
		}
		fmt.Fprintf(&b, " — %s moved to %s", prose.SessionCount(t.moved), prose.List(to))
	case t.full:
		b.WriteString(" — no other account has room")
	}
	return b.String()
}

func yearNotice(s standing, now time.Time) notify.Notice {
	ending := s.TokenYear().Ending(now)
	return notify.Notice{Account: s.ID, News: prose.TokenSaid(ending.News()), Message: s.led(s.Title() + ": " + prose.TokenSaid(ending.Told()))}
}

func heldNotice(e ReadHeld, accounts standings) notify.Notice {
	cause := status.RefusedRead(e.Refused)
	said, _ := cause.Said()
	news := "held: " + said + " — " + cause.Renewing()
	held, _ := accounts.of(e.Account)
	return notify.Notice{Account: e.Account, News: news, Message: held.led(accounts.title(e.Account) + " " + news)}
}

func moveNotice(e Moved, accounts standings) notify.Notice {
	say := func(name func(id string) string) string {
		return fmt.Sprintf("session %s moved from %s to %s (%s)", status.ShortID(e.Session), name(e.From), name(e.To), e.Reason)
	}
	from, _ := accounts.of(e.From)
	return notify.Notice{Account: e.From, News: say(byID), Message: from.led(say(accounts.title))}
}
