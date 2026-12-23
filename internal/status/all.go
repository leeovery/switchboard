package status

import "slices"

// AllNow is every account, whatever the pin names or holds any back.
type AllNow struct {
	Windows []AllWindowNow
}

type AllWindowNow struct {
	WindowName
	// The accounts whose use is known, a stale one's as last read among them.
	Of int
	// Used is the mean. Room is in accounts' worth, to the limit rather than
	// the reserve. Pace is nil if none is running.
	Used, Room float64
	Pace       *float64
	// Every account counted is stale.
	Stale bool
}

// All is zero with one account, which it would only repeat.
func (m Moment) All() AllNow {
	if len(m.Accounts) < 2 {
		return AllNow{}
	}
	var keys []string
	for _, a := range m.Accounts {
		for _, w := range a.Windows {
			if !slices.Contains(keys, w.Key) {
				keys = append(keys, w.Key)
			}
		}
	}
	slices.SortFunc(keys, m.CompareWindows)
	var all AllNow
	for _, key := range keys {
		if w := allWindowOf(m.Accounts, key); w.Of > 0 {
			all.Windows = append(all.Windows, w)
		}
	}
	return all
}

func allWindowOf(accounts []AccountNow, key string) AllWindowNow {
	var all AllWindowNow
	var used, paces float64
	var running, stale int
	for _, a := range accounts {
		w, ok := a.Window(key)
		if !ok || w.Kind == WindowTokenless || w.Kind == WindowUnread {
			continue
		}
		all.WindowName = w.WindowName
		all.Of++
		used += w.Used
		all.Room += max(0, 1-w.Used)
		if w.Pace != nil {
			paces, running = paces+*w.Pace, running+1
		}
		if w.Kind == WindowStale {
			stale++
		}
	}
	if all.Of == 0 {
		return all
	}
	all.Used, all.Stale, all.Pace = used/float64(all.Of), stale == all.Of, meanOf(paces, running)
	return all
}
