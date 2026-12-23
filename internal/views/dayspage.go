package views

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// DaysPage is Trends' MODELS BY DAY.
type DaysPage struct {
	Weeks   []string
	ToCome  int
	ByModel []DaysStrip
}

type DaysStrip struct {
	Of   string
	Days []StripDay
	// nil if none of it is priced.
	Share *float64
}

// Level is 0 to 4. Limit is set only in an account's strip.
type StripDay struct {
	Level int
	Limit bool
}

func (p DaysPage) Recorded() bool {
	return len(p.ByModel) > 0
}

type weekDays struct {
	first   time.Time
	days    []*Day
	through int
}

func weekDaysOf(days []Day, now time.Time, starts time.Weekday, n int, last time.Time) weekDays {
	today := dayfile.CivilOf(now)
	w := weekDays{first: weeksTo(last, starts, n), days: make([]*Day, 7*n)}
	w.through = min(w.index(today), len(w.days)-1)
	for i := range days {
		if day, ok := dayfile.Civil(days[i].Day); ok && !day.Before(w.first) && w.index(day) <= w.through {
			w.days[w.index(day)] = &days[i]
		}
	}
	return w
}

func (w weekDays) toCome() int {
	return len(w.days) - 1 - w.through
}

func (w weekDays) index(day time.Time) int {
	return int(day.Sub(w.first) / (24 * time.Hour))
}

func daysPageOf(in HistoryInput, days []Day) DaysPage {
	w := weekDaysOf(days, in.Now, in.WeekStarts, weeksShown, weekOf(dayfile.CivilOf(in.Now), in.WeekStarts))
	return DaysPage{
		Weeks:   weekDates(w.first, weeksShown),
		ToCome:  w.toCome(),
		ByModel: w.byFamily(versions{table: in.Prices, family: in.Family}),
	}
}

type familyDays struct {
	worth []Worth
	sum   Worth
	used  bool
}

func (f *familyDays) amounts() []ledger.Picodollars {
	amounts := make([]ledger.Picodollars, len(f.worth))
	for i, w := range f.worth {
		amounts[i] = w.amount()
	}
	return amounts
}

func (w weekDays) byFamily(v versions) []DaysStrip {
	families := make(map[string]*familyDays)
	for i, d := range w.days {
		if d == nil {
			continue
		}
		for _, a := range d.Accounts {
			for _, m := range a.Models {
				w.addModel(families, v, i, m)
			}
		}
	}
	names := slices.SortedFunc(maps.Keys(families), func(a, b string) int {
		return cmp.Or(cmp.Compare(v.familyRank(a), v.familyRank(b)), cmp.Compare(a, b))
	})
	names = slices.DeleteFunc(names, func(name string) bool { return !families[name].used })
	var total Worth
	var active []ledger.Picodollars
	amounts := make([][]ledger.Picodollars, len(names))
	for i, name := range names {
		total.add(families[name].sum)
		amounts[i] = families[name].amounts()
		active = appendActive(active, amounts[i])
	}
	cuts := quarterCuts(active)
	strips := make([]DaysStrip, len(names))
	for i, name := range names {
		strips[i] = DaysStrip{Of: name, Days: levelled(amounts[i], cuts), Share: shareOf(families[name].sum, total.amount())}
	}
	return strips
}

func (w weekDays) addModel(families map[string]*familyDays, v versions, i int, m ledger.PricedModel) {
	if m.Model == "" {
		return
	}
	name := v.familyOf(m.Model)
	f := families[name]
	if f == nil {
		f = &familyDays{worth: make([]Worth, len(w.days))}
		families[name] = f
	}
	f.worth[i].addModel(m)
	f.sum.addModel(m)
	f.used = f.used || used(m.ModelDay)
}

func (w weekDays) risesOf(id, week string) (rises []float64, limits []int) {
	rises, limits = make([]float64, len(w.days)), make([]int, len(w.days))
	for d, day := range w.days {
		own := accountOn(day, id)
		rises[d], limits[d] = own.Rise[week], fiveHourLimits(own.Limits)
	}
	return rises, limits
}

func accountOn(day *Day, id string) ledger.AccountDay {
	if day == nil {
		return ledger.AccountDay{}
	}
	i := slices.IndexFunc(day.Accounts, func(a ledger.PricedAccount) bool { return a.Account == id })
	if i < 0 {
		return ledger.AccountDay{}
	}
	return day.Accounts[i].AccountDay
}

func fiveHourLimits(limits []ledger.Limit) int {
	n := 0
	for _, l := range limits {
		if l.Window == claude.FiveHourWindow {
			n++
		}
	}
	return n
}

func appendActive[V cmp.Ordered](active, values []V) []V {
	for _, value := range values {
		if shade(value, nil) > 0 {
			active = append(active, value)
		}
	}
	return active
}

func levelled[V cmp.Ordered](values []V, cuts []V) []StripDay {
	days := make([]StripDay, len(values))
	for i, value := range values {
		days[i].Level = shade(value, cuts)
	}
	return days
}
