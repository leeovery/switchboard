package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

var Plans = []string{PlanPro, PlanMax, PlanUltra}

const (
	PlanPro   = "pro"
	PlanMax   = "max"
	PlanUltra = "ultra"
)

// Anthropic renamed these plans; configs may still give the old names.
var planAliases = map[string]string{"max5x": PlanMax, "max20x": PlanUltra}

func planNamed(plan string) string {
	if now, ok := planAliases[plan]; ok {
		return now
	}
	return plan
}

func isPlan(plan string) bool {
	return slices.Contains(Plans, planNamed(plan))
}

func planNames() string {
	last := len(Plans) - 1
	return strings.Join(Plans[:last], ", ") + " or " + Plans[last]
}

// In US dollars.
type Prices struct {
	// A month. The file may give an alias, which loading renames.
	Plans map[string]float64 `toml:"plans"`
	// By the model ids the API uses.
	Models map[string]ModelPrices `toml:"models"`
}

// Per million tokens; nil if the config leaves one out.
type ModelPrices struct {
	Input        *float64 `toml:"input"`
	Output       *float64 `toml:"output"`
	CacheRead    *float64 `toml:"cache_read"`
	CacheWrite5m *float64 `toml:"cache_write_5m"`
	CacheWrite1h *float64 `toml:"cache_write_1h"`
}

func (m ModelPrices) Complete() bool {
	return !slices.ContainsFunc(m.kinds(), func(k tokenPrice) bool { return k.price == nil })
}

type tokenPrice struct {
	kind  string
	price *float64
}

func (m ModelPrices) kinds() []tokenPrice {
	return []tokenPrice{
		{kind: "input", price: m.Input}, {kind: "output", price: m.Output}, {kind: "cache_read", price: m.CacheRead},
		{kind: "cache_write_5m", price: m.CacheWrite5m}, {kind: "cache_write_1h", price: m.CacheWrite1h},
	}
}

func checkPrices(p Prices) error {
	var errs []error
	for _, plan := range slices.Sorted(maps.Keys(p.Plans)) {
		key := planPriceKey(plan)
		if !isPlan(plan) {
			errs = append(errs, unknownKey(key))
			continue
		}
		errs = append(errs, checkPrice(key, p.Plans[plan], "the plan's price in US dollars a month"), checkPricedOnce(p, plan))
	}
	for _, model := range slices.Sorted(maps.Keys(p.Models)) {
		for _, k := range p.Models[model].kinds() {
			if k.price != nil {
				errs = append(errs, checkPrice(toml.Key{"prices", "models", model, k.kind}.String(), *k.price, "the price in US dollars a million tokens"))
			}
		}
	}
	return errors.Join(errs...)
}

func checkPricedOnce(p Prices, plan string) error {
	now := planNamed(plan)
	if _, both := p.Plans[now]; now == plan || !both {
		return nil
	}
	return fmt.Errorf("%s and %s price the same plan: give it one price, by %s", planPriceKey(plan), planPriceKey(now), planPriceKey(now))
}

func planPriceKey(plan string) string {
	return toml.Key{"prices", "plans", plan}.String()
}

func (p Prices) renamed() Prices {
	if p.Plans == nil {
		return p
	}
	plans := make(map[string]float64, len(p.Plans))
	for plan, price := range p.Plans {
		plans[planNamed(plan)] = price
	}
	p.Plans = plans
	return p
}

// Far past any real price, and small enough that each still fits an int64 in
// picodollars.
const priceMost = 1_000_000

func checkPrice(key string, price float64, of string) error {
	if price >= 0 && price <= priceMost {
		return nil
	}
	return wrongValue(key, strconv.FormatFloat(price, 'g', -1, 64), "must be a number from 0 to 1,000,000: "+of)
}
