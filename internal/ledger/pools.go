package ledger

import (
	"cmp"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
)

// Summaries before it hold all their work in no pool.
const poolsVersion = 7

// Work in no pool, as releases before pools filed it, is the first pool's. first gives "" until the
// move to pools is done.
func FirstPool(first func() string) Option {
	return func(o *options) { o.firstPool = first }
}

// It records the pool each idle account is in when a day is first summarised. A day summarised
// again keeps the pools named then, even none, so no late line stamps a day with where an account
// is now. Only the router's ledger is given it.
func IdlePools(poolOf func(account string) (string, bool)) Option {
	return func(o *options) { o.idlePools = poolOf }
}

// What a reader summarises days by: one made on the same grounds can be reused. First is the first
// pool's id.
type Grounds struct {
	Caps  Caps
	First string
}

func (g Grounds) Same(h Grounds) bool {
	return g.Caps.Same(h.Caps) && g.First == h.First
}

// It makes held and made comparable before made is to know held, so that an account's pools still
// add up to its whole. held may be nil.
func (d days) fitted(made Summary, held *Summary) (Summary, *Summary) {
	made.Accounts = d.idlePlaced(slices.Clone(made.Accounts), held)
	first, asked := d.firstOf(made, held)
	var fit *Summary
	if held != nil {
		f := *held
		f.Accounts = slices.Clone(held.Accounts)
		for i, h := range f.Accounts {
			j := slices.IndexFunc(made.Accounts, func(a AccountDay) bool { return a.Account == h.Account })
			if j >= 0 {
				made.Accounts[j], f.Accounts[i] = fittedAccount(made.Accounts[j], h, held.Version < poolsVersion, first != "")
			}
		}
		fit = &f
	}
	// fittedAccount's second case can leave work in no pool where neither had any.
	if !asked {
		first, _ = d.firstOf(made, fit)
	}
	if first != "" {
		made = made.unpooledIn(first)
		if fit != nil {
			*fit = fit.unpooledIn(first)
		}
	}
	return made, fit
}

// With a held summary, the pools of idle accounts are already fixed.
func (d days) idlePlaced(accounts []AccountDay, held *Summary) []AccountDay {
	if d.idlePools == nil || held != nil {
		return accounts
	}
	for i, a := range accounts {
		if a.Account == "" || !a.Idle() {
			continue
		}
		if pool, ok := d.idlePools(a.Account); ok {
			accounts[i].Pool = pool
		}
	}
	return accounts
}

// asked is false if neither has work in no pool.
func (d days) firstOf(made Summary, held *Summary) (string, bool) {
	unpooled := made.worksIn("") || held != nil && held.worksIn("")
	if !unpooled || d.firstPool == nil {
		return "", false
	}
	return d.firstPool(), true
}

// The two days may split work by pool differently: held may be from before pools, or before its
// lines were given the first pool.
//
// If made counts no less, its lines hold all of held's, so held is split as made is; but not once
// the first pool is known, for work in no pool: a loss in another pool would hide behind lines
// filed in the first since. If held was never split and lines were lost, their pools can't be told,
// so all of made's work goes in held's one pool. Otherwise each pool is compared alone, as the
// whole wouldn't show a loss in one.
func fittedAccount(made, held AccountDay, unsplit, firstKnown bool) (AccountDay, AccountDay) {
	renamed := !firstKnown && held.worksIn("") && !made.worksIn("")
	switch {
	case (unsplit || renamed) && made.covers(held.Work):
		held = held.pooled(made.poolDays())
	case unsplit:
		pool := held.Pool
		if held.Pools != nil {
			pool = ""
		}
		made.Pool, made.Pools = pool, nil
		held.Pool, held.Pools = pool, nil
	}
	return made, held
}

func (s Summary) worksIn(pool string) bool {
	return slices.ContainsFunc(s.Accounts, func(a AccountDay) bool { return a.worksIn(pool) })
}

func (s Summary) unpooledIn(pool string) Summary {
	accounts := make([]AccountDay, len(s.Accounts))
	for i, a := range s.Accounts {
		accounts[i], _ = a.unpooledIn(pool)
	}
	s.Accounts = accounts
	return s
}

func (a AccountDay) worksIn(pool string) bool {
	return slices.ContainsFunc(a.poolDays(), func(p PoolDay) bool { return config.SamePool(p.Pool, pool) })
}

// It means w's lines hold every one held's did, as far as counts can tell.
func (w Work) covers(held Work) bool {
	if w.Sessions < held.Sessions || w.MovedOn < held.MovedOn || w.MovedOff < held.MovedOff {
		return false
	}
	return !slices.ContainsFunc(held.Models, func(h ModelDay) bool {
		i := slices.IndexFunc(w.Models, func(m ModelDay) bool { return m.key() == h.key() })
		return i < 0 || !w.Models[i].countsNoLess(h)
	})
}

func (m ModelDay) countsNoLess(held ModelDay) bool {
	return m.Upstream >= held.Upstream && m.NoUsage >= held.NoUsage && m.Unsent >= held.Unsent &&
		m.Checks >= held.Checks && m.Counts >= held.Counts && m.Sessions >= held.Sessions && m.askersCountNoLess(held)
}

func (m ModelDay) askersCountNoLess(held ModelDay) bool {
	return !slices.ContainsFunc(held.Askers, func(h AskerDay) bool {
		a := m.asker(h.Asker)
		return a.Upstream < h.Upstream || a.NoUsage < h.NoUsage
	})
}

// false if it had no work in no pool.
func (a AccountDay) unpooledIn(pool string) (AccountDay, bool) {
	return a.repooled(func(id string) string { return cmp.Or(id, pool) })
}

// Two pools given one id become one. false if nothing changed.
func (a AccountDay) repooled(pool func(id string) string) (AccountDay, bool) {
	if a.Idle() {
		return a.idleRepooled(pool)
	}
	days := slices.Clone(a.poolDays())
	changed := false
	for i, d := range days {
		if to := pool(d.Pool); to != d.Pool {
			days[i].Pool, changed = to, true
		}
	}
	if !changed {
		return a, false
	}
	merged := mergedBy(days, PoolDay.key, mergedPool, strings.Compare)
	for i, p := range merged {
		// A session that moved in both moved once.
		merged[i].MovedOn, merged[i].MovedOff = min(p.MovedOn, a.MovedOn), min(p.MovedOff, a.MovedOff)
	}
	return a.pooled(merged), true
}

// A day that names no pool still names none: which it was in was never recorded.
func (a AccountDay) idleRepooled(pool func(id string) string) (AccountDay, bool) {
	was := a.IdlePool()
	if was == "" {
		return a, false
	}
	a.Pool = pool(was)
	return a, a.Pool != was
}

// The pool an idle account was in as the day was summarised. "" for a day with work, or one that
// never recorded it.
func (a AccountDay) IdlePool() string {
	if !a.Idle() {
		return ""
	}
	return a.Pool
}

// pools is sorted, each once, "" for lines that named none. It may be changed in place.
func RecordingPool(pools []string, pool string) []string {
	if i, held := slices.BinarySearch(pools, pool); !held {
		pools = slices.Insert(pools, i, pool)
	}
	return pools
}

// nil if the lines named no pool, so what's stored is the same as before pools.
func StoredPools(pools []string) []string {
	if slices.Equal(pools, []string{""}) {
		return nil
	}
	return pools
}

// nil reads back as the one pool "".
func RecordedPools(stored []string) []string {
	if len(stored) == 0 {
		return []string{""}
	}
	return stored
}

// The one rule for which pool a request is of. first is "" until the move to pools is done.
func PoolRecorded(recorded, first string) string {
	return cmp.Or(recorded, first)
}

// Ids are compared by config.SamePool, never ==.
func RecordedIn(recorded, pool, first string) bool {
	return config.SamePool(PoolRecorded(recorded, first), pool)
}

// nil means every pool.
type RoutedIn func(recorded string) bool

func routedIn(pool, first string) RoutedIn {
	return func(recorded string) bool { return RecordedIn(recorded, pool, first) }
}

// The session itself if the request was in the pool, "" if in another. Every pool's requests still
// raise an account's windows, but only the pool's count as the session's own.
func (in RoutedIn) Owner(recorded, session string) string {
	if in != nil && !in(recorded) {
		return ""
	}
	return session
}

// It groups the ids that are one pool, as "" and the first pool's id are once the first is known.
func poolsApart(pools []string, first string) [][]string {
	var apart [][]string
	for _, pool := range pools {
		i := slices.IndexFunc(apart, func(of []string) bool { return RecordedIn(pool, poolOf(of, first), first) })
		if i < 0 {
			apart = append(apart, []string{pool})
			continue
		}
		apart[i] = append(apart[i], pool)
	}
	return apart
}

func poolOf(pools []string, first string) string {
	return PoolRecorded(pools[0], first)
}

// entry has its Pools, State and Part replaced by the pool's. apart is as in stateKey. outside
// means none of the entry's lines were in the pool, so only lines after it can be.
type entryState struct {
	entry   DigestEntry
	apart   int
	outside bool
}

// false if e holds no state of the pool alone: its builder knew another first pool, or folded none
// apart.
func (e DigestEntry) in(in RoutedIn) (entryState, bool) {
	if in == nil {
		return entryState{entry: e}, true
	}
	kept := slices.DeleteFunc(slices.Clone(e.Pools), func(pool string) bool { return !in(pool) })
	switch {
	case len(kept) == 0:
		return entryState{outside: true}, true
	case len(kept) == len(e.Pools):
		return entryState{entry: e}, true
	}
	i := slices.IndexFunc(e.Apart, func(s PoolState) bool { return slices.Equal(s.Pools, kept) })
	if i < 0 {
		return entryState{}, false
	}
	s := e.Apart[i]
	return entryState{entry: DigestEntry{RestsOn: e.RestsOn, Pools: s.Pools, State: s.State, Part: s.Part}, apart: i + 1}, true
}

// Version, Lines and Bytes stay the whole day's.
func (s Summary) InPool(pool, first string) Summary {
	var accounts []AccountDay
	for _, a := range s.Accounts {
		if in := a.InPool(pool, first); in.Account != "" || !in.Idle() {
			accounts = append(accounts, in)
		}
	}
	s.Accounts = accounts
	return s
}

// An account's windows are kept whole, as they're its own whatever its pool. first is "" until the
// move to pools is done.
func (a AccountDay) InPool(pool, first string) AccountDay {
	if first != "" {
		a, _ = a.unpooledIn(first)
	}
	a.Work = a.workIn(pool)
	a.Pool, a.Pools = pool, nil
	return a
}

// Lines may record one pool's id in two cases, so all that match are merged. With no work there,
// its sessions are nil or empty as the whole's are.
func (a AccountDay) workIn(pool string) Work {
	if a.Pools == nil && config.SamePool(a.Pool, pool) {
		return a.Work
	}
	var in []Work
	for _, p := range a.Pools {
		if config.SamePool(p.Pool, pool) {
			in = append(in, p.Work)
		}
	}
	switch {
	case len(in) > 0:
		return mergedWorks(in)
	case a.SessionIDs == nil:
		return Work{}
	}
	return Work{SessionIDs: []string{}}
}

func mergedWorks(works []Work) Work {
	merged := works[0]
	for _, w := range works[1:] {
		merged = mergedWork(merged, w)
	}
	return merged
}

// Empty for a day of no work, though it may name a pool.
func (a AccountDay) poolDays() []PoolDay {
	switch {
	case a.Pools != nil:
		return a.Pools
	case a.Idle():
		return nil
	}
	return []PoolDay{{Pool: a.Pool, Work: a.Work}}
}

func (p PoolDay) key() string {
	return p.Pool
}

// A day with no pools keeps the pool it names.
func (a AccountDay) pooled(pools []PoolDay) AccountDay {
	a.Pools = nil
	switch len(pools) {
	case 0:
	case 1:
		a.Pool = pools[0].Pool
	default:
		a.Pool, a.Pools = "", pools
	}
	return a
}

func (w Work) Idle() bool {
	return len(w.Models) == 0 && w.Sessions == 0 && w.MovedOn == 0 && w.MovedOff == 0
}
