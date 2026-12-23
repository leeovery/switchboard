package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	OneMoreThanYouNeed = "one more than you need"
	OneTooFew          = "one too few"
	TooFew             = "too few"
	AboutRight         = "about right"
)

const (
	CouldGo       = "could go"
	BarelyUsed    = "barely used"
	HitsItsLimit  = "hits its limit most weeks"
	PlentyToSpare = "plenty to spare most weeks"
	EndsWithRoom  = "ends most weeks with room"
	RoomToSpare   = "room to spare together"
	LittleToSpare = "little to spare together"
)

// The verdicts' thresholds. LimitWeeks is out of VerdictWeeks and is held in
// proportion to the weeks there are. The rest are percentages.
const (
	VerdictWeeks = 7
	LimitWeeks   = 3
	PlentyLeft   = 40
	BarelyLeft   = 75
	CouldGoUsed  = 10
	RoomLeft     = 25
)

// Capacity is Weeks' verdicts, from replaying each judged week alone: one
// every account's peak is known in, its week ended. WithOneFewer is nil with
// one account. Drop, DropName, DropLabel and WithTwoFewer are set only for one
// more than you need, the last with three accounts or more.
type Capacity struct {
	Weeks        int                `json:"weeks"`
	Judged       []string           `json:"judged"`
	Short        int                `json:"short"`
	WithOneFewer *int               `json:"with_one_fewer,omitempty"`
	WithTwoFewer *int               `json:"with_two_fewer,omitempty"`
	WithOneMore  int                `json:"with_one_more"`
	Drop         string             `json:"drop,omitempty"`
	DropLabel    string             `json:"drop_label,omitempty"`
	Verdict      string             `json:"verdict,omitempty"`
	Accounts     []AccountVerdict   `json:"accounts"`
	DropName     status.AccountName `json:"-"`
}

// AccountVerdict is over the weeks Capacity judges in history, but over the
// account's own whole weeks on the dashboard. WithoutIt is how many judged
// weeks would be short without it, nil with one account. All is every account
// together.
type AccountVerdict struct {
	Account string `json:"account,omitempty"`
	status.AccountName
	All         bool     `json:"all,omitempty"`
	Verdict     string   `json:"verdict,omitempty"`
	Weeks       int      `json:"weeks"`
	Limits      int      `json:"limits"`
	LeftAtReset *float64 `json:"left_at_reset,omitempty"`
	WithoutIt   *int     `json:"without_it,omitempty"`
}

func capacityOf(placed []placedWeek, counts func(week string) bool, accounts config.Accounts, r replay, key string) Capacity {
	c := Capacity{Weeks: len(r.weeks), Judged: r.dates(), Short: r.count(r.shortAsNow), WithOneMore: r.count(r.shortWithOneMore)}
	without := make([]int, len(accounts))
	for x := range accounts {
		without[x] = r.count(func(week replayed) bool { return r.shortWithout(week, x) })
	}
	c.judge(r, accounts, without)
	c.Accounts = make([]AccountVerdict, 0, len(accounts)+1)
	several := len(accounts) > 1
	for x, a := range accounts {
		v := recordOf(placed, counts, x, a, key).verdict(c.Verdict == OneMoreThanYouNeed && without[x] <= c.Short)
		v.Account, v.AccountName = a.ID, status.ConfiguredName(a)
		if several {
			v.WithoutIt = &without[x]
		}
		c.Accounts = append(c.Accounts, v)
	}
	c.Accounts = append(c.Accounts, r.together())
	return c
}

func (c *Capacity) judge(r replay, accounts config.Accounts, without []int) {
	dropped := -1
	if len(accounts) > 1 {
		dropped = r.fewest(without, -1)
		c.WithOneFewer = &without[dropped]
	}
	if c.Weeks == 0 {
		return
	}
	if c.Verdict = c.headline(); c.Verdict != OneMoreThanYouNeed {
		return
	}
	c.Drop, c.DropName = accounts[dropped].ID, status.ConfiguredName(accounts[dropped])
	c.DropLabel = c.DropName.Label
	if len(accounts) > 2 {
		c.WithTwoFewer = r.withTwoFewer(dropped)
	}
}

// A set short on 4 or more weeks of 7 is never one more than you need: with
// every week short, one fewer can't be short on more, which says nothing.
func (c Capacity) headline() string {
	short := 7*c.Short >= 4*c.Weeks
	switch {
	case short && 2*c.WithOneMore <= c.Short:
		return OneTooFew
	case short:
		return TooFew
	case c.WithOneFewer != nil && *c.WithOneFewer <= c.Short:
		return OneMoreThanYouNeed
	}
	return AboutRight
}

type replay struct {
	weeks []replayed
	sizes []int64
	usual int64
}

type replayed struct {
	week        string
	peaks, caps []millionths
}

func replayOf(placed []placedWeek, isWhole func(week string) bool, accounts config.Accounts, p plans, key string) replay {
	var r replay
	r.sizes, r.usual = sizesOf(accounts, p.table)
	for _, w := range placed {
		if week, ok := w.judged(accounts, key); ok && isWhole(w.week) {
			r.weeks = append(r.weeks, week)
		}
	}
	return r
}

// A week with any peak unknown isn't judged, rather than counted as one in
// which that account had no room.
func (p placedWeek) judged(accounts config.Accounts, key string) (replayed, bool) {
	if len(accounts) == 0 {
		return replayed{}, false
	}
	week := replayed{week: p.week, peaks: make([]millionths, len(accounts)), caps: make([]millionths, len(accounts))}
	for i, a := range accounts {
		peak, ok := p.peaks[i][key]
		if !ok || !peak.known || peak.open {
			return replayed{}, false
		}
		week.peaks[i], week.caps[i] = peak.use, capOf(a, peak.reserve)
	}
	return week, true
}

func (r replay) latest(n int) replay {
	r.weeks = r.weeks[max(0, len(r.weeks)-n):]
	return r
}

func (r replay) dates() []string {
	dates := make([]string, len(r.weeks))
	for i, week := range r.weeks {
		dates[i] = week.week
	}
	return dates
}

func sizesOf(accounts config.Accounts, table ledger.Table) (sizes []int64, usual int64) {
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.Plan
	}
	return table.Sizes(ids)
}

// The reserve recorded with the peak, where one was, not today's: the cap it
// stopped at was the one held then.
func capOf(a config.Account, recorded *float64) millionths {
	return millionthsOf(score.ReserveFrom(readings.ReserveThen(recorded, a.Reserve)))
}

func (p peak) atCap(a config.Account) bool {
	return p.use >= capOf(a, p.reserve)
}

func (r replay) count(short func(week replayed) bool) int {
	n := 0
	for _, week := range r.weeks {
		if short(week) {
			n++
		}
	}
	return n
}

func (r replay) shortAsNow(week replayed) bool {
	for x, use := range week.peaks {
		if use >= week.caps[x] {
			return true
		}
	}
	return false
}

// The dropped accounts' use is shared among the rest by their sizes.
func (r replay) shortWithout(week replayed, dropped ...int) bool {
	var load, room int64
	for j, use := range week.peaks {
		if slices.Contains(dropped, j) {
			load += int64(use) * r.sizes[j]
		} else {
			room += r.sizes[j]
		}
	}
	for j, use := range week.peaks {
		if !slices.Contains(dropped, j) && int64(use)*room+load >= int64(week.caps[j])*room {
			return true
		}
	}
	return false
}

func (r replay) shortWithOneMore(week replayed) bool {
	var room int64
	for _, size := range r.sizes {
		room += size
	}
	for x, use := range week.peaks {
		if int64(use)*room >= int64(week.caps[x])*(room+r.usual) {
			return true
		}
	}
	return false
}

func (r replay) withTwoFewer(dropped int) *int {
	without := make([]int, len(r.sizes))
	for x := range without {
		if x != dropped {
			without[x] = r.count(func(week replayed) bool { return r.shortWithout(week, dropped, x) })
		}
	}
	return &without[r.fewest(without, dropped)]
}

// Ties go to the account that used least, then the first configured.
func (r replay) fewest(without []int, except int) int {
	best := -1
	for x := range without {
		switch {
		case x == except:
		case best < 0, without[x] < without[best], without[x] == without[best] && r.used(x) < r.used(best):
			best = x
		}
	}
	return best
}

func (r replay) used(x int) millionths {
	var used millionths
	for _, week := range r.weeks {
		used += week.peaks[x]
	}
	return used
}

func (r replay) together() AccountVerdict {
	var t told
	for _, week := range r.weeks {
		t = t.plus(r.toldOf(week))
	}
	v := t.facts()
	v.All = true
	if t.rec.weeks == 0 {
		return v
	}
	v.Verdict = LittleToSpare
	if t.rec.leftAtLeast(RoomLeft) {
		v.Verdict = RoomToSpare
	}
	return v
}

func (r replay) toldOf(week replayed) told {
	t := told{weeks: 1}
	for _, use := range week.peaks {
		t.rec.add(use)
	}
	if r.shortAsNow(week) {
		t.short = 1
	}
	return t
}

type told struct {
	rec          record
	weeks, short int
}

func (t told) plus(o told) told {
	return told{rec: t.rec.plus(o.rec), weeks: t.weeks + o.weeks, short: t.short + o.short}
}

func (t told) facts() AccountVerdict {
	v := AccountVerdict{Weeks: t.weeks, Limits: t.short}
	if t.rec.weeks > 0 {
		share := meanOf(t.rec.left, t.rec.weeks)
		v.LeftAtReset = &share
	}
	return v
}

type record struct {
	used, left    millionths
	weeks, limits int
}

func recordOf(placed []placedWeek, counts func(week string) bool, x int, a config.Account, key string) record {
	var rec record
	for _, w := range placed {
		if counts(w.week) {
			rec = rec.plus(w.recordOf(x, a, key))
		}
	}
	return rec
}

func (p placedWeek) recordOf(x int, a config.Account, key string) record {
	var rec record
	if peak, ok := p.peaks[x][key]; ok && peak.known && !peak.open {
		rec.add(peak.use)
		if peak.atCap(a) {
			rec.limits++
		}
	}
	return rec
}

func (rec record) told() told {
	return told{rec: rec, weeks: rec.weeks, short: rec.limits}
}

func (rec record) plus(o record) record {
	return record{used: rec.used + o.used, left: rec.left + o.left, weeks: rec.weeks + o.weeks, limits: rec.limits + o.limits}
}

func (rec *record) add(use millionths) {
	rec.used, rec.left, rec.weeks = rec.used+use, rec.left+use.left(), rec.weeks+1
}

func (rec record) leftAtLeast(percent int) bool {
	return rec.leftSaid() >= percent
}

// Verdicts are judged on the whole percentage shown beside them, so none
// contradicts its figure.
func (rec record) leftSaid() int {
	return prose.WholePercent(meanOf(rec.left, rec.weeks))
}

func (rec record) usedSaid() int {
	return prose.WholePercent(meanOf(rec.used, rec.weeks))
}

func (rec record) verdict(spared bool) AccountVerdict {
	v := rec.told().facts()
	if rec.weeks == 0 {
		return v
	}
	switch {
	case spared && rec.limits == 0 && rec.usedSaid() <= CouldGoUsed:
		v.Verdict = CouldGo
	case rec.leftAtLeast(BarelyLeft):
		v.Verdict = BarelyUsed
	case VerdictWeeks*rec.limits >= LimitWeeks*rec.weeks:
		v.Verdict = HitsItsLimit
	case rec.leftAtLeast(PlentyLeft):
		v.Verdict = PlentyToSpare
	default:
		v.Verdict = EndsWithRoom
	}
	return v
}
