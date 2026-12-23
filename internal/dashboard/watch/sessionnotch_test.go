package watch

import (
	"runtime"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/ledger"
)

// The screen is drawn after each turn of the wheel, so its cost mustn't grow with the
// history. Bytes allocated are counted, not time, so a busy machine never fails it.
func TestANotchOnASessionsPageCostsWhatsOnScreenNotItsHistory(t *testing.T) {
	tests := []struct {
		name  string
		lines func(n int) []ledger.Line
		big   int
		open  bool
	}{
		{name: "over its turns", lines: func(n int) []ledger.Line { return promptedLines(n, start.Add(-time.Duration(n)*time.Minute)) }, big: 5000},
		{name: "over its turn open's requests", lines: oneTurnLines, big: 20_000, open: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			small, big := notchCost(t, tt.lines(50), tt.open), notchCost(t, tt.lines(tt.big), tt.open)
			if big > small+historyAllowance {
				t.Errorf("a notch allocates %d bytes over a page of 50, and %d over one of %d; want no more than %d more", small, big, tt.big, historyAllowance)
			}
		})
	}
}

// The numbers drawn are wider over a hundred times the history: a few kilobytes,
// measured 17 Nov 2026. Counting every request at each frame added 46 KB over 5,000
// turns, and making every turn's row 300 KB.
const historyAllowance = 16 << 10

func oneTurnLines(n int) []ledger.Line {
	lines := promptedLines(n, start.Add(-time.Duration(n)*time.Minute))
	for i := range lines {
		lines[i].Prompt = "prompt-1"
	}
	return lines
}

// The average over ten turns down and ten up, once the page has been drawn once.
func notchCost(t *testing.T, lines []ledger.Line, open bool) uint64 {
	t.Helper()
	h, _ := pageHarness(t, lines)
	h.openPage(idD28C)
	h.settle()
	if open {
		h.keys(enterKey)
		h.settle()
		if got := len(h.shownPage().Requests); got != len(lines) {
			t.Fatalf("the turn opened %d requests, want its %d", got, len(lines))
		}
	}
	_ = h.model.View()
	notch := func(button tea.MouseButton) {
		h.timers = nil
		h.deliver(h.update(tea.MouseWheelMsg{X: 10, Y: 34, Button: button})...)
		_ = h.model.View()
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		notch(tea.MouseWheelDown)
	}
	scrolled := h.shownPage()
	for range 10 {
		notch(tea.MouseWheelUp)
	}
	runtime.ReadMemStats(&after)
	if scrolled.Scroll == 0 && scrolled.RequestsScroll == 0 {
		t.Fatalf("ten notches down scrolled nothing, want the page of %d lines scrolled", len(lines))
	}
	return (after.TotalAlloc - before.TotalAlloc) / 20
}
