package prose_test

import (
	"testing"

	"github.com/leeovery/switchboard/internal/prose"
)

func TestAskerWordsTheNameItsStoredUnder(t *testing.T) {
	for stored, want := range map[string]string{
		"subagents": "subagents", "conversations": "conversations", "side_requests": "side requests", "compactions": "compactions", "unknown": "unknown",
	} {
		t.Run(stored, func(t *testing.T) {
			if got := prose.Asker(stored); got != want {
				t.Errorf("Asker(%q) = %q, want %q", stored, got, want)
			}
		})
	}
}

func TestWorthKindWordsWhatAWorthWentOn(t *testing.T) {
	for name, want := range map[string]string{
		"cache_read": "re-reading", "cache_write": "cache writes", "output": "output", "input": "new input", "web_search": "web searches", "other": "other",
	} {
		t.Run(name, func(t *testing.T) {
			if got := prose.WorthKind(name); got != want {
				t.Errorf("WorthKind(%q) = %q, want %q", name, got, want)
			}
		})
	}
}
