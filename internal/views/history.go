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

// History is what history builds over the days asked for, block by block,
// each oldest first, as it prints them: the days, the year's grid, each
// month's rows, the weeks' peaks, the weeks' tokens, the accounts' totals
// and plans, and the weeks' verdicts; the accounts removed that the days
// name, each by the label it showed last; and those configured in another
// pool than the one read that the days name, each with the pool it's in now.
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

// HistoryInput is what a History is built from.
type HistoryInput struct {
	// Ledger gives the days' summaries.
	Ledger LedgerDays
	// From is when the days asked for start, and Now the time now: they're
	// the local days from From's to today's, those the ledger holds.
	From, Now time.Time
	// VerdictWeeks is how many weeks a History's Capacity judges, the latest
	// of those it can, whatever days are asked for: zero judges every one it
	// can of the days asked for.
	VerdictWeeks int
	// Began is the start of the ledger's first day, as LedgerStart tells it,
	// a pool's first day of work of a pool's days, as PoolRead's Start tells
	// it, for a Past, and NewHistory, to count the days from: zero where
	// it's unknown.
	Began time.Time
	// Prices price the days' requests, at today's prices, and the plans, and
	// name the models' versions and families.
	Prices ledger.Table
	// Accounts are the configured accounts, whose plans the worth is priced
	// against, and Removed the accounts removed, as status.RemovedOf gives
	// them, and Moved those configured in another pool than the one read,
	// as status.MovedOf gives them, which the days may name too.
	Accounts config.Accounts
	Removed  status.RemovedAccounts
	Moved    status.MovedAccounts
	// WeekStarts is the day the calendar's weeks start on.
	WeekStarts time.Weekday
	// WeekWindow is the key of the window a week long every model shares,
	// as internal/claude names it: the accounts' own weeks, which Weeks
	// counts, are its.
	WeekWindow string
	// Family reads a model's family from its id, as internal/claude does,
	// for a model the version table doesn't name.
	Family func(model string) string
	// PoolLabel labels a pool the days name by its id, as the JSON gives
	// each beside its id: nil leaves them unlabelled.
	PoolLabel func(pool string) string
	// read is when a Past's days were read, as it takes them: its Now as
	// NewPast takes them, and as Since takes those it's given; never moved
	// on as it's taken to a later Now alone.
	read time.Time
}

// lookBack is how many days before the first asked for the ledger's days are
// read, for the resets of the accounts' weeks alone, so the week still
// running as the days asked for begin is known by the reset that began it.
const lookBack = 7

// NewHistory builds the History of the days in asks for, its plans priced
// over the period they make, as askedPeriod has it, from the first counted,
// as countedFrom has it. The days, the Year, the months and the tokens list
// the days from the first counted alone, as the dashboard's Year and Tokens
// do, as a pool's read holds the ledger's days before the pool began, which
// aren't its; the accounts' weeks, totals and plans are over every day
// asked for, as the dashboard's Weeks and Accounts are, as an account's
// windows are its own, whatever pool it worked in; and the verdicts are over
// the weeks in's VerdictWeeks says, for which alone days before those asked
// for are read.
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

// judgedFrom is the first day the verdicts judge from, as in's VerdictWeeks
// has it, of the days asked for, from from to to: a calendar week further
// back than it counts, as last week can't be judged while an account's own
// week begun in it still runs.
func (in HistoryInput) judgedFrom(from, to time.Time) time.Time {
	if in.VerdictWeeks == 0 {
		return from
	}
	return weeksTo(to.AddDate(0, 0, -7), in.WeekStarts, in.VerdictWeeks+1)
}

// capacityFrom is the Capacity, each account's own verdict among it, over one
// set of weeks: the whole weeks of the days read from first on that can be
// judged, after the last an account gone worked in, as goneUntil has it; the
// latest of those alone, where in's VerdictWeeks says how many.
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

// goneUntil is the first day's date of the last calendar week of days in
// which an account gone worked: "" where none did. The accounts configured
// did the work alone only since, so a verdict on weeks to then would be on
// other accounts than there are now.
func (in HistoryInput) goneUntil(days []Day) string {
	for _, d := range slices.Backward(days) {
		if slices.ContainsFunc(d.Accounts, func(a ledger.PricedAccount) bool { return in.gone(a.Account, d.Day) && didWork(a) }) {
			week, _ := weekKey(in.WeekStarts)(d)
			return week
		}
	}
	return ""
}

// gone reports whether the work of the account with the given id on the day
// with the given date is that of one that has left those read since: in
// another pool now, or removed on that local day or after. Work after its
// removal is another Mac's, as an import brings it, so it doesn't count, nor
// does that of an account only another Mac configures, which was never
// removed, or of an id nothing knows.
func (in HistoryInput) gone(id, day string) bool {
	if _, moved := in.Moved.Of(id); moved {
		return true
	}
	removed, ok := in.Removed.Of(id)
	return ok && !removed.Removed.IsZero() && day <= dayfile.DateOf(removed.Removed)
}

// didWork reports whether the account's day holds a request counted, as used
// has it.
func didWork(a ledger.PricedAccount) bool {
	return slices.ContainsFunc(a.Models, func(m ledger.PricedModel) bool { return used(m.ModelDay) })
}

// names name the accounts the days may name: those configured, removed, and
// in another pool than the one read.
func (in HistoryInput) names() status.Names {
	return status.NamesOf(in.Accounts, in.Removed).WithMoved(in.Moved)
}

// noLongerHere counts the accounts no longer here that days name: those
// removed, and those moved to another pool, as History lists them. The
// requests none answered are no account's, so it counts none for them.
func (in HistoryInput) noLongerHere(days []Day) int {
	return len(removedNamed(in.Removed, days)) + len(movedNamed(in.Moved, days))
}

// removedNamed are the accounts of removed that days name, as namedIn has
// them.
func removedNamed(removed status.RemovedAccounts, days []Day) status.RemovedAccounts {
	return namedIn(removed, func(a status.RemovedAccount) string { return a.ID }, days)
}

// movedNamed are the accounts of moved that days name, as namedIn has them.
func movedNamed(moved status.MovedAccounts, days []Day) status.MovedAccounts {
	return namedIn(moved, func(a status.MovedAccount) string { return a.ID }, days)
}

// namedIn are the accounts given that days name, each by the id id gives,
// in their order: empty, never nil, where they name none, so the JSON lists
// none.
func namedIn[S ~[]A, A any](accounts S, id func(A) string, days []Day) S {
	named := S{}
	for _, a := range accounts {
		if slices.ContainsFunc(days, func(d Day) bool { return d.names(id(a)) }) {
			named = append(named, a)
		}
	}
	return named
}

// names reports whether the day names the account with the given id, ids
// compared ignoring case.
func (d Day) names(id string) bool {
	return slices.ContainsFunc(d.Accounts, func(a ledger.PricedAccount) bool { return strings.EqualFold(a.Account, id) })
}

// countedFrom is the date of the first day counted of the days asked for
// from the one with the date asked, days being those of them the ledger
// gives: the later of it and the first the ledger holds, as the ledger
// gives every day from the later of the two, or the day work began, at
// began, where that's known and later, as begunOn has it, as a pool's work
// begins after the ledger does, as PoolRead's Start tells it.
func countedFrom(asked string, days []Day, began time.Time) string {
	counted := asked
	if len(days) > 0 {
		counted = max(counted, days[0].Day)
	}
	return begunOn(counted, began)
}

// splitAt splits days, in order, at the one with the given date: those
// before it, and it and those after.
func splitAt(days []Day, date string) (before, from []Day) {
	i := slices.IndexFunc(days, func(d Day) bool { return d.Day >= date })
	if i < 0 {
		return days, nil
	}
	return days[:i], days[i:]
}

// lookingBack splits days, in order, at the day first, as dayfile.Civil gives
// a day: those of the lookBack days before it, and it and those after.
func lookingBack(days []Day, first time.Time) (before, from []Day) {
	before, from = splitAt(days, first.Format(time.DateOnly))
	_, before = splitAt(before, first.AddDate(0, 0, -lookBack).Format(time.DateOnly))
	return before, from
}

// wholeWeek reports whether a calendar week, by its first day's date, is
// whole among days, which run to today, this week the one with the first day
// given: begun on their first day or after, and over, so its accounts' weeks
// placed there have each ended by its reset, a week still running being
// placed under this week.
func wholeWeek(days []Day, this time.Time) func(week string) bool {
	current := this.Format(time.DateOnly)
	first := current
	if len(days) > 0 {
		first = days[0].Day
	}
	return func(week string) bool { return week >= first && week < current }
}

// Day is a day of the ledger as Days draws it: its summary as the ledger
// holds it, priced, and its worth by family.
type Day struct {
	ledger.Priced
	ByFamily []FamilyWorth `json:"by_family,omitempty"`
}

// MarshalJSON gives the day as its fields have it, a field added to it or
// to the summary among them, but for what the summary keeps to know when to
// summarise the day again: its version, the lines and bytes of the day's
// files it was made from, and each account's windows read in the week
// before. They say how the summary was made, not what the day did, so the
// verb promises none of them.
func (d Day) MarshalJSON() ([]byte, error) {
	type day Day
	accounts := make([]dayAccount, len(d.Accounts))
	for i, a := range d.Accounts {
		accounts[i] = dayAccount{PricedAccount: a}
	}
	// The fields below, shallower than the day's of the same names, take
	// their places: Version, Lines and Bytes are left out as nil, and
	// Accounts gives each account's day as dayAccount does, ByFamily after
	// it, as the day gives them.
	return json.Marshal(struct {
		day
		Version  *int          `json:"version,omitempty"`
		Lines    *int          `json:"lines,omitempty"`
		Bytes    *ledger.Bytes `json:"bytes,omitempty"`
		Accounts []dayAccount  `json:"accounts,omitempty"`
		ByFamily []FamilyWorth `json:"by_family,omitempty"`
	}{day: day(d), Accounts: accounts, ByFamily: d.ByFamily})
}

// dayAccount is an account's day as a Day's JSON gives it: priced, but for
// the windows read in the week before, which its field, shallower than the
// summary's of the same name, hides, left out as nil.
type dayAccount struct {
	ledger.PricedAccount
	ReadBefore *[]string `json:"read_before,omitempty"`
}

// FamilyWorth is what a family's requests were worth, by the family's name
// as the version table gives it, as opus.
type FamilyWorth struct {
	Family string `json:"family"`
	Worth
}

// pricedDays are the summaries priced at in's prices in effect on the day
// with the date today, each with its worth by family, and each pool they
// name labelled as in's PoolLabel labels it.
func pricedDays(summaries []ledger.Summary, in HistoryInput, today string, v versions) []Day {
	days := make([]Day, len(summaries))
	for i, s := range summaries {
		days[i] = v.day(in.Prices.Priced(s, today), in.PoolLabel)
	}
	return days
}

// day is the priced summary as a Day, with its worth by family, each pool
// its accounts name labelled as label labels it, where it's given.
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

// used reports whether a model's day on an account holds a request counted,
// as every list and count of the models used takes it: a message, upstream
// or answered by the router itself. A model whose day holds Claude Code's
// quota checks or counts of tokens alone wasn't used, as neither is work
// done for you: no view lists it, nor counts it among the versions. Its
// checks' few tokens on a day summarised before version 5, which priced
// them, are counted in the day's sums alone.
func used(m ledger.ModelDay) bool {
	return m.Requests() > 0
}

// requests counts the day's requests, every account's.
func (d Day) requests() int {
	n := 0
	for _, a := range d.Accounts {
		for _, m := range a.Models {
			n += m.Requests()
		}
	}
	return n
}

// accountWorths are what the days' requests were worth, by account.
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

// familySums are what requests were worth, by family.
type familySums map[string]Worth

// add adds w to the family's.
func (s familySums) add(family string, w Worth) {
	sum := s[family]
	sum.add(w)
	s[family] = sum
}

// addModel adds what a model's day was worth to its family's: none of the
// requests whose bodies couldn't be read, which name no model, and so spent
// nothing, nor of a model not used, as used says.
func (s familySums) addModel(v versions, m ledger.PricedModel) {
	if m.Model == "" || !used(m.ModelDay) {
		return
	}
	var w Worth
	w.addModel(m)
	s.add(v.familyOf(m.Model), w)
}

// versions name the models' versions and families as the version table
// does, and as family reads a family from its id, for a model it doesn't
// name.
type versions struct {
	table  ledger.Table
	family func(model string) string
}

// familyOf is the family of the model with the given id.
func (v versions) familyOf(model string) string {
	if version, ok := v.table.Version(model); ok {
		return version.Family
	}
	return v.family(model)
}

// familyRank places a family as the version table orders them: Opus,
// Sonnet, Fable, then Haiku, those it doesn't know after.
func (v versions) familyRank(family string) int {
	i := slices.IndexFunc(v.table.Versions, func(version ledger.Version) bool { return version.Family == family })
	if i < 0 {
		return len(v.table.Versions)
	}
	return i
}

// of is the version of the model with the given id, by the shortest id the
// version table names it by, its alias, as claude-haiku-4-5, so its ids
// count as one, and where the table places it; or its own id, after every
// version the table names, for one it doesn't.
func (v versions) of(model string) (id string, rank int) {
	i := slices.IndexFunc(v.table.Versions, func(version ledger.Version) bool { return slices.Contains(version.IDs, model) })
	if i < 0 {
		return model, len(v.table.Versions)
	}
	return slices.MinFunc(v.table.Versions[i].IDs, func(a, b string) int { return cmp.Compare(len(a), len(b)) }), i
}

// byFamily lists sums, in the version table's order of families, then by
// name.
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

// span is a run of days that fall in one period, by its key.
type span struct {
	key  string
	days []Day
}

// spansOf splits days, in order, into runs of those key gives the same key,
// passing over those it reports false for.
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
