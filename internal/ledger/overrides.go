package ledger

import (
	"maps"
	"slices"

	"github.com/leeovery/switchboard/internal/config"
)

// It leaves t as it is. The config's prices apply to every day alike. A model the table doesn't
// know needs every token price: the ids it passes over for want of one are returned, for the caller
// to tell of.
func (t Table) With(prices config.Prices) (Table, []string) {
	t.Models, t.Plans = slices.Clone(t.Models), slices.Clone(t.Plans)
	var passed []string
	for _, id := range slices.Sorted(maps.Keys(prices.Models)) {
		if !t.priceModel(id, prices.Models[id]) {
			passed = append(passed, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(prices.Plans)) {
		t.pricePlan(id, inDollars(prices.Plans[id]))
	}
	return t, passed
}

// It prices all the model's ids.
func (t *Table) priceModel(id string, given config.ModelPrices) bool {
	switch i := slices.IndexFunc(t.Models, func(m Model) bool { return slices.Contains(m.IDs, id) }); {
	case i < 0 && !given.Complete():
		return false
	case given == (config.ModelPrices{}):
	case i >= 0:
		m := &t.Models[i]
		m.Prices = slices.Clone(m.Prices)
		for j := range m.Prices {
			m.Prices[j] = m.Prices[j].with(given)
		}
		t.Overridden = true
	default:
		t.Models = append(t.Models, Model{IDs: []string{id}, Prices: []Prices{Prices{WebSearch: perThousand(webSearch), USOnlyPercent: globalOnly}.with(given)}})
		t.Overridden = true
	}
	return true
}

func (t *Table) pricePlan(id string, monthly Picodollars) {
	i := slices.IndexFunc(t.Plans, func(p Plan) bool { return p.ID == id })
	if i < 0 {
		return
	}
	t.Plans[i].Prices = []PlanPrice{{Monthly: monthly}}
	t.Overridden = true
}

func (p Prices) with(given config.ModelPrices) Prices {
	for _, set := range []struct {
		price *Picodollars
		given *float64
	}{
		{&p.Input, given.Input}, {&p.Output, given.Output}, {&p.CacheRead, given.CacheRead},
		{&p.CacheWrite5m, given.CacheWrite5m}, {&p.CacheWrite1h, given.CacheWrite1h},
	} {
		if set.given != nil {
			*set.price = perMTok(*set.given)
		}
	}
	return p
}
