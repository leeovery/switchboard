package router

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/prime"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	// How long an account has no room for the requests refused on it, whatever
	// its windows read.
	refusedFor = 10 * time.Minute
	// How long a limit holds if the upstream doesn't say.
	limitedFor = 5 * time.Minute
)

// Orders the requests sent and the readings taken in for certain, while a wall
// clock can be set back between them. Zero, as for what the state file kept, is
// before them all.
type moment uint64

type usage struct {
	// taken is the moment each reading was taken in.
	windows map[string]quota.Window
	taken   map[string]moment
	// When each was last read, zero if that isn't known. They differ, as an
	// answer reads only the windows its model counts.
	readAt  map[string]time.Time
	updated time.Time
	// probed is when the last probe ended, whatever it read, and the backoff
	// runs from it. ended is when the last one that gave anything ended, even
	// on an old token, and a prime is judged at it.
	probed, ended time.Time
	// A refused read's error outlasts later failures of other kinds.
	probeErr    string
	refusedRead quota.ReadRefusal
	// Probes in a row that read nothing, up to backingOff.
	misses int
	// When the refusals in a row began. heldTold is whether the hold they
	// started has been told of.
	refusedSince time.Time
	heldTold     bool
	// Why a hold told before a restart was refused, if the token changed while
	// the router was down, so its lift is still to be told. "" otherwise.
	liftUntold quota.ReadRefusal
	warned     map[string]time.Time
	// The moment the account last went out on another token. A probe or request
	// sent before says nothing of this one's.
	afresh moment
	// A probe that ends while this is set went out on a token the account no
	// longer holds.
	tokenless bool
	// Set until a probe ends on the token the account holds, so the rounds
	// probe it however lately the account was read: a token replaced by hand
	// may be another subscription's.
	unchecked bool
	// The windows the last probe expected but couldn't read, each until it's
	// read.
	failures []quota.Failure
	// From the answer to the request sent last, at extraSent.
	extra     quota.ExtraUsage
	extraSent moment
	// Of the account's token, so they hold back every request.
	refused refusals
	// By model family, and each holds back only that family's requests.
	forbidden map[string]refusals
	// The limit reached last, as its latest answer says. Only this one holds
	// requests back.
	limited limit
	// The limits that may still be in force, newest last, with every window
	// each has been named in. A limit reached again in one of those windows
	// keeps its identity.
	reached []limit
	// The windows at the account's reserve when last looked at, for the log.
	reserved []string
	// The reserve each window's last line in the readings history was recorded
	// under. Missing if that isn't known.
	recordedUnder map[string]float64
	trails        trails
	fast          map[string]forecast.Fast
	// When the request was sent whose answer showed the window reset by hand. A
	// reading from one sent before that is from before the reset.
	resetBy map[string]moment
	// The shared windows the account no longer reports, each with the moment
	// that was seen, zero if the state file kept it.
	absent map[string]moment
}

// Holds for refusedFor. by is the id of the request refused.
type refusal struct {
	at     time.Time
	status int
	by     string
}

func (r refusal) inForce(now time.Time) bool {
	return !r.at.IsZero() && now.Sub(r.at) < refusedFor
}

func (r refusal) until() time.Time {
	return r.at.Add(refusedFor)
}

func (r refusal) report(family string) status.Refusal {
	return status.Refusal{Until: r.until(), Status: r.status, Family: family}
}

type refusals []refusal

// Zero if there's none.
func (rs refusals) latest() refusal {
	if len(rs) == 0 {
		return refusal{}
	}
	return slices.MaxFunc(rs, func(a, b refusal) int { return a.at.Compare(b.at) })
}

func (rs refusals) inForce(now time.Time) bool {
	return rs.latest().inForce(now)
}

func (rs refusals) with(r refusal) refusals {
	return append(slices.DeleteFunc(slices.Clone(rs), func(old refusal) bool { return !old.inForce(r.at) }), r)
}

func (rs refusals) without(by string) refusals {
	return slices.DeleteFunc(slices.Clone(rs), func(r refusal) bool { return r.by == by })
}

// Holds back the requests its windows count, or every request if it names none,
// whatever the account's windows read, as they may not show it. guessed is when
// it lifts if the upstream didn't say.
type limit struct {
	status.Limit
	guessed time.Time
	set     moment
}

// If the account has room only after every window named has reset, something
// not named holds it until then, so no window lifts sooner.
func limitOf(reached quota.Outcome, windows []string, now time.Time) limit {
	guess := now.Add(limitedFor)
	named := status.Limit{Windows: reached.Rejected, Until: reached.LimitedUntil.UTC()}
	for key, reset := range reached.Resets {
		if !reset.After(now) {
			reset = guess
		}
		named.Resets = withTime(named.Resets, key, reset)
		named.Until = score.Later(named.Until, reset)
	}
	if !named.Until.After(now) {
		named.Until = guess
	}
	if last, _ := named.Lifts(anyWindow); last.Before(named.Until) {
		named.Resets = nil
	}
	return limit{Limit: limitIn(windows, named.LiftsOff), guessed: guess}
}

func among(keys []string) func(key string) bool {
	return func(key string) bool { return slices.Contains(keys, key) }
}

func anyWindow(string) bool {
	return true
}

func (l limit) inForce(now time.Time) bool {
	return now.Before(l.Until)
}

// The same limit, reached again, if they share a window it still holds. A limit
// that names none holds them all.
func (l limit) again(windows []string, now time.Time) bool {
	return l.inForce(now) && (len(windows) == 0 || l.Bars(now, among(windows)))
}

// The request must have been sent after the limit was set, as an earlier one
// may show the room there was before it. The windows can't show a limit that
// named none lifted: only time does, or an answered request, as in admits.
func (l limit) liftedBy(windows []quota.Window, at time.Time, sent moment) bool {
	if len(l.Windows) == 0 || sent <= l.set {
		return false
	}
	for _, key := range l.AsOf(at).Windows {
		i := slices.IndexFunc(windows, func(w quota.Window) bool { return w.Key == key })
		if i < 0 || !score.Available(windows[i:i+1], 0, anyWindow, at) {
			return false
		}
	}
	return true
}

// Any request answered with success shows a limit that named no window lifted,
// as it held back every request.
func (l limit) admits(at time.Time, sent moment) bool {
	return l.inForce(at) && len(l.Windows) == 0 && sent > l.set
}

// It's safe for concurrent use.
type state struct {
	accounts accounts
	pools    *membership
	policy   score.Policy
	family   func(model string) string
	now      func() time.Time
	// Both are called with s.mu held, so they mustn't block or call s. routine
	// is for what the state file can keep less often: a reading off an answer,
	// or how a probe went.
	changed, routine func()
	// Called with s.mu held, so it mustn't block or call s. It reports whether
	// it queued the lines: they're dropped until Run opens the history.
	history func([]readings.Reading) bool
	moments atomic.Uint64

	mu    sync.Mutex
	usage map[string]*usage
	seen  map[string]map[string]bool
	// Counts the limits reached, from 1 as the router starts, as each one's
	// identity.
	limits int
	// grouped is what demand was last reckoned in, and can be behind pools
	// until regroup. sizes are in Pro weeks, by account. days is each pool's
	// day rate.
	grouped *poolTable
	sizes   map[string]float64
	days    map[string]forecast.Day
	// By account id, so seed can place each reading in the pool its account was
	// in then.
	joined map[string]poolsJoined
	hold   forecast.Hold
	// A copy of the sessions' pins, kept up by repin.
	pins pins
	// Under a lock of its own, which is taken with s.mu held, never before it.
	paces *paces
}

func newState(accounts accounts, pools *membership, policy score.Policy, family func(string) string, now func() time.Time, changed, routine func()) *state {
	s := &state{
		accounts: accounts,
		pools:    pools,
		policy:   policy,
		family:   family,
		now:      now,
		changed:  changed,
		routine:  routine,
		history:  func([]readings.Reading) bool { return false },
		usage:    make(map[string]*usage, len(accounts)),
		seen:     make(map[string]map[string]bool),
		grouped:  pools.current(),
		days:     make(map[string]forecast.Day),
		joined:   make(map[string]poolsJoined),
		paces:    &paces{},
	}
	s.sizes = s.sizesIn(s.grouped)
	s.pacePools()
	for _, a := range accounts {
		s.usage[a.ID] = &usage{
			windows:       make(map[string]quota.Window),
			taken:         make(map[string]moment),
			readAt:        make(map[string]time.Time),
			forbidden:     make(map[string]refusals),
			trails:        make(trails),
			fast:          make(map[string]forecast.Fast),
			resetBy:       make(map[string]moment),
			absent:        make(map[string]moment),
			tokenless:     !a.hasToken(),
			recordedUnder: make(map[string]float64),
		}
	}
	return s
}

func (s *state) mark() moment {
	return moment(s.moments.Add(1))
}

// whole is whether the reading has every window that counts the request, as an
// answer with success to one that spends quota does. It returns the limits the
// reading shows lifted early.
func (s *state) recordAnswer(id string, windows []quota.Window, sent moment, whole bool) []LimitLifted {
	at := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	was := slices.Clone(u.reached)
	changed, took, news := s.take(id, windows, at, sent, whole)
	renoted := s.toHistory(id, changed, at, readings.FromAnswer)
	switch {
	case news || renoted:
		s.changed()
	case took:
		s.routine()
	}
	return u.liftedSince(id, was, at)
}

// news is whether a window was retired or is back. s.mu must be held.
func (s *state) take(id string, windows []quota.Window, at time.Time, sent moment, whole bool) (changed []quota.Window, took, news bool) {
	s.regroup()
	u := s.usage[id]
	taken := s.mark()
	counting, back := u.unretire(windows, sent)
	changed, risen, took := u.take(counting, at, sent, taken)
	var retired []string
	if whole {
		retired = u.retire(windows, s.policy.Shared, sent, taken)
	}
	for key, rise := range risen {
		s.rose(s.grouped.in, id, key, rise, at)
	}
	s.judgeRooms(s.roomsNow(), at)
	for _, key := range back {
		logger.Info("reports the window again", "account", id, "window", key)
	}
	for _, key := range retired {
		logger.Info("no longer reports the window", "account", id, "window", key)
	}
	return changed, took, len(back) > 0 || len(retired) > 0
}

// A whole reading that reports one shared window reports every one the account
// has, so one it leaves out is gone. If it reports none of them, only a model's
// own, it says nothing. A window read off a request sent later, but answered
// first, stands.
func (u *usage) retire(windows []quota.Window, shared []string, sent, taken moment) []string {
	reports := func(key string) bool {
		return slices.ContainsFunc(windows, func(w quota.Window) bool { return w.Key == key })
	}
	if !slices.ContainsFunc(shared, reports) {
		return nil
	}
	var retired []string
	for _, key := range shared {
		if _, gone := u.absent[key]; gone || reports(key) || sent < u.taken[key] {
			continue
		}
		u.forget(key)
		u.absent[key] = taken
		retired = append(retired, key)
	}
	return retired
}

func (u *usage) forget(key string) {
	delete(u.windows, key)
	delete(u.taken, key)
	delete(u.readAt, key)
	delete(u.resetBy, key)
	delete(u.recordedUnder, key)
	u.forgetRates(key)
}

// A reading of a retired window is stale if its request was sent before the
// window was seen gone. One sent since brings it back.
func (u *usage) unretire(windows []quota.Window, sent moment) (counting []quota.Window, back []string) {
	for _, w := range windows {
		gone, retired := u.absent[w.Key]
		switch {
		case !retired:
		case sent < gone:
			continue
		default:
			delete(u.absent, w.Key)
			back = append(back, w.Key)
		}
		counting = append(counting, w)
	}
	return counting, back
}

// An account never read counts as having the window.
func (s *state) primable(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, gone := s.usage[id].absent[s.policy.Started]
	return !gone
}

func (s *state) recordExtra(id string, extra quota.ExtraUsage, sent moment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if took, _ := s.usage[id].takeExtra(extra, sent); took {
		s.routine()
	}
}

func (u *usage) takeExtra(extra quota.ExtraUsage, sent moment) (took, changed bool) {
	if !extra.Given() || sent < u.extraSent {
		return false, false
	}
	changed = extraOtherwise(u.extra, extra)
	u.extra, u.extraSent = extra, sent
	return true, changed
}

func extraOtherwise(held, e quota.ExtraUsage) bool {
	switch {
	case held.Status != e.Status || !held.ResetsAt.Equal(e.ResetsAt):
		return true
	case held.Utilization == nil || e.Utilization == nil:
		return held.Utilization != e.Utilization
	}
	return *held.Utilization != *e.Utilization
}

func (s *state) admitted(id string, sent moment) []LimitLifted {
	at := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	was := slices.Clone(u.reached)
	u.admitted(at, sent)
	return u.liftedSince(id, was, at)
}

// was is a copy of u.reached from before the change. A limit that had already
// run out isn't news.
func (u *usage) liftedSince(id string, was []limit, now time.Time) []LimitLifted {
	var lifted []LimitLifted
	for _, l := range was {
		if l.inForce(now) && !slices.ContainsFunc(u.reached, func(r limit) bool { return r.ID == l.ID }) {
			lifted = append(lifted, LimitLifted{Account: id, Limit: l.ID})
		}
	}
	return lifted
}

// A probe on a token the account no longer holds still gives its usage, the
// same on either token, and its end, for a prime's verdict. How it went says
// nothing of the present token, so it starts no hold or backoff. A hold started
// by a probe on the present token is saved at once, so a router stopped soon
// after never tells it twice.
func (s *state) recordProbe(id string, probed quota.Probe, err error, sent moment, from readings.Source) probeTaken {
	at := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	taken := probeTaken{tokenGone: sent < u.afresh || u.tokenless}
	if !taken.tokenGone {
		u.unchecked = false
	}
	if err != nil {
		if !taken.tokenGone {
			u.probed, u.ended = at, at
			started := u.failed(redact.Text(err.Error()), quota.RefusalOf(err), at)
			u.misses = min(u.misses+1, backingOff)
			if !started {
				s.routine()
				return taken
			}
			u.heldTold, taken.held = true, &ReadHeld{Account: id, Refused: u.refusedRead, Status: quota.APIStatusOf(err)}
			s.changed()
		}
		return taken
	}
	u.ended = at
	if !taken.tokenGone {
		taken.warn = u.warnOf(probed.Failures, at)
		u.probed, u.failures = at, slices.Clone(probed.Failures)
	}
	was := slices.Clone(u.reached)
	if probed.Admitted {
		u.admitted(at, sent)
	}
	changed, took, windowNews := s.take(id, probed.Windows, at, sent, probed.Admitted)
	tookExtra, newExtra := u.takeExtra(probed.Extra, sent)
	renoted := s.toHistory(id, changed, at, from)
	news := windowNews || newExtra || len(changed) > 0 || renoted
	took = took || tookExtra
	for key, models := range probed.Models {
		for _, model := range models {
			news = s.see(key, model) || news
		}
	}
	switch {
	case news:
		s.changed()
	case took || !taken.tokenGone:
		s.routine()
	}
	taken.lifted = u.liftedSince(id, was, at)
	return taken
}

// held is nil if no hold started. warn are the keys of the unread windows to
// warn of.
type probeTaken struct {
	tokenGone bool
	lifted    []LimitLifted
	held      *ReadHeld
	warn      []string
}

// A window is warned of when first unread, then every rewarnAfter until it's
// read. A probe that neither reads a window nor fails to says nothing of it.
func (u *usage) warnOf(failures []quota.Failure, now time.Time) []string {
	var warn []string
	for _, f := range failures {
		if at, ok := u.warned[f.Window]; ok && now.Sub(at) < rewarnAfter {
			continue
		}
		if u.warned == nil {
			u.warned = make(map[string]time.Time)
		}
		u.warned[f.Window] = now
		warn = append(warn, f.Window)
	}
	return warn
}

func (s *state) learn(model string, windows []quota.Window) {
	s.mu.Lock()
	defer s.mu.Unlock()
	news := false
	for _, w := range windows {
		news = s.see(w.Key, model) || news
	}
	if news {
		s.changed()
	}
}

// An unknown model says nothing. s.mu must be held.
func (s *state) see(key, model string) bool {
	if model == "" {
		return false
	}
	return s.seeFamily(key, s.family(model))
}

// s.mu must be held.
func (s *state) seeFamily(key, family string) bool {
	if s.seen[key][family] {
		return false
	}
	if s.seen[key] == nil {
		s.seen[key] = make(map[string]bool)
	}
	s.seen[key][family] = true
	return true
}

// It reports false if the account has gone out on another token since sent, as
// it was the old one that was refused.
func (s *state) refuse(id string, status int, by string, sent moment) (time.Time, bool) {
	r := refusal{at: s.now().UTC(), status: status, by: by}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	if sent < u.afresh {
		return time.Time{}, false
	}
	u.refused = u.refused.with(r)
	return r.until(), true
}

// Probes and requests sent before this say nothing of the new token. It reports
// false if no refusal was in force.
func (s *state) tokenReplaced(id string) (RefusalLifted, bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	held := u.refused.inForce(now)
	u.refused = nil
	u.probesAfresh()
	u.afresh, u.unchecked = s.mark(), true
	return RefusalLifted{Account: id}, held
}

// The same token back excuses none of the failures still to come on it. Another
// one does, through tokenReplaced, which is called first.
func (s *state) tokenGained(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	u.probesAfreshOnItsToken()
	u.tokenless, u.unchecked = false, true
}

// A restart with the lost token back would take up what the state file kept of
// its probes, so all that goes but a refused read, which that token would only
// meet again.
func (s *state) tokenLost(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	u.probesAfreshOnItsToken()
	u.tokenless = true
}

// For another token, so a refused read goes too.
func (u *usage) probesAfresh() {
	u.probed, u.probeErr, u.refusedRead, u.refusedSince, u.misses, u.failures, u.warned = time.Time{}, "", "", time.Time{}, 0, nil, nil
	u.heldTold = false
}

// For the same token, lost or back, so a refused read stays: it would only be
// refused again.
func (u *usage) probesAfreshOnItsToken() {
	err, refused, since, told := u.probeErr, u.refusedRead, u.refusedSince, u.heldTold
	keep := u.readRefused()
	u.probesAfresh()
	if keep {
		u.probeErr, u.refusedRead, u.refusedSince, u.heldTold = err, refused, since, told
	}
}

func (s *state) forbid(id, family string, status int, by string) time.Time {
	r := refusal{at: s.now().UTC(), status: status, by: by}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	u.forbidden[family] = u.forbidden[family].with(r)
	return r.until()
}

// A token's refusals stay, as they say something of the account. by is the
// request's id.
func (s *state) takeBack(by string) []RefusalLifted {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	var lifted []RefusalLifted
	for _, a := range s.accounts {
		u := s.usage[a.ID]
		for _, family := range slices.Sorted(maps.Keys(u.forbidden)) {
			rs := u.forbidden[family]
			kept := rs.without(by)
			if slices.ContainsFunc(rs, func(r refusal) bool { return r.by == by && r.inForce(now) }) {
				lifted = append(lifted, RefusalLifted{Account: a.ID, Family: family, Request: by})
			}
			u.forbidden[family] = kept
		}
	}
	return lifted
}

// A limit reached while one holds a window it names is that one again, and
// keeps its identity, but holds as this answer says, the latest word. It
// reports false, changing nothing, if every window named has been reset by hand
// since the request was sent.
func (s *state) reachLimit(id string, reached quota.Outcome, sent moment) (LimitReached, bool) {
	now := s.now().UTC()
	set := s.mark()
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	kept := u.sinceReset(reached.Rejected, sent)
	if len(reached.Rejected) > 0 && len(kept) == 0 {
		return LimitReached{Account: id, Windows: slices.Clone(reached.Rejected)}, false
	}
	identity, again := u.reachedAgain(kept, now)
	if !again {
		s.limits++
		identity = s.limits
	}
	u.limited = limitOf(reached, kept, now)
	u.limited.ID, u.limited.set = identity, set
	u.noteReached(u.limited)
	return LimitReached{Account: id, Windows: slices.Clone(kept), Until: u.limited.Until, Resets: maps.Clone(u.limited.Resets), Limit: identity, Again: again}, true
}

func (u *usage) reachedAgain(windows []string, now time.Time) (int, bool) {
	u.reached = slices.DeleteFunc(u.reached, func(l limit) bool { return !l.inForce(now) })
	for _, l := range slices.Backward(u.reached) {
		if l.again(windows, now) {
			return l.ID, true
		}
	}
	return 0, false
}

// l is the latest word on the windows it names, and can bring their resets
// sooner, as after a reset by hand. If it names none, it doesn't say when any
// resets, so the later time holds.
func (u *usage) noteReached(l limit) {
	i := slices.IndexFunc(u.reached, func(r limit) bool { return r.ID == l.ID })
	if i < 0 {
		l.Windows, l.Resets = slices.Clone(l.Windows), maps.Clone(l.Resets)
		u.reached = append(u.reached, l)
		return
	}
	r := &u.reached[i]
	of := func(was, latest time.Time) time.Time { return cmp.Or(latest, was) }
	if len(l.Windows) == 0 && len(r.Windows) > 0 {
		of = score.Later
	}
	r.Limit, r.set = reachedToo(r.Limit, l.Limit, of), l.set
}

// A limit's event ends when the limit does, so what's left of a limit stands
// only if it holds as long. Otherwise the whole limit goes, and one reached
// later is another.
func (u *usage) lift() {
	lifted := u.limited
	u.limited = limit{}
	i := slices.IndexFunc(u.reached, func(l limit) bool { return l.ID == lifted.ID })
	if i < 0 {
		return
	}
	r := &u.reached[i]
	left := limitIn(slices.DeleteFunc(slices.Clone(r.Windows), among(lifted.Windows)), r.LiftsOff)
	if len(lifted.Windows) == 0 || left.Until.Before(r.Until) {
		u.reached = slices.Delete(u.reached, i, i+1)
		return
	}
	left.ID = r.ID
	r.Limit = left
}

// A window reset by hand since the request was sent no longer has the use the
// upstream rejected. A limit naming none can't be told from one in a window
// that wasn't reset.
func (u *usage) sinceReset(windows []string, sent moment) []string {
	return slices.DeleteFunc(slices.Clone(windows), func(key string) bool {
		by, ok := u.resetBy[key]
		return ok && !u.windows[key].RestartedAt.IsZero() && sent < by
	})
}

// An account the state file kept a reading of needs no probe.
func (s *state) startDue(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	return u.updated.IsZero() && s.probeable(u, now)
}

func (s *state) due(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	return now.Sub(u.updated) > staleAfter && s.probeable(u, now) && !u.spacedOff(now)
}

// A spent or refused account is probed however lately it was read: only a probe
// shows a limit lifted by hand, and only a clean read lifts a refusal.
func (s *state) refreshing(ask refreshAsk) func(id string, now time.Time) bool {
	return func(id string, now time.Time) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		u := s.usage[id]
		stale := now.Sub(u.updated) > ask.maxAge || u.spent(s.policy, now) || u.readRefused()
		return stale && s.probeable(u, now) && (!ask.spaced || !u.spacedOff(now))
	}
}

// For an account with no room, in case a window has reset unseen.
func (s *state) dueAgain(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	return now.Sub(u.updated) >= reprobeAfter && s.probeable(u, now) && !u.spacedOff(now)
}

// An account whose probes fail isn't probed at every ask. s.mu must be held.
func (s *state) probeable(u *usage, now time.Time) bool {
	return now.Sub(u.probed) >= reprobeAfter && u.harmless(s.policy, now)
}

// A probe is a request, so it would start a lapsed window. That costs nothing
// if the account can take no request anyway, and only a probe shows that it can
// again.
func (u *usage) harmless(policy score.Policy, now time.Time) bool {
	return u.spent(policy, now) || u.readRefused() || len(policy.Lapsed(u.latest(), now)) == 0
}

// clears reports whether a window started then would reset before the account's
// next prime.
func (s *state) rounding(clears func(id string, now time.Time) bool) func(id string, now time.Time) bool {
	return func(id string, now time.Time) bool {
		due, ifClear := s.onRounds(id, now)
		return due || ifClear && clears(id, now)
	}
}

func (s *state) onRounds(id string, now time.Time) (due, ifClear bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage[id].onRounds(s.policy, now)
}

// due is whether to probe now. ifClear is whether to probe if the window that
// would start resets before the next prime. A week about to reset unread is due
// whatever the other windows read.
func (u *usage) onRounds(policy score.Policy, now time.Time) (due, ifClear bool) {
	switch {
	case u.refused.inForce(now) || now.Sub(u.probed) < retryAfter(u.misses):
		return false, false
	case u.weekEnding(now):
		return true, false
	case now.Sub(u.updated) < unreadFor && !u.unchecked:
		return false, false
	}
	harmless := u.harmless(policy, now)
	return harmless, !harmless
}

// One probe within beforeWeekReset of the reset is the window's only attempt,
// whether or not it read the window.
func (u *usage) weekEnding(now time.Time) bool {
	for key, w := range u.windows {
		if !quota.MultiDay(key) || w.ResetsAt.IsZero() {
			continue
		}
		from := score.Current(w, now).ResetsAt.Add(-beforeWeekReset)
		if !now.Before(from) && score.Later(u.readAt[key], u.probed).Before(from) {
			return true
		}
	}
	return false
}

// It reports false while the token is refused or the account is spent, as a
// prime couldn't start its window.
func (s *state) nextPrime(id string, schedule prime.Schedule, now time.Time) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	if freed, ok := u.freed(s.policy, now); !ok || freed.After(now) {
		return time.Time{}, false
	}
	return u.primeAt(id, schedule, s.policy, now)
}

// When the primer should look again. Unlike nextPrime, it looks past a refusal
// or spent quota to when that ends, so the prime is on time.
func (s *state) nextLook(id string, schedule prime.Schedule, now time.Time) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	freed, ok := u.freed(s.policy, now)
	if !ok {
		return time.Time{}, false
	}
	return u.primeAt(id, schedule, s.policy, freed.In(now.Location()))
}

// A failed prime waits longer, and a refused read as long as its backoff on the
// rounds. It reports false if the schedule can't say.
func (u *usage) primeAt(id string, schedule prime.Schedule, policy score.Policy, from time.Time) (time.Time, bool) {
	at, ok := schedule.Next(id, u.latest(), from)
	if !ok {
		return time.Time{}, false
	}
	retry := reprobeAfter
	if u.primeFailed(policy) {
		retry = reprimeAfter
	}
	if u.readRefused() {
		retry = max(retry, retryAfter(u.misses))
	}
	return score.Later(at, u.probed.Add(retry)), true
}

// When no refused token or spent quota holds back a prime, now if none does. It
// reports false if a spent window's reset isn't known.
func (u *usage) freed(policy score.Policy, now time.Time) (time.Time, bool) {
	at := now
	if u.refused.inForce(now) {
		at = score.Later(at, u.refused.latest().until())
	}
	if until, _ := u.limited.Lifts(policy.IsShared); until.After(now) {
		at = score.Later(at, until)
	}
	windows := u.current(policy, now)
	for i, w := range windows {
		switch {
		case score.Available(windows[i:i+1], 0, policy.IsShared, now):
		case w.ResetsAt.IsZero():
			return time.Time{}, false
		default:
			at = score.Later(at, w.ResetsAt)
		}
	}
	return at, true
}

func (s *state) primeFailed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage[id].primeFailed(s.policy)
}

func (u *usage) primeFailed(policy score.Policy) bool {
	windows := u.latest()
	return u.probeErr != "" || len(windows) == 0 || len(policy.Lapsed(windows, u.ended)) > 0
}

func (s *state) view(pool, model string, now time.Time) view {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteReserves(now)
	return s.viewing(pool, model, now)
}

// For saying where a request would go without sending one, so it leaves the log
// alone.
func (s *state) glance(pool, model string, now time.Time) view {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.viewing(pool, model, now)
}

// Every choice is made from one view, of one reading of the pools, so none goes
// outside its pool. s.mu must be held.
func (s *state) viewing(pool, model string, now time.Time) view {
	family, applies := s.family(model), s.counting(model)
	pools := s.pools.current()
	v := view{policy: s.policy, now: now, applies: applies, pool: pools.of(pool), apart: pools.apart()}
	for _, a := range s.accounts {
		if !pools.holds(v.pool, a.ID) {
			continue
		}
		v.members = append(v.members, a.ID)
		if !a.hasToken() {
			continue
		}
		u := s.usage[a.ID]
		pace, _ := u.pace(s.policy, now)
		perishing, known := u.recentRate(s.policy.Perishable, now)
		v.candidates = append(v.candidates, score.Candidate{
			ID: a.ID, Windows: u.current(s.policy, now), Reserve: a.Reserve,
			Rate: pace.Rate, PerishableRate: perishing, PerishableKnown: known,
		})
		if u.barred(now, family, applies) {
			v.barred = append(v.barred, a.ID)
		}
		if u.refuses(now, family) {
			v.refused = append(v.refused, a.ID)
		}
		if u.readRefused() {
			if v.readRefused == nil {
				v.readRefused = make(map[string]readRefusal)
			}
			v.readRefused[a.ID] = readRefusal{cause: status.RefusedRead(u.refusedRead), since: u.refusedSince}
		}
		if u.limited.inForce(now) {
			if v.limited == nil {
				v.limited = make(map[string]limit)
			}
			v.limited[a.ID] = u.limited
		}
	}
	return v
}

// Called for every choice, so the log tells of a reserve before any choice it
// holds back. s.mu must be held.
func (s *state) noteReserves(now time.Time) {
	for _, a := range s.accounts {
		if a.hasToken() {
			s.usage[a.ID].noteReserve(a, s.policy, now)
		}
	}
}

func (u *usage) noteReserve(a account, policy score.Policy, now time.Time) {
	reserved := score.AtReserve(u.current(policy, now), a.Reserve, now)
	if held := except(reserved, u.reserved); len(held) > 0 {
		logger.Info("held back by its reserve", "account", a.ID, "windows", strings.Join(held, ","), "reserve", a.Reserve)
	}
	if freed := except(u.reserved, reserved); len(freed) > 0 {
		logger.Info("let go at its reset", "account", a.ID, "windows", strings.Join(freed, ","))
	}
	u.reserved = reserved
}

func except(keys, others []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return slices.Contains(others, key) })
}

func (u *usage) barred(now time.Time, family string, applies func(key string) bool) bool {
	return u.refuses(now, family) || u.limited.Bars(now, applies)
}

func (u *usage) refuses(now time.Time, family string) bool {
	return u.turnedAway(now) || u.forbidden[family].inForce(now)
}

// For a request of any model, whatever the windows read.
func (u *usage) shut(now time.Time, shared func(key string) bool) bool {
	return u.turnedAway(now) || u.limited.Bars(now, shared)
}

// Like shut at a moment gone, when a refused read holds only from when the
// refusals began.
func (u *usage) shutThen(at time.Time, shared func(key string) bool) bool {
	return u.refused.inForce(at) || u.heldByReadAt(at) || u.limited.Bars(at, shared)
}

// The upstream refusing the token also keeps the account off the rounds and
// unprimed. A refused read doesn't, as only another read can lift it.
func (u *usage) turnedAway(now time.Time) bool {
	return u.refused.inForce(now) || u.readRefused()
}

// The subscription has ended, or the token is refused. Only a clean read or
// another token clears it.
func (u *usage) readRefused() bool {
	return status.RefusedRead(u.refusedRead) != 0
}

func (s *state) readRefusedSaid(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	said, _ := status.RefusedRead(s.usage[id].refusedRead).Said()
	return said
}

// For a moment gone. Routing uses turnedAway, which holds whatever the clock
// says.
func (u *usage) heldByReadAt(at time.Time) bool {
	return u.readRefused() && !at.Before(u.refusedSince)
}

// A read that times out, or fails in any other way, doesn't say a refusal has
// ended, so the account stays held. Another refusal changes why, but not since
// when. It reports whether a hold started.
func (u *usage) failed(err string, refused quota.ReadRefusal, at time.Time) (started bool) {
	refusal := status.RefusedRead(refused) != 0
	switch {
	case u.readRefused() && !refusal:
		return false
	case refusal && !u.readRefused():
		u.refusedSince, started = at, true
	}
	u.probeErr, u.refusedRead = err, refused
	return started
}

// A refused account takes no request until a clean read, so probing it sooner
// than the rounds' backoff gains nothing, and logs another warning.
func (u *usage) spacedOff(now time.Time) bool {
	return u.readRefused() && now.Sub(u.probed) < retryAfter(u.misses)
}

// By its limits, not its reserve, for a request of any model.
func (u *usage) spent(policy score.Policy, now time.Time) bool {
	windows := u.current(policy, now)
	return u.limited.Bars(now, policy.IsShared) || len(windows) > 0 && !score.Available(windows, 0, policy.IsShared, now)
}

// A window not yet seen on any family counts too.
func (s *state) counting(model string) func(key string) bool {
	family := s.family(model)
	others := make(map[string]bool)
	for key, families := range s.seen {
		if !s.policy.IsShared(key) && !families[family] {
			others[key] = true
		}
	}
	return func(key string) bool { return !others[key] }
}

// It reports false if every reading was stale, leaving the account as it was.
// risen is how far each window's use rose.
func (u *usage) take(windows []quota.Window, at time.Time, sent, taken moment) (changed []quota.Window, risen map[string]float64, took bool) {
	var merged []quota.Window
	for _, w := range windows {
		held := u.windows[w.Key]
		kept, outcome := mergeLater(held, w, sent > u.taken[w.Key])
		if outcome == stale || u.fromBeforeReset(held, w, sent) {
			continue
		}
		if outcome == counted {
			kept = startedAgain(held, kept, at)
			if score.ResetByHand(held, kept) {
				u.resetBy[w.Key] = sent
			}
			u.windows[w.Key], u.taken[w.Key], u.readAt[w.Key] = kept, taken, at
			if rise := u.note(held, kept, at); rise > 0 {
				if risen == nil {
					risen = make(map[string]float64)
				}
				risen[w.Key] = rise
			}
		}
		if readsOtherwise(held, kept) {
			changed = append(changed, kept)
		}
		u.failures = slices.DeleteFunc(u.failures, func(f quota.Failure) bool { return f.Window == w.Key })
		delete(u.warned, w.Key)
		merged = append(merged, kept)
	}
	if len(merged) == 0 {
		return nil, nil, false
	}
	u.updated, u.probeErr, u.refusedRead, u.refusedSince, u.misses, u.heldTold = at, "", "", time.Time{}, 0, false
	if u.limited.liftedBy(merged, at, sent) {
		u.lift()
	}
	u.liftReached(merged, at, sent)
	return changed, risen, true
}

// These limits hold nothing back, as only u.limited does. But one lifted can't
// be reached again, so each lift is news.
func (u *usage) liftReached(windows []quota.Window, at time.Time, sent moment) {
	u.reached = slices.DeleteFunc(u.reached, func(l limit) bool {
		held := l.ID == u.limited.ID && u.limited.inForce(at)
		return !held && l.liftedBy(windows, at, sent)
	})
}

// An answer to a request sent before a reset by hand would put back the use the
// reset took away.
func (u *usage) fromBeforeReset(held, w quota.Window, sent moment) bool {
	by, ok := u.resetBy[w.Key]
	return ok && !held.RestartedAt.IsZero() && w.ResetsAt.Equal(held.ResetsAt) && sent < by
}

func readsOtherwise(held, kept quota.Window) bool {
	return kept.Utilization != held.Utilization || !kept.ResetsAt.Equal(held.ResetsAt) || kept.Status != held.Status
}

func (u *usage) admitted(at time.Time, sent moment) {
	if u.limited.admits(at, sent) {
		u.lift()
	}
}

type fate int

const (
	// Of a window that's gone, so it changes nothing.
	stale fate = iota
	// Older than the reading held, which stands.
	outweighed
	counted
)

// after is whether w's request was sent after held was taken in. Then w counts
// however low it reads, as after a reset by hand. An earlier request may have
// been overtaken, so the resets decide. A later reset is a new window, and an
// earlier one is stale. With the same one, use only rises, so the higher
// stands, and so does a rejection in either.
func mergeLater(held, w quota.Window, after bool) (quota.Window, fate) {
	switch {
	case after || w.ResetsAt.IsZero() || w.ResetsAt.After(held.ResetsAt):
		return w, counted
	case w.ResetsAt.Before(held.ResetsAt):
		return held, stale
	case w.Utilization >= held.Utilization:
		if held.Status == quota.StatusRejected {
			w.Status = held.Status
		}
		return w, counted
	case w.Status == quota.StatusRejected && held.Status != quota.StatusRejected:
		held.Status = w.Status
		return held, counted
	default:
		return held, outweighed
	}
}

// RestartedAt is at after a reset by hand, and zero for a new window, which
// runs its whole length before its reset.
func startedAgain(held, kept quota.Window, at time.Time) quota.Window {
	switch {
	case kept.ResetsAt.IsZero() || !kept.ResetsAt.Equal(held.ResetsAt):
		kept.RestartedAt = time.Time{}
	case score.ResetByHand(held, kept):
		kept.RestartedAt = at
	default:
		kept.RestartedAt = held.RestartedAt
	}
	return kept
}

func (s *state) document(pinned ...string) status.Document {
	return s.documentOf(s.everyAccount(), pinned)
}

func (s *state) documentOf(rd poolRead, pinned []string) status.Document {
	now := s.now()
	accounts := s.statuses(now, rd, pinned)
	doc := status.Document{
		GeneratedAt: now.UTC(),
		Source:      status.SourceRouter,
		Best:        status.Best(s.policy, accounts, pinned, now),
		Primary:     status.PrimaryOf(accounts),
		Accounts:    accounts,
	}
	if pool, ok := rd.demandOf(); ok {
		doc.Demand = s.demand(now, pool)
	}
	return doc
}

func (s *state) statuses(now time.Time, rd poolRead, pinned []string) []status.Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.regroup()
	all := []status.Account{}
	for _, a := range s.accounts {
		if !rd.holds(a.ID) {
			continue
		}
		u := s.usage[a.ID]
		st := u.status(a, s.policy, now)
		if primary, known := rd.primary(a.ID); known {
			st.Primary = primary
		}
		if a.hasToken() {
			st.Pressure = u.pressure(a, s.policy, slices.Contains(pinned, a.ID), now)
			st.Rates = u.rates(now)
		}
		all = append(all, st)
	}
	return all
}

func (s *state) standings(now time.Time) standings {
	pools := s.pools.current()
	s.mu.Lock()
	defer s.mu.Unlock()
	var all standings
	for _, a := range s.accounts {
		if a.hasToken() {
			st := s.usage[a.ID].standing(a, s.policy, now)
			st.in, st.pool = pools.poolOf[a.ID], pools.named(a.ID)
			all = append(all, st)
		}
	}
	return all
}

// held are the windows that hold back requests of any model, the limit's first,
// never a model's own.
func (u *usage) standing(a account, policy score.Policy, now time.Time) standing {
	limited := u.limited.Bars(now, policy.IsShared)
	st, yearOf := u.statusOf(a, policy, now)
	s := standing{
		Account: st,
		yearOf:  yearOf,
		quota:   !limited && score.Available(st.Windows, a.Reserve, policy.IsShared, now),
		known:   limited || len(st.Windows) > 0,
		refused: u.turnedAway(now),
	}
	if limited {
		s.held = slices.DeleteFunc(u.limited.AsOf(now).Windows, func(key string) bool { return !policy.IsShared(key) })
	}
	for _, w := range st.Windows {
		if !score.Available([]quota.Window{w}, a.Reserve, policy.IsShared, now) {
			s.held = withEach(s.held, w.Key)
		}
	}
	return s
}

func (u *usage) status(a account, policy score.Policy, now time.Time) status.Account {
	st, _ := u.statusOf(a, policy, now)
	return st
}

// yearOf is the hash of the token whose year it gives, "" if it gives none.
func (u *usage) statusOf(a account, policy score.Policy, now time.Time) (st status.Account, yearOf string) {
	st = status.Configured(a.Account)
	if !a.hasToken() {
		st.Error, st.TokenForeign = a.lacks()
		return st, ""
	}
	st.TokenSet = true
	if taken, of, ok := a.secret.tokenTaken(); ok {
		st, yearOf = st.WithTokenTaken(taken), of
	}
	st.FetchedAt = u.updated
	st.Windows, st.Extra = u.latest(), u.extra
	st = st.AsOf(policy, now)
	st.Failures = slices.Clone(u.failures)
	st.Error, st.RefusedRead = u.probeErr, u.refusedRead
	st.Limit = u.limited.AsOf(now)
	st.Refused = u.refusedStatus(now)
	return st, yearOf
}

// The token's comes first, as it holds back every request. Zero if none is in
// force.
func (u *usage) refusedStatus(now time.Time) status.Refusal {
	if u.refused.inForce(now) {
		return u.refused.latest().report("")
	}
	var latest status.Refusal
	for _, family := range slices.Sorted(maps.Keys(u.forbidden)) {
		if r := u.forbidden[family].latest(); r.inForce(now) && r.until().After(latest.Until) {
			latest = r.report(family)
		}
	}
	return latest
}

// In quota.Sort's order, nil if there are none.
func (u *usage) latest() []quota.Window {
	if len(u.windows) == 0 {
		return nil
	}
	windows := slices.Collect(maps.Values(u.windows))
	quota.Sort(windows)
	return windows
}

// A window that has lapsed reads empty.
func (u *usage) current(policy score.Policy, now time.Time) []quota.Window {
	return policy.AsOf(u.latest(), now)
}

func (s *state) saved() savedUsage {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved := savedUsage{
		Readings: make(map[string]savedReading), WindowFamilies: make(map[string][]string), Hold: s.hold, PoolsJoined: s.savedJoined(),
	}
	for id, u := range s.usage {
		if reading, ok := u.saved(); ok {
			saved.Readings[id] = reading
		}
	}
	for key, families := range s.seen {
		saved.WindowFamilies[key] = slices.Sorted(maps.Keys(families))
	}
	return saved
}

func (u *usage) saved() (savedReading, bool) {
	if len(u.windows) == 0 && len(u.absent) == 0 && !u.extra.Given() && u.probed.IsZero() && u.probeErr == "" {
		return savedReading{}, false
	}
	return savedReading{
		ReadAt: u.updated, Windows: u.latest(), WindowsReadAt: u.windowsReadAt(),
		WindowsAbsent: slices.Sorted(maps.Keys(u.absent)), Extra: u.extra,
		Probed: u.probed, ProbeError: u.probeErr, RefusedRead: u.refusedRead, Misses: u.misses, RefusedSince: u.refusedSince,
		HeldTold: u.heldTold, RecordedUnder: maps.Clone(u.recordedUnder),
	}, true
}

func (u *usage) windowsReadAt() map[string]time.Time {
	readAt := maps.Clone(u.readAt)
	maps.DeleteFunc(readAt, func(_ string, at time.Time) bool { return at.IsZero() })
	return readAt
}

// It reports whether the file must be written again, as something was dropped
// or changed.
func (s *state) recall(saved savedUsage, holding func(id string) tokenKept) (changed bool) {
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = saved.Hold
	changed = s.recallJoined(saved.PoolsJoined, now)
	for id, reading := range saved.Readings {
		u, configured := s.usage[id]
		if !configured {
			changed = true
			continue
		}
		if u.recall(reading, holding(id), s.policy.IsShared, now) {
			changed = true
		}
	}
	for key, families := range saved.WindowFamilies {
		for _, family := range families {
			s.seeFamily(key, family)
		}
	}
	return changed
}

// How the probes went is taken up only if the account still holds the same
// token. A file edited by hand can hold anything, so odd values are put right.
// It reports whether any was, or was left out.
func (u *usage) recall(kept savedReading, token tokenKept, shared func(key string) bool, now time.Time) (changed bool) {
	for _, w := range kept.Windows {
		u.windows[w.Key] = w
		u.readAt[w.Key] = kept.WindowsReadAt[w.Key].UTC()
	}
	for _, key := range kept.WindowsAbsent {
		if _, read := u.windows[key]; !read && shared(key) {
			u.absent[key] = 0
		}
	}
	u.updated, u.extra = kept.ReadAt.UTC(), kept.Extra
	maps.Copy(u.recordedUnder, kept.RecordedUnder)
	if token.same {
		u.probed, u.misses = score.Earlier(kept.Probed.UTC(), now), min(max(kept.Misses, 0), backingOff)
		u.probeErr, u.refusedRead = redact.Text(kept.ProbeError), kept.RefusedRead
		u.refusedSince, u.heldTold = u.refusalKept(kept, now), kept.HeldTold && u.readRefused()
	} else if kept.HeldTold {
		u.liftUntold = kept.RefusedRead
	}
	if !token.usable {
		u.probesAfreshOnItsToken()
	}
	u.unchecked = !token.held()
	return !u.probed.Equal(kept.Probed) || u.misses != kept.Misses || u.probeErr != kept.ProbeError ||
		u.refusedRead != kept.RefusedRead || !u.refusedSince.Equal(kept.RefusedSince) || u.heldTold != kept.HeldTold
}

// Why each hold told before a restart was refused, if the account's token
// changed while the router was down, so the lift is still to be told. Each is
// given once.
func (s *state) liftsUntold() map[string]quota.ReadRefusal {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lifts map[string]quota.ReadRefusal
	for id, u := range s.usage {
		if u.liftUntold == "" {
			continue
		}
		if lifts == nil {
			lifts = make(map[string]quota.ReadRefusal)
		}
		lifts[id], u.liftUntold = u.liftUntold, ""
	}
	return lifts
}

// Holds a router from before kept but never told of. Each is given once.
func (s *state) untold() []ReadHeld {
	s.mu.Lock()
	defer s.mu.Unlock()
	var untold []ReadHeld
	for _, id := range slices.Sorted(maps.Keys(s.usage)) {
		if u := s.usage[id]; u.readRefused() && !u.heldTold {
			u.heldTold = true
			untold = append(untold, ReadHeld{Account: id, Refused: u.refusedRead, Late: true, Since: u.refusedSince})
		}
	}
	return untold
}

// A file edited by hand may have no RefusedSince, so the last probe's end
// stands in, never before the refusal. Zero if no read was refused.
func (u *usage) refusalKept(kept savedReading, now time.Time) time.Time {
	if !u.readRefused() {
		return time.Time{}
	}
	since := kept.RefusedSince
	if since.IsZero() {
		since = kept.Probed
	}
	return score.Earlier(since.UTC(), now)
}
