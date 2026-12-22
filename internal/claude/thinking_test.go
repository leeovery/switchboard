package claude_test

import (
	"testing"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
)

// pricedBound is whether the thinking of each model switchboard prices is
// bound to its account. A model newly priced needs a row here.
var pricedBound = map[string]bool{
	"claude-fable-5-2":           true,
	"claude-fable-5-1":           false,
	"claude-fable-5":             false,
	"claude-opus-5-6":            true,
	"claude-opus-5-5":            false,
	"claude-opus-5":              false,
	"claude-opus-4-8":            false,
	"claude-opus-4-7":            false,
	"claude-opus-4-6":            false,
	"claude-opus-4-5-20251101":   false,
	"claude-opus-4-5":            false,
	"claude-sonnet-5-6":          true,
	"claude-sonnet-5-5":          true,
	"claude-sonnet-5":            false,
	"claude-sonnet-4-6":          false,
	"claude-sonnet-4-5-20250929": false,
	"claude-sonnet-4-5":          false,
	"claude-haiku-5-5":           true,
	"claude-haiku-4-5-20251001":  false,
	"claude-haiku-4-5":           false,
}

func TestEveryPricedModelsThinkingIsKnownToBeBoundOrFree(t *testing.T) {
	for _, m := range ledger.Pricing.Models {
		for _, id := range m.IDs {
			t.Run(id, func(t *testing.T) {
				want, listed := pricedBound[id]
				if !listed {
					t.Fatalf("%q is priced, but this test doesn't say whether its thinking is bound: look it up, and add it here and to thinking.go", id)
				}
				if got := (claude.Provider{}).ThinkingBound(id); got != want {
					t.Errorf("ThinkingBound(%q) = %v, want %v", id, got, want)
				}
				if !(claude.Provider{}).ThinkingKnown(id) {
					t.Errorf("ThinkingKnown(%q) = false, want true: it's priced", id)
				}
			})
		}
	}
}

func TestAModelNotKnownToBeFreeIsTakenAsBound(t *testing.T) {
	tests := []struct {
		name, model      string
		wantBound, known bool
	}{
		{name: "a snapshot of a free model", model: "claude-opus-5-20260724", known: true},
		{name: "a snapshot of a bound model", model: "claude-sonnet-5-5-20260915", wantBound: true, known: true},
		{name: "a later version than a free model's", model: "claude-opus-5-7", wantBound: true},
		{name: "a snapshot of a later version", model: "claude-opus-5-7-20270301", wantBound: true},
		{name: "a later version whose number starts as a free model's", model: "claude-opus-5-51", wantBound: true},
		{name: "a new generation", model: "claude-opus-6", wantBound: true},
		{name: "a new family", model: "claude-novel-1", wantBound: true},
		{name: "a name that isn't an id", model: "sonnet", wantBound: true},
		{name: "a request naming no model", model: "", known: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (claude.Provider{}).ThinkingBound(tt.model); got != tt.wantBound {
				t.Errorf("ThinkingBound(%q) = %v, want %v", tt.model, got, tt.wantBound)
			}
			if got := (claude.Provider{}).ThinkingKnown(tt.model); got != tt.known {
				t.Errorf("ThinkingKnown(%q) = %v, want %v", tt.model, got, tt.known)
			}
		})
	}
}
