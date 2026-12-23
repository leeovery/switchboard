package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

// EventFilter is the Log's Events' ONLY panel. A choice with nothing ticked
// keeps every event.
type EventFilter struct {
	Kinds    []string
	Accounts []string
	Sessions []string
}

func (f EventFilter) Equal(o EventFilter) bool {
	return slices.Equal(f.Kinds, o.Kinds) && slices.Equal(f.Accounts, o.Accounts) && slices.Equal(f.Sessions, o.Sessions)
}

func (f EventFilter) Keeps(e LogEvent) bool {
	return ticked(f.Kinds, e.Kind) && tickedAny(f.Accounts, e.Accounts) && ticked(f.Sessions, e.Session)
}

// Reach bounds only how far back the Events read to fill their view. It uses
// sessions alone: no summary tells the days of a kind or account, as the router
// tells of events no line or reading counts.
func (f EventFilter) Reach() (LogFilter, bool) {
	return LogFilter{Sessions: f.Sessions}, len(f.Sessions) > 0
}

// Bounds reports whether the events' files are needed to bound the fill, as
// with kinds or accounts ticked.
func (f EventFilter) Bounds() bool {
	return len(f.Kinds) > 0 || len(f.Accounts) > 0
}

// FiledFrom is the day of the earliest event filed in the span that f's kinds
// and accounts keep, "" if none. Sessions are Reach's job.
func (f EventFilter) FiledFrom(filed Events, from, to time.Time) string {
	if filed == nil {
		return ""
	}
	f.Sessions = nil
	for line := range filed.Between(from, to) {
		if f.Keeps(LogEvent{Kind: line.Kind, Session: line.Session, Accounts: namedAccounts(line.Event)}) {
			return Today(line.At).Date
		}
	}
	return ""
}

type EventCount struct {
	All, Shown int
	Kinds      map[string]int
	Accounts   map[string]int
	Sessions   map[string]int
}

func (c EventCount) Hidden() int {
	return c.All - c.Shown
}

func (c *EventCount) add(e LogEvent, shown bool) {
	if c.Kinds == nil {
		c.Kinds, c.Accounts, c.Sessions = make(map[string]int), make(map[string]int), make(map[string]int)
	}
	c.All++
	if shown {
		c.Shown++
	}
	c.Kinds[e.Kind]++
	for _, a := range e.Accounts {
		c.Accounts[a]++
	}
	if e.Session != "" {
		c.Sessions[e.Session]++
	}
}

// A limit, cap or refusal names its own account, never where its sessions
// went.
func namedAccounts(e status.Event) []string {
	var ids []string
	switch {
	case e.Kind == status.EventMoved:
		ids = []string{e.From, e.To}
	case (e.Kind == status.EventPin || e.Kind == status.EventAuto) && e.Session == "" && len(e.Accounts) > 0:
		ids = e.Accounts
	default:
		ids = []string{e.Account}
	}
	var named []string
	for _, id := range ids {
		if id != "" && !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	return named
}
