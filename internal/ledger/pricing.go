package ledger

import "slices"

// From https://platform.claude.com/docs/en/about-claude/pricing, read on 7 October 2026 and checked
// on 11 October, 17 November, and 22 and 29 December. The Mythos models, open only to verified
// organizations, and those retired before the ledger began on 7 October aren't in it. One retired
// since keeps its row, as Claude Sonnet 4.5 does (retired 30 November 2026), for the requests
// recorded of it.
//
// A model's first row is dated its launch, by its release notes, with a row more from each day a
// price changed, as Claude Sonnet 5.5's cache reads did on 7 October 2026. A cache read is the
// page's own price: its share of the input's differs by model. US-only inference costs a tenth more
// on Claude 4.6 and later, and a web search $10 a thousand on every model.
//
// Claude 4.6 and later price a long context at their standard rates, but Claude Haiku 5.5 charges
// more for a prompt over 100,000 tokens, and is priced here at its lower rate. The 1M-token beta
// that charged more on Claude Sonnet 4 and 4.5 was retired on 30 April 2026.
//
// The plans are in US dollars a month, at their launch prices, unchanged since: Pro on 7 September
// 2023, and Max and Ultra, launched as Max 5x and Max 20x, on 9 April 2025.
var Pricing = Table{AsOf: "2026-12-22", Plans: plans, Versions: versions, Models: []Model{
	priced("2026-11-09", 8, 10, 16, 0.20, 40, usOnly, "claude-fable-5-2"),
	priced("2026-09-01", 10, 12.50, 20, 0.25, 50, usOnly, "claude-fable-5-1"),
	priced("2026-06-09", 10, 12.50, 20, 1, 50, usOnly, "claude-fable-5"),
	priced("2026-12-21", 4, 5, 8, 0.20, 20, usOnly, "claude-opus-5-6"),
	priced("2026-09-22", 4, 5, 8, 0.20, 20, usOnly, "claude-opus-5-5"),
	priced("2026-07-24", 5, 6.25, 10, 0.50, 25, usOnly, "claude-opus-5"),
	priced("2026-05-28", 5, 6.25, 10, 0.50, 25, usOnly, "claude-opus-4-8"),
	priced("2026-04-16", 5, 6.25, 10, 0.50, 25, usOnly, "claude-opus-4-7"),
	priced("2026-02-05", 5, 6.25, 10, 0.50, 25, usOnly, "claude-opus-4-6"),
	priced("2025-11-24", 5, 6.25, 10, 0.50, 25, globalOnly, "claude-opus-4-5-20251101", "claude-opus-4-5"),
	priced("2026-12-21", 2, 2.50, 4, 0.10, 10, usOnly, "claude-sonnet-5-6"),
	priced("2026-09-28", 2, 2.50, 4, 0.20, 10, usOnly, "claude-sonnet-5-5").then("2026-10-07", 2, 2.50, 4, 0.10, 10),
	priced("2026-06-30", 2, 2.50, 4, 0.20, 10, usOnly, "claude-sonnet-5"),
	priced("2026-02-17", 3, 3.75, 6, 0.30, 15, usOnly, "claude-sonnet-4-6"),
	priced("2025-09-29", 3, 3.75, 6, 0.30, 15, globalOnly, "claude-sonnet-4-5-20250929", "claude-sonnet-4-5"),
	priced("2026-10-07", 0.10, 0.125, 0.20, 0.01, 0.50, usOnly, "claude-haiku-5-5"),
	priced("2025-10-15", 1, 1.25, 2, 0.10, 5, globalOnly, "claude-haiku-4-5-20251001", "claude-haiku-4-5"),
}}

var plans = []Plan{
	plan("pro", "Pro", 1, "2023-09-07", 20),
	plan("max", "Max", 5, "2025-04-09", 100),
	plan("ultra", "Ultra", 10, "2025-04-09", 200),
}

// By family in the order Families gives, newest first within each.
var versions = shaded([]Version{
	version("Opus 5.6", "claude-opus-5-6"),
	version("Opus 5.5", "claude-opus-5-5"),
	version("Opus 5", "claude-opus-5"),
	version("Opus 4.8", "claude-opus-4-8"),
	version("Opus 4.7", "claude-opus-4-7"),
	version("Opus 4.6", "claude-opus-4-6"),
	version("Opus 4.5", "claude-opus-4-5-20251101", "claude-opus-4-5"),
	version("Sonnet 5.6", "claude-sonnet-5-6"),
	version("Sonnet 5.5", "claude-sonnet-5-5"),
	version("Sonnet 5", "claude-sonnet-5"),
	version("Sonnet 4.6", "claude-sonnet-4-6"),
	version("Sonnet 4.5", "claude-sonnet-4-5-20250929", "claude-sonnet-4-5"),
	version("Fable 5.2", "claude-fable-5-2"),
	version("Fable 5.1", "claude-fable-5-1"),
	version("Fable 5", "claude-fable-5"),
	version("Haiku 5.5", "claude-haiku-5-5"),
	version("Haiku 4.5", "claude-haiku-4-5-20251001", "claude-haiku-4-5"),
})

const (
	// A percentage of a token's price.
	usOnly = 110
	// The model doesn't offer US-only inference: none before Claude 4.6 does.
	globalOnly = 0
	// Dollars a thousand.
	webSearch = 10
)

// Dollars a million tokens.
func priced(from string, input, write5m, write1h, read, output float64, usOnlyPercent int64, ids ...string) Model {
	return Model{IDs: ids, Prices: []Prices{prices(from, input, write5m, write1h, read, output, usOnlyPercent)}}
}

func (m Model) then(from string, input, write5m, write1h, read, output float64) Model {
	before := m.Prices[len(m.Prices)-1]
	m.Prices = append(slices.Clip(m.Prices), prices(from, input, write5m, write1h, read, output, before.USOnlyPercent))
	return m
}

func prices(from string, input, write5m, write1h, read, output float64, usOnlyPercent int64) Prices {
	return Prices{
		From: from, Input: perMTok(input), CacheWrite5m: perMTok(write5m), CacheWrite1h: perMTok(write1h), CacheRead: perMTok(read),
		Output: perMTok(output), WebSearch: perThousand(webSearch), USOnlyPercent: usOnlyPercent,
	}
}

// size is in Pro weeks, monthly in dollars.
func plan(id, name string, size int64, from string, monthly float64) Plan {
	return Plan{ID: id, Name: name, Size: size, Prices: []PlanPrice{{From: from, Monthly: inDollars(monthly)}}}
}

// The family is the first id's.
func version(name string, ids ...string) Version {
	return Version{IDs: ids, Name: name, Family: FamilyOf(ids[0])}
}
