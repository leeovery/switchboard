package views

import (
	"cmp"
	"hash/maphash"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
)

// pointing estimates the points a session took of its accounts' windows. A
// window counts every session's use, so each rise is shared out by tokens among
// the account's requests that ended since the last one. Only runs of
// consecutive days the session made requests on count. Runs before the last are
// done. The last is sealed up to a point, its later answers held. What changes
// pointing returns afresh.
type pointing struct {
	days []string
	done map[string]map[string]float64
	run  *runShares
	// held is the last run's unsealed answers, and today's and yesterday's while
	// not yet the session's days, in case one becomes so.
	held map[string]answersHeld
	// folded counts each day's answers let go of, so a day read again whole can be
	// checked.
	folded map[string]int
	points map[string]map[string]int
}

// through: everything read or ended before it is taken in, as no answer yet to
// come is older.
type runShares struct {
	first, last string
	through     instant
	accounts    map[string]*accountShares
}

type accountShares struct {
	windows map[string]*windowShare
	ours    map[unique.Handle[string]]bool
}

type tokensEnded struct {
	all, ours int64
}

// pending are the tokens ended since the last reading that climbed.
type windowShare struct {
	climb   *ledger.Climb
	shared  bool
	models  map[unique.Handle[string]]bool
	pending tokensEnded
	share   float64
}

// read is when its windows were read: as the first byte passed, else at the
// end.
type answered struct {
	flight
	read           instant
	account, model unique.Handle[string]
	tokens         int64
	ours           bool
	windows        []claude.KeptWindow
	sum            uint64
}

var endless = instant{sec: math.MaxInt64}

func isAnswer(l *ledger.Line) bool {
	return l.Counted() && l.Account != ""
}

func answeredOf(l *ledger.Line, id string) answered {
	return answerOf(l, l.Session == id)
}

func answerOf(l *ledger.Line, ours bool) answered {
	t, _ := l.Tokens()
	a := answered{
		flight: flightOf(l), account: unique.Make(l.Account), model: unique.Make(l.Model), tokens: int64(t.Input + t.Output + t.CacheRead + t.CacheWrite),
		ours: ours, windows: claude.KeptWindows(l.Limits),
	}
	a.read = a.end
	if l.FirstMS != nil {
		a.read = instantOf(l.At.Add(time.Duration(*l.FirstMS) * time.Millisecond))
	}
	a.sum = a.summed()
	return a
}

// summed lets an answer without an id be known again: a field added to answered
// goes in here.
func (a *answered) summed() uint64 {
	var h maphash.Hash
	h.SetSeed(sumsSeed)
	maphash.WriteComparable(&h, struct {
		flight
		read           instant
		account, model string
		tokens         int64
		ours           bool
		windows        int
	}{a.flight, a.read, a.account.Value(), a.model.Value(), a.tokens, a.ours, len(a.windows)})
	for _, w := range a.windows {
		maphash.WriteComparable(&h, w)
	}
	return h.Sum64()
}

func answersIn(lines []ledger.Held, id string) []answered {
	var answers []answered
	for i := range lines {
		if l := &lines[i].Line; isAnswer(l) {
			answers = append(answers, answeredOf(l, id))
		}
	}
	return answers
}

func (a *answered) key() turnKey {
	k, ok := a.idKey()
	if !ok {
		k.sum = a.sum
	}
	return k
}

func (a *answered) sealedBy(through instant) (both, either bool) {
	read, ended := a.read.compare(through) < 0, a.end.compare(through) < 0
	return read && ended, read || ended
}

// The order must be the same however the lines were read, so never by sum,
// whose seed differs from run to run.
func readFirst(a, b *answered) int {
	if c := cmp.Or(a.read.compare(b.read), a.end.compare(b.end), strings.Compare(a.request, b.request)); c != 0 {
		return c
	}
	return slices.CompareFunc(a.windows, b.windows, keptFirst)
}

func keptFirst(x, y claude.KeptWindow) int {
	v, w := x.Window(), y.Window()
	return cmp.Or(strings.Compare(v.Key, w.Key), cmp.Compare(v.Utilization, w.Utilization), v.ResetsAt.Compare(w.ResetsAt), strings.Compare(string(v.Status), string(w.Status)))
}

// A read of everything: runs before the last are done at once. The last, and
// today's and yesterday's answers, are held unsealed for sealedAt.
func pointingOf(answers map[string][]answered, day LedgerDay) *pointing {
	answers = distinctAnswers(answers)
	p := &pointing{days: daysOf(answers), held: make(map[string]answersHeld), folded: make(map[string]int)}
	runs := runsOf(p.days)
	for i, dates := range runs {
		r := &runShares{first: dates[0], last: dates[len(dates)-1], through: unsealed, accounts: make(map[string]*accountShares)}
		if i == len(runs)-1 {
			p.run = r
			break
		}
		var all []answered
		for _, date := range dates {
			all = append(all, answers[date]...)
			p.folded[date] = len(answers[date])
		}
		r.fold(all, unsealed, endless)
		p.done = withShares(p.done, r.shares())
	}
	yesterday := yesterdayOf(day)
	for date, given := range answers {
		if len(given) > 0 && (p.run.holds(date) || date >= yesterday && !p.isDay(date)) {
			p.held[date] = heldOf(given)
		}
	}
	return p
}

// A request with an id counts once, however often its line is given.
func distinctAnswers(answers map[string][]answered) map[string][]answered {
	distinct := make(map[string][]answered, len(answers))
	for date, given := range answers {
		distinct[date] = answersHeld{}.unheld(given)
	}
	return distinct
}

func daysOf(answers map[string][]answered) []string {
	var dates []string
	for date, held := range answers {
		if slices.ContainsFunc(held, func(a answered) bool { return a.ours }) {
			dates = append(dates, date)
		}
	}
	slices.Sort(dates)
	return dates
}

func runsOf(dates []string) [][]string {
	var runs [][]string
	for i, date := range dates {
		if i == 0 || date != nextDate(dates[i-1]) {
			runs = append(runs, nil)
		}
		runs[len(runs)-1] = append(runs[len(runs)-1], date)
	}
	return runs
}

func nextDate(date string) string {
	_, end, _ := dayfile.Day(date)
	return Today(end).Date
}

func yesterdayOf(day LedgerDay) string {
	return dayfile.DateOf(dayfile.DayStart(day.Start, -1))
}

func startOf(date string) instant {
	start, _, _ := dayfile.Day(date)
	return instantOf(start)
}

func (p *pointing) isDay(date string) bool {
	_, found := slices.BinarySearch(p.days, date)
	return found
}

func (r *runShares) holds(date string) bool {
	return r != nil && r.first <= date && date <= r.last
}

func (p *pointing) sealedTo(date string) instant {
	switch {
	case !p.isDay(date):
		return unsealed
	case p.run.holds(date):
		return p.run.through
	}
	return endless
}

// It reports false where the answers would change what's sealed or done, so the
// session's page must be read whole again. p comes back itself where it takes
// nothing in.
func (p *pointing) took(date string, given []answered, whole bool, day LedgerDay) (*pointing, bool) {
	yesterday := yesterdayOf(day)
	if !p.isDay(date) && date < yesterday {
		return p, !slices.ContainsFunc(given, func(a answered) bool { return a.ours })
	}
	added, sealed, ok := p.held[date].given(given, p.sealedTo(date), whole)
	switch {
	case !ok, whole && p.isDay(date) && sealed != p.folded[date]:
		return nil, false
	case len(added) == 0:
		return p, true
	}
	q := p.cloned()
	q.held[date] = q.held[date].with(added)
	if !q.isDay(date) && slices.ContainsFunc(added, func(a answered) bool { return a.ours }) {
		return q.joining(date)
	}
	return q, !q.run.holds(date) || q.run.takes(added)
}

// Oldest first, so each new day of the session's joins after the one before.
func (p *pointing) tookDays(answers map[string][]answered, day LedgerDay) (*pointing, bool) {
	for _, d := range slices.Sorted(maps.Keys(answers)) {
		var ok bool
		if p, ok = p.took(d, answers[d], true, day); !ok {
			return nil, false
		}
	}
	return p, true
}

// A day joins only after the last: the next extends the run, a later one starts
// a new run and finishes the old. On or before the last, or the day after a
// done run, it would change what's sealed or done, so it reports false.
func (p *pointing) joining(date string) (*pointing, bool) {
	r := p.run
	switch {
	case r != nil && date == nextDate(r.last):
		extended := *r
		extended.last = date
		p.run, p.days = &extended, append(slices.Clip(p.days), date)
		return p, p.run.takes(p.held[date].all())
	case len(p.days) > 0 && date <= nextDate(p.days[len(p.days)-1]):
		return nil, false
	case r != nil:
		p.finish()
	}
	p.run = &runShares{first: date, last: date, through: unsealed, accounts: make(map[string]*accountShares)}
	p.days = append(slices.Clip(p.days), date)
	return p, true
}

func (p *pointing) finish() {
	r := p.run.cloned()
	r.fold(p.runAnswers(), r.through, endless)
	p.done = withShares(p.done, r.shares())
	for date, held := range p.held {
		if r.holds(date) {
			p.folded[date] += len(held.all())
			delete(p.held, date)
		}
	}
	p.run = nil
}

// A model that first reads a model-only window would have changed how sealed
// requests counted, so it can't be taken.
func (r *runShares) takes(answers []answered) bool {
	for i := range answers {
		a := &answers[i]
		sealed := r.accounts[a.account.Value()]
		if sealed == nil {
			continue
		}
		for _, k := range a.windows {
			if w := sealed.windows[k.Window().Key]; w != nil && !w.shared && !w.models[a.model] {
				return false
			}
		}
	}
	return true
}

// The last run is sealed no further than the start of the next day, which may
// yet join it. One that ended before yesterday is done. Once older than
// yesterday, a day not the session's has its answers dropped, as it can join
// only by a whole read.
func (p *pointing) sealedAt(horizon instant, day LedgerDay) *pointing {
	q := p.cloned()
	yesterday := yesterdayOf(day)
	maps.DeleteFunc(q.held, func(date string, _ answersHeld) bool { return !q.isDay(date) && date < yesterday })
	switch r := q.run; {
	case r == nil:
	case r.last < yesterday:
		q.finish()
	default:
		// The later of the two, so the seal never moves back.
		through := later(r.through, earlier(horizon, startOf(nextDate(r.last))))
		if through.compare(r.through) > 0 {
			sealed := r.cloned()
			sealed.fold(q.runAnswers(), r.through, through)
			sealed.through = through
			q.run = sealed
			q.letGo(through)
		}
	}
	q.points = q.worked()
	return q
}

// Only an answer both read and ended before through goes: the other half of one
// still has to be folded.
func (p *pointing) letGo(through instant) {
	for date, held := range p.held {
		if !p.run.holds(date) {
			continue
		}
		all := held.all()
		kept := slices.DeleteFunc(slices.Clone(all), func(a answered) bool { both, _ := a.sealedBy(through); return both })
		switch p.folded[date] += len(all) - len(kept); {
		case len(kept) == 0:
			delete(p.held, date)
		case len(kept) < len(all):
			p.held[date] = heldOf(kept)
		}
	}
}

func (p *pointing) worked() map[string]map[string]int {
	taken := p.taken()
	points := make(map[string]map[string]int, len(taken))
	for account, shares := range taken {
		points[account] = make(map[string]int, len(shares))
		for key, share := range shares {
			points[account][key] = prose.WholePercent(share)
		}
	}
	return points
}

// The held answers are folded on a copy, so what's sealed stays as it was.
func (p *pointing) taken() map[string]map[string]float64 {
	taken := withShares(p.done, nil)
	if p.run != nil {
		open := p.run.cloned()
		open.fold(p.runAnswers(), p.run.through, endless)
		taken = withShares(taken, open.shares())
	}
	return taken
}

func (p *pointing) of(account string) map[string]int {
	if p == nil {
		return nil
	}
	return p.points[account]
}

func (p *pointing) runAnswers() []answered {
	var answers []answered
	for date, held := range p.held {
		if p.run.holds(date) {
			answers = append(answers, held.all()...)
		}
	}
	return answers
}

// What's held per day, the last run and the done shares are shared: nothing
// changes them in place.
func (p *pointing) cloned() *pointing {
	c := *p
	c.held, c.folded, c.days = maps.Clone(p.held), maps.Clone(p.folded), slices.Clip(p.days)
	return &c
}

func withShares(taken, shares map[string]map[string]float64) map[string]map[string]float64 {
	added := make(map[string]map[string]float64, len(taken))
	for account, s := range taken {
		added[account] = maps.Clone(s)
	}
	for account, s := range shares {
		for key, share := range s {
			if added[account] == nil {
				added[account] = make(map[string]float64)
			}
			added[account][key] += share
		}
	}
	return added
}

func (r *runShares) cloned() *runShares {
	c := *r
	c.accounts = make(map[string]*accountShares, len(r.accounts))
	for account, a := range r.accounts {
		c.accounts[account] = a.cloned()
	}
	return &c
}

// answers must be every one held of the run, past until too, as a window's
// models are told from them all. r must be the caller's own.
func (r *runShares) fold(answers []answered, from, until instant) {
	byAccount := make(map[string][]*answered)
	for i := range answers {
		account := answers[i].account.Value()
		byAccount[account] = append(byAccount[account], &answers[i])
	}
	for account, given := range byAccount {
		a := r.accounts[account]
		if a == nil {
			a = &accountShares{windows: make(map[string]*windowShare), ours: make(map[unique.Handle[string]]bool)}
			r.accounts[account] = a
		}
		a.fold(given, from, until)
	}
}

func (r *runShares) shares() map[string]map[string]float64 {
	shares := make(map[string]map[string]float64, len(r.accounts))
	for account, a := range r.accounts {
		if s := a.shares(); len(s) > 0 {
			shares[account] = s
		}
	}
	return shares
}

func (a *accountShares) cloned() *accountShares {
	c := &accountShares{windows: make(map[string]*windowShare, len(a.windows)), ours: maps.Clone(a.ours)}
	for key, w := range a.windows {
		cw := *w
		cw.climb = w.climb.Clone()
		c.windows[key] = &cw
	}
	return c
}

// A request's reading comes with its first byte, before its output, which a
// later reading counts. A model's own window counts only the models whose
// answers read it.
// Readings go in read order, each after the requests ended by then, so a fold
// in parts climbs and shares exactly as one of everything.
func (a *accountShares) fold(answers []*answered, from, until instant) {
	models := modelsRead(answers)
	var reading, ending []*answered
	for _, r := range answers {
		if r.read.compare(from) >= 0 && r.read.compare(until) < 0 {
			reading = append(reading, r)
		}
		if r.end.compare(from) >= 0 && r.end.compare(until) < 0 {
			ending = append(ending, r)
		}
	}
	slices.SortFunc(reading, readFirst)
	slices.SortFunc(ending, func(x, y *answered) int { return x.end.compare(y.end) })
	next := 0
	for _, r := range reading {
		for ; next < len(ending) && ending[next].end.compare(r.read) <= 0; next++ {
			a.ended(ending[next])
		}
		at := r.read.time()
		for _, k := range r.windows {
			w := k.Window()
			a.window(w.Key, models).take(w, at)
		}
	}
	for _, r := range ending[next:] {
		a.ended(r)
	}
}

func modelsRead(answers []*answered) map[string]map[unique.Handle[string]]bool {
	models := make(map[string]map[unique.Handle[string]]bool)
	for _, r := range answers {
		for _, k := range r.windows {
			key := k.Window().Key
			if models[key] == nil {
				models[key] = make(map[unique.Handle[string]]bool)
			}
			models[key][r.model] = true
		}
	}
	return models
}

func (a *accountShares) ended(r *answered) {
	for _, w := range a.windows {
		if w.countsToward(r.model) {
			w.pending.add(r)
		}
	}
	if r.ours {
		a.ours[r.model] = true
	}
}

// Requests ended before a window's first reading go uncounted, as that reading
// climbs nothing.
func (a *accountShares) window(key string, models map[string]map[unique.Handle[string]]bool) *windowShare {
	if w := a.windows[key]; w != nil {
		return w
	}
	w := &windowShare{climb: ledger.NewClimb(key, nil), shared: slices.Contains(claude.SharedWindows(), key), models: models[key]}
	a.windows[key] = w
	return w
}

func (a *accountShares) shares() map[string]float64 {
	shares := make(map[string]float64)
	for key, w := range a.windows {
		for model := range a.ours {
			if w.countsToward(model) {
				shares[key] = w.share
				break
			}
		}
	}
	return shares
}

func (e *tokensEnded) add(r *answered) {
	e.all += r.tokens
	if r.ours {
		e.ours += r.tokens
	}
}

func (w *windowShare) countsToward(model unique.Handle[string]) bool {
	return w.shared || w.models[model]
}

// A reading that says nothing of the window leaves pending to the next.
func (w *windowShare) take(reading quota.Window, at time.Time) {
	climbed, ok := w.climb.Take(reading, at)
	if !ok {
		return
	}
	all, ours := w.pending.all, w.pending.ours
	w.pending = tokensEnded{}
	if climbed > 0 && all > 0 {
		w.share += climbed * float64(ours) / float64(all)
	}
}

func earlier(a, b instant) instant {
	if a.compare(b) <= 0 {
		return a
	}
	return b
}
