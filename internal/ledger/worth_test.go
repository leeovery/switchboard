package ledger_test

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

const today = "2026-10-07"

func dollars(d float64) ledger.Picodollars {
	return ledger.Picodollars(math.Round(d * 1e12))
}

func worthOf(t *testing.T, table ledger.Table, model, geo, usage, date string) ledger.Worth {
	t.Helper()
	w, ok := table.Worth(model, geo, json.RawMessage(usage), date)
	if !ok {
		t.Fatalf("Worth(%s, %q, %s, %s) is unpriced, want it priced", model, geo, usage, date)
	}
	return w
}

func TestEachKindOfCountIsWorthItsPrice(t *testing.T) {
	tests := []struct {
		name  string
		usage string
		want  ledger.Picodollars
	}{
		{name: "input", usage: `{"input_tokens":12}`, want: dollars(12 * 4e-6)},
		{name: "writes to the cache for five minutes", usage: `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":3120}}`,
			want: dollars(3120 * 5e-6)},
		{name: "writes to the cache for an hour", usage: `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_1h_input_tokens":3120}}`,
			want: dollars(3120 * 8e-6)},
		{name: "reads from the cache", usage: `{"cache_read_input_tokens":182340}`, want: dollars(182340 * 0.2e-6)},
		{name: "output", usage: `{"output_tokens":845}`, want: dollars(845 * 20e-6)},
		{name: "web searches, beyond their tokens", usage: `{"server_tool_use":{"web_search_requests":3}}`, want: dollars(0.03)},
		{name: "web fetches, which cost nothing beyond their tokens", usage: `{"server_tool_use":{"web_fetch_requests":2}}`},
		{name: "the thinking within the output, which costs nothing more", usage: `{"output_tokens":845,"output_tokens_details":{"thinking_tokens":600}}`,
			want: dollars(845 * 20e-6)},
		{name: "the model's own turns, which its usage sums", usage: `{"input_tokens":12,"iterations":[{"type":"message","input_tokens":5},{"type":"message","input_tokens":7}]}`,
			want: dollars(12 * 4e-6)},
		{name: "what isn't a count, as the service tier", usage: `{"output_tokens":845,"service_tier":"standard","inference_geo":"not_available"}`,
			want: dollars(845 * 20e-6)},
		{name: "every kind at once", usage: `{"input_tokens":12,"cache_creation_input_tokens":3120,"cache_read_input_tokens":182340,` +
			`"cache_creation":{"ephemeral_5m_input_tokens":120,"ephemeral_1h_input_tokens":3000},"output_tokens":845,"server_tool_use":{"web_search_requests":1}}`,
			want: dollars(12*4e-6 + 120*5e-6 + 3000*8e-6 + 182340*0.2e-6 + 845*20e-6 + 0.01)},
		{name: "none", usage: ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := worthOf(t, ledger.Pricing, "claude-opus-5-5", "", tt.usage, today)
			if got.Cost != tt.want || len(got.Unpriced) > 0 {
				t.Errorf("on Claude Opus 5.5, %s is worth %+v, want %v, all of it priced", tt.usage, got, tt.want)
			}
		})
	}
}

func TestEachModelIsPricedAsAnthropicsPricingPageGivesIt(t *testing.T) {
	// Anthropic's pricing page on 22 December 2026, in dollars a million tokens: input, cache
	// writes for five minutes and an hour, cache reads, output. Claude Haiku 5.5's are for a prompt
	// up to 100,000 tokens.
	page := []struct {
		ids                                   []string
		input, write5m, write1h, read, output float64
	}{
		{ids: []string{"claude-fable-5-2"}, input: 8, write5m: 10, write1h: 16, read: 0.20, output: 40},
		{ids: []string{"claude-fable-5-1"}, input: 10, write5m: 12.50, write1h: 20, read: 0.25, output: 50},
		{ids: []string{"claude-fable-5"}, input: 10, write5m: 12.50, write1h: 20, read: 1, output: 50},
		{ids: []string{"claude-opus-5-6"}, input: 4, write5m: 5, write1h: 8, read: 0.20, output: 20},
		{ids: []string{"claude-opus-5-5"}, input: 4, write5m: 5, write1h: 8, read: 0.20, output: 20},
		{ids: []string{"claude-opus-5"}, input: 5, write5m: 6.25, write1h: 10, read: 0.50, output: 25},
		{ids: []string{"claude-opus-4-8"}, input: 5, write5m: 6.25, write1h: 10, read: 0.50, output: 25},
		{ids: []string{"claude-opus-4-7"}, input: 5, write5m: 6.25, write1h: 10, read: 0.50, output: 25},
		{ids: []string{"claude-opus-4-6"}, input: 5, write5m: 6.25, write1h: 10, read: 0.50, output: 25},
		{ids: []string{"claude-opus-4-5-20251101", "claude-opus-4-5"}, input: 5, write5m: 6.25, write1h: 10, read: 0.50, output: 25},
		{ids: []string{"claude-sonnet-5-6"}, input: 2, write5m: 2.50, write1h: 4, read: 0.10, output: 10},
		{ids: []string{"claude-sonnet-5-5"}, input: 2, write5m: 2.50, write1h: 4, read: 0.10, output: 10},
		{ids: []string{"claude-sonnet-5"}, input: 2, write5m: 2.50, write1h: 4, read: 0.20, output: 10},
		{ids: []string{"claude-sonnet-4-6"}, input: 3, write5m: 3.75, write1h: 6, read: 0.30, output: 15},
		{ids: []string{"claude-sonnet-4-5-20250929", "claude-sonnet-4-5"}, input: 3, write5m: 3.75, write1h: 6, read: 0.30, output: 15},
		{ids: []string{"claude-haiku-5-5"}, input: 0.10, write5m: 0.125, write1h: 0.20, read: 0.01, output: 0.50},
		{ids: []string{"claude-haiku-4-5-20251001", "claude-haiku-4-5"}, input: 1, write5m: 1.25, write1h: 2, read: 0.10, output: 5},
	}
	// ttl is 5m or 1h.
	cacheWrite := func(ttl string) string {
		return fmt.Sprintf(`{"cache_creation_input_tokens":1000000,"cache_creation":{"ephemeral_%s_input_tokens":1000000}}`, ttl)
	}
	for _, m := range page {
		for _, id := range m.ids {
			t.Run(id, func(t *testing.T) {
				for _, priced := range []struct {
					usage   string
					dollars float64
				}{
					{usage: `{"input_tokens":1000000}`, dollars: m.input},
					{usage: cacheWrite("5m"), dollars: m.write5m},
					{usage: cacheWrite("1h"), dollars: m.write1h},
					{usage: `{"cache_read_input_tokens":1000000}`, dollars: m.read},
					{usage: `{"output_tokens":1000000}`, dollars: m.output},
					{usage: `{"server_tool_use":{"web_search_requests":1000}}`, dollars: 10},
				} {
					if got := worthOf(t, ledger.Pricing, id, "", priced.usage, ledger.Pricing.AsOf); got.Cost != dollars(priced.dollars) {
						t.Errorf("%s is worth %s, want $%v, as the pricing page gives it", priced.usage, got.Cost.Cents(), priced.dollars)
					}
				}
			})
		}
	}
	if got := len(ledger.Pricing.Models); got != len(page) {
		t.Errorf("the table prices %d models, want the %d on the pricing page the ledger can hold", got, len(page))
	}
}

func TestClaudeSonnet55sCacheReadsCostLessFromTheDayTheirPriceFell(t *testing.T) {
	tests := []struct {
		date string
		want ledger.Picodollars
	}{
		{date: "2026-09-28", want: dollars(0.20)},
		{date: "2026-10-06", want: dollars(0.20)},
		{date: "2026-10-07", want: dollars(0.10)},
		{date: "2026-10-11", want: dollars(0.10)},
	}
	for _, tt := range tests {
		t.Run(tt.date, func(t *testing.T) {
			got := worthOf(t, ledger.Pricing, "claude-sonnet-5-5", "", `{"cache_read_input_tokens":1000000}`, tt.date)
			if got.Cost != tt.want {
				t.Errorf("a million tokens read from the cache on %s are worth %s, want %s", tt.date, got.Cost.Cents(), tt.want.Cents())
			}
		})
	}
}

func TestEachModelLaunchedSinceNovemberIsPricedFromTheDayItLaunched(t *testing.T) {
	// A million tokens of each kind.
	tokens := `{"input_tokens":1000000,"cache_creation_input_tokens":2000000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":1000000,"ephemeral_1h_input_tokens":1000000},` +
		`"cache_read_input_tokens":1000000,"output_tokens":1000000}`
	tests := []struct {
		id, launched string
		want         float64
	}{
		{id: "claude-fable-5-2", launched: "2026-11-09", want: 8 + 10 + 16 + 0.20 + 40},
		{id: "claude-opus-5-6", launched: "2026-12-21", want: 4 + 5 + 8 + 0.20 + 20},
		{id: "claude-sonnet-5-6", launched: "2026-12-21", want: 2 + 2.50 + 4 + 0.10 + 10},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			// A day before a model's first prices takes them, so the worth alone doesn't say which
			// day they're from.
			i := slices.IndexFunc(ledger.Pricing.Models, func(m ledger.Model) bool { return slices.Contains(m.IDs, tt.id) })
			if i < 0 {
				t.Fatalf("the price table has no %s", tt.id)
			}
			if from := ledger.Pricing.Models[i].Prices[0].From; from != tt.launched {
				t.Errorf("%s is priced from %s, want %s, the day it launched", tt.id, from, tt.launched)
			}
			for _, date := range []string{tt.launched, ledger.Pricing.AsOf} {
				if got := worthOf(t, ledger.Pricing, tt.id, "", tokens, date); got.Cost != dollars(tt.want) {
					t.Errorf("on %s, %s is worth %s, want $%v", date, tokens, got.Cost.Cents(), tt.want)
				}
				if got := worthOf(t, ledger.Pricing, tt.id, "us", tokens, date); got.Cost != dollars(tt.want*1.1) {
					t.Errorf("on %s, in the US, %s is worth %s, want $%v, a tenth more", date, tokens, got.Cost.Cents(), tt.want*1.1)
				}
			}
		})
	}
}

func pricedOn(m ledger.ModelDay, date string) ledger.PricedModel {
	summary := ledger.Summary{Version: 8, Day: date, Accounts: []ledger.AccountDay{{Account: "work", Models: []ledger.ModelDay{m}}}}
	return ledger.Pricing.Priced(summary, date).Accounts[0].Models[0]
}

func costsSummed(c ledger.Costs) ledger.Picodollars {
	return c.Input + c.CacheWrite + c.CacheRead + c.Output + c.WebSearch
}

func TestAWorthsCostsAreEachKindsWorthAloneAndAddUpToIt(t *testing.T) {
	const (
		input  = `"input_tokens":1013`
		writes = `"cache_creation_input_tokens":5000,"cache_creation":{"ephemeral_5m_input_tokens":2003,"ephemeral_1h_input_tokens":2997}`
		reads  = `"cache_read_input_tokens":70001`
		output = `"output_tokens":907`
		search = `"server_tool_use":{"web_search_requests":3}`
	)
	every := "{" + strings.Join([]string{input, writes, reads, output, search}, ",") + "}"
	for _, m := range ledger.Pricing.Models {
		for _, prices := range m.Prices {
			geos := []string{"", "global"}
			if prices.USOnlyPercent > 0 {
				geos = append(geos, "us")
			}
			for _, geo := range geos {
				id, date := m.IDs[0], prices.From
				t.Run(fmt.Sprintf("%s from %s, asked for in %q", id, date, geo), func(t *testing.T) {
					alone := func(counts string) ledger.Picodollars {
						return worthOf(t, ledger.Pricing, id, geo, "{"+counts+"}", date).Cost
					}
					want := ledger.Costs{Input: alone(input), CacheWrite: alone(writes), CacheRead: alone(reads), Output: alone(output), WebSearch: alone(search)}
					got := pricedOn(ledger.ModelDay{Model: id, InferenceGeo: geo, Upstream: 1, Usage: usage(every)}, date)
					if got.Costs != want {
						t.Errorf("the worth went on %+v, want %+v", got.Costs, want)
					}
					if sum, worth := costsSummed(got.Costs), worthOf(t, ledger.Pricing, id, geo, every, date).Cost; got.Worth == nil || *got.Worth != worth || sum != worth {
						t.Errorf("the costs add up to %d of a worth of %v, want the usage's own, %d", sum, got.Worth, worth)
					}
				})
			}
		}
	}
}

func TestAWorthsCostsAreGivenWhereItsWorthIsAndAddUpToItWhateverItsUsage(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 2000 {
		model, geo := []string{"claude-opus-5-5", "claude-haiku-4-5", "claude-opus-9"}[r.IntN(3)], []string{"", "us", "eu"}[r.IntN(3)]
		used := usage(spentUsage(r))
		worth, priced := ledger.Pricing.Worth(model, geo, used, today)
		got := pricedOn(ledger.ModelDay{Model: model, InferenceGeo: geo, Upstream: 1, Usage: used}, today)
		if (got.Worth != nil) != priced || priced && *got.Worth != worth.Cost || costsSummed(got.Costs) != worth.Cost {
			t.Fatalf("the usage %s of %s in %q is worth %v, going on %+v; want the usage's own worth, %d, %v", used, model, geo, got.Worth, got.Costs, worth.Cost, priced)
		}
	}
}

func TestCostsPastWhatPicodollarsHoldAreReportedNeverWrapped(t *testing.T) {
	const most = ledger.Picodollars(math.MaxInt64)
	if got, fits := (ledger.Costs{Input: 1, Output: most - 1}).Plus(ledger.Costs{Input: most - 1, Output: 1}); !fits || got != (ledger.Costs{Input: most, Output: most}) {
		t.Errorf("Plus() = %+v, %t; want each kind's sum, all of which fit", got, fits)
	}
	if got, fits := (ledger.Costs{Input: 1, Output: most}).Plus(ledger.Costs{Output: 1}); fits || got != (ledger.Costs{}) {
		t.Errorf("Plus() = %+v, %t; want none, as the output's sum doesn't fit", got, fits)
	}
}

func TestAModelsDayIsPricedByAsker(t *testing.T) {
	const (
		read = `{"cache_read_input_tokens":1000000}`
		both = `{"cache_read_input_tokens":2000000,"output_tokens":1000}`
	)
	worth := func(d float64) *ledger.Picodollars { return new(dollars(d)) }
	reads := quota.Tokens{CacheRead: 1000000}
	tests := []struct {
		name  string
		model ledger.ModelDay
		want  []ledger.PricedAsker
	}{
		{
			name: "each asker's own usage, unpriced only where its own went without",
			model: ledger.ModelDay{Model: "claude-opus-5-5", Upstream: 4, NoUsage: 1, Usage: usage(both), Askers: []ledger.AskerDay{
				{Asker: ledger.AskerSubagents, Upstream: 2, NoUsage: 1, Usage: usage(read)},
				{Asker: ledger.AskerConversations, Upstream: 2, Usage: usage(`{"cache_read_input_tokens":1000000,"output_tokens":1000}`)}}},
			want: []ledger.PricedAsker{
				{Asker: ledger.AskerSubagents, Tokens: reads, Worth: worth(0.2), Unpriced: []string{"no_usage"}},
				{Asker: ledger.AskerConversations, Tokens: quota.Tokens{CacheRead: 1000000, Output: 1000}, Worth: worth(0.22)}},
		},
		{
			name: "in the US, each a tenth more",
			model: ledger.ModelDay{Model: "claude-opus-5-5", InferenceGeo: "us", Upstream: 1, Usage: usage(read),
				Askers: []ledger.AskerDay{{Asker: ledger.AskerCompactions, Upstream: 1, Usage: usage(read)}}},
			want: []ledger.PricedAsker{{Asker: ledger.AskerCompactions, Tokens: reads, Worth: worth(0.22)}},
		},
		{
			name: "a model the table doesn't know, none of it priced",
			model: ledger.ModelDay{Model: "claude-opus-9", Upstream: 1, Usage: usage(read),
				Askers: []ledger.AskerDay{{Asker: ledger.AskerSideRequests, Upstream: 1, Usage: usage(read)}}},
			want: []ledger.PricedAsker{{Asker: ledger.AskerSideRequests, Tokens: reads, Unpriced: []string{"claude-opus-9"}}},
		},
		{
			name:  "a day that never kept its askers, all of it an unknown one's",
			model: ledger.ModelDay{Model: "claude-opus-5-5", Upstream: 2, NoUsage: 1, Usage: usage(read)},
			want:  []ledger.PricedAsker{{Asker: ledger.AskerUnknown, Tokens: reads, Worth: worth(0.2), Unpriced: []string{"no_usage"}}},
		},
		{name: "a day of nothing sent on, no asker's", model: ledger.ModelDay{Model: "claude-opus-5-5", Unsent: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pricedOn(tt.model, today); !reflect.DeepEqual(got.ByAsker, tt.want) {
				t.Errorf("the model's askers are\n%s\nwant\n%s", askersSaid(got.ByAsker), askersSaid(tt.want))
			}
		})
	}
}

func askersSaid(askers []ledger.PricedAsker) string {
	var b strings.Builder
	for _, a := range askers {
		worth := "none"
		if a.Worth != nil {
			worth = a.Worth.Cents()
		}
		fmt.Fprintf(&b, "%s: %+v, worth %s, unpriced %q\n", a.Asker, a.Tokens, worth, a.Unpriced)
	}
	return b.String()
}

func TestARequestIsPricedAtTheDayAskedFor(t *testing.T) {
	// Its output price falls the day after the request.
	changed := ledger.Table{AsOf: today, Models: []ledger.Model{{IDs: []string{"claude-test-1"}, Prices: []ledger.Prices{
		{From: "2026-09-01", Output: dollars(20e-6)},
		{From: "2026-10-06", Output: dollars(15e-6)},
	}}}}
	line := ledger.Line{At: on(0, 9, 0), Model: "claude-test-1", Usage: usage(`{"output_tokens":1000}`)}
	tests := []struct {
		name string
		date string
		want ledger.Picodollars
	}{
		{name: "its own day, before the change", date: date, want: dollars(1000 * 20e-6)},
		{name: "today's, since the change", date: today, want: dollars(1000 * 15e-6)},
		{name: "the day the change took effect", date: "2026-10-06", want: dollars(1000 * 15e-6)},
		{name: "a day before the model's first prices, at those", date: "2026-08-01", want: dollars(1000 * 20e-6)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := changed.Request(&line, tt.date); !ok || got.Cost != tt.want {
				t.Errorf("Request() at %s = %+v, %v, want %v", tt.date, got, ok, tt.want)
			}
		})
	}
}

func TestUSOnlyInferenceCostsATenthMoreOnTheModelsThatOfferIt(t *testing.T) {
	tokens := `{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_creation":{"ephemeral_5m_input_tokens":1000,"ephemeral_1h_input_tokens":1000},` +
		`"cache_read_input_tokens":10000,"output_tokens":500,"server_tool_use":{"web_search_requests":2}}`
	// For the usage's tokens, without the web searches.
	opusTokens := 1000*4e-6 + 1000*5e-6 + 1000*8e-6 + 10000*0.2e-6 + 500*20e-6
	haikuTokens := 1000*0.1e-6 + 1000*0.125e-6 + 1000*0.2e-6 + 10000*0.01e-6 + 500*0.5e-6
	searches := 0.02
	tests := []struct {
		name   string
		model  string
		geo    string
		want   ledger.Picodollars
		priced bool
	}{
		{name: "asked for nowhere", model: "claude-opus-5-5", want: dollars(opusTokens + searches), priced: true},
		{name: "asked for globally", model: "claude-opus-5-5", geo: "global", want: dollars(opusTokens + searches), priced: true},
		{name: "asked for in the US, each token a tenth more, the searches as they were", model: "claude-opus-5-5", geo: "us",
			want: dollars(opusTokens*1.1 + searches), priced: true},
		{name: "asked for nowhere on Claude Haiku 5.5", model: "claude-haiku-5-5", want: dollars(haikuTokens + searches), priced: true},
		{name: "asked for in the US on Claude Haiku 5.5, each token a tenth more", model: "claude-haiku-5-5", geo: "us",
			want: dollars(haikuTokens*1.1 + searches), priced: true},
		{name: "asked for in the US on a model that doesn't offer it", model: "claude-haiku-4-5", geo: "us"},
		{name: "asked for in a geo the table doesn't know", model: "claude-opus-5-5", geo: "eu"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ledger.Pricing.Worth(tt.model, tt.geo, json.RawMessage(tokens), today)
			if ok != tt.priced || got.Cost != tt.want {
				t.Errorf("Worth() = %+v, %v, want %v, %v", got, ok, tt.want, tt.priced)
			}
		})
	}
}

func TestALongRequestIsPricedAtTheStandardRates(t *testing.T) {
	// 900,000 tokens of input. Neither rate for a long prompt is in the table: the 1M-token beta's
	// on Claude Sonnet 4.5, retired before the ledger began, nor Claude Haiku 5.5's.
	for _, model := range []string{"claude-sonnet-4-5", "claude-sonnet-4-6", "claude-opus-5-5", "claude-haiku-5-5"} {
		t.Run(model, func(t *testing.T) {
			long := ledger.Line{At: on(0, 9, 0), Model: model, Betas: []string{"context-1m-2025-08-07"},
				Usage: usage(`{"input_tokens":900000,"output_tokens":1000}`)}
			short := ledger.Line{At: on(0, 9, 0), Model: model, Usage: usage(`{"input_tokens":9000,"output_tokens":10}`)}
			longWorth, longOK := ledger.Pricing.Request(&long, today)
			shortWorth, shortOK := ledger.Pricing.Request(&short, today)
			if !longOK || !shortOK || longWorth.Cost != 100*shortWorth.Cost {
				t.Errorf("the long request is worth %v, the short %v, want the long a hundred times the short, at the same rates", longWorth.Cost, shortWorth.Cost)
			}
		})
	}
}

func TestAModelTheTableDoesntKnowIsUnpricedNeverFree(t *testing.T) {
	for _, model := range []string{"claude-opus-9", "", "claude-opus-5-5-20270101"} {
		if got, ok := ledger.Pricing.Worth(model, "", json.RawMessage(`{"input_tokens":12}`), today); ok {
			t.Errorf("Worth() of %q = %+v, want it unpriced", model, got)
		}
	}
}

func TestWhatThePricesCantPriceIsLeftUnpricedNotGuessed(t *testing.T) {
	tests := []struct {
		name         string
		usage        string
		want         ledger.Picodollars
		wantUnpriced []string
	}{
		{
			name:         "a server tool's requests the table doesn't know",
			usage:        `{"input_tokens":12,"server_tool_use":{"web_search_requests":1,"code_execution_requests":2,"web_fetch_requests":1}}`,
			want:         dollars(12*4e-6 + 0.01),
			wantUnpriced: []string{"server_tool_use.code_execution_requests"},
		},
		{
			name:         "writes to the cache it doesn't say the lasts of",
			usage:        `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`,
			want:         dollars(3000 * 8e-6),
			wantUnpriced: []string{"cache_creation_input_tokens"},
		},
		{
			name:         "writes to the cache of a last the table doesn't know",
			usage:        `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_1h_input_tokens":3000,"ephemeral_1d_input_tokens":120}}`,
			want:         dollars(3000 * 8e-6),
			wantUnpriced: []string{"cache_creation.ephemeral_1d_input_tokens"},
		},
		{
			name: "another model's turns, as an advisor's, which the API charges at that model's prices",
			usage: `{"input_tokens":12,"iterations":[{"type":"message","input_tokens":12},` +
				`{"type":"advisor_message","model":"claude-opus-5","input_tokens":823,"output_tokens":1612,"cache_read_input_tokens":0}]}`,
			want:         dollars(12 * 4e-6),
			wantUnpriced: []string{"iterations.advisor_message.input_tokens", "iterations.advisor_message.output_tokens"},
		},
		{
			name:  "a count the table doesn't know, of none",
			usage: `{"input_tokens":12,"server_tool_use":{"code_execution_requests":0}}`,
			want:  dollars(12 * 4e-6),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := worthOf(t, ledger.Pricing, "claude-opus-5-5", "", tt.usage, today)
			if got.Cost != tt.want || !slices.Equal(got.Unpriced, tt.wantUnpriced) {
				t.Errorf("%s is worth %+v, want %v, with %q unpriced", tt.usage, got, tt.want, tt.wantUnpriced)
			}
		})
	}
}

func TestAnAmountIsShownToTheCentOrTheDollarAndGivenInDollarsExactly(t *testing.T) {
	tests := []struct {
		amount                  ledger.Picodollars
		cents, dollars, grouped string
		json                    string
	}{
		{amount: 0, cents: "$0.00", dollars: "$0", grouped: "$0", json: "0"},
		{amount: 1, cents: "$0.00", dollars: "$0", grouped: "$0", json: "0.000000000001"},
		{amount: dollars(0.004999), cents: "$0.00", dollars: "$0", grouped: "$0", json: "0.004999"},
		{amount: dollars(0.005), cents: "$0.01", dollars: "$0", grouped: "$0", json: "0.005"},
		{amount: dollars(46.153846), cents: "$46.15", dollars: "$46", grouped: "$46", json: "46.153846"},
		{amount: dollars(412.532118), cents: "$412.53", dollars: "$413", grouped: "$413", json: "412.532118"},
		{amount: dollars(12), cents: "$12.00", dollars: "$12", grouped: "$12", json: "12"},
		{amount: dollars(27479.5), cents: "$27479.50", dollars: "$27480", grouped: "$27,480", json: "27479.5"},
		{amount: -dollars(1.5), cents: "-$1.50", dollars: "-$2", grouped: "-$2", json: "-1.5"},
		{amount: -dollars(1234.4), cents: "-$1234.40", dollars: "-$1234", grouped: "-$1,234", json: "-1234.4"},
	}
	for _, tt := range tests {
		got, err := json.Marshal(tt.amount)
		if tt.amount.Cents() != tt.cents || tt.amount.Dollars() != tt.dollars || tt.amount.GroupedDollars() != tt.grouped || err != nil || string(got) != tt.json {
			t.Errorf("%d picodollars shows as %s, %s and %s and is given as %s (%v), want %s, %s, %s and %s",
				tt.amount, tt.amount.Cents(), tt.amount.Dollars(), tt.amount.GroupedDollars(), got, err, tt.cents, tt.dollars, tt.grouped, tt.json)
		}
	}
}

func TestAnAmountIsShownToTheCentItsThousandsSetApart(t *testing.T) {
	tests := []struct {
		amount ledger.Picodollars
		want   string
	}{
		{amount: 0, want: "$0.00"},
		{amount: dollars(412.532118), want: "$412.53"},
		{amount: dollars(3257.855), want: "$3,257.86"},
		{amount: dollars(27479.5), want: "$27,479.50"},
		{amount: -dollars(1234.4), want: "-$1,234.40"},
	}
	for _, tt := range tests {
		if got := tt.amount.GroupedCents(); got != tt.want {
			t.Errorf("%d picodollars shows as %s, want %s", tt.amount, got, tt.want)
		}
	}
}

func TestAnAmountToTheCentIsWhatCentsShows(t *testing.T) {
	tests := []struct {
		amount, want ledger.Picodollars
	}{
		{amount: 0, want: 0},
		{amount: 1, want: 0},
		{amount: dollars(0.004999), want: 0},
		{amount: dollars(0.005), want: dollars(0.01)},
		{amount: dollars(46.153846), want: dollars(46.15)},
		{amount: -dollars(0.005), want: -dollars(0.01)},
		{amount: -dollars(1.5), want: -dollars(1.5)},
	}
	for _, tt := range tests {
		if got := tt.amount.ToTheCent(); got != tt.want || got.Cents() != tt.amount.Cents() {
			t.Errorf("%d picodollars to the cent is %d, shown as %s; want %d, as %s", tt.amount, got, got.Cents(), tt.want, tt.amount.Cents())
		}
	}
}

func TestASumOrAProductPastWhatPicodollarsHoldIsReportedNeverWrapped(t *testing.T) {
	const most, least = ledger.Picodollars(math.MaxInt64), ledger.Picodollars(math.MinInt64)
	sums := []struct {
		a, b ledger.Picodollars
		fits bool
	}{
		{a: dollars(2), b: dollars(3), fits: true},
		{a: most - 1, b: 1, fits: true},
		{a: most, b: 1},
		{a: most / 2, b: most/2 + 2},
		{a: least + 1, b: -1, fits: true},
		{a: least, b: -1},
		{a: most, b: least, fits: true},
	}
	for _, tt := range sums {
		if got, fits := tt.a.Plus(tt.b); fits != tt.fits || fits && got != tt.a+tt.b {
			t.Errorf("%d.Plus(%d) = %d, %t; want fits %t", tt.a, tt.b, got, fits, tt.fits)
		}
	}
	products := []struct {
		p    ledger.Picodollars
		n    int64
		fits bool
	}{
		{p: dollars(4e-6), n: 1_000_000, fits: true},
		{p: most, n: 0, fits: true},
		{p: 0, n: math.MaxInt64, fits: true},
		{p: most, n: 1, fits: true},
		{p: most/2 + 1, n: 2},
		{p: dollars(4e-6), n: math.MaxInt64},
		{p: least, n: -1},
		{p: -1, n: math.MinInt64},
		{p: least, n: 1, fits: true},
	}
	for _, tt := range products {
		if got, fits := tt.p.Times(tt.n); fits != tt.fits || fits && got != tt.p*ledger.Picodollars(tt.n) {
			t.Errorf("%d.Times(%d) = %d, %t; want fits %t", tt.p, tt.n, got, fits, tt.fits)
		}
	}
}

func TestTheMostPicodollarsHoldIsShownToTheCentWithoutWrappingRound(t *testing.T) {
	const most = ledger.Picodollars(math.MaxInt64)
	if got, want := most.ToTheCent(), most/dollars(0.01)*dollars(0.01); got != want || got.Cents() != "$9223372.03" {
		t.Errorf("the most Picodollars hold, to the cent, is %d, shown as %s; want %d, the cent below, as $9223372.03", got, got.Cents(), want)
	}
	if got := most.GroupedDollars(); got != "$9,223,372" {
		t.Errorf("the most Picodollars hold, to the dollar, is %s; want $9,223,372", got)
	}
}

func TestAWorthPastWhatPicodollarsHoldIsUnpricedNeverWrapped(t *testing.T) {
	// 500 billion tokens at $20 a million are $10 million, past the $9.2 million Picodollars hold.
	const past = `{"input_tokens":10,"output_tokens":500000000000}`
	line := asked("1", on(0, 9, 0))
	line.Usage = usage(past)
	if got, ok := ledger.Pricing.Request(&line, today); ok {
		t.Errorf("Request() = %+v, priced; want it unpriced", got)
	}
	if got, ok := ledger.Pricing.Summed(&line, today); ok || got.Cost != 0 || !slices.Equal(got.Unpriced, []string{ledger.TooLarge}) {
		t.Errorf("Summed() = %+v, %t; want no cost, unpriced as %s", got, ok, ledger.TooLarge)
	}
	tests := []struct {
		name  string
		model ledger.ModelDay
		want  []string
	}{
		{name: "a model's day", model: ledger.ModelDay{Model: "claude-opus-5-5", Upstream: 1, Usage: usage(past)}, want: []string{ledger.TooLarge}},
		{name: "and what else it leaves unpriced", model: ledger.ModelDay{Model: "claude-opus-5-5", Upstream: 2, NoUsage: 1,
			Usage: usage(`{"output_tokens":500000000000,"server_tool_use":{"code_execution_requests":1}}`)},
			want: []string{"no_usage", "server_tool_use.code_execution_requests", ledger.TooLarge}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary := ledger.Summary{Version: 2, Day: date, Accounts: []ledger.AccountDay{{Account: "work", Models: []ledger.ModelDay{tt.model}}}}
			got := ledger.Pricing.Priced(summary, today).Accounts[0].Models[0]
			if got.Worth != nil || !slices.Equal(got.Unpriced, tt.want) {
				t.Errorf("the model's day is worth %v, unpriced %q; want no worth, unpriced %q", got.Worth, got.Unpriced, tt.want)
			}
		})
	}
}

func TestAMoveWhoseRewritePassesWhatPicodollarsHoldIsntPriced(t *testing.T) {
	line := asked("1", on(0, 9, 0))
	line.Usage = usage(`{"input_tokens":2000000000000,"output_tokens":1}`)
	if got, ok := ledger.Pricing.Rewrite(&line, ledger.LongCache, today); ok {
		t.Errorf("Rewrite() = %v, priced; want it unpriced: 2 trillion tokens at $8 a million are worth $16 million", got)
	}
}

func TestASummaryIsPricedModelByModel(t *testing.T) {
	summary := ledger.Summary{Version: 1, Day: date, Lines: 9, Accounts: []ledger.AccountDay{
		{Account: "work", Sessions: 2, Models: []ledger.ModelDay{
			{Model: "claude-opus-5-5", Upstream: 2, Sessions: 1, Usage: usage(`{"input_tokens":1000,"output_tokens":100}`)},
			{Model: "claude-opus-5-5", InferenceGeo: "us", Upstream: 1, Sessions: 1, Usage: usage(`{"input_tokens":1000,"output_tokens":100}`)},
			{Model: "claude-opus-9", Upstream: 1, Sessions: 1, Usage: usage(`{"input_tokens":1000}`)},
			{Model: "claude-haiku-4-5", Checks: 1, Usage: usage(`{"input_tokens":8,"output_tokens":1,"server_tool_use":{"code_execution_requests":1}}`)},
			{Model: "claude-sonnet-5-5", Upstream: 2, NoUsage: 1, Sessions: 1, Usage: usage(`{"input_tokens":1000,"output_tokens":100}`)},
			{Model: "claude-fable-5", Upstream: 1, NoUsage: 1, Sessions: 1},
		}},
		{Models: []ledger.ModelDay{{Unsent: 1, Sessions: 1}}, Sessions: 1},
	}}

	got, err := json.Marshal(ledger.Pricing.Priced(summary, today))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":1,"day":"2026-10-05","lines":9,"accounts":[` +
		`{"account":"work","sessions":2,"moved_on":0,"moved_off":0,"models":[` +
		`{"model":"claude-opus-5-5","upstream":2,"no_usage":0,"unsent":0,"checks":0,"counts":0,"sessions":1,"usage":{"input_tokens":1000,"output_tokens":100},"worth":0.006},` +
		`{"model":"claude-opus-5-5","inference_geo":"us","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,"sessions":1,` +
		`"usage":{"input_tokens":1000,"output_tokens":100},"worth":0.0066},` +
		`{"model":"claude-opus-9","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,"sessions":1,"usage":{"input_tokens":1000},"unpriced":["claude-opus-9"]},` +
		`{"model":"claude-haiku-4-5","upstream":0,"no_usage":0,"unsent":0,"checks":1,"counts":0,"sessions":0,` +
		`"usage":{"input_tokens":8,"output_tokens":1,"server_tool_use":{"code_execution_requests":1}},"worth":0.000013,"unpriced":["server_tool_use.code_execution_requests"]},` +
		`{"model":"claude-sonnet-5-5","upstream":2,"no_usage":1,"unsent":0,"checks":0,"counts":0,"sessions":1,"usage":{"input_tokens":1000,"output_tokens":100},` +
		`"worth":0.003,"unpriced":["no_usage"]},` +
		`{"model":"claude-fable-5","upstream":1,"no_usage":1,"unsent":0,"checks":0,"counts":0,"sessions":1,"worth":0,"unpriced":["no_usage"]}]},` +
		`{"sessions":1,"moved_on":0,"moved_off":0,"models":[{"upstream":0,"no_usage":0,"unsent":1,"checks":0,"counts":0,"sessions":1}]}]}`
	if string(got) != want {
		t.Errorf("the priced summary is\n%s\nwant\n%s: each model's worth beside it, none where the model is unpriced, and the requests that went "+
			"upstream without usage named unpriced, never free", got, want)
	}
}

func TestAnAccountsDayInEachPoolIsPricedAsTheWholeIsAndLabelledAsItsReaderNamesIt(t *testing.T) {
	spent := usage(`{"input_tokens":1000,"output_tokens":100}`)
	opus := func(upstream int) ledger.ModelDay {
		return ledger.ModelDay{Model: "claude-opus-5-5", Upstream: upstream, Sessions: 1, Usage: spent}
	}
	summary := ledger.Summary{Version: 8, Day: date, Lines: 2, Accounts: []ledger.AccountDay{{
		Account: "work", Sessions: 2, Models: []ledger.ModelDay{opus(2)},
		Pools: []ledger.PoolDay{{Pool: "b2n8", Sessions: 1, Models: []ledger.ModelDay{opus(1)}}, {Pool: "q7mt", Sessions: 1, Models: []ledger.ModelDay{opus(1)}}},
	}}}
	label := func(pool string) string { return map[string]string{"b2n8": "Default", "q7mt": "Acme"}[pool] }

	got, err := json.Marshal(ledger.Pricing.Priced(summary, today).Accounts[0].Named(label))
	if err != nil {
		t.Fatal(err)
	}
	model := `"model":"claude-opus-5-5","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,"sessions":1,"usage":{"input_tokens":1000,"output_tokens":100}`
	want := `{"account":"work","sessions":2,"moved_on":0,"moved_off":0,` +
		`"models":[{` + strings.Replace(model, `"upstream":1`, `"upstream":2`, 1) + `,"worth":0.006}],"pools":[` +
		`{"pool":"b2n8","sessions":1,"moved_on":0,"moved_off":0,"pool_label":"Default","models":[{` + model + `,"worth":0.006}]},` +
		`{"pool":"q7mt","sessions":1,"moved_on":0,"moved_off":0,"pool_label":"Acme","models":[{` + model + `,"worth":0.006}]}]}`
	if string(got) != want {
		t.Errorf("the account's day priced is\n%s\nwant\n%s", got, want)
	}
}

func TestAModelsDayTheTablePricesNoneOfNamesWhy(t *testing.T) {
	spent := usage(`{"input_tokens":1000}`)
	tests := []struct {
		name  string
		model ledger.ModelDay
		want  []string
	}{
		{name: "a model the table doesn't know, by its id", model: ledger.ModelDay{Model: "claude-opus-9", Upstream: 1, Usage: spent},
			want: []string{"claude-opus-9"}},
		{name: "a geo the table doesn't price a model it knows in, by the geo", model: ledger.ModelDay{Model: "claude-opus-5-5", InferenceGeo: "eu", Upstream: 1, Usage: spent},
			want: []string{"inference_geo:eu"}},
		{name: "requests that named no model", model: ledger.ModelDay{Upstream: 1, Usage: spent}, want: []string{"no_model"}},
		{name: "and requests that went upstream without usage", model: ledger.ModelDay{Model: "claude-opus-9", Upstream: 1, NoUsage: 1},
			want: []string{"claude-opus-9", "no_usage"}},
		{name: "none where they spent nothing, their worth none", model: ledger.ModelDay{Model: "claude-opus-9", Unsent: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary := ledger.Summary{Version: 2, Day: date, Accounts: []ledger.AccountDay{{Account: "work", Models: []ledger.ModelDay{tt.model}}}}
			got := ledger.Pricing.Priced(summary, today).Accounts[0].Models[0]
			if got.Worth != nil || !slices.Equal(got.Unpriced, tt.want) {
				t.Errorf("the model's day is worth %v, unpriced %q, want no worth, unpriced %q", got.Worth, got.Unpriced, tt.want)
			}
		})
	}
}

func TestARequestThatWentUpstreamWithoutUsageIsUnpricedNeverFree(t *testing.T) {
	answered := asked("1", on(0, 9, 0))
	tests := []struct {
		name string
		edit func(l *ledger.Line)
		want ledger.Worth
	}{
		{name: "one whose answer gave its usage", edit: func(*ledger.Line) {}, want: ledger.Worth{Cost: dollars(10*4e-6 + 20*20e-6)}},
		{name: "one cut short", edit: func(l *ledger.Line) { l.Usage, l.CutOff = nil, true }, want: ledger.Worth{Unpriced: []string{"no_usage"}}},
		{name: "one the API answered with an error", edit: func(l *ledger.Line) { l.Usage, l.Status = nil, 529 }, want: ledger.Worth{Unpriced: []string{"no_usage"}}},
		{name: "a line of no kind cut short, as the summary tallies it upstream", edit: func(l *ledger.Line) { l.Usage, l.Kind, l.CutOff = nil, "", true },
			want: ledger.Worth{Unpriced: []string{"no_usage"}}},
		{name: "a kind a later router adds, cut short", edit: func(l *ledger.Line) { l.Usage, l.Kind, l.CutOff = nil, "batch", true },
			want: ledger.Worth{Unpriced: []string{"no_usage"}}},
		{name: "one the router answered itself", edit: func(l *ledger.Line) { l.Usage, l.Attempts, l.Status = nil, 0, 429 }},
		{name: "a count of tokens, which spends nothing", edit: func(l *ledger.Line) { l.Usage, l.Kind = nil, ledger.KindCount }},
		{name: "the client's quota check", edit: func(l *ledger.Line) { l.Usage, l.Kind = nil, ledger.KindCheck }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := answered
			tt.edit(&line)
			if got, ok := ledger.Pricing.Request(&line, today); !ok || got.Cost != tt.want.Cost || !slices.Equal(got.Unpriced, tt.want.Unpriced) {
				t.Errorf("Request() = %+v, %v, want %+v", got, ok, tt.want)
			}
		})
	}
}

func TestAQuotaCheckIsWorthNothingWhateverItSpent(t *testing.T) {
	tests := []struct {
		name string
		edit func(l *ledger.Line)
	}{
		{name: "of a model the table prices", edit: func(*ledger.Line) {}},
		{name: "of a model the table doesn't know", edit: func(l *ledger.Line) { l.Model = "claude-opus-9" }},
		{name: "in a geo the table doesn't price its model in", edit: func(l *ledger.Line) { l.Model, l.Shape.InferenceGeo = "claude-haiku-4-5", "us" }},
		{name: "without usage", edit: func(l *ledger.Line) { l.Usage, l.CutOff = nil, true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check := asked("1", on(0, 9, 0))
			check.Kind = ledger.KindCheck
			tt.edit(&check)
			if got, _ := ledger.Pricing.Request(&check, today); got.Cost != 0 || len(got.Unpriced) > 0 {
				t.Errorf("Request() = %+v, want nothing: a check isn't work done for the session", got)
			}
			if got, _ := ledger.Pricing.Summed(&check, today); got.Cost != 0 || len(got.Unpriced) > 0 {
				t.Errorf("Summed() = %+v, want nothing added, nor named unpriced", got)
			}
		})
	}
}

func TestAMovesCostIsItsRequestsCacheWriteAlone(t *testing.T) {
	// What a move's cost leaves out.
	const rest = `"input_tokens":12,"cache_read_input_tokens":182340,"output_tokens":845,"server_tool_use":{"web_search_requests":1,"code_execution_requests":1}`
	tests := []struct {
		name  string
		edit  func(l *ledger.Line)
		usage string
		want  ledger.Worth
	}{
		{name: "writes for five minutes, at the price of one", usage: `{` + rest + `,"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":3120}}`,
			want: ledger.Worth{Cost: dollars(3120 * 5e-6)}},
		{name: "writes for an hour, at the price of one", usage: `{` + rest + `,"cache_creation_input_tokens":182000,"cache_creation":{"ephemeral_1h_input_tokens":182000}}`,
			want: ledger.Worth{Cost: dollars(182000 * 8e-6)}},
		{name: "writes for each, each at its own", usage: `{` + rest + `,"cache_creation_input_tokens":3120,` +
			`"cache_creation":{"ephemeral_5m_input_tokens":120,"ephemeral_1h_input_tokens":3000}}`,
			want: ledger.Worth{Cost: dollars(120*5e-6 + 3000*8e-6)}},
		{name: "writes it doesn't say the lasts of, unpriced", usage: `{` + rest + `,"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`,
			want: ledger.Worth{Cost: dollars(3000 * 8e-6), Unpriced: []string{"cache_creation_input_tokens"}}},
		{name: "writes it doesn't break down at all, unpriced", usage: `{` + rest + `,"cache_creation_input_tokens":3120}`,
			want: ledger.Worth{Unpriced: []string{"cache_creation_input_tokens"}}},
		{name: "writes of a last the table doesn't know, unpriced", usage: `{` + rest + `,"cache_creation_input_tokens":3120,` +
			`"cache_creation":{"ephemeral_1h_input_tokens":3000,"ephemeral_1d_input_tokens":120}}`,
			want: ledger.Worth{Cost: dollars(3000 * 8e-6), Unpriced: []string{"cache_creation.ephemeral_1d_input_tokens"}}},
		{name: "no writes, nothing", usage: `{` + rest + `}`},
		{name: "writes in the US, a tenth more", edit: func(l *ledger.Line) { l.Shape.InferenceGeo = "us" },
			usage: `{` + rest + `,"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`,
			want:  ledger.Worth{Cost: dollars(3000 * 8e-6 * 1.1)}},
		{name: "an answer without usage, unpriced, never free", edit: func(l *ledger.Line) { l.CutOff = true },
			want: ledger.Worth{Unpriced: []string{"no_usage"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := asked("1", on(0, 9, 0))
			line.Usage = usage(tt.usage)
			if tt.edit != nil {
				tt.edit(&line)
			}
			if got, ok := ledger.Pricing.CacheWrite(&line, today); !ok || got.Cost != tt.want.Cost || !slices.Equal(got.Unpriced, tt.want.Unpriced) {
				t.Errorf("CacheWrite() of %s = %+v, %v, want %+v", tt.usage, got, ok, tt.want)
			}
		})
	}
}

func TestAMovesCostIsUnpricedWhereItsRequestIs(t *testing.T) {
	write := usage(`{"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`)
	for _, line := range []ledger.Line{
		{Model: "claude-opus-9", Kind: ledger.KindMessage, Attempts: 1, Usage: write},
		{Model: "claude-haiku-4-5", Kind: ledger.KindMessage, Attempts: 1, Usage: write, Shape: ledger.Shape{InferenceGeo: "us"}},
	} {
		if got, ok := ledger.Pricing.CacheWrite(&line, today); ok {
			t.Errorf("CacheWrite() of %s in %q = %+v, want it unpriced, as its request is", line.Model, line.Shape.InferenceGeo, got)
		}
	}
}

func TestASumOfRequestsNamesWhatItCantPrice(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(l *ledger.Line)
		want   ledger.Worth
		priced bool
	}{
		{name: "one the table prices, at its worth", edit: func(*ledger.Line) {}, want: ledger.Worth{Cost: dollars(10*4e-6 + 20*20e-6)}, priced: true},
		{name: "one the table prices, but without usage", edit: func(l *ledger.Line) { l.Usage, l.CutOff = nil, true },
			want: ledger.Worth{Unpriced: []string{"no_usage"}}, priced: true},
		{name: "one of a model the table doesn't know, by its id", edit: func(l *ledger.Line) {
			l.Model = "claude-opus-9"
			l.Usage = usage(`{"input_tokens":10,"cache_read_input_tokens":0,"output_tokens":20,"output_tokens_details":{"thinking_tokens":5},` +
				`"server_tool_use":{"web_fetch_requests":1,"web_search_requests":1}}`)
		}, want: ledger.Worth{Unpriced: []string{"claude-opus-9"}}},
		{name: "one of a model the table doesn't know, without usage", edit: func(l *ledger.Line) { l.Model, l.Usage = "claude-opus-9", nil },
			want: ledger.Worth{Unpriced: []string{"claude-opus-9", "no_usage"}}},
		{name: "one of a model the table doesn't know whose usage costs nothing, none", edit: func(l *ledger.Line) {
			l.Model, l.Usage = "claude-opus-9", usage(`{"input_tokens":0,"server_tool_use":{"web_fetch_requests":1}}`)
		}},
		{name: "one of a model the table doesn't know, the router answered itself", edit: func(l *ledger.Line) {
			l.Model, l.Usage, l.Attempts, l.Status = "claude-opus-9", nil, 0, 429
		}},
		{name: "one in a geo the table doesn't price its model in, by the geo", edit: func(l *ledger.Line) { l.Model, l.Shape.InferenceGeo = "claude-haiku-4-5", "us" },
			want: ledger.Worth{Unpriced: []string{"inference_geo:us"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := asked("1", on(0, 9, 0))
			tt.edit(&line)
			got, priced := ledger.Pricing.Summed(&line, today)
			if got.Cost != tt.want.Cost || !slices.Equal(got.Unpriced, tt.want.Unpriced) || priced != tt.priced {
				t.Errorf("Summed() = %+v, priced: %v, want %+v, priced: %v", got, priced, tt.want, tt.priced)
			}
		})
	}
}

func TestACachesWritesLastFiveMinutesOnlyWhereEachDoes(t *testing.T) {
	tests := []struct {
		usage string
		want  time.Duration
	}{
		{usage: `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":3120,"ephemeral_1h_input_tokens":0}}`, want: 5 * time.Minute},
		{usage: `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":3120}}`, want: time.Hour},
		{usage: `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":120,"ephemeral_1h_input_tokens":3000}}`, want: time.Hour},
		// Writes not broken down count as an hour's.
		{usage: `{"cache_creation_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":120}}`, want: time.Hour},
		{usage: `{"cache_creation":{"ephemeral_5m_input_tokens":120}}`, want: 5 * time.Minute},
		{usage: `{"cache_creation_input_tokens":3120}`, want: time.Hour},
		// These wrote nothing, so nothing is said of them.
		{usage: `{"cache_read_input_tokens":3120,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}`},
		{usage: `{"cache_read_input_tokens":3120,"cache_creation_input_tokens":0}`},
		{usage: ``},
	}
	for _, tt := range tests {
		if got, ok := (ledger.Reply{Usage: usage(tt.usage)}).CacheLife(); got != tt.want || ok != (tt.want != 0) {
			t.Errorf("CacheLife() of %s = %v, %v, want %v, as it wrote to the cache", tt.usage, got, ok, tt.want)
		}
	}
}

func TestAMoveWouldWriteTheWholePromptAgainAtTheCachesOwnPrice(t *testing.T) {
	// The prompt is 12 input, 182,340 read and 3,120 written. The output and the search are left
	// out.
	const prompt = `"input_tokens":12,"cache_read_input_tokens":182340,"output_tokens":845,"server_tool_use":{"web_search_requests":1},` +
		`"cache_creation_input_tokens":3120`
	const tokens = 12 + 182340 + 3120
	tests := []struct {
		name string
		geo  string
		life time.Duration
		want ledger.Picodollars
	}{
		{name: "writes for an hour, at the price of one", life: ledger.LongCache, want: dollars(tokens * 8e-6)},
		{name: "writes for five minutes, at the price of one", life: ledger.ShortCache, want: dollars(tokens * 5e-6)},
		{name: "in the US, a tenth more", geo: "us", life: ledger.LongCache, want: dollars(tokens * 8e-6 * 1.1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := asked("1", on(0, 9, 0))
			line.Usage, line.Shape.InferenceGeo = usage(`{`+prompt+`,"cache_creation":{"ephemeral_1h_input_tokens":3120}}`), tt.geo
			if got, ok := ledger.Pricing.Rewrite(&line, tt.life, today); !ok || got != tt.want {
				t.Errorf("Rewrite() for %v = %v, %v, want %v", tt.life, got, ok, tt.want)
			}
		})
	}
}

func TestAMoveWhosePromptIsntKnownIsntPriced(t *testing.T) {
	write := usage(`{"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`)
	for _, line := range []ledger.Line{
		{Model: "claude-opus-9", Kind: ledger.KindMessage, Attempts: 1, Usage: write},
		{Model: "claude-haiku-4-5", Kind: ledger.KindMessage, Attempts: 1, Usage: write, Shape: ledger.Shape{InferenceGeo: "us"}},
		{Model: "claude-opus-5-5", Kind: ledger.KindMessage, Attempts: 1, CutOff: true},
	} {
		if got, ok := ledger.Pricing.Rewrite(&line, ledger.LongCache, today); ok {
			t.Errorf("Rewrite() of %s in %q, usage %s, = %v, want it unpriced", line.Model, line.Shape.InferenceGeo, line.Usage, got)
		}
	}
}
