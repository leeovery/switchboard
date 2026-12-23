package ledger

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
)

// Millionths of a millionth of a dollar: every price is whole cents a million tokens, so a token's
// is a whole number, US-only inference's tenth more too, and a worth is exact.
type Picodollars int64

// Dollars a million tokens.
func perMTok(dollars float64) Picodollars {
	return Picodollars(math.Round(dollars * 1e6))
}

// Dollars a thousand.
func perThousand(dollars float64) Picodollars {
	return Picodollars(math.Round(dollars * 1e9))
}

func inDollars(dollars float64) Picodollars {
	return Picodollars(math.Round(dollars * 1e12))
}

const (
	Dollar Picodollars = 1_000_000_000_000
	cent               = Dollar / 100
)

// Named among what a worth leaves unpriced if the sum passes what Picodollars hold, some $9.2
// million.
const TooLarge = "too_large"

// Every sum of worth must go through it: false means the sum overflowed.
func (p Picodollars) Plus(o Picodollars) (Picodollars, bool) {
	sum := p + o
	return sum, (sum >= p) == (o >= 0)
}

// false if it overflows. Dividing back misses only MinInt64 by -1.
func (p Picodollars) Times(n int64) (Picodollars, bool) {
	product := p * Picodollars(n)
	return product, n == 0 || product/Picodollars(n) == p && (n != -1 || p != math.MinInt64)
}

// As "$412.53".
func (p Picodollars) Cents() string {
	cents := p.wholeCents()
	return fmt.Sprintf("%s$%d.%02d", p.sign(), cents/100, cents%100)
}

// As "$3,257.86".
func (p Picodollars) GroupedCents() string {
	cents := p.wholeCents()
	return fmt.Sprintf("%s$%s.%02d", p.sign(), prose.Grouped(int(cents/100)), cents%100)
}

// A half cent rounds away from zero, but toward it if that would overflow.
func (p Picodollars) ToTheCent() Picodollars {
	rounded, fits := p.wholeCents().Times(int64(cent))
	if !fits {
		rounded = p.abs() / cent * cent
	}
	if p < 0 {
		return -rounded
	}
	return rounded
}

func (p Picodollars) wholeCents() Picodollars {
	return p.abs().nearest(cent)
}

// As "$413".
func (p Picodollars) Dollars() string {
	return fmt.Sprintf("%s$%d", p.sign(), p.wholeDollars())
}

// As "$27,480".
func (p Picodollars) GroupedDollars() string {
	return p.sign() + "$" + prose.Grouped(int(p.wholeDollars()))
}

func (p Picodollars) wholeDollars() Picodollars {
	return p.abs().nearest(Dollar)
}

// A half rounds up. It compares part with the rest of unit, as adding half a unit could overflow.
func (p Picodollars) nearest(unit Picodollars) Picodollars {
	whole, part := p/unit, p%unit
	if part >= unit-part {
		whole++
	}
	return whole
}

// In dollars, exactly, as 412.532118.
func (p Picodollars) MarshalJSON() ([]byte, error) {
	dollars := fmt.Sprintf("%s%d", p.sign(), p.abs()/Dollar)
	if part := p.abs() % Dollar; part > 0 {
		dollars += strings.TrimRight(fmt.Sprintf(".%012d", part), "0")
	}
	return []byte(dollars), nil
}

func (p Picodollars) abs() Picodollars {
	return max(p, -p)
}

func (p Picodollars) sign() string {
	if p < 0 {
		return "-"
	}
	return ""
}

type Prices struct {
	// A date, as 2026-09-22.
	From string
	// A token's prices.
	Input, CacheWrite5m, CacheWrite1h, CacheRead, Output Picodollars
	WebSearch                                            Picodollars
	// A percentage of a token's price, 0 if the model doesn't offer US-only inference.
	USOnlyPercent int64
}

// Prices are oldest first.
type Model struct {
	IDs    []string
	Prices []Prices
}

type Table struct {
	// The date the prices were read.
	AsOf     string
	Models   []Model
	Plans    []Plan
	Versions []Version
	// The config's prices stand in place of some of the table's.
	Overridden bool
}

// Unpriced are the paths of the counts Cost leaves out, as nothing prices them, and noUsage.
type Worth struct {
	Cost     Picodollars
	Unpriced []string
}

// Some requests went upstream but were answered without usage, so what they spent is unknown.
const noUsage = "no_usage"

// It reports false, never a cost of zero, if the table can't price the model or geo, or the cost
// overflows. geo is "" if the request asked for none.
func (t Table) Worth(model, geo string, usage json.RawMessage, date string) (Worth, bool) {
	return t.priced(model, geo, billOf(countsOf(usage)), false, date)
}

// Worth's cost by what it went on, and false where Worth is.
func (t Table) Costs(model, geo string, usage json.RawMessage, date string) (Costs, bool) {
	return t.costs(model, geo, billOf(countsOf(usage)), date)
}

func (t Table) costs(model, geo string, billed bill, date string) (Costs, bool) {
	prices, ok := t.pricesIn(model, geo, date)
	if !ok {
		return Costs{}, false
	}
	costs, _, fits := prices.costs(billed)
	return costs, fits
}

// Only tests reach it, the reference SummedSpend is held to.
func (t Table) Request(l *Line, date string) (Worth, bool) {
	return t.priced(l.Model, l.Shape.InferenceGeo, billOf(countsOf(l.worthUsage())), l.unmetered(), date)
}

// What a move cost: the request that moved its session wrote its context again on the new account.
func (t Table) CacheWrite(l *Line, date string) (Worth, bool) {
	return t.priced(l.Model, l.Shape.InferenceGeo, billOf(countsOf(l.Usage).only(cacheWrites, cacheTTLs)), l.unmetered(), date)
}

// Only tests call it, the reference SummedSpend is held to.
func (t Table) Summed(l *Line, date string) (Worth, bool) {
	held := countsOf(l.worthUsage())
	return t.summable(l.Model, l.Shape.InferenceGeo, billOf(held), held.costly(), l.unmetered(), date)
}

// What moving its session would cost, as the new account holds none of its cache. life is how long
// the writes would last.
func (t Table) Rewrite(l *Line, life time.Duration, date string) (Picodollars, bool) {
	tokens, metered := l.Tokens()
	return t.rewrite(l.Model, l.Shape.InferenceGeo, tokens, metered, life, date)
}

func (t Table) rewrite(model, geo string, tokens quota.Tokens, metered bool, life time.Duration, date string) (Picodollars, bool) {
	prices, priced := t.pricesIn(model, geo, date)
	if !metered || !priced {
		return 0, false
	}
	price := prices.CacheWrite1h
	if life == ShortCache {
		price = prices.CacheWrite5m
	}
	return price.Times(int64(tokens.Input + tokens.CacheRead + tokens.CacheWrite))
}

// The prompt cache's two lifetimes. Claude Code uses the hour's on a subscription.
const (
	ShortCache = 5 * time.Minute
	LongCache  = time.Hour
)

// false if it wrote nothing. Writes not broken down count as an hour's. Only tests call it, the
// reference Spend's CacheLife is held to.
func (r Reply) CacheLife() (time.Duration, bool) {
	held := countsOf(r.Usage)
	written, _ := held[cacheWrites].(int64)
	ttls, _ := held[cacheTTLs].(counts)
	short, _ := ttls[shortWrites].(int64)
	return cacheLife(written, held.total(cacheTTLs), short)
}

// brokenDown are the writes the usage gives a lifetime for, short those of five minutes.
func cacheLife(written, brokenDown, short int64) (time.Duration, bool) {
	switch written = max(written, brokenDown); {
	case written == 0:
		return 0, false
	case short == written:
		return ShortCache, true
	}
	return LongCache, true
}

func (t Table) priced(model, geo string, billed bill, unmetered bool, date string) (Worth, bool) {
	prices, ok := t.pricesIn(model, geo, date)
	if !ok {
		return Worth{}, false
	}
	return prices.worth(billed, unmetered)
}

// costly is whether the usage holds a count that costs anything, unmetered whether some requests
// gave none. If it isn't priced, the worth names why.
func (t Table) summable(model, geo string, billed bill, costly, unmetered bool, date string) (Worth, bool) {
	prices, ok := t.pricesIn(model, geo, date)
	if !ok {
		return Worth{Unpriced: t.wholly(model, geo, costly, unmetered, date)}, false
	}
	return prices.worth(billed, unmetered)
}

// wPriced and oPriced are whether the table priced any of each.
func (w Worth) and(wPriced bool, o Worth, oPriced bool) (Worth, bool) {
	sum, fits := Worth{Cost: w.Cost, Unpriced: withPaths(w.Unpriced, o.Unpriced)}, true
	if oPriced {
		sum.Cost, fits = w.Cost.Plus(o.Cost)
	}
	if !fits || slices.Contains(sum.Unpriced, TooLarge) {
		return sum.tooLarge(), false
	}
	return sum, wPriced || oPriced
}

func countsOf(usage json.RawMessage) counts {
	held := make(counts)
	held.add(usage)
	return held
}

func (c counts) only(names ...string) counts {
	kept := make(counts, len(names))
	for _, name := range names {
		if v, ok := c[name]; ok {
			kept[name] = v
		}
	}
	return kept
}

func (t Table) prices(model, date string) (Prices, bool) {
	i := slices.IndexFunc(t.Models, func(m Model) bool { return slices.Contains(m.IDs, model) })
	if i < 0 || len(t.Models[i].Prices) == 0 {
		return Prices{}, false
	}
	return inEffect(t.Models[i].Prices, date), true
}

func (t Table) pricesIn(model, geo, date string) (Prices, bool) {
	prices, ok := t.prices(model, date)
	if !ok {
		return Prices{}, false
	}
	return prices.in(geo)
}

// The prices, not the days they took effect.
func (t Table) SamePrices(model, a, b string) bool {
	onA, _ := t.prices(model, a)
	onB, _ := t.prices(model, b)
	onA.From, onB.From = "", ""
	return onA == onB
}

type dated interface {
	effective() string
}

func (p Prices) effective() string { return p.From }

// all is oldest first, and never empty. A day before the first price takes it.
func inEffect[P dated](all []P, date string) P {
	in := all[0]
	for _, p := range all[1:] {
		if p.effective() <= date {
			in = p
		}
	}
	return in
}

func (p Prices) in(geo string) (Prices, bool) {
	switch {
	case geo == "" || geo == "global":
		return p, true
	case geo == "us" && p.USOnlyPercent > 0:
		raise := func(price Picodollars) Picodollars { return price * Picodollars(p.USOnlyPercent) / 100 }
		p.Input, p.CacheWrite5m, p.CacheWrite1h = raise(p.Input), raise(p.CacheWrite5m), raise(p.CacheWrite1h)
		p.CacheRead, p.Output = raise(p.CacheRead), raise(p.Output)
		return p, true
	}
	return Prices{}, false
}

const (
	// Every write, which the counts within cacheTTLs break down by how long each lasts.
	cacheWrites = "cache_creation_input_tokens"
	cacheTTLs   = "cache_creation"
	shortWrites = "ephemeral_5m_input_tokens"
)

// Paths, or prefixes ending in a dot. Web fetches cost only their tokens. Thinking is part of the
// output, and iterations are already in the usage's own sums.
var uncharged = []string{"server_tool_use.web_fetch_requests", "output_tokens_details.", "iterations.message."}

// One of the counts a price charges for.
type charge int

const (
	chargeInput charge = iota
	chargeWrite5m
	chargeWrite1h
	chargeRead
	chargeOutput
	chargeWebSearch
	charges
)

func chargeOf(path string) (charge, bool) {
	switch path {
	case "input_tokens":
		return chargeInput, true
	case cacheTTLs + "." + shortWrites:
		return chargeWrite5m, true
	case cacheTTLs + ".ephemeral_1h_input_tokens":
		return chargeWrite1h, true
	case "cache_read_input_tokens":
		return chargeRead, true
	case "output_tokens":
		return chargeOutput, true
	case "server_tool_use.web_search_requests":
		return chargeWebSearch, true
	}
	return 0, false
}

func (p Prices) byCharge() [charges]Picodollars {
	return [charges]Picodollars{
		chargeInput: p.Input, chargeWrite5m: p.CacheWrite5m, chargeWrite1h: p.CacheWrite1h,
		chargeRead: p.CacheRead, chargeOutput: p.Output, chargeWebSearch: p.WebSearch,
	}
}

// charged is by charge. unpriced are the paths no price charges for, in order.
type bill struct {
	charged  [charges]int64
	unpriced []string
}

// The cache's writes are priced by how long they last. Any the usage doesn't break down are
// unpriced, as they may have lasted either.
func billOf(usage counts) bill {
	var b bill
	brokenDown := usage.total(cacheTTLs)
	usage.each("", func(path string, n int64) {
		switch c, charged := chargeOf(path); {
		case charged:
			b.charged[c] += n
		case n != 0 && !free(path) && (path != cacheWrites || n > brokenDown):
			b.unpriced = append(b.unpriced, path)
		}
	})
	slices.Sort(b.unpriced)
	return b
}

func (b bill) same(o bill) bool {
	return b.charged == o.charged && slices.Equal(b.unpriced, o.unpriced)
}

func (p Prices) worth(billed bill, unmetered bool) (Worth, bool) {
	w := Worth{Unpriced: slices.Clone(billed.unpriced)}
	if unmetered {
		w.Unpriced = append(w.Unpriced, noUsage)
		slices.Sort(w.Unpriced)
	}
	var fits bool
	if _, w.Cost, fits = p.costs(billed); !fits {
		return w.tooLarge(), false
	}
	return w, true
}

// A Worth's cost by what it went on. CacheWrite is of both lifetimes.
type Costs struct {
	Input, CacheWrite, CacheRead, Output, WebSearch Picodollars
}

// false if it overflows.
func (c Costs) Plus(o Costs) (Costs, bool) {
	for _, add := range []struct {
		to *Picodollars
		by Picodollars
	}{{&c.Input, o.Input}, {&c.CacheWrite, o.CacheWrite}, {&c.CacheRead, o.CacheRead}, {&c.Output, o.Output}, {&c.WebSearch, o.WebSearch}} {
		sum, fits := add.to.Plus(add.by)
		if !fits {
			return Costs{}, false
		}
		*add.to = sum
	}
	return c, true
}

// costs add up to sum. false if it overflows.
func (p Prices) costs(billed bill) (costs Costs, sum Picodollars, fits bool) {
	var by [charges]Picodollars
	for c, price := range p.byCharge() {
		if by[c], fits = price.Times(billed.charged[c]); fits {
			sum, fits = sum.Plus(by[c])
		}
		if !fits {
			return Costs{}, 0, false
		}
	}
	writes, fits := by[chargeWrite5m].Plus(by[chargeWrite1h])
	return Costs{
		Input: by[chargeInput], CacheWrite: writes, CacheRead: by[chargeRead], Output: by[chargeOutput], WebSearch: by[chargeWebSearch],
	}, sum, fits
}

func (w Worth) tooLarge() Worth {
	return Worth{Unpriced: withPaths(w.Unpriced, []string{TooLarge})}
}

func free(path string) bool {
	return slices.ContainsFunc(uncharged, func(within string) bool {
		return path == within || strings.HasSuffix(within, ".") && strings.HasPrefix(path, within)
	})
}

// A count's path is its name after those it's within, dots between.
func (c counts) each(prefix string, f func(path string, n int64)) {
	for name, v := range c {
		switch v := v.(type) {
		case int64:
			f(prefix+name, v)
		case counts:
			v.each(prefix+name+".", f)
		}
	}
}

func (c counts) total(name string) int64 {
	within, _ := c[name].(counts)
	var sum int64
	for _, v := range within {
		n, _ := v.(int64)
		sum += n
	}
	return sum
}

// Worked out as it's read, never written.
type Priced struct {
	Summary
	Accounts []PricedAccount `json:"accounts,omitempty"`
}

// PoolLabel is "" until Named sets it.
type PricedAccount struct {
	AccountDay
	PoolLabel string        `json:"pool_label,omitempty"`
	Models    []PricedModel `json:"models,omitempty"`
	Pools     []PricedPool  `json:"pools,omitempty"`
}

// PoolLabel is "" until Named sets it.
type PricedPool struct {
	PoolDay
	PoolLabel string        `json:"pool_label,omitempty"`
	Models    []PricedModel `json:"models,omitempty"`
}

func (a PricedAccount) Named(label func(pool string) string) PricedAccount {
	if a.Pool != "" {
		a.PoolLabel = label(a.Pool)
	}
	a.Pools = slices.Clone(a.Pools)
	for i, p := range a.Pools {
		a.Pools[i].PoolLabel = label(p.Pool)
	}
	return a
}

// Worth is nil if the model is unpriced. Unpriced says why, or which counts the worth leaves out.
// Costs is Worth by what it went on. ByAsker adds up to the model's tokens and worth, even if the
// day never kept its askers.
type PricedModel struct {
	ModelDay
	Worth    *Picodollars  `json:"worth,omitempty"`
	Unpriced []string      `json:"unpriced,omitempty"`
	Costs    Costs         `json:"-"`
	ByAsker  []PricedAsker `json:"-"`
}

// Worth and Unpriced are as PricedModel's.
type PricedAsker struct {
	Asker    Asker
	Tokens   quota.Tokens
	Worth    *Picodollars
	Unpriced []string
}

// inferenceGeo is a prefix, as in inference_geo:eu.
const (
	noModel      = "no_model"
	inferenceGeo = "inference_geo:"
)

func (t Table) Priced(s Summary, date string) Priced {
	priced := Priced{Summary: s}
	for _, a := range s.Accounts {
		account := PricedAccount{AccountDay: a, Models: t.pricedModels(a.Models, date)}
		for _, p := range a.Pools {
			account.Pools = append(account.Pools, PricedPool{PoolDay: p, Models: t.pricedModels(p.Models, date)})
		}
		priced.Accounts = append(priced.Accounts, account)
	}
	return priced
}

func (t Table) pricedModels(models []ModelDay, date string) []PricedModel {
	var priced []PricedModel
	for _, m := range models {
		model := PricedModel{ModelDay: m}
		model.Worth, model.Unpriced, model.Costs = t.pricedUsage(m, m.Usage, m.NoUsage > 0, date)
		for _, a := range m.byAsker() {
			asker := PricedAsker{Asker: a.Asker, Tokens: a.Tokens()}
			asker.Worth, asker.Unpriced, _ = t.pricedUsage(m, a.Usage, a.NoUsage > 0, date)
			model.ByAsker = append(model.ByAsker, asker)
		}
		priced = append(priced, model)
	}
	return priced
}

func (t Table) pricedUsage(m ModelDay, usage json.RawMessage, unmetered bool, date string) (*Picodollars, []string, Costs) {
	held := countsOf(usage)
	billed := billOf(held)
	w, ok := t.summable(m.Model, m.InferenceGeo, billed, held.costly(), unmetered, date)
	if !ok {
		return nil, w.Unpriced, Costs{}
	}
	costs, _ := t.costs(m.Model, m.InferenceGeo, billed, date)
	return &w.Cost, w.Unpriced, costs
}

// nil if they spent nothing: their worth is none, not unknown.
func (t Table) wholly(model, geo string, costly, unmetered bool, date string) []string {
	var named string
	_, known := t.prices(model, date)
	switch {
	case !costly && !unmetered:
		return nil
	case model == "":
		named = noModel
	case known:
		named = inferenceGeo + geo
	default:
		named = model
	}
	unpriced := []string{named}
	if unmetered {
		unpriced = append(unpriced, noUsage)
	}
	slices.Sort(unpriced)
	return unpriced
}

func (c counts) costly() bool {
	costly := false
	c.each("", func(path string, n int64) { costly = costly || n != 0 && !free(path) })
	return costly
}
