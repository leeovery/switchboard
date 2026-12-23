package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/status"
)

func (from LanesFrom) useOf(a status.AccountNow) Use {
	key := from.viewKey()
	if _, _, named := from.Timeline.Named(); named {
		return from.highest(a.ID, key)
	}
	w, ok := a.Window(key)
	if !ok {
		return Use{Tokenless: !a.TokenSet, TokenForeign: a.TokenForeign, Unread: a.TokenSet && !a.Read}
	}
	use := Use{Key: key}
	switch w.Kind {
	case status.WindowTokenless:
		use.Tokenless, use.TokenForeign = true, w.TokenForeign
	case status.WindowUnread:
		use.Unread = true
	default:
		use.Used, use.Read = w.Used, true
		use.Stale = w.Kind == status.WindowStale
		if use.Stale {
			use.StaleCause, use.ReadAt = w.Stale, w.At
		}
	}
	return use
}

func (from LanesFrom) highest(id, key string) Use {
	first, last, _ := from.Timeline.Named()
	use := Use{Key: key, Highest: true}
	for _, s := range from.Days {
		if day, ok := dayfile.Civil(s.Day); !ok || day.Before(first) || day.After(last) {
			continue
		}
		for _, a := range s.Accounts {
			if used, read := a.Highest[key]; a.Account == id && read {
				use.Used, use.Read = max(use.Used, used), true
			}
		}
	}
	return use
}

func (from LanesFrom) resetsKnown(a status.AccountNow, past pastOf) []time.Time {
	known := past.resets
	if w, ok := a.Window(from.viewKey()); ok {
		known = append(slices.Clip(known), w.Next)
	}
	return known
}

// Call before backWithRoom: Back marks the reset where a stretch's own hold
// lifts, and backWithRoom carries Back on to the room after.
func (from LanesFrom) marked(a status.AccountNow, stretches []LaneStretch) []Reset {
	tl, key := from.Timeline, from.viewKey()
	var at []time.Time
	if w, ok := a.Window(key); ok {
		at = append(at, w.Next)
	}
	if _, _, named := tl.Named(); named {
		at = append(at, from.resetsSeen(a.ID, key)...)
	}
	slices.SortFunc(at, time.Time.Compare)
	var resets []Reset
	for _, t := range at {
		if c := tl.Column(t); c >= 0 && c < tl.Columns {
			back := slices.ContainsFunc(stretches, func(s LaneStretch) bool { return s.Back.Equal(t) })
			resets = append(resets, Reset{Column: c, At: t, Back: back})
		}
	}
	return resets
}

func (from LanesFrom) resetsSeen(id, key string) []time.Time {
	var seen []time.Time
	for _, s := range from.Days {
		for _, a := range s.Accounts {
			for _, r := range a.Resets {
				if a.Account == id && r.Window == key {
					seen = append(seen, r.At)
				}
			}
		}
	}
	return seen
}
