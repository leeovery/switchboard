package views

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// History is what the history verb prints, each block oldest first. Removed
// and Moved are the accounts no longer here that the days name.
type History struct {
	Days     []Day                  `json:"days"`
	Year     Year                   `json:"year"`
	Months   []Month                `json:"months"`
	Weeks    []Week                 `json:"weeks"`
	Tokens   []TokenWeek            `json:"tokens"`
	Totals   Totals                 `json:"totals"`
	Plans    []PlanCost             `json:"plans"`
	Capacity Capacity               `json:"capacity"`
	Removed  status.RemovedAccounts `json:"removed"`
	Moved    status.MovedAccounts   `json:"moved"`
}

type HistoryInput struct {
	Ledger    LedgerDays
	From, Now time.Time
	// Zero judges every week of the days asked for.
	VerdictWeeks int
	// Zero if unknown.
	Began      time.Time
	Prices     ledger.Table
	Accounts   config.Accounts
	Removed    status.RemovedAccounts
	Moved      status.MovedAccounts
	WeekStarts time.Weekday
	// WeekWindow is the week-long window every model shares.
	WeekWindow string
	Family     func(model string) string
	// nil leaves pools unlabelled.
	PoolLabel func(pool string) string
	// read is when a Past's days were read, not moved on with Now.
	read time.Time
}

// lookBack days are read before those asked for, so a week already running is
// known by the reset that began it.
const lookBack = 7

// NewHistory counts days, year, months and tokens from the pool's first day,
// but weeks, totals and plans over every day asked for, as an account's
// windows are its own whatever pool it worked in.
func NewHistory(in HistoryInput) History {
	from, to := dayfile.CivilOf(in.From), dayfile.CivilOf(in.Now)
	asked, today := from.Format(time.DateOnly), to.Format(time.DateOnly)
	v := versions{table: in.Prices, family: in.Family}
	p := plans{accounts: in.Accounts, table: in.Prices}
	judged := in.judgedFrom(from, to)
	earlier := max(0, int(from.Sub(judged)/(24*time.Hour)))
	read := pricedDays(in.Ledger.Days(in.From.AddDate(0, 0, -earlier-lookBack)), in, today, v)
	before, all := lookingBack(read, from)
	placed := weeklyOf(in.WeekWindow, in.WeekStarts, in.Now).placedWeeks(before, all, in.Accounts)
	counted := countedFrom(asked, all, in.Began)
	_, days := splitAt(all, counted)
	last, whole := askedPeriod(from, to, in.WeekStarts)
	return History{
		Days:     days,
		Year:     yearOf(days),
		Months:   monthsOf(days, p, v, counted, today),
		Weeks:    weeksOf(placed, in.Accounts),
		Tokens:   tokensOf(days, p, in.names(), v, counted, in.WeekStarts),
		Totals:   accountTotalsOf(before, all, in.Accounts, movedNamed(in.Moved, all), v),
		Plans:    plansOf(all, p, pricedOver(asked, last.Format(time.DateOnly), counted, whole)),
		Capacity: in.capacityFrom(judged, read, p),
		Removed:  removedNamed(in.Removed, days),
		Moved:    movedNamed(in.Moved, days),
	}
}

// A week further back than counted, as last week can't be judged while an
// account's own week begun in it still runs.
func (in HistoryInput) judgedFrom(from, to time.Time) time.Time {
	if in.VerdictWeeks == 0 {
		return from
	}
	return weeksTo(to.AddDate(0, 0, -7), in.WeekStarts, in.VerdictWeeks+1)
}

func (in HistoryInput) capacityFrom(first time.Time, read []Day, p plans) Capacity {
	before, days := lookingBack(read, first)
	placed := weeklyOf(in.WeekWindow, in.WeekStarts, in.Now).placedWeeks(before, days, in.Accounts)
	isWhole, gone := wholeWeek(days, weekOf(dayfile.CivilOf(in.Now), in.WeekStarts)), in.goneUntil(days)
	r := replayOf(placed, func(week string) bool { return week > gone && isWhole(week) }, in.Accounts, p, in.WeekWindow)
	if in.VerdictWeeks > 0 {
		r = r.latest(in.VerdictWeeks)
	}
	judged := r.dates()
	return capacityOf(placed, func(week string) bool { return slices.Contains(judged, week) }, in.Accounts, r, in.WeekWindow)
}

// Weeks up to an account's departure are on other accounts than there are now.
func (in HistoryInput) goneUntil(days []Day) string {
	for _, d := range slices.Backward(days) {
		if slices.ContainsFunc(d.Accounts, func(a ledger.PricedAccount) bool { return in.gone(a.Account, d.Day) && didWork(a) }) {
			week, _ := weekKey(in.WeekStarts)(d)
			return week
		}
	}
	return ""
}

// An account removed here counts as gone up to that day. Later work is another
// Mac's, brought by an import, so it doesn't count.
func (in HistoryInput) gone(id, day string) bool {
	if _, moved := in.Moved.Of(id); moved {
		return true
	}
	removed, ok := in.Removed.Of(id)
	return ok && !removed.Removed.IsZero() && day <= dayfile.DateOf(removed.Removed)
}

func didWork(a ledger.PricedAccount) bool {
	return slices.ContainsFunc(a.Models, func(m ledger.PricedModel) bool { return used(m.ModelDay) })
}

func (in HistoryInput) names() status.Names {
	return status.NamesOf(in.Accounts, in.Removed).WithMoved(in.Moved)
}

func (in HistoryInput) noLongerHere(days []Day) int {
	return len(removedNamed(in.Removed, days)) + len(movedNamed(in.Moved, days))
}

func removedNamed(removed status.RemovedAccounts, days []Day) status.RemovedAccounts {
	return namedIn(removed, func(a status.RemovedAccount) string { return a.ID }, days)
}

func movedNamed(moved status.MovedAccounts, days []Day) status.MovedAccounts {
	return namedIn(moved, func(a status.MovedAccount) string { return a.ID }, days)
}

// Empty, never nil, so the JSON lists none.
func namedIn[S ~[]A, A any](accounts S, id func(A) string, days []Day) S {
	named := S{}
	for _, a := range accounts {
		if slices.ContainsFunc(days, func(d Day) bool { return d.names(id(a)) }) {
			named = append(named, a)
		}
	}
	return named
}

func (d Day) names(id string) bool {
	return slices.ContainsFunc(d.Accounts, func(a ledger.PricedAccount) bool { return strings.EqualFold(a.Account, id) })
}

func countedFrom(asked string, days []Day, began time.Time) string {
	counted := asked
	if len(days) > 0 {
		counted = max(counted, days[0].Day)
	}
	return begunOn(counted, began)
}

func splitAt(days []Day, date string) (before, from []Day) {
	i := slices.IndexFunc(days, func(d Day) bool { return d.Day >= date })
	if i < 0 {
		return days, nil
	}
	return days[:i], days[i:]
}

func lookingBack(days []Day, first time.Time) (before, from []Day) {
	before, from = splitAt(days, first.Format(time.DateOnly))
	_, before = splitAt(before, first.AddDate(0, 0, -lookBack).Format(time.DateOnly))
	return before, from
}

// A week begun before days isn't whole, nor is this one, still running.
func wholeWeek(days []Day, this time.Time) func(week string) bool {
	current := this.Format(time.DateOnly)
	first := current
	if len(days) > 0 {
		first = days[0].Day
	}
	return func(week string) bool { return week >= first && week < current }
}

type Day struct {
	ledger.Priced
	ByFamily []FamilyWorth `json:"by_family,omitempty"`
}

// MarshalJSON leaves out what the summary keeps only to know when to redo it.
func (d Day) MarshalJSON() ([]byte, error) {
	type day Day
	accounts := make([]dayAccount, len(d.Accounts))
	for i, a := range d.Accounts {
		accounts[i] = dayAccount{PricedAccount: a}
	}
	// The shallower fields below take the places of the day's own.
	return json.Marshal(struct {
		day
		Version  *int          `json:"version,omitempty"`
		Lines    *int          `json:"lines,omitempty"`
		Bytes    *ledger.Bytes `json:"bytes,omitempty"`
		Accounts []dayAccount  `json:"accounts,omitempty"`
		ByFamily []FamilyWorth `json:"by_family,omitempty"`
	}{day: day(d), Accounts: accounts, ByFamily: d.ByFamily})
}

type dayAccount struct {
	ledger.PricedAccount
	ReadBefore *[]string `json:"read_before,omitempty"`
}

type FamilyWorth struct {
	Family string `json:"family"`
	Worth
}

func pricedDays(summaries []ledger.Summary, in HistoryInput, today string, v versions) []Day {
	days := make([]Day, len(summaries))
	for i, s := range summaries {
		days[i] = v.day(in.Prices.Priced(s, today), in.PoolLabel)
	}
	return days
}

func (v versions) day(priced ledger.Priced, label func(pool string) string) Day {
	sums := familySums{}
	for i, a := range priced.Accounts {
		for _, m := range a.Models {
			sums.addModel(v, m)
		}
		if label != nil {
			priced.Accounts[i] = a.Named(label)
		}
	}
	return Day{Priced: priced, ByFamily: v.byFamily(sums)}
}

// used reports whether a model did work for you: quota checks and token counts
// aren't work. Days summarised before version 5 priced checks, which their
// sums still hold.
func used(m ledger.ModelDay) bool {
	return m.Requests() > 0
}

func (d Day) requests() int {
	n := 0
	for _, a := range d.Accounts {
		for _, m := range a.Models {
			n += m.Requests()
		}
	}
	return n
}

func accountWorths(days []Day) map[string]Worth {
	worths := make(map[string]Worth)
	for _, d := range days {
		for _, a := range d.Accounts {
			w := worths[a.Account]
			for _, m := range a.Models {
				w.addModel(m)
			}
			worths[a.Account] = w
		}
	}
	return worths
}

type familySums map[string]Worth

func (s familySums) add(family string, w Worth) {
	sum := s[family]
	sum.add(w)
	s[family] = sum
}

func (s familySums) addModel(v versions, m ledger.PricedModel) {
	if m.Model == "" || !used(m.ModelDay) {
		return
	}
	var w Worth
	w.addModel(m)
	s.add(v.familyOf(m.Model), w)
}

type versions struct {
	table  ledger.Table
	family func(model string) string
}

func (v versions) familyOf(model string) string {
	if version, ok := v.table.Version(model); ok {
		return version.Family
	}
	return v.family(model)
}

func (v versions) familyRank(family string) int {
	i := slices.IndexFunc(v.table.Versions, func(version ledger.Version) bool { return version.Family == family })
	if i < 0 {
		return len(v.table.Versions)
	}
	return i
}

func (v versions) of(model string) (id string, rank int) {
	i := slices.IndexFunc(v.table.Versions, func(version ledger.Version) bool { return slices.Contains(version.IDs, model) })
	if i < 0 {
		return model, len(v.table.Versions)
	}
	return slices.MinFunc(v.table.Versions[i].IDs, func(a, b string) int { return cmp.Compare(len(a), len(b)) }), i
}

func (v versions) byFamily(sums familySums) []FamilyWorth {
	names := slices.SortedFunc(maps.Keys(sums), func(a, b string) int {
		return cmp.Or(cmp.Compare(v.familyRank(a), v.familyRank(b)), cmp.Compare(a, b))
	})
	listed := make([]FamilyWorth, len(names))
	for i, name := range names {
		listed[i] = FamilyWorth{Family: name, Worth: sums[name]}
	}
	return listed
}

type span struct {
	key  string
	days []Day
}

func spansOf(days []Day, key func(Day) (string, bool)) []span {
	var spans []span
	for _, d := range days {
		k, ok := key(d)
		switch n := len(spans); {
		case !ok:
		case n > 0 && spans[n-1].key == k:
			spans[n-1].days = append(spans[n-1].days, d)
		default:
			spans = append(spans, span{key: k, days: []Day{d}})
		}
	}
	return spans
}
