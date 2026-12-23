package watch

import (
	"time"

	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const highlightFor = 5 * time.Second

type news struct {
	told   bool
	router router.Health
	seen   views.EventKey
	// By event id, when a look first saw each one still picked out.
	since map[int]time.Time
}

// The first router's document is no news, as no look came before it. Another
// router's ids start again from 1, so all its events are. A probed document tells
// of none.
func (n news) looked(look status.Moment, from router.Health) news {
	if !look.Routed {
		return n
	}
	told := views.EventsSince(time.Time{}, look, from.StartedAt, nil)
	since := make(map[int]time.Time)
	switch {
	case !n.told:
		return news{told: true, router: from, seen: newest(told, views.EventKey{}), since: since}
	case from.Same(n.router):
		since = lasting(n.since, look.Now, highlightFor)
	default:
		n.seen = views.EventKey{}
	}
	for _, e := range told {
		if e.Key.After(n.seen) {
			since[e.Key.ID] = look.Now
		}
	}
	return news{told: true, router: from, seen: newest(told, n.seen), since: since}
}

func newest(told []views.Event, seen views.EventKey) views.EventKey {
	for _, e := range told {
		if e.Key.After(seen) {
			seen = e.Key
		}
	}
	return seen
}

func (n news) another(from router.Health) bool {
	return n.told && !from.Same(n.router)
}

func (n news) faded(now time.Time) map[int]float64 {
	return fading(n.since, now, highlightFor)
}

func lasting[K comparable](since map[K]time.Time, now time.Time, lasts time.Duration) map[K]time.Time {
	still := make(map[K]time.Time)
	for key, at := range since {
		if now.Sub(at) < lasts {
			still[key] = at
		}
	}
	return still
}

// 0 is just seen, 1 gone. It's nil if none is still picked out.
func fading[K comparable](since map[K]time.Time, now time.Time, lasts time.Duration) map[K]float64 {
	var faded map[K]float64
	for key, at := range since {
		if p := progress(now.Sub(at), lasts); p < 1 {
			if faded == nil {
				faded = make(map[K]float64)
			}
			faded[key] = easeInCubic(p)
		}
	}
	return faded
}
