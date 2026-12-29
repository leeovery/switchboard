package views

import (
	"iter"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// PoolRead filters what's recorded to one pool's work, each request by the pool
// it recorded at the time, and windows by the pool the account is in now. The
// zero value reads every pool's.
type PoolRead struct {
	ID string
	// Once the move to pools is done, the first pool's id: work recorded in no pool
	// is its.
	First string
	// False where nothing places the account.
	PoolOf func(account string) (string, bool)
	none   bool
}

// Where every pool is fenced and none named, so their work is never shown
// together.
func NoPool() PoolRead {
	return PoolRead{none: true}
}

func (p PoolRead) holds(account string) bool {
	return !p.none && status.AccountIn(account, p.ID, p.PoolOf)
}

func (p PoolRead) reads(account string) bool {
	return p.every() || p.holds(account)
}

func (p PoolRead) every() bool {
	return p.ID == "" && !p.none
}

func (p PoolRead) keeps(recorded string) bool {
	return p.every() || !p.none && ledger.RecordedIn(recorded, p.ID, p.First)
}

func (p PoolRead) in() ledger.RoutedIn {
	if p.every() {
		return nil
	}
	return p.keeps
}

func (p PoolRead) keepsOf(pools []string) (some, all bool) {
	if p.every() {
		return true, true
	}
	kept := 0
	for _, pool := range pools {
		if p.keeps(pool) {
			kept++
		}
	}
	return kept > 0, kept == len(pools)
}

// A day with lines but no standing summary, as today, may hold anything.
func (p PoolRead) mayHoldOn(l LedgerHeld, date string) bool {
	switch {
	case p.every():
		return true
	case p.none:
		return false
	}
	day, ok := dayfile.DayBounds(date)
	if !ok {
		return false
	}
	held, told := l.DaysHeldOn(day.FileDates())
	return !told || slices.ContainsFunc(p.summaries(held), LogFilter{}.through().mayKeep)
}

func (p PoolRead) Lines(lines iter.Seq[ledger.Held]) iter.Seq[ledger.Held] {
	if p.every() {
		return lines
	}
	return func(yield func(ledger.Held) bool) {
		for h := range lines {
			if p.keeps(h.Pool) && !yield(h) {
				return
			}
		}
	}
}

// It may return lines itself, so don't change the result in place.
func (p PoolRead) Held(lines []ledger.Held) []ledger.Held {
	return keptIn(p, lines, func(h *ledger.Held) string { return h.Pool })
}

func keptIn[L any](p PoolRead, lines []L, pool func(*L) string) []L {
	if p.every() {
		return lines
	}
	for i := range lines {
		if !p.keeps(pool(&lines[i])) {
			return keptPast(p, lines, i, pool)
		}
	}
	return lines
}

func keptPast[L any](p PoolRead, lines []L, dropped int, pool func(*L) string) []L {
	held := slices.Clone(lines[:dropped])
	for i := dropped + 1; i < len(lines); i++ {
		if p.keeps(pool(&lines[i])) {
			held = append(held, lines[i])
		}
	}
	return held
}

// The store takes the pool's lines. Every line is still kept for the pages'
// points, which share rises across every session.
func (p PoolRead) Took(gained []ledger.Held, days map[string][]ledger.Held) Taken {
	t := Taken{gained: takenOf(p.Held(gained)), days: make(map[string]takenLines, len(days)), read: tailRead{gained: p.ownedAll(gained), days: make(map[string][]ledger.Held, len(days))}}
	for date, lines := range days {
		t.days[date], t.read.days[date] = takenOf(p.Held(lines)), p.ownedAll(lines)
	}
	return t
}

// A line routed in another pool loses its session, so it still counts in its
// account's rises but not as the session's own.
func (p PoolRead) ownedAll(lines []ledger.Held) []ledger.Held {
	in := p.in()
	i := slices.IndexFunc(lines, func(h ledger.Held) bool { return in.Owner(h.Pool, h.Session) != h.Session })
	if i < 0 {
		return lines
	}
	owned := slices.Clone(lines)
	for ; i < len(owned); i++ {
		owned[i].Session = in.Owner(owned[i].Pool, owned[i].Session)
	}
	return owned
}

func (p PoolRead) Days(l LedgerDays) LedgerDays {
	if p.every() {
		return l
	}
	return poolDays{read: p, days: l}
}

func (p PoolRead) Dates(l LedgerDates) LedgerDates {
	if p.every() {
		return l
	}
	return poolDates{read: p, dates: l}
}

func (p PoolRead) summaries(read []ledger.Summary) []ledger.Summary {
	days := make([]ledger.Summary, len(read))
	for i, s := range read {
		days[i] = p.summary(s)
	}
	return days
}

func (p PoolRead) summary(s ledger.Summary) ledger.Summary {
	if p.none {
		s.Accounts = nil
		return s
	}
	whole := s.Accounts
	s = s.InPool(p.ID, p.First)
	s.Accounts = slices.DeleteFunc(s.Accounts, func(a ledger.AccountDay) bool {
		return a.Idle() && !p.showsIdle(accountDayOf(whole, a.Account))
	})
	return s
}

// An idle day naming its pool shows there too, but in no other pool where
// nothing places the account now.
func (p PoolRead) showsIdle(day ledger.AccountDay) bool {
	if pool := day.IdlePool(); pool != "" {
		return p.keeps(pool) || status.AccountPlacedIn(day.Account, p.ID, p.PoolOf)
	}
	return p.holds(day.Account)
}

func accountDayOf(days []ledger.AccountDay, account string) ledger.AccountDay {
	if i := slices.IndexFunc(days, func(a ledger.AccountDay) bool { return a.Account == account }); i >= 0 {
		return days[i]
	}
	return ledger.AccountDay{Account: account}
}

type poolDays struct {
	read PoolRead
	days LedgerDays
}

func (d poolDays) Days(from time.Time) []ledger.Summary {
	return d.read.summaries(d.days.Days(from))
}

// So a pool added to an old ledger doesn't count the days before it as days of
// none. Nil where l can't tell where it begins.
func (p PoolRead) Start(l LedgerDates) LedgerStart {
	start, ok := l.(LedgerStart)
	switch {
	case !ok || p.every():
		return start
	case p.none:
		return todayStart{}
	}
	return poolStart{start: start, dates: p.Dates(l)}
}

type todayStart struct{}

func (todayStart) FirstDay(now time.Time) (time.Time, error) {
	return dayfile.DayStart(now.Local(), 0), nil
}

type poolStart struct {
	start LedgerStart
	dates LedgerDates
}

const poolStartRead = 31

// A pool yet to work begins today, so every day's summary isn't read at each
// ask.
func (s poolStart) FirstDay(now time.Time) (time.Time, error) {
	first, err := s.start.FirstDay(now)
	if err != nil {
		return first, err
	}
	today := dayfile.DayStart(now.Local(), 0)
	for dates := range slices.Chunk(dayfile.Span(first, dayfile.DayStart(today, -1)), poolStartRead) {
		for _, day := range s.dates.DaysOn(dates) {
			if workedOn(day) {
				start, _, _ := dayfile.Day(day.Day)
				return start, nil
			}
		}
	}
	return today, nil
}

func workedOn(s ledger.Summary) bool {
	return slices.ContainsFunc(s.Accounts, func(a ledger.AccountDay) bool { return !a.Idle() })
}

type poolDates struct {
	read  PoolRead
	dates LedgerDates
}

func (d poolDates) DaysOn(dates []string) []ledger.Summary {
	return d.read.summaries(d.dates.DaysOn(dates))
}

func (p PoolRead) Windows(w Windows) Windows {
	if p.every() {
		return w
	}
	return Windows{Windows: slices.DeleteFunc(slices.Clone(w.Windows), func(r WindowReadings) bool { return !p.reads(r.Account) })}
}

func (p PoolRead) Shows(e status.Event) bool {
	return p.every() || !p.none && e.InPool(p.ID, p.First, p.PoolOf)
}

func (p PoolRead) ShowsHeld(h events.Held) bool {
	return p.Shows(h.Event)
}

func (p PoolRead) Events(held iter.Seq[events.Held]) iter.Seq[events.Held] {
	if p.every() {
		return held
	}
	return func(yield func(events.Held) bool) {
		for h := range held {
			if p.ShowsHeld(h) && !yield(h) {
				return
			}
		}
	}
}

func (p PoolRead) Filed(e Events) Events {
	if p.every() || e == nil {
		return e
	}
	return poolEvents{Events: e, read: p}
}

// filteredBy recognises only poolEvents itself: a reader wrapping one passes as
// every pool's, and the moves other pools' events tell are lost. Unwrap it
// first.
func filteredBy(filed Events) (Events, func(e status.Event) bool) {
	if pool, ok := filed.(poolEvents); ok {
		return pool.Events, pool.read.Shows
	}
	return filed, func(status.Event) bool { return true }
}

type poolEvents struct {
	Events
	read PoolRead
}

func (e poolEvents) Between(from, to time.Time) iter.Seq[events.Line] {
	return func(yield func(events.Line) bool) {
		for l := range e.Events.Between(from, to) {
			if e.read.Shows(l.Event) && !yield(l) {
				return
			}
		}
	}
}

// Ledger gives each session as if only its lines in the pool existed, resting
// on a state folded from those alone. A reader taking every line is still
// handed every pool's, for the points.
func (p PoolRead) Ledger(l Ledger) Ledger {
	if p.every() || l == nil {
		return l
	}
	return poolLedger{Ledger: l, read: p}
}

type poolLedger struct {
	Ledger
	read PoolRead
}

func (l poolLedger) Sessions(in ledger.RoutedIn, ids []string, rest func(id string) ledger.Rest, take func(date string, line ledger.Line)) map[string]ledger.SessionFrom {
	return l.inPool(ids, l.Ledger.Sessions(l.within(in), ids, rest, l.owning(take)))
}

func (l poolLedger) SessionsOf(in ledger.RoutedIn, ids []string, rest func(id string) ledger.Rest, take func(date string, line ledger.Line)) map[string]ledger.SessionFrom {
	return l.inPool(ids, l.Ledger.SessionsOf(l.within(in), ids, rest, l.owning(take)))
}

// A pool read through another reads no wider than either.
func (l poolLedger) within(in ledger.RoutedIn) ledger.RoutedIn {
	keeps := l.read.in()
	if in == nil {
		return keeps
	}
	return func(recorded string) bool { return in(recorded) && keeps(recorded) }
}

func (l poolLedger) owning(take func(string, ledger.Line)) func(string, ledger.Line) {
	if take == nil {
		return nil
	}
	in := l.read.in()
	return func(date string, line ledger.Line) {
		line.Session = in.Owner(line.Pool, line.Session)
		take(date, line)
	}
}

// A session with no line in the pool is dropped, unless asked for and resting
// on a state. Else one resumed in another pool would have its state restored at
// every read, and never be listed.
func (l poolLedger) inPool(asked []string, sessions map[string]ledger.SessionFrom) map[string]ledger.SessionFrom {
	in := make(map[string]ledger.SessionFrom, len(sessions))
	for id, s := range sessions {
		if s.Lines = keptIn(l.read, s.Lines, func(line *ledger.Line) string { return line.Pool }); len(s.Lines) == 0 {
			s.Lines = nil
		}
		if s.Lines != nil || s.Base != nil && slices.Contains(asked, id) {
			in[id] = s
		}
	}
	return in
}
