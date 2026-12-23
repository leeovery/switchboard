package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

type monthPart struct{ num, den int64 }

// A year of 365 days or 366 is 12 months.
var (
	aWeek       = monthPart{12, 52}
	aMonth      = monthPart{1, 1}
	twelveWeeks = monthPart{12 * 12, 52}
	aYear       = monthPart{12, 1}
)

func days(n int) monthPart {
	return monthPart{12 * int64(n), 365}
}

func daysOver(first, last time.Time) monthPart {
	return days(int(last.Sub(first)/(24*time.Hour)) + 1)
}

func prorate(monthly ledger.Picodollars, s monthPart) *ledger.Picodollars {
	whole, part := monthly/ledger.Picodollars(s.den), int64(monthly)%s.den
	wholes, fits := whole.Times(s.num)
	if !fits {
		return nil
	}
	return summedPrice(&wholes, new(ledger.Picodollars((part*s.num+s.den/2)/s.den)))
}

func summedPrice(a, b *ledger.Picodollars) *ledger.Picodollars {
	if a == nil || b == nil {
		return nil
	}
	sum, fits := a.Plus(*b)
	if !fits {
		return nil
	}
	return &sum
}

// Days that make one of the dial's periods are priced as it, to its end. Where
// two begin on one day, the shortest wins.
func askedPeriod(asked, today time.Time, weekStarts time.Weekday) (last time.Time, whole monthPart) {
	for _, l := range lengths {
		if asked.Equal(l.first(today, weekStarts)) {
			return l.last(today, weekStarts), l.share()
		}
	}
	return today, daysOver(asked, today)
}

type priced struct {
	share monthPart
	at    string
	none  bool
}

// A period counting began part-way through is priced by the day from then to
// its end. One wholly before it is priced none.
func pricedOver(first, last, from string, uncut monthPart) priced {
	start, startOK := dayfile.Civil(from)
	end, endOK := dayfile.Civil(last)
	switch {
	case from <= first || !startOK || !endOK:
		return priced{share: uncut, at: first}
	case end.Before(start):
		return priced{share: days(0), at: first, none: true}
	}
	return priced{share: daysOver(start, end), at: from}
}

func weekOf(day time.Time, starts time.Weekday) time.Time {
	return day.AddDate(0, 0, -int((7+day.Weekday()-starts)%7))
}

// Cost and Ratio are nil where no plan is known or the figure overflows. Plans
// is zero for one account's own.
type Against struct {
	Cost  *ledger.Picodollars `json:"cost,omitempty"`
	Ratio *float64            `json:"against,omitempty"`
	Plans PlansKnown          `json:"plans,omitzero"`
}

type PlansKnown struct {
	Known int `json:"known"`
	Of    int `json:"of"`
}

func (k PlansKnown) Said() string {
	if short := k.SaidShort(); short != "" {
		return short + " known"
	}
	return ""
}

func (k PlansKnown) SaidShort() string {
	if k.Known == 0 || k.Known >= k.Of {
		return ""
	}
	return k.Words().String()
}

func (k PlansKnown) SaidCompact() string {
	if k.SaidShort() == "" {
		return ""
	}
	return prose.Grouped(k.Known) + "/" + prose.Grouped(k.Of)
}

func (k PlansKnown) Words() status.Words {
	switch {
	case k.Known == 0:
		return nil
	case k.Known < k.Of:
		return slices.Concat(status.Words{status.Figure(prose.Grouped(k.Known)), status.Plain(" of ")}, CountedWords(k.Of, "plan"))
	}
	return CountedWords(k.Known, "plan")
}

func against(cost *ledger.Picodollars, worth Worth) Against {
	if cost == nil {
		return Against{}
	}
	a := Against{Cost: cost}
	if *cost > 0 && !worth.tooLarge() {
		ratio := float64(worth.amount()) / float64(*cost)
		a.Ratio = &ratio
	}
	return a
}

type plans struct {
	accounts config.Accounts
	table    ledger.Table
}

func (p plans) of(account string) (ledger.Plan, bool) {
	for _, a := range p.accounts {
		if a.ID == account && a.Plan != "" {
			return p.table.Plan(a.Plan)
		}
	}
	return ledger.Plan{}, false
}

// The worth counted is only of the accounts whose plans are known.
func (p plans) against(worths map[string]Worth, pr priced) Against {
	cost := new(ledger.Picodollars)
	var worth Worth
	prices, counted := p.monthly(pr.price)
	for i, a := range p.accounts {
		if monthly := prices[i]; monthly != nil {
			cost = summedPrice(cost, prorate(*monthly, pr.share))
			worth.add(worths[a.ID])
		}
	}
	if counted.Known == 0 || pr.none {
		return Against{Plans: counted}
	}
	a := against(cost, worth)
	a.Plans = counted
	return a
}

// In the config's order, nil where a plan isn't known.
func (p plans) monthly(price func(ledger.Plan) ledger.Picodollars) ([]*ledger.Picodollars, PlansKnown) {
	prices := make([]*ledger.Picodollars, len(p.accounts))
	known := PlansKnown{Of: len(p.accounts)}
	for i, a := range p.accounts {
		if plan, ok := p.of(a.ID); ok {
			prices[i] = new(price(plan))
			known.Known++
		}
	}
	return prices, known
}

func pricesSummed(prices []*ledger.Picodollars) *ledger.Picodollars {
	known := slices.DeleteFunc(slices.Clone(prices), func(price *ledger.Picodollars) bool { return price == nil })
	if len(known) == 0 {
		return nil
	}
	sum := new(ledger.Picodollars)
	for _, price := range known {
		sum = summedPrice(sum, price)
	}
	return sum
}

func (pr priced) price(plan ledger.Plan) ledger.Picodollars {
	return plan.Price(pr.at)
}

// Of an unknown plan only the worth is given. All's price, cost and worth
// cover only the accounts whose plans are known.
type PlanCost struct {
	Account string `json:"account,omitempty"`
	status.AccountName
	All   bool                `json:"all,omitempty"`
	Plan  string              `json:"plan,omitempty"`
	Price *ledger.Picodollars `json:"price,omitempty"`
	Against
	Worth
}

func (p PlanCost) Monthly() string {
	if p.Price == nil {
		return ""
	}
	return PerMonth(*p.Price)
}

func PerMonth(price ledger.Picodollars) string {
	return price.GroupedDollars() + "/mo"
}

func PlansAtMost(accounts config.Accounts, table ledger.Table) []PlanCost {
	prices, known := plans{accounts: accounts, table: table}.monthly(ledger.Plan.Most)
	costs := make([]PlanCost, 0, len(accounts)+1)
	for i, a := range accounts {
		cost := PlanCost{Account: a.ID, AccountName: status.ConfiguredName(a)}
		if prices[i] != nil {
			cost.Plan, cost.Price = a.Plan, prices[i]
		}
		costs = append(costs, cost)
	}
	return append(costs, PlanCost{All: true, Price: pricesSummed(prices), Plans: known})
}

func plansOf(days []Day, p plans, pr priced) []PlanCost {
	worths := accountWorths(days)
	costs := make([]PlanCost, 0, len(p.accounts)+1)
	prices, _ := p.monthly(pr.price)
	all := PlanCost{All: true, Price: pricesSummed(prices), Against: p.against(worths, pr)}
	for i, a := range p.accounts {
		cost := PlanCost{Account: a.ID, AccountName: status.ConfiguredName(a), Worth: worths[a.ID]}
		if monthly := prices[i]; monthly != nil {
			cost.Plan, cost.Price = a.Plan, monthly
			if !pr.none {
				cost.Against = against(prorate(*monthly, pr.share), cost.Worth)
			}
			all.add(cost.Worth)
		}
		costs = append(costs, cost)
	}
	return append(costs, all)
}
