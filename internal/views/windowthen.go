package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/status"
)

// Resets is zero where unknown.
type WindowThen struct {
	Key, Name string
	Use       float64
	Resets    time.Time
}

// A nil names falls back to status.NameOfKey.
func windowsThen(windows []claude.WindowRead, names func(key string) string) []WindowThen {
	named := eventFacts{name: names}
	var then []WindowThen
	for _, w := range windows {
		then = append(then, WindowThen{Key: w.Key, Name: named.windowOf(w.Key), Use: w.Use, Resets: w.Resets})
	}
	order := status.CompareWindows(claude.Policy())
	slices.SortStableFunc(then, func(a, b WindowThen) int { return order(a.Key, b.Key) })
	return then
}
