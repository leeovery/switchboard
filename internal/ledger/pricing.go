package ledger

import "slices"

// Pricing is the price table switchboard carries: every model on Anthropic's
// pricing page, https://platform.claude.com/docs/en/about-claude/pricing, as
// read on 7 October 2026, the day the ledger began recording, and checked on
// 11 October, 17 November and 22 December, but the Mythos models, open only to
// verified organizations, and those the API had retired before the ledger
// began, as no answer of theirs is in it to price. One retired since keeps its
// rows, as Claude Sonnet 4.5 does, retired on 30 November 2026, for the
// requests the ledger holds of it. Each model's prices are those it launched
// with, on the day its release notes give, with a row more from each day one
// of them changed, as Claude Sonnet 5.5's cache reads did on 7 October 2026. A
// cache read is the page's own price, never worked out from the input's, as
// its share of it differs from model to model. US-only inference costs a tenth
// more on Claude 4.6 and later, and a web search $10 a thousand, beyond its
// tokens, on every model. No long-context rate is kept: Claude 4.6 and later
// price their whole context at their standard rates, but Claude Haiku 5.5,
// which charges more for a prompt over 100,000 tokens, is priced at its lower
// rate whatever a prompt's length; and the 1M-token beta that charged more on
// Claude Sonnet 4 and 4.5 was retired on 30 April 2026.
//
// Beside the models, it prices the plans a subscription is on, a month, in US
// dollars, each at the price it launched at, unchanged since: Pro on 7
// September 2023, and Max and Ultra, launched as Max 5x and Max 20x, on 9
// April 2025. And it names the models' versions, a row each, by family, in
// the order Families gives, Opus, Sonnet, Fable, then Haiku, and within a
// family newest first, by the day each launched.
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

// plans are the plans the price table prices.
var plans = []Plan{
	plan("pro", "Pro", 1, "2023-09-07", 20),
	plan("max", "Max", 5, "2025-04-09", 100),
	plan("ultra", "Ultra", 10, "2025-04-09", 200),
}

// versions are the version table's rows.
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
	// usOnly is what a token costs where a request asks for US-only
	// inference, as a percentage of its price, on Claude 4.6 and later.
	usOnly = 110
	// globalOnly is a model that doesn't offer US-only inference, as those
	// before Claude 4.6 don't.
	globalOnly = 0
	// webSearch is a web search's price, as dollars a thousand.
	webSearch = 10
)

// priced is the model the ids given name, priced from the day with the date
// from on, each price given as dollars a million tokens: of input, of writing
// the prompt cache for five minutes and for an hour, of reading it, and of
// output, US-only inference costing usOnlyPercent of each.
func priced(from string, input, write5m, write1h, read, output float64, usOnlyPercent int64, ids ...string) Model {
	return Model{IDs: ids, Prices: []Prices{prices(from, input, write5m, write1h, read, output, usOnlyPercent)}}
}

// then is the model with prices more, from the day with the date from on,
// given as priced gives them, US-only inference costing as it did before.
func (m Model) then(from string, input, write5m, write1h, read, output float64) Model {
	before := m.Prices[len(m.Prices)-1]
	m.Prices = append(slices.Clip(m.Prices), prices(from, input, write5m, write1h, read, output, before.USOnlyPercent))
	return m
}

// prices are the prices, from the day with the date from on, that priced
// gives.
func prices(from string, input, write5m, write1h, read, output float64, usOnlyPercent int64) Prices {
	return Prices{
		From: from, Input: perMTok(input), CacheWrite5m: perMTok(write5m), CacheWrite1h: perMTok(write1h), CacheRead: perMTok(read),
		Output: perMTok(output), WebSearch: perThousand(webSearch), USOnlyPercent: usOnlyPercent,
	}
}

// plan is the plan the config names id, shown as name, of the size given in
// Pro weeks, priced from the day with the date from on at monthly dollars a
// month.
func plan(id, name string, size int64, from string, monthly float64) Plan {
	return Plan{ID: id, Name: name, Size: size, Prices: []PlanPrice{{From: from, Monthly: inDollars(monthly)}}}
}

// version is the version the ids given name, shown as name, of the family
// its first id names, as FamilyOf reads it.
func version(name string, ids ...string) Version {
	return Version{IDs: ids, Name: name, Family: FamilyOf(ids[0])}
}
