package views

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

type Month struct {
	Month    string `json:"month"`
	Requests int    `json:"requests"`
	Worth
	Against
	Limits   map[string]int `json:"limits,omitempty"`
	ByFamily []FamilyWorth  `json:"by_family,omitempty"`
}

func (m Month) LimitCount() int {
	return limitCount(m.Limits)
}

// A month costs its plans' prices whole, as of its first day, but for the one
// counting began part-way through. The month still running has no ratio.
func monthsOf(days []Day, p plans, v versions, from, today string) []Month {
	months := []Month{}
	for _, s := range spansOf(days, monthKey) {
		m := Month{Month: s.key}
		sums := familySums{}
		for _, d := range s.days {
			m.addDay(d)
			for _, f := range d.ByFamily {
				sums.add(f.Family, f.Worth)
			}
		}
		m.ByFamily = v.byFamily(sums)
		first, _ := dayfile.MonthStart(s.key)
		m.Against = p.against(accountWorths(s.days), pricedOver(s.key+"-01", first.AddDate(0, 1, -1).Format(time.DateOnly), from, aMonth))
		if strings.HasPrefix(today, s.key+"-") {
			m.Ratio = nil
		}
		months = append(months, m)
	}
	return months
}

func (m *Month) addDay(d Day) {
	for _, a := range d.Accounts {
		for _, l := range a.Limits {
			if m.Limits == nil {
				m.Limits = make(map[string]int)
			}
			m.Limits[l.Window]++
		}
		for _, model := range a.Models {
			m.Requests += model.Requests()
			m.addModel(model)
		}
	}
}

func monthKey(d Day) (string, bool) {
	return monthOf(d.Day)
}

func monthOf(date string) (string, bool) {
	day, ok := dayfile.Civil(date)
	return dayfile.MonthOf(day), ok
}
