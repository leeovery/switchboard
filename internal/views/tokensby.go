package views

import (
	"github.com/leeovery/switchboard/internal/ledger"
)

// Versions is how many model versions it used. Share is of what's priced of the period's worth, nil
// where none of this row's is.
type AskerTokens struct {
	Asker    ledger.Asker `json:"asker"`
	Versions int          `json:"versions"`
	Tokens
	Worth
	Share *float64 `json:"share,omitempty"`
}

type askerTally map[ledger.Asker]*talliedAsker

type talliedAsker struct {
	AskerTokens
	versions map[string]bool
}

func (t askerTally) of(asker ledger.Asker) *talliedAsker {
	tallied, ok := t[asker]
	if !ok {
		tallied = &talliedAsker{Asker: asker, versions: make(map[string]bool)}
		t[asker] = tallied
	}
	return tallied
}

func (t askerTally) add(v versions, m ledger.PricedModel) {
	for _, a := range m.ByAsker {
		asker := t.of(a.Asker)
		asker.count(a.Tokens)
		asker.add(Worth{Amount: a.Worth, Unpriced: a.Unpriced})
		if m.Model != "" {
			id, _ := v.of(m.Model)
			asker.versions[id] = true
		}
	}
}

func (t askerTally) list(whole Worth) []AskerTokens {
	var listed []AskerTokens
	for _, asker := range ledger.Askers() {
		if tallied, ok := t[asker]; ok {
			row := tallied.AskerTokens
			row.Versions, row.Share = len(tallied.versions), shareOf(row.Worth, whole.amount())
			listed = append(listed, row)
		}
	}
	return listed
}

// What a worth goes on, named as Tokens names each kind.
type WorthKind string

const (
	WorthOfCacheReads  WorthKind = "cache_read"
	WorthOfCacheWrites WorthKind = "cache_write"
	WorthOfOutput      WorthKind = "output"
	WorthOfInput       WorthKind = "input"
	// Charged by the search, not the token.
	WorthOfWebSearches WorthKind = "web_search"
)

// Share is of what's priced of the period's worth.
type KindWorth struct {
	Kind WorthKind `json:"kind"`
	Worth
	Share *float64 `json:"share,omitempty"`
}

// Those that cost nothing are left out, so there are none where nothing is priced.
func kindsOf(costs ledger.Costs, whole Worth) []KindWorth {
	var kinds []KindWorth
	for _, k := range []struct {
		kind WorthKind
		cost ledger.Picodollars
	}{
		{WorthOfCacheReads, costs.CacheRead}, {WorthOfCacheWrites, costs.CacheWrite}, {WorthOfOutput, costs.Output}, {WorthOfInput, costs.Input},
		{WorthOfWebSearches, costs.WebSearch},
	} {
		if whole.Amount == nil || k.cost == 0 {
			continue
		}
		worth := Worth{Amount: &k.cost}
		kinds = append(kinds, KindWorth{Kind: k.kind, Worth: worth, Share: shareOf(worth, whole.amount())})
	}
	return kinds
}
