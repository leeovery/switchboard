package status

import (
	"cmp"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

type Pool struct {
	Accounts []string     `json:"accounts"`
	Pinned   bool         `json:"pinned,omitempty"`
	Windows  []PoolWindow `json:"windows"`
}

type PoolWindow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// The accounts that have the window, or may have it.
	Of int `json:"of"`
	// In accounts' worth: 1.5 is an account and a half.
	Room float64 `json:"room"`
	// The accounts' mean use, nil if none is counted.
	Used *float64 `json:"used,omitempty"`
	// The mean even pace of the windows running, nil if none is.
	Pace *float64 `json:"pace,omitempty"`
}

const (
	UpcomingBack    = "back"
	UpcomingRunsOut = "runs_out"
	UpcomingReset   = "reset"
	UpcomingPrime   = "prime"
)

type Upcoming struct {
	At      time.Time `json:"at"`
	Account string    `json:"account"`
	Kind    string    `json:"kind"`
	// "" for an account back from holding every request, and for a prime.
	Window string `json:"window,omitempty"`
	// Cap is set if it's back from, or runs out at, its cap rather than its
	// limit. Refused is set if the refusal of its token lifts last.
	Cap     bool `json:"cap,omitempty"`
	Refused bool `json:"refused,omitempty"`
}

// WorkedOut goes by the document's own fields only, so doing it twice changes
// nothing, and an older router's document gains what it lacks.
func (d Document) WorkedOut(policy score.Policy) Document {
	d = d.forecasted(policy)
	judged := d.judgeAll(d.GeneratedAt, policy)
	pool, coming := d.pool(judged), d.comingUp(judged, d.GeneratedAt)
	d.Accounts = slices.Clone(d.Accounts)
	for i, j := range judged {
		d.Accounts[i].Windows = j.measured()
	}
	d.Pool, d.ComingUp = pool, coming
	return d
}

// AccountWorkedOut leaves out the forecast, run-outs, the pool and what's
// coming up.
func (d Document) AccountWorkedOut(id string, policy score.Policy) (Account, bool) {
	a, ok := d.Account(id)
	if ok {
		a.Windows = d.windowStatesOf(a, d.GeneratedAt, policy).measuredWindows()
	}
	return a, ok
}

// capped and refused are holds on every request: a cap or a refusal of one
// model's isn't set here.
type standing struct {
	lapsed      []string
	held        Hold
	limited     bool
	capped      bool
	refused     bool
	refusedRead StaleCause
}

// A document can note a window lapsed that the account doesn't list.
func (a Account) hasLapsed(key string, at time.Time, policy score.Policy) bool {
	w, ok := a.Window(key)
	if !ok {
		w = quota.Window{Key: key}
	}
	return a.lapsed(w, at, policy)
}

func (a Account) lapsed(w quota.Window, at time.Time, policy score.Policy) bool {
	return slices.Contains(a.Lapsed, w.Key) || policy.HasLapsed(w, at)
}

func (a Account) lapsedAt(at time.Time, policy score.Policy) []string {
	var keys []string
	for _, w := range a.Windows {
		if a.lapsed(w, at, policy) {
			keys = append(keys, w.Key)
		}
	}
	return keys
}

// WindowAt gives a lapsed window empty with no reset, as it isn't running. Any
// other that has reset since it was read runs on, empty, to its next reset.
func (a Account) WindowAt(key string, at time.Time, policy score.Policy) (quota.Window, bool) {
	w, ok := a.Window(key)
	if !ok {
		return quota.Window{}, false
	}
	return a.asItStands(w, at, policy), true
}

func (a Account) asItStands(w quota.Window, at time.Time, policy score.Policy) quota.Window {
	return windowAsOf(w, a.lapsed(w, at, policy), at)
}

func windowAsOf(w quota.Window, lapsed bool, at time.Time) quota.Window {
	if lapsed {
		return quota.Window{Key: w.Key, Label: w.Label}
	}
	return score.Current(w, at)
}

func (d Document) paceOf(stands quota.Window, now time.Time) (float64, bool) {
	return score.Elapsed(stands, d.readAt(now))
}

func (d Document) allowanceOf(a Account, stands quota.Window, now time.Time) quota.Allowance {
	from := d.readAt(now)
	// A window that started after the read counts from its start, so its
	// allowance is never spread over more than its length.
	if start, _, ok := stands.Span(); ok {
		from = score.Later(from, start)
	}
	allowance, _ := score.AllowanceOf(stands, d.floor(a), from)
	return allowance
}

func (a Account) idleAt(at time.Time, policy score.Policy) bool {
	return a.hasLapsed(policy.Started, at, policy)
}

func (s standing) running(key string) bool {
	return !slices.Contains(s.lapsed, key)
}

func (s standing) every() bool {
	return s.limited && s.held.Every
}

func (s standing) outOfQuota() bool {
	return s.every() || s.capped
}

func (s standing) shut() bool {
	return s.outOfQuota() || s.turnedAway()
}

func (s standing) turnedAway() bool {
	return s.refused || s.refusedRead != 0
}

type lastHold int

const (
	lastLimit lastHold = iota
	lastCap
	lastRefusal
)

// back is zero if none holds, or one has no known end. If two lift together,
// last is the limit before the cap, and either before the refusal.
func (s standing) back(capBack, refused time.Time) (back time.Time, last lastHold) {
	var lifts []time.Time
	if s.every() {
		lifts = append(lifts, s.held.Until)
	}
	if s.capped {
		lifts = append(lifts, capBack)
	}
	last = s.quotaLast(capBack)
	quotaBack := s.held.Until
	if last == lastCap {
		quotaBack = capBack
	}
	if s.refusedRead != 0 {
		refused = time.Time{}
	}
	if s.turnedAway() {
		lifts = append(lifts, refused)
		if !s.outOfQuota() || refused.After(quotaBack) {
			last = lastRefusal
		}
	}
	return lastLift(lifts), last
}

// A hold with no known end lifts last.
func (s standing) quotaLast(capBack time.Time) lastHold {
	switch {
	case !s.capped:
		return lastLimit
	case !s.every(), capBack.IsZero():
		return lastCap
	case s.held.Until.IsZero():
		return lastLimit
	case capBack.After(s.held.Until):
		return lastCap
	}
	return lastLimit
}

func lastLift(lifts []time.Time) time.Time {
	var last time.Time
	for _, t := range lifts {
		if t.IsZero() {
			return time.Time{}
		}
		last = score.Later(last, t)
	}
	return last
}

// A limit that names no window holds the account, but takes no window's room:
// each has what its reading leaves.
func (s standing) holds(key string) bool {
	return s.limited && slices.Contains(s.held.Windows, key)
}

func (d Document) measure(a Account, s standing, key string, stands quota.Window, at time.Time) (*float64, quota.Allowance) {
	var pace *float64
	if p, ok := d.paceOf(stands, at); ok {
		pace = &p
	}
	if s.holds(key) {
		return pace, quota.Allowance{}
	}
	return pace, d.allowanceOf(a, stands, at)
}

func (d Document) floor(a Account) float64 {
	if d.reserveHolds(a) {
		return floorUnder(a.Reserve)
	}
	return floorUnder(0)
}

func floorUnder(reserve float64) float64 {
	return 1 - reserve
}

func (d Document) pool(accounts []judgedAccount) Pool {
	if !d.pooled() {
		return Pool{}
	}
	members := d.members(accounts)
	p := Pool{Pinned: !d.Pin.IsZero(), Windows: []PoolWindow{}}
	var keys []string
	for _, m := range members {
		p.Accounts = append(p.Accounts, m.states.account.ID)
		for _, w := range m.windows {
			if !slices.Contains(keys, w.window.Key) {
				keys = append(keys, w.window.Key)
			}
		}
	}
	slices.SortFunc(keys, quota.CompareKeys)
	for _, key := range keys {
		if w := poolWindow(members, key); w.kept(len(members)) {
			p.Windows = append(p.Windows, w)
		}
	}
	return p
}

func (d Document) members(accounts []judgedAccount) []judgedAccount {
	var members []judgedAccount
	for _, j := range accounts {
		if d.inPool(j.states.account.ID) {
			members = append(members, j)
		}
	}
	return members
}

func (w PoolWindow) kept(members int) bool {
	return keeps(w.Of, members)
}

func keeps(of, members int) bool {
	return of >= 2 || of == members
}

func (d Document) poolLacks(accounts []judgedAccount, key string) bool {
	if !d.pooled() {
		return false
	}
	members := d.members(accounts)
	return !keeps(haveOrMay(members, key), len(members))
}

func haveOrMay(members []judgedAccount, key string) int {
	n := 0
	for _, m := range members {
		if !m.states.lacksWindow(key) {
			n++
		}
	}
	return n
}

func (d Document) pooled() bool {
	return len(d.Accounts) > 1 && slices.ContainsFunc(d.Accounts, func(a Account) bool { return d.inPool(a.ID) })
}

func (d Document) inPool(id string) bool {
	return d.Pin.IsZero() || d.Pin.Has(id)
}

func poolWindow(members []judgedAccount, key string) PoolWindow {
	pw := PoolWindow{Key: key, Of: haveOrMay(members, key)}
	var used, paces float64
	var counted, running int
	for _, m := range members {
		w, ok := m.window(key)
		if !ok {
			continue
		}
		pw.Label = cmp.Or(pw.Label, w.window.Label)
		pw.Room += w.room
		if u, ok := m.usedOf(w); ok {
			used, counted = used+u, counted+1
		}
		if w.pace != nil {
			paces, running = paces+*w.pace, running+1
		}
	}
	pw.Used, pw.Pace = meanOf(used, counted), meanOf(paces, running)
	return pw
}

func meanOf(sum float64, n int) *float64 {
	if n == 0 {
		return nil
	}
	return new(sum / float64(n))
}

// The pool's bar fills to its accounts' mean use instead.
func PoolUsed(room float64, accounts int) float64 {
	return 1 - room/float64(accounts)
}

func (j judgedAccount) usedOf(w judged) (float64, bool) {
	if j.states.uncounted() {
		return 0, false
	}
	return w.stands.Utilization, true
}

func (s windowStates) uncounted() bool {
	_, unknown := s.unknown(true)
	return unknown || s.stood.turnedAway()
}

func (s windowStates) poolRoom(j judged) float64 {
	w := j.window
	switch {
	case s.uncounted():
		return 0
	// Out of quota, it can't start this window, even if the hold lifts before
	// the reset.
	case w.Key == s.policy.Started && s.stood.outOfQuota():
		return 0
	case s.heldThrough(j.stands.ResetsAt):
		return 0
	case s.stood.holds(w.Key):
		return 0
	}
	return score.Room(w, s.doc.floor(s.account), s.now)
}

// comingUp is nil, not empty, if nothing is, to match a document read back from
// JSON.
func (d Document) comingUp(judged []judgedAccount, now time.Time) []Upcoming {
	var all []Upcoming
	for _, j := range judged {
		all = append(all, d.comingTo(j)...)
	}
	for _, s := range d.Prime.Slots {
		all = append(all, Upcoming{At: s.Next, Account: s.Account, Kind: UpcomingPrime})
	}
	var after []Upcoming
	for _, u := range all {
		if u.At.After(now) {
			u.At = u.At.UTC()
			after = append(after, u)
		}
	}
	slices.SortStableFunc(after, func(x, y Upcoming) int { return x.At.Compare(y.At) })
	return after
}

func (d Document) comingTo(j judgedAccount) []Upcoming {
	backs := d.backs(j)
	return slices.Concat(backs, j.runningOut(), j.resets(backs))
}

func (d Document) backs(j judgedAccount) []Upcoming {
	var backs []Upcoming
	if j.states.stood.outOfQuota() {
		backs = j.backFromEvery()
	}
	return append(backs, d.backsOfModels(j)...)
}

func (d Document) backsOfModels(j judgedAccount) []Upcoming {
	a, s, policy := j.states.account, j.states.stood, j.states.policy
	if s.refusedRead != 0 {
		return nil
	}
	var backs []Upcoming
	for _, key := range s.held.Windows {
		if s.limited && !policy.IsShared(key) {
			backs = append(backs, Upcoming{At: j.states.liftsAt(key), Account: a.ID, Kind: UpcomingBack, Window: key})
		}
	}
	if !d.reserveHolds(a) {
		return backs
	}
	for _, key := range j.states.reached {
		if w, ok := j.window(key); ok && !policy.IsShared(key) && !s.holds(key) {
			backs = append(backs, Upcoming{At: w.window.ResetsAt, Account: a.ID, Kind: UpcomingBack, Window: key, Cap: true})
		}
	}
	return backs
}

func (j judgedAccount) backFromEvery() []Upcoming {
	s := j.states
	if s.back.IsZero() {
		return nil
	}
	return []Upcoming{{At: s.back, Account: s.account.ID, Kind: UpcomingBack, Cap: s.last == lastCap, Refused: s.last == lastRefusal}}
}

func (j judgedAccount) runningOut() []Upcoming {
	// Its use can't rise while it can take no request.
	if j.states.stood.shut() {
		return nil
	}
	var outs []Upcoming
	for _, w := range j.windows {
		if kind, _ := j.states.kindOf(w); kind == WindowRunsOut {
			outs = append(outs, Upcoming{At: w.out.At, Account: j.states.account.ID, Kind: UpcomingRunsOut, Window: w.window.Key, Cap: w.out.Reserve})
		}
	}
	return outs
}

// resets leaves out one that only repeats an account coming back, one its
// account's hold lasts through, and a model's own week resetting with the
// shared week.
func (j judgedAccount) resets(backs []Upcoming) []Upcoming {
	var resets []Upcoming
	for _, w := range j.windows {
		key, next := w.window.Key, w.stands.ResetsAt
		back := slices.ContainsFunc(backs, func(b Upcoming) bool {
			return b.At.Equal(next) && (b.Window == "" || b.Window == key)
		})
		if !j.states.stood.running(key) || next.IsZero() || back || j.states.heldThrough(next) || j.resetsWithItsWeek(w, next) {
			continue
		}
		resets = append(resets, Upcoming{At: next, Account: j.states.account.ID, Kind: UpcomingReset, Window: key})
	}
	return resets
}

func (j judgedAccount) resetsWithItsWeek(w judged, next time.Time) bool {
	policy := j.states.policy
	length, ok := quota.Length(w.window.Key)
	if !ok || policy.IsShared(w.window.Key) {
		return false
	}
	return slices.ContainsFunc(j.windows, func(shared judged) bool {
		l, ok := quota.Length(shared.window.Key)
		return ok && l == length && policy.IsShared(shared.window.Key) && shared.stands.ResetsAt.Equal(next)
	})
}
