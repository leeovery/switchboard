package ledger

import (
	"cmp"
	"slices"
)

type Plan struct {
	ID   string
	Name string
	// In Pro weeks, as Anthropic publishes each plan's weekly usage against Pro's.
	Size int64
	// Dollars a month, oldest first.
	Prices []PlanPrice
}

type PlanPrice struct {
	// A date, as 2025-04-09.
	From    string
	Monthly Picodollars
}

func (p PlanPrice) effective() string { return p.From }

func (t Table) Plan(id string) (Plan, bool) {
	i := slices.IndexFunc(t.Plans, func(p Plan) bool { return p.ID == id })
	if i < 0 || len(t.Plans[i].Prices) == 0 {
		return Plan{}, false
	}
	return t.Plans[i], true
}

// A plan the table doesn't know takes the usual size: the plan most accounts are on, the larger if
// two tie, and 1 if none is known.
func (t Table) Sizes(plans []string) (sizes []int64, usual int64) {
	sizes = make([]int64, len(plans))
	known := make(map[int64]int)
	for i, id := range plans {
		if plan, ok := t.Plan(id); ok {
			sizes[i] = plan.Size
			known[plan.Size]++
		}
	}
	usual = 1
	for size, n := range known {
		if n > known[usual] || n == known[usual] && size > usual {
			usual = size
		}
	}
	for i := range sizes {
		if sizes[i] == 0 {
			sizes[i] = usual
		}
	}
	return sizes, usual
}

// p must have a price, as those Table.Plan returns do. Most needs one too.
func (p Plan) Price(date string) Picodollars {
	return inEffect(p.Prices, date).Monthly
}

// The most it has cost on any day.
func (p Plan) Most() Picodollars {
	return slices.MaxFunc(p.Prices, func(a, b PlanPrice) int { return cmp.Compare(a.Monthly, b.Monthly) }).Monthly
}
