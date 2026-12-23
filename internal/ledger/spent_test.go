package ledger_test

import (
	"encoding/json"
	"fmt"
	"math/big"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
)

const spentSeeds = 150

// They include a model with no US-only inference, one that launches on one of spentDates, and one
// only the config prices.
var spentModels = []struct{ model, geo string }{
	{model: opus}, {model: opus, geo: "us"}, {model: opus, geo: "eu"},
	{model: "claude-sonnet-5-5"}, {model: haiku, geo: "us"}, {model: "claude-haiku-5-5"},
	{model: "claude-opus-9"}, {model: "claude-opus-9", geo: "us"},
	{model: "claude-test-1"}, {model: "claude-test-1", geo: "us"},
	{model: ""},
}

// Before most models launched; the day the changing table's price falls; the day Claude Sonnet
// 5.5's cache reads fell and Claude Haiku 5.5 launched; and a day after.
var spentDates = []string{"2026-09-01", "2026-10-06", "2026-10-07", "2026-10-12"}

type spentTable struct {
	name  string
	table ledger.Table
}

// The carried table; it with prices from the config; one whose prices changed; and one that prices
// nothing.
func spentTables(t *testing.T) []spentTable {
	t.Helper()
	unknown := config.ModelPrices{Input: new(6.0), Output: new(30.0), CacheRead: new(0.6), CacheWrite5m: new(7.5), CacheWrite1h: new(12.0)}
	return []spentTable{
		{name: "the table switchboard carries", table: ledger.Pricing},
		{name: "the config's prices", table: overridden(t, ledger.Pricing, config.Prices{Models: map[string]config.ModelPrices{opus: {Input: new(3.3)}, "claude-opus-9": unknown}})},
		{name: "a table whose prices changed", table: changing},
		{name: "a table that prices nothing", table: ledger.Table{}},
	}
}

func spentLines(seed uint64) []ledger.Line {
	r := rand.New(rand.NewPCG(seed, seed))
	lines := make([]ledger.Line, r.IntN(41))
	for i := range lines {
		m := spentModels[r.IntN(len(spentModels))]
		lines[i] = spentLine(m.model, m.geo, spentUsage(r), spendKinds[r.IntN(len(spendKinds))].edit)
	}
	return lines
}

func spentUsage(r *rand.Rand) string {
	if r.IntN(5) == 0 {
		return spendUsages[r.IntN(len(spendUsages))].usage
	}
	drawn := func(names ...string) map[string]any {
		counts := make(map[string]any)
		for _, name := range names {
			if r.IntN(2) == 0 {
				counts[name] = spentCount(r)
			}
		}
		return counts
	}
	usage := drawn("input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens")
	for _, within := range []struct {
		name  string
		names []string
	}{
		{name: "cache_creation", names: []string{"ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens"}},
		{name: "server_tool_use", names: []string{"web_search_requests", "web_fetch_requests", "code_execution_requests"}},
		{name: "output_tokens_details", names: []string{"thinking_tokens"}},
	} {
		if counts := drawn(within.names...); len(counts) > 0 {
			usage[within.name] = counts
		}
	}
	// A map of counts always marshals.
	b, _ := json.Marshal(usage)
	return string(b)
}

// Mostly ordinary; now and then none, negative as a file edited by hand could hold, or trillions,
// which overflow Picodollars but not an int64.
func spentCount(r *rand.Rand) int64 {
	switch r.IntN(10) {
	case 0:
		return 0
	case 1:
		return -r.Int64N(1_000)
	case 2:
		return 1_000_000_000_000 + r.Int64N(1_000_000_000_000)
	}
	return r.Int64N(200_000)
}

func spentLine(model, geo, usage string, edit func(l *ledger.Line)) ledger.Line {
	l := spendLine(usage, edit)
	l.Model, l.Shape.InferenceGeo = model, geo
	return l
}

func answered(*ledger.Line)  {}
func checked(l *ledger.Line) { l.Kind = ledger.KindCheck }
func cutOff(l *ledger.Line)  { l.CutOff, l.Status = true, 0 }
func neverUp(l *ledger.Line) { l.Attempts, l.Status = 0, 429 }

func spentOfLines(lines []ledger.Line) ledger.Spent {
	var spent ledger.Spent
	for i := range lines {
		spent.Add(lines[i].Model, lines[i].Shape.InferenceGeo, ledger.SpendOf(&lines[i]))
	}
	return spent
}

// The reference: each request priced alone, summed with big.Int so nothing wraps round.
func requestsSummed(table ledger.Table, lines []ledger.Line, date string) (ledger.Worth, bool) {
	cost := new(big.Int)
	priced := false
	var unpriced []string
	for i := range lines {
		w, ok := table.Summed(&lines[i], date)
		if ok {
			cost.Add(cost, big.NewInt(int64(w.Cost)))
			priced = true
		}
		for _, name := range w.Unpriced {
			if !slices.Contains(unpriced, name) {
				unpriced = append(unpriced, name)
			}
		}
	}
	if slices.Contains(unpriced, ledger.TooLarge) || !cost.IsInt64() {
		priced, cost = false, new(big.Int)
		if !slices.Contains(unpriced, ledger.TooLarge) {
			unpriced = append(unpriced, ledger.TooLarge)
		}
	}
	slices.Sort(unpriced)
	return ledger.Worth{Cost: ledger.Picodollars(cost.Int64()), Unpriced: unpriced}, priced
}

func pricedOtherwise(tables []spentTable, spent ledger.Spent, lines []ledger.Line) []string {
	var problems []string
	for _, tt := range tables {
		for _, date := range spentDates {
			got, gotPriced := tt.table.SummedSpent(spent, date)
			if want, wantPriced := requestsSummed(tt.table, lines, date); !reflect.DeepEqual([]any{got, gotPriced}, []any{want, wantPriced}) {
				problems = append(problems, fmt.Sprintf("by %s on %s, SummedSpent(%s) = %+v, priced: %t; want %+v, priced: %t, as its %d requests each priced and summed",
					tt.name, date, spentJSON(spent), got, gotPriced, want, wantPriced, len(lines)))
			}
		}
	}
	return problems
}

func spentJSON(spent ledger.Spent) string {
	b, err := json.Marshal(spent)
	if err != nil {
		return fmt.Sprintf("(unwritten: %v)", err)
	}
	return string(b)
}

func TestASpentPricesAsItsRequestsEachPricedAndSummed(t *testing.T) {
	tables := spentTables(t)
	for seed := range uint64(spentSeeds) {
		lines := spentLines(seed)
		for _, problem := range pricedOtherwise(tables, spentOfLines(lines), lines) {
			t.Errorf("seed %d: %s", seed, problem)
		}
	}
}

func TestASpentPricesEachModelAndGeoAsItsRequestsDo(t *testing.T) {
	opusInput, opusOutput := dollars(4e-6), dollars(20e-6)
	used := `{"input_tokens":10,"output_tokens":20}`
	tests := []struct {
		name   string
		lines  []ledger.Line
		want   ledger.Worth
		priced bool
	}{
		{name: "none"},
		{name: "a request the table prices that spent nothing, priced at nothing", lines: []ledger.Line{spentLine(opus, "", "", neverUp)}, priced: true},
		{name: "a quota check, priced at nothing whatever it spent", lines: []ledger.Line{spentLine(opus, "", used, checked)}, priced: true},
		{name: "a quota check of a model the table doesn't know, none", lines: []ledger.Line{spentLine("claude-opus-9", "", used, checked)}},
		{name: "requests of a model, their counts summed", lines: []ledger.Line{spentLine(opus, "", used, answered), spentLine(opus, "", used, answered)},
			want: ledger.Worth{Cost: 2 * (10*opusInput + 20*opusOutput)}, priced: true},
		{name: "of two models, each at its own prices", lines: []ledger.Line{
			spentLine(opus, "", used, answered), spentLine("claude-sonnet-5-5", "", `{"cache_read_input_tokens":1000000}`, answered),
		}, want: ledger.Worth{Cost: 10*opusInput + 20*opusOutput + dollars(0.10)}, priced: true},
		{name: "in the US, a tenth more", lines: []ledger.Line{spentLine(opus, "us", used, answered)},
			want: ledger.Worth{Cost: (10*opusInput + 20*opusOutput) * 110 / 100}, priced: true},
		{name: "web searches at their price", lines: []ledger.Line{spentLine(opus, "", `{"server_tool_use":{"web_search_requests":2}}`, answered)},
			want: ledger.Worth{Cost: dollars(0.02)}, priced: true},
		{name: "one cut off, the rest priced, naming no_usage", lines: []ledger.Line{spentLine(opus, "", "", cutOff), spentLine(opus, "", used, answered)},
			want: ledger.Worth{Cost: 10*opusInput + 20*opusOutput, Unpriced: []string{"no_usage"}}, priced: true},
		{name: "a count the prices don't know, named once of two requests", lines: []ledger.Line{
			spentLine(opus, "", `{"output_tokens":5,"server_tool_use":{"code_execution_requests":1}}`, answered),
			spentLine(opus, "", `{"output_tokens":5,"server_tool_use":{"code_execution_requests":2}}`, answered),
		}, want: ledger.Worth{Cost: 10 * opusOutput, Unpriced: []string{"server_tool_use.code_execution_requests"}}, priced: true},
		{name: "a model the table doesn't know, by its id", lines: []ledger.Line{
			spentLine("claude-opus-9", "", used, answered), spentLine("claude-opus-9", "", "", neverUp),
		}, want: ledger.Worth{Unpriced: []string{"claude-opus-9"}}},
		{name: "a model the table doesn't know, one of its requests cut off", lines: []ledger.Line{
			spentLine("claude-opus-9", "", "", cutOff), spentLine("claude-opus-9", "", used, answered),
		}, want: ledger.Worth{Unpriced: []string{"claude-opus-9", "no_usage"}}},
		{name: "a model the table doesn't know whose requests spent nothing, none", lines: []ledger.Line{
			spentLine("claude-opus-9", "", `{"input_tokens":0,"server_tool_use":{"web_fetch_requests":1}}`, answered), spentLine("claude-opus-9", "", "", neverUp),
		}},
		{name: "a geo the table doesn't price its model in, by the geo", lines: []ledger.Line{spentLine(haiku, "us", used, answered)},
			want: ledger.Worth{Unpriced: []string{"inference_geo:us"}}},
		{name: "no model, by no_model", lines: []ledger.Line{spentLine("", "", used, answered)}, want: ledger.Worth{Unpriced: []string{"no_model"}}},
		{name: "priced and unpriced together", lines: []ledger.Line{
			spentLine(opus, "", used, answered), spentLine("claude-opus-9", "", used, answered), spentLine(haiku, "us", "", cutOff),
		}, want: ledger.Worth{Cost: 10*opusInput + 20*opusOutput, Unpriced: []string{"claude-opus-9", "inference_geo:us", "no_usage"}}, priced: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spent := spentOfLines(tt.lines)
			if got, priced := ledger.Pricing.SummedSpent(spent, today); !reflect.DeepEqual([]any{got, priced}, []any{tt.want, tt.priced}) {
				t.Errorf("SummedSpent(%s) = %+v, priced: %t; want %+v, priced: %t", spentJSON(spent), got, priced, tt.want, tt.priced)
			}
			if want, priced := requestsSummed(ledger.Pricing, tt.lines, today); !reflect.DeepEqual([]any{want, priced}, []any{tt.want, tt.priced}) {
				t.Errorf("each request priced and summed gives %+v, priced: %t; want %+v, priced: %t, as SummedSpent gives it", want, priced, tt.want, tt.priced)
			}
		})
	}
}

// At the config's most, $1,000,000 a million tokens, a token costs a dollar, so some 9 million
// reach the most Picodollars hold.
func TestASpentPricedPastWhatPicodollarsHoldReadsAsUnpriced(t *testing.T) {
	table := overridden(t, ledger.Pricing, config.Prices{Models: map[string]config.ModelPrices{opus: {Input: new(1_000_000.0)}}})
	tests := []struct {
		name     string
		requests []int64
	}{
		{name: "a request priced past it alone", requests: []int64{10_000_000}},
		{name: "two requests each priced within it, but not their sum", requests: []int64{5_000_000, 5_000_000}},
		{name: "one past it among others within it", requests: []int64{1_000, 10_000_000, 2_000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var lines []ledger.Line
			cost := new(big.Int)
			for _, input := range tt.requests {
				lines = append(lines, spentLine(opus, "", fmt.Sprintf(`{"input_tokens":%d}`, input), answered))
				cost.Add(cost, new(big.Int).Mul(big.NewInt(input), big.NewInt(int64(ledger.Dollar))))
			}
			if cost.IsInt64() {
				t.Fatalf("the requests cost %s, within what Picodollars hold; want a case past it", cost)
			}
			want := ledger.Worth{Unpriced: []string{ledger.TooLarge}}
			spent := spentOfLines(lines)
			if got, priced := table.SummedSpent(spent, today); !reflect.DeepEqual(got, want) || priced {
				t.Errorf("SummedSpent(%s) = %+v, priced: %t; want %+v, unpriced", spentJSON(spent), got, priced, want)
			}
			if summed, priced := requestsSummed(table, lines, today); !reflect.DeepEqual(summed, want) || priced {
				t.Errorf("each request priced and summed gives %+v, priced: %t; want %+v, unpriced, as SummedSpent gives it", summed, priced, want)
			}
		})
	}
}

func TestASpentTakesItsRequestsInAnyOrderAlike(t *testing.T) {
	for seed := range uint64(spentSeeds) {
		lines := spentLines(seed)
		shuffled := slices.Clone(lines)
		rand.New(rand.NewPCG(seed, seed+1)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if got, want := spentOfLines(shuffled), spentOfLines(lines); !reflect.DeepEqual(got, want) {
			t.Errorf("seed %d: its requests taken in another order, the Spent holds %s; want %s", seed, spentJSON(got), spentJSON(want))
		}
	}
}

func TestACopyOfASpentIsItsOwn(t *testing.T) {
	for seed := range uint64(spentSeeds) {
		lines := spentLines(seed)
		var spent ledger.Spent
		copies := make([]ledger.Spent, len(lines))
		for i := range lines {
			copies[i] = spent
			spent.Add(lines[i].Model, lines[i].Shape.InferenceGeo, ledger.SpendOf(&lines[i]))
		}
		for i, copied := range copies {
			if want := spentOfLines(lines[:i]); !reflect.DeepEqual(copied, want) {
				t.Errorf("seed %d: copied after %d requests, then %d more taken in by what it was copied of, it holds %s; want %s, as of the %d",
					seed, i, len(lines)-i, spentJSON(copied), spentJSON(want), i)
			}
		}
	}
}
