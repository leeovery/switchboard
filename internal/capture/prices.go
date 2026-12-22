package capture

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

// drawnPrices is the price table the frames were drawn at, which their
// fixtures inject in place of the built-in table: its versions and prices
// fixed, as of the built-in table of 22 December 2026, so a model launched
// since changes no frame. Every model is priced alike, at a sample of Opus 5's
// rates, and the table dated 1 October 2026 as the frames were drawn. The
// plans' sizes and names aren't fixed but follow the built-in table, as the
// forecast and setup read them there: a change to either changes frames.
//
// To have a fixture draw a newer model, add it to drawnVersions first of its
// family, with the family's shades moved down and the version it follows made
// Older; add it to versionOrder, with its shares, for the year's days to hold
// it, and ask for it by its id in the fixture's world; then regenerate the
// frames.
var drawnPrices = ledger.Table{AsOf: "2026-10-01", Plans: drawnPlans(), Versions: drawnVersions, Models: drawnModels()}

// drawnMonthly is what each plan costs a month, by its id.
var drawnMonthly = map[string]ledger.PlanPrice{
	"pro":   {From: "2023-09-07", Monthly: 20 * ledger.Dollar},
	"max":   {From: "2025-04-09", Monthly: 100 * ledger.Dollar},
	"ultra": {From: "2025-04-09", Monthly: 200 * ledger.Dollar},
}

// drawnPlans are the built-in table's plans, at drawnMonthly's prices.
func drawnPlans() []ledger.Plan {
	plans := slices.Clone(ledger.Pricing.Plans)
	for i, p := range plans {
		if price, ok := drawnMonthly[p.ID]; ok {
			plans[i].Prices = []ledger.PlanPrice{price}
		}
	}
	return plans
}

// drawnVersions are the versions the fixtures name, each family's newest
// first.
var drawnVersions = []ledger.Version{
	{IDs: []string{"claude-opus-5-6"}, Name: "Opus 5.6", Family: "opus", Shade: 1},
	{IDs: []string{opus55}, Name: "Opus 5.5", Family: "opus", Shade: 2, Older: true},
	{IDs: []string{opus5}, Name: "Opus 5", Family: "opus", Older: true},
	{IDs: []string{"claude-opus-4-8"}, Name: "Opus 4.8", Family: "opus", Older: true},
	{IDs: []string{"claude-opus-4-7"}, Name: "Opus 4.7", Family: "opus", Older: true},
	{IDs: []string{"claude-opus-4-6"}, Name: "Opus 4.6", Family: "opus", Older: true},
	{IDs: []string{"claude-opus-4-5-20251101", "claude-opus-4-5"}, Name: "Opus 4.5", Family: "opus", Older: true},
	{IDs: []string{"claude-sonnet-5-6"}, Name: "Sonnet 5.6", Family: "sonnet", Shade: 3},
	{IDs: []string{sonnet55}, Name: "Sonnet 5.5", Family: "sonnet", Shade: 4, Older: true},
	{IDs: []string{sonnet5}, Name: "Sonnet 5", Family: "sonnet", Older: true},
	{IDs: []string{"claude-sonnet-4-6"}, Name: "Sonnet 4.6", Family: "sonnet", Older: true},
	{IDs: []string{"claude-sonnet-4-5-20250929", "claude-sonnet-4-5"}, Name: "Sonnet 4.5", Family: "sonnet", Older: true},
	{IDs: []string{"claude-fable-5-2"}, Name: "Fable 5.2", Family: "fable", Shade: 5},
	{IDs: []string{fable51}, Name: "Fable 5.1", Family: "fable", Older: true},
	{IDs: []string{"claude-fable-5"}, Name: "Fable 5", Family: "fable", Older: true},
	{IDs: []string{"claude-haiku-5-5"}, Name: "Haiku 5.5", Family: "haiku", Shade: 6},
	{IDs: []string{"claude-haiku-4-5-20251001", haiku45}, Name: "Haiku 4.5", Family: "haiku", Older: true},
}

// drawnModels prices every version alike.
func drawnModels() []ledger.Model {
	alike := []ledger.Prices{{
		From: "2025-09-29", Input: 5_000_000, CacheWrite5m: 6_250_000, CacheWrite1h: 10_000_000, CacheRead: 500_000,
		Output: 25_000_000, WebSearch: ledger.Dollar / 100, USOnlyPercent: 110,
	}}
	models := make([]ledger.Model, len(drawnVersions))
	for i, v := range drawnVersions {
		models[i] = ledger.Model{IDs: v.IDs, Prices: alike}
	}
	return models
}
