package router

import (
	"maps"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/notify"
)

// SHA256 is the token's hash in hex, never the token. A warning told covers
// every one of more days.
type toldYear struct {
	SHA256 string `json:"sha256"`
	Within int    `json:"within"`
}

func (t toldYear) covers(sum string, days int) bool {
	return t.SHA256 == sum && t.Within <= days
}

// The state file keeps this, so a restart tells nothing twice.
type yearsTold struct {
	mu      sync.Mutex
	told    map[string]toldYear
	changed func()
}

func newYearsTold(changed func()) *yearsTold {
	return &yearsTold{told: make(map[string]toldYear), changed: changed}
}

// A notice counts as told once it's returned, whether or not it posts.
func (y *yearsTold) due(accounts standings, now time.Time) []notify.Notice {
	y.mu.Lock()
	defer y.mu.Unlock()
	var due []notify.Notice
	for _, s := range accounts {
		within, warned := s.TokenYear().Warned(now)
		if !warned || y.told[s.ID].covers(s.yearOf, within) {
			continue
		}
		y.told[s.ID] = toldYear{SHA256: s.yearOf, Within: within}
		due = append(due, yearNotice(s, now))
	}
	if len(due) > 0 {
		y.changed()
	}
	return due
}

func (y *yearsTold) recall(saved map[string]toldYear, configured func(id string) bool) bool {
	y.mu.Lock()
	defer y.mu.Unlock()
	y.told = make(map[string]toldYear, len(saved))
	for id, told := range saved {
		if configured(id) {
			y.told[id] = told
		}
	}
	return len(y.told) < len(saved)
}

func (y *yearsTold) saved() map[string]toldYear {
	y.mu.Lock()
	defer y.mu.Unlock()
	return maps.Clone(y.told)
}
