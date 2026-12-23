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
	// refusedFor is how long an account has no room for the requests the
	// upstream refused on it, whatever its windows say.
	refusedFor = 10 * time.Minute
	// limitedFor is how long an account under a limit has no room for the
	// requests it holds back, when the upstream doesn't say.
	limitedFor = 5 * time.Minute
)

// moment is a point in the order of the requests the router sends and the
// readings it takes in, as the router counts them: of two, the greater came
// later, for certain, where a wall clock can be set back between them. Zero
// comes before them all, as the readings the state file kept do.
type moment uint64

// usage is what the router knows of one account's usage.
type usage struct {
	// windows holds the latest reading of each window, by key, and taken the
	// moment each reading held was taken in.
	windows map[string]quota.Window
	taken   map[string]moment
	// readAt holds, by key, when each window was last read, by a reading that
	// counts, as mergeLater says: an answer reads only the windows its model
	// counts. Zero is unknown, as for a window the state file kept without it.
	readAt map[string]time.Time
	// updated is when a reading last came in.
	updated time.Time
	// probed is when a probe of the account last ended, whether it read
	// anything or not, which its probes' backoff runs from; and ended is when
	// the last probe the account took anything in from ended, which a prime's
	// verdict is judged at, as primeFailed says. A probe on the token before
	// that read the account moves ended alone, as recordProbe says.
	probed, ended time.Time
	// probeErr says why the last probe read nothing, but a refused read's
	// error outlasts the failures after it, as failed says, and refusedRead
	// why the API refused it, where it did, as refusalOf reads it off the
	// probe's failure; and misses counts the probes in a row that read
	// nothing, until a reading comes in, to backingOff. refusedSince is when
	// its read was first refused, of the refusals refusedRead has kept in a
	// row, which the hold runs from, zero while none has; and heldTold
	// whether that hold has been told of, as ReadHeld. liftUntold is why a
	// hold told before a restart was refused, where the state file kept it of
	// a token the account no longer holds, so the token's change lifted it
	// while the router was down: room again is yet to tell that lift, as
	// liftsUntold hands it on; "" otherwise.
	probeErr     string
	refusedRead  quota.ReadRefusal
	misses       int
	refusedSince time.Time
	heldTold     bool
	liftUntold   quota.ReadRefusal
	// warned holds, by key, when each window the last probe couldn't read was
	// last warned of, as warnOf has it. It's kept in memory alone.
	warned map[string]time.Time
	// afresh is the moment the account last went out on another token, as
	// tokenReplaced marks it: a probe or a request sent before went out on the
	// token before, so neither how the probe went nor the upstream's refusal
	// of the request's token is the account's. It's kept in memory alone,
	// as moments are.
	afresh moment
	// tokenless is set while the account has no usable token, from as it
	// loses one, or as the router starts without one, until it gains one: a
	// probe that ends meanwhile went out on a token it no longer holds, as
	// one on the token before did.
	tokenless bool
	// unchecked is set from as the account goes out on another token, or
	// gains one, or the router starts on another than the state file kept it
	// holding, until a probe on it ends: its rounds probe it however lately
	// the account was read, as onRounds says, so a token replaced by hand
	// with another subscription's is found so on its next round where a
	// probe is harmless. It's kept in memory alone.
	unchecked bool
	// failures are the windows the last probe expected and couldn't read,
	// each until it's read.
	failures []quota.Failure
	// extra is the account's extra usage, as the answer or probe to give it
	// whose request was sent last left it, at extraSent: the state file's
	// counts as sent before every moment.
	extra     quota.ExtraUsage
	extraSent moment
	// refused are the upstream's refusals of the account's token, which hold
	// back every request.
	refused refusals
	// forbidden holds, by model family, the upstream's refusals of requests of
	// the family on the account, its token standing, which hold back the
	// family's requests alone.
	forbidden map[string]refusals
	// limited is the limit the account last reached, which holds as the
	// latest answer reaching it says.
	limited limit
	// reached are the limits the account has reached that may be in force,
	// the newest last, each with every window it has been named in, but those
	// lift has taken from it, and its identity, which a limit reached again in
	// one of them keeps, though another has been reached since.
	reached []limit
	// reserved are the keys of the windows last found to have reached the
	// account's reserve.
	reserved []string
	// recordedUnder holds, by key, the reserve the readings history last
	// queued a line of each window under, as note has it, which the state
	// file keeps: none of a window whose last line isn't known so, as one a
	// router from before wrote, or one read before a state file was lost.
	recordedUnder map[string]float64
	// trails are how its windows have been read lately, which their paces
	// are measured over.
	trails trails
	// fast holds, by key, each window's fast rate, of the rises its trail
	// takes, as note has it, which a week's forecast goes by. It's kept in
	// memory alone, taken up from the readings history as the router starts,
	// as the trails are.
	fast map[string]forecast.Fast
	// resetBy holds, by key, the moment the request was sent whose answer
	// showed the window reset by hand: a reading of it off the answer to one
	// sent before is from before the reset. It's kept in memory alone, as the
	// state file's readings count as taken before every moment.
	resetBy map[string]moment
	// absent holds, by key, the windows every model shares that the
	// account's whole readings stopped reporting, as retire has them, each
	// with the moment the reading that showed it gone was taken in: zero for
	// one the state file kept, which counts before every moment.
	absent map[string]moment
}

// refusal is the upstream refusing requests on an account, answering with
// status, at a time, as it refused the request with the id by: the account
// has no room for them for refusedFor after.
type refusal struct {
	at     time.Time
	status int
	by     string
}

// inForce reports whether the refusal is in force at now.
func (r refusal) inForce(now time.Time) bool {
	return !r.at.IsZero() && now.Sub(r.at) < refusedFor
}

// until is when the refusal ends.
func (r refusal) until() time.Time {
	return r.at.Add(refusedFor)
}

// report is the refusal as the status document gives it, holding back the
// requests of family, or every request when that's "".
func (r refusal) report(family string) status.Refusal {
	return status.Refusal{Until: r.until(), Status: r.status, Family: family}
}

// refusals are the upstream's refusals that hold back the same requests on an
// account, each of a request of its own, which can take its own back.
type refusals []refusal

// latest returns the latest of the refusals, which holds longest, or zero
// when there's none.
func (rs refusals) latest() refusal {
	if len(rs) == 0 {
		return refusal{}
	}
	return slices.MaxFunc(rs, func(a, b refusal) int { return a.at.Compare(b.at) })
}

// inForce reports whether a refusal is in force at now.
func (rs refusals) inForce(now time.Time) bool {
	return rs.latest().inForce(now)
}

// with returns the refusals with r too, and without those no longer in force
// as it came.
func (rs refusals) with(r refusal) refusals {
	return append(slices.DeleteFunc(slices.Clone(rs), func(old refusal) bool { return !old.inForce(r.at) }), r)
}

// without returns the refusals without those of the request with the given
// id.
func (rs refusals) without(by string) refusals {
	return slices.DeleteFunc(slices.Clone(rs), func(r refusal) bool { return r.by == by })
}

// limit is a limit an account reached, as the status document gives it, and
// the moment it was set. It holds back the requests its windows count, or
// every request when it names none, whatever the account's windows read: a
// rejection they don't show, or that a reading from before it outweighs, holds
// as well as one they do. guessed is when it lifts off any window the upstream
// gave no time to come for, as the router guesses.
type limit struct {
	status.Limit
	guessed time.Time
	set     moment
}

// limitOf is the limit reached gives, as an answer to a request reaching it
// at now says, in the windows given, of those it names. It lifts off each as
// that window resets, or as the account has room again, by the answer, where
// its reset isn't given; and limitedFor from now, where that has passed. Where
// the account has room only after every window named has reset, what holds it
// till then isn't named, so none lifts sooner.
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

// among returns what reports whether a window's key is among keys.
func among(keys []string) func(key string) bool {
	return func(key string) bool { return slices.Contains(keys, key) }
}

// anyWindow counts a window whatever its key.
func anyWindow(string) bool {
	return true
}

// inForce reports whether the limit is in force at now: it hasn't lifted.
func (l limit) inForce(now time.Time) bool {
	return now.Before(l.Until)
}

// again reports whether a limit reached at now in windows is this one,
// reached again: this one is in force, and they share a window this one holds
// still, or either names none, as a limit that names no window holds them all.
// A limit naming only windows this one holds none of is another.
func (l limit) again(windows []string, now time.Time) bool {
	return l.inForce(now) && (len(windows) == 0 || l.Bars(now, among(windows)))
}

// liftedBy reports whether windows, read at a time off the answer to a request
// sent at sent, show the limit lifted: the request was sent after the limit
// was set, as the answer to one sent before may show room there was before
// it, and each window it holds still read again, with room. A limit reached in
// no window named can't be seen to lift in the windows: it lifts in time, or
// once a request sent after it is answered with success, as admits says.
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

// admits reports whether a request sent at sent, answered with success at at
// on the account, shows the limit lifted: the limit, in force, was reached in
// no window named, which holds back every request, and set before the request
// was sent.
func (l limit) admits(at time.Time, sent moment) bool {
	return l.inForce(at) && len(l.Windows) == 0 && sent > l.set
}

// state is what the router knows of every account's usage, learnt from the
// responses it forwards and from probes, and of which requests each window
// counts. It's safe for concurrent use.
type state struct {
	accounts accounts
	// pools are the pools the accounts are in, which a choice's view is
	// narrowed to the request's of.
	pools  *membership
	policy score.Policy
	// family names the family of models a model belongs to.
	family func(model string) string
	now    func() time.Time
	// changed hears of each change to what the state file keeps of the
	// accounts' usage, and routine of each that's only routine, which it
	// keeps less often: a reading off the answer to a request, or one that
	// reads as before, and how a probe went. Both hear with s.mu held: they
	// mustn't block, nor call s.
	changed, routine func()
	// history hears, with s.mu held, of each line for the readings history,
	// as recording gives them, and reports whether it queued them: it mustn't
	// block, nor call s. New has it the router's history's, which drops what
	// it hears until Run opens it; newState's queues nothing.
	history func([]readings.Reading) bool
	// moments counts the moments marked.
	moments atomic.Uint64

	mu    sync.Mutex
	usage map[string]*usage
	// seen holds, by window key, the model families whose requests a window
	// has been reported on.
	seen map[string]map[string]bool
	// limits counts the limits reached, each one's identity the count as it
	// was reached, from 1 as the router starts.
	limits int
	// grouped are the pools each pool's demand is reckoned in, as regroup
	// last found them; sizes holds each account's size, in Pro weeks, by its
	// id, as sizesIn has them; and days holds each pool's day rate, by the
	// pool's id, of its accounts' weeks' rises, as rose takes them in, over
	// the time it had room, as judgeRooms judges it.
	grouped *poolTable
	sizes   map[string]float64
	days    map[string]forecast.Day
	// joined holds, by id, the pools each account joined latest, as
	// joinPools records them, which the state file keeps, so seed takes up
	// each reading in the pool its account was in as it was read.
	joined map[string]poolsJoined
	// hold is the hold curve, of the answers' tokens by how long their
	// sessions had been on their accounts, as answered takes them in, which
	// the state file keeps.
	hold forecast.Hold
	// pins are each pool's pin, as the router last told them, as repin and
	// recallPins have them.
	pins pins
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
	}
	s.sizes = s.sizesIn(s.grouped)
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

// mark returns a new moment, after every moment marked before it: the one a
// request goes upstream at, which the reading its answer gives is judged by.
func (s *state) mark() moment {
	return moment(s.moments.Add(1))
}

// recordAnswer takes in a reading of an account's windows, off the answer to
// a request sent at sent, whole saying whether it's a whole reading, as the
// answer to a request that spends the account's quota, answered with success,
// is: it reports every window that counts the request. Each window is merged
// with the reading of its key before it, and the account's other windows
// stand, but those a whole reading retires, as take says. It returns the news
// of each limit of the account's the reading shows lifted early, as
// liftedSince has it. The state file keeps a reading off an answer as a
// routine change, and a window retired or back, or its line recorded under
// another reserve than its last, as news.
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

// take takes in windows read of the account with the given id at a time, off
// the answer to a request sent at sent, as its usage's take does, but those
// of windows retired since, as unretire says; and, of a whole reading, as
// whole says, retires each window every model shares it doesn't report, as
// retire says. The day rate of the account's pool, as the pools are
// regrouped first, takes in the rises it reads, as rose says, and the pools
// are judged afresh for room, as judgeRooms says. It notes in the log each
// window retired, and each back. It returns the windows that read otherwise,
// and whether it took any, as its usage's take does, and whether a window was
// retired or is back, which is news. s.mu must be held.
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

// retire retires each of shared, the windows every model shares, that
// windows, a whole reading off the answer to a request sent at sent, taken in
// at taken, doesn't report, where it reports one of them: an answer that
// reports every window counting its request reports each of them the account
// has. One that reports none of them, as one of a model's own window alone,
// says nothing of them. A window read off a request sent after this one,
// answered first, stands. A window retired is forgotten, and absent from
// taken on, as unretire has it. It returns the keys of those it retires.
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

// forget forgets the window named key: its reading, when and by what it was
// taken in, any reset by hand it was read to have had, the reserve its last
// line was recorded under, and its rates, as forgetRates says.
func (u *usage) forget(key string) {
	delete(u.windows, key)
	delete(u.taken, key)
	delete(u.readAt, key)
	delete(u.resetBy, key)
	delete(u.recordedUnder, key)
	u.forgetRates(key)
}

// unretire returns windows, read off the answer to a request sent at sent,
// but each of a window retired, as retire has it, whose request was sent
// before the reading that retired it was taken in: the upstream may have
// reckoned it first, so it's stale. A window retired that's read off one
// sent since is back: it's absent no longer, and unretire returns its key
// among back.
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

// primable reports whether the account with the given id has a window to
// prime: the window a request starts, as policy names it, hasn't been
// retired, as retire has it. An account never read has.
func (s *state) primable(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, gone := s.usage[id].absent[s.policy.Started]
	return !gone
}

// recordExtra takes in an account's extra usage, off the answer to a request
// sent at sent, as takeExtra does.
func (s *state) recordExtra(id string, extra quota.ExtraUsage, sent moment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if took, _ := s.usage[id].takeExtra(extra, sent); took {
		s.routine()
	}
}

// takeExtra takes in extra usage off the answer to a request, or a probe,
// sent at sent, and reports whether it did, took, and whether what it took
// reads otherwise than before, changed: it takes it where any of it was
// given, and no request sent later has given it already.
func (u *usage) takeExtra(extra quota.ExtraUsage, sent moment) (took, changed bool) {
	if !extra.Given() || sent < u.extraSent {
		return false, false
	}
	changed = extraOtherwise(u.extra, extra)
	u.extra, u.extraSent = extra, sent
	return true, changed
}

// extraOtherwise reports whether extra usage e reads otherwise than held.
func extraOtherwise(held, e quota.ExtraUsage) bool {
	switch {
	case held.Status != e.Status || !held.ResetsAt.Equal(e.ResetsAt):
		return true
	case held.Utilization == nil || e.Utilization == nil:
		return held.Utilization != e.Utilization
	}
	return *held.Utilization != *e.Utilization
}

// admitted notes that the upstream answered a request on the account, sent
// at sent, with success, which lifts the account's limit as admits says, and
// returns the news of it lifting early, as liftedSince has it.
func (s *state) admitted(id string, sent moment) []LimitLifted {
	at := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	was := slices.Clone(u.reached)
	u.admitted(at, sent)
	return u.liftedSince(id, was, at)
}

// liftedSince returns the news of each of was, the limits the account with
// the given id had reached as they stood before what was taken in at now,
// that lifted early then: each was in force, and is among those the account
// reached no longer, as a limit lifted is. Of one that had ended by then,
// there's none.
func (u *usage) liftedSince(id string, was []limit, now time.Time) []LimitLifted {
	var lifted []LimitLifted
	for _, l := range was {
		if l.inForce(now) && !slices.ContainsFunc(u.reached, func(r limit) bool { return r.ID == l.ID }) {
			lifted = append(lifted, LimitLifted{Account: id, Limit: l.ID})
		}
	}
	return lifted
}

// recordProbe takes in what probing an account, from sent on, found, as a
// prime or not, as from says: its usage, its extra usage among it, and which
// models reported each window, and whether a request of it was answered with
// success, or why it read nothing; and returns what it took in, as probeTaken
// has it. It tells whether the probe went out on a token the account no
// longer holds: the token before, sent before the account last went out on
// another, as tokenReplaced marks it, or one it has lost since, as tokenLost
// has it, whatever the probe was sent on. Of one of those, it takes in what
// it read alone, the subscription's usage,
// which reads the same on either token, and when it ended, for a prime's
// verdict, but not why it read nothing, what it couldn't read, or the backoff
// its end would start. Its reading stamps the account read, and clears its
// probes' error and backoff, as any reading does: none can have come since
// the account took up its token, as its probes go out one at a time. A
// probe a request of which was answered with success, on whichever token,
// reads the account whole, as take has it. A probe on the token the account
// holds, however it went, checks that token, as unchecked says. The state file
// keeps how a probe on the account's own token went, its error with nothing
// shaped like a token in it, as a routine change, but a hold it starts, as
// news, so a router stopped soon after never tells it again; and a reading
// that reads otherwise than before, or retires a window or has one back, or
// records a window's line under another reserve than its last, as news.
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

// probeTaken is what a probe's reading took in, as recordProbe has it:
// whether the probe went out on a token the account no longer holds; the
// news of each limit of the account's it showed lifted early; the news of
// the hold its read refused started, as failed says, nil where it started
// none; and the keys of the windows it couldn't read to warn of, as warnOf
// has them.
type probeTaken struct {
	tokenGone bool
	lifted    []LimitLifted
	held      *ReadHeld
	warn      []string
}

// warnOf returns the keys of the windows of failures, which a probe of the
// account at now couldn't read, to warn of: each it couldn't read for the
// first time since it was last read, and each last warned of rewarnAfter
// ago or more. It notes when each was warned of, which holds until the
// window is read, as take has it, or the account starts afresh: a probe
// that neither reads a window nor fails to, as one whose family answers
// without it, forgets nothing.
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

// learn notes that the response to a request for model reported windows:
// each counts requests of the model's family.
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

// see notes that the window named key counts requests of model's family, and
// reports whether that's news. A model that isn't known says nothing. s.mu
// must be held.
func (s *state) see(key, model string) bool {
	if model == "" {
		return false
	}
	return s.seeFamily(key, s.family(model))
}

// seeFamily notes that the window named key counts requests of family, and
// reports whether that's news. s.mu must be held.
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

// refuse notes that the upstream refused the account's token, answering the
// request with the id by, sent at sent, with status: the account has no room
// for refusedFor, until the time it returns. It reports false, noting
// nothing, when the account has gone out on another token since sent, as
// tokenReplaced marks it: the token refused is one it had before.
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

// tokenReplaced notes that the account with the given id goes out on another
// token from now on: the upstream's refusals of the one before no longer hold
// it back, its probes start afresh, as probesAfresh says, the token's to be
// checked, as unchecked says, and neither how a probe sent before, still out
// on the one before, goes, though what it reads stands, as recordProbe says,
// nor the upstream's refusal of the token a request sent before went out on,
// as refuse says, is the account's. It returns the news of the refusals
// lifting, and reports false when none was in force.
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

// tokenGained notes that the account with the given id has a usable token
// again, or for the first time: its probes start afresh, but for its read
// refused, as probesAfreshOnItsToken says, and the token's to be checked, as
// unchecked says. A token it had before, back unchanged, excuses none of the
// failures of the probes and requests still out on it: only another does,
// which tokenReplaced notes, before this, as the account goes out on it.
func (s *state) tokenGained(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	u.probesAfreshOnItsToken()
	u.tokenless, u.unchecked = false, true
}

// tokenLost notes that the account with the given id has no usable token:
// its probes start afresh, but for its read refused, as
// probesAfreshOnItsToken says, so the state file keeps none of how they went
// on the token it lost, which a restart with that token back would otherwise
// take up, as one the router never lost, but the refusal, which that token
// back would only meet again; and until it gains one, a probe that ends went
// out on a token it doesn't hold, as recordProbe says, and leaves nothing of
// how it went.
func (s *state) tokenLost(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	u.probesAfreshOnItsToken()
	u.tokenless = true
}

// probesAfresh forgets how the account's probes went, as it goes out on a
// token it didn't have: the probes on another say nothing of it, so neither
// their errors, a read refused among them, the windows they couldn't read,
// nor their backoff hold.
func (u *usage) probesAfresh() {
	u.probed, u.probeErr, u.refusedRead, u.refusedSince, u.misses, u.failures, u.warned = time.Time{}, "", "", time.Time{}, 0, nil, nil
	u.heldTold = false
}

// probesAfreshOnItsToken forgets how the account's probes went, as
// probesAfresh does, as it loses its token or has it back, but its read
// refused, as readRefused says, and when that began: the same token would
// only be refused again, and another one, which lifts it, goes out by way of
// tokenReplaced.
func (u *usage) probesAfreshOnItsToken() {
	err, refused, since, told := u.probeErr, u.refusedRead, u.refusedSince, u.heldTold
	keep := u.readRefused()
	u.probesAfresh()
	if keep {
		u.probeErr, u.refusedRead, u.refusedSince, u.heldTold = err, refused, since, told
	}
}

// forbid notes that the upstream refused the account the request with the id
// by, of a model of family, answering with status, though not its token: the
// account has no room for the family's requests for refusedFor, until the
// time it returns.
func (s *state) forbid(id, family string, status int, by string) time.Time {
	r := refusal{at: s.now().UTC(), status: status, by: by}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	u.forbidden[family] = u.forbidden[family].with(r)
	return r.until()
}

// takeBack takes back, on every account, the refusals of the request with
// the given id that hold back its model family, and returns the news of
// those in force lifting, in the order configured. The refusals of an
// account's token stand, as they say something of the account, and so do
// other requests' refusals.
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

// reachLimit notes that the account reached its limit, as reached, the answer
// to a request sent at sent, says, in the windows it names, if any, till when
// limitOf has it lift off each, or limitedFor from now when that isn't to
// come, and returns the news of it. Reached while a limit the account reached
// holds a window it names, it's that limit reached again, which keeps its
// identity; any other is a new limit, with an identity of its own. Either way
// it holds from now as this answer says, the upstream's latest word: one that
// doesn't say until when extends a limit reached again. The answer to a
// request sent after it, showing it lifted, lifts it sooner. It holds in the
// windows named but those reset by hand since the request was sent, as
// sinceReset says, and when it named some and none is left, it's no limit: it
// reports false, and the account is as it was.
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

// reachedAgain returns the identity of the newest limit the account reached
// that a limit reached at now in windows is, reached again, as again judges,
// reporting false when it's none of them.
func (u *usage) reachedAgain(windows []string, now time.Time) (int, bool) {
	u.reached = slices.DeleteFunc(u.reached, func(l limit) bool { return !l.inForce(now) })
	for _, l := range slices.Backward(u.reached) {
		if l.again(windows, now) {
			return l.ID, true
		}
	}
	return 0, false
}

// noteReached notes l, the limit the account reached last, among those it
// has reached: as a new one, or as the one with its identity, set as l is, and
// named in its windows too. That one lifts off the windows l names as l does,
// as the upstream's latest word on them can bring their resets sooner, as
// after one made by hand, and off any other as it did, as l says nothing of
// those. Where l names none, it says nothing of when any of them resets, so
// each is held till the later of the two.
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

// lift lifts the limit the account reached last, as it's seen to have lifted
// before its time, off the windows its latest answer named, so a limit reached
// in them after is another. It holds any other it was reached in still, but
// only where that's till the limit was to end: a limit's event ends when the
// limit does, and nothing would tell of one ending sooner. Else, and where the
// answer named none, the whole limit lifts.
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

// sinceReset returns windows, those a limit reached as the answer to a request
// sent at sent names, but those read reset by hand, as they now stand, off the
// answer to a request sent after it, as fromBeforeReset has a reading of them:
// their use, which the upstream rejected, the reset took away. A limit that
// names none can't be told from one reached in a window that wasn't reset.
func (u *usage) sinceReset(windows []string, sent moment) []string {
	return slices.DeleteFunc(slices.Clone(windows), func(key string) bool {
		by, ok := u.resetBy[key]
		return ok && !u.windows[key].RestartedAt.IsZero() && sent < by
	})
}

// startDue reports whether an account wants probing as the router starts, at
// now: nothing has been read of it, and it can be probed, as probeable says,
// so one a choice has probed already in vain waits its minute. One read
// before, whose reading the state file kept, wants none.
func (s *state) startDue(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	return u.updated.IsZero() && s.probeable(u, now)
}

// due reports whether an account's usage wants probing at now, before a
// choice: nothing has been read of it for staleAfter, it can be probed, as
// probeable says, and its read refused doesn't space it off, as spacedOff
// says.
func (s *state) due(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	return now.Sub(u.updated) > staleAfter && s.probeable(u, now) && !u.spacedOff(now)
}

// refreshing returns what reports whether a refresh asking as ask does probes
// an account at now: nothing has been read of it for longer than ask's max
// age, or it can take no request anyway, however lately it was read: it's
// spent, as spent says, as the answer that reached its limit reads it, and a
// limit lifted by hand shows only to a probe, or its last read was refused,
// as readRefused says, as only a read that comes back clean lifts that; it
// can be probed, as probeable says; and, where ask is spaced, its read
// refused doesn't space it off, as spacedOff says.
func (s *state) refreshing(ask refreshAsk) func(id string, now time.Time) bool {
	return func(id string, now time.Time) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		u := s.usage[id]
		stale := now.Sub(u.updated) > ask.maxAge || u.spent(s.policy, now) || u.readRefused()
		return stale && s.probeable(u, now) && (!ask.spaced || !u.spacedOff(now))
	}
}

// dueAgain reports whether an account whose usage leaves it no room wants
// probing again at now, in case a window has reset unseen: nothing has been
// read of it in the last reprobeAfter, it can be probed, as probeable says,
// and its read refused doesn't space it off, as spacedOff says.
func (s *state) dueAgain(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	return now.Sub(u.updated) >= reprobeAfter && s.probeable(u, now) && !u.spacedOff(now)
}

// probeable reports whether the account whose usage is u can be probed at
// now: no probe of it has ended in the last reprobeAfter, so an account whose
// probes fail isn't probed at every ask, and a probe of it starts no window
// it shouldn't, as harmless says. s.mu must be held.
func (s *state) probeable(u *usage, now time.Time) bool {
	return now.Sub(u.probed) >= reprobeAfter && u.harmless(s.policy, now)
}

// harmless reports whether a probe of the account at now starts no window it
// shouldn't, as policy judges: none of its windows has lapsed, as a probe is
// a request, and would start it. An account that can take no request anyway
// is the exception, as a probe that starts its window costs nothing: one
// that's spent, as spent says, as a probe is how a limit lifted before its
// reset, as by a reset made by hand, is seen; and one whose last read was
// refused, as readRefused says, as a read that comes back clean is how it
// takes requests again.
func (u *usage) harmless(policy score.Policy, now time.Time) bool {
	return u.spent(policy, now) || u.readRefused() || len(policy.Lapsed(u.latest(), now)) == 0
}

// rounding returns what reports whether the router's rounds probe an account
// at now, as onRounds says, clears reporting, where it's asked, whether a
// window the account starts then would reset before it's next primed.
func (s *state) rounding(clears func(id string, now time.Time) bool) func(id string, now time.Time) bool {
	return func(id string, now time.Time) bool {
		due, ifClear := s.onRounds(id, now)
		return due || ifClear && clears(id, now)
	}
}

// onRounds reports whether the router's rounds probe the account with the
// given id at now, as usage's onRounds says.
func (s *state) onRounds(id string, now time.Time) (due, ifClear bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage[id].onRounds(s.policy, now)
}

// onRounds reports, as policy judges the account's windows at now, whether
// the router's rounds probe it, due; and, where they don't, ifClear, whether
// they would should the window a probe starts reset before its next prime,
// which the caller says. Nothing is due while its token is refused, nor until
// retryAfter has passed since its last probe ended. Then a week of its about
// to reset unread, as weekEnding says, is due whatever its other windows
// read; else the account must have gone unread for unreadFor, or hold a token
// unchecked, and is due where a probe of it is harmless, as harmless says,
// and due if clear where it isn't.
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

// weekEnding reports whether a window of the account's longer than a day
// resets within beforeWeekReset of now, as it runs then, as score.Current
// has it, so a reset passed since it was read has its next a length on; and
// since beforeWeekReset before that reset, nothing has read the window, and
// no probe of the account has ended, whether it read the window or not: one
// probe is the window's one attempt.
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

// nextPrime returns when the account with the given id is next to be primed,
// at now or after, as primeAt says. It reports false when the schedule can't
// say, and while the account's token is refused, or it's spent, as spent
// says: a prime couldn't start its window.
func (s *state) nextPrime(id string, schedule prime.Schedule, now time.Time) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[id]
	if freed, ok := u.freed(s.policy, now); !ok || freed.After(now) {
		return time.Time{}, false
	}
	return u.primeAt(id, schedule, s.policy, now)
}

// nextLook returns when the primer is next to look at whether the account
// with the given id is due a prime: when it's next to be primed, as nextPrime
// says, or, while its token is refused or it's spent, when it could next be,
// once neither holds it back, as freed says, so it's primed on time once it
// can start a window. It reports false when neither can say.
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

// primeAt returns when the account with the given id is next to be primed, at
// from or after: when schedule says of its windows as last read, but not
// before reprobeAfter has passed since a probe of it last ended, or
// reprimeAfter when that one failed as a prime, as primeFailed says, and
// where its read was refused, as readRefused says, not before its rounds'
// backoff has, as retryAfter has it, where that's longer: as spacedOff holds
// back a choice's probe. It reports false when the schedule can't say.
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

// freed returns when, at now or after, nothing holds back a prime of the
// account: its token's refusal has ended, and it's spent no longer, as spent
// says, a limit holding back its every request having ended, and each spent
// window every model shares having reset. It reports false when one of those
// windows' reset isn't known.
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

// primeFailed reports whether the last probe of the account with the given
// id failed as a prime, as its usage's primeFailed says.
func (s *state) primeFailed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage[id].primeFailed(s.policy)
}

// primeFailed reports whether the account's last probe failed as a prime: it
// read nothing, or the window a request starts, as policy names it, wasn't
// running as it ended, by what has been read, so the prime didn't start it.
func (u *usage) primeFailed(policy score.Policy) bool {
	windows := u.latest()
	return u.probeErr != "" || len(windows) == 0 || len(policy.Lapsed(windows, u.ended)) > 0
}

// view returns what a choice of account for a request of model, naming the
// pool with the given id, "" for none, knows at now: the pool it's in, as
// viewing has it, and every account in the pool with a token, as it stands,
// with its reserve, the pace its pressure window is being used at and its
// perishable window's recent rate, which windows count the request, which
// accounts have no room for it whatever their windows read, which of those
// refused it lately, or had their read refused, and the limits in force on
// them, whether or not they hold it back. It notes in the log how the
// accounts' reserves hold them back, as noteReserves says.
func (s *state) view(pool, model string, now time.Time) view {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteReserves(now)
	return s.viewing(pool, model, now)
}

// glance returns what view does, noting nothing in the log: for saying where
// a request would go without one being sent, which leaves the log to tell of
// a reserve as a choice finds it.
func (s *state) glance(pool, model string, now time.Time) view {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.viewing(pool, model, now)
}

// viewing returns what view does, but for noting anything. The pool is the
// one named, else the first, as the pools stand as it reads them, whose
// accounts are the only ones it knows: every choice is made from a view, so
// none goes outside the pool, and none mixes two readings of the pools.
// s.mu must be held.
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

// noteReserves notes in the log, as it finds the accounts at now, each window
// that has reached its account's reserve since they were last looked at,
// which holds the account back from the router's own choices, and each that
// has reset since, letting it go. The router looks at them afresh for every
// choice, so the log tells of a reserve before any choice it holds back, and
// of its letting go before any choice it doesn't. s.mu must be held.
func (s *state) noteReserves(now time.Time) {
	for _, a := range s.accounts {
		if a.hasToken() {
			s.usage[a.ID].noteReserve(a, s.policy, now)
		}
	}
}

// noteReserve notes in the log the account's windows that have reached its
// reserve at now since it was last looked at, as they stand as policy judges,
// and those that have reset since.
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

// except returns the keys that aren't among others, in order.
func except(keys, others []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return slices.Contains(others, key) })
}

// barred reports whether the account has no room at now, whatever its windows
// read, for a request of a model of family, applies saying which windows count
// it: a refusal in force holds it back, or a limit the account reached does.
func (u *usage) barred(now time.Time, family string, applies func(key string) bool) bool {
	return u.refuses(now, family) || u.limited.Bars(now, applies)
}

// refuses reports whether a refusal in force at now holds back a request of a
// model of family: the account's token's, as turnedAway has it, or the
// family's.
func (u *usage) refuses(now time.Time, family string) bool {
	return u.turnedAway(now) || u.forbidden[family].inForce(now)
}

// shut reports whether the account has no room at now for a request of any
// model, whatever its windows read: it's turned away, as turnedAway says, or
// a limit it reached holds back the requests of every model, which shared
// says the windows of.
func (u *usage) shut(now time.Time, shared func(key string) bool) bool {
	return u.turnedAway(now) || u.limited.Bars(now, shared)
}

// shutThen reports whether the account had no room at at, a moment gone, as
// seed judges the history, for a request of any model, as shut says, but
// held back by its read refused only from when that began, as heldByReadAt
// says, as the moments before it weren't.
func (u *usage) shutThen(at time.Time, shared func(key string) bool) bool {
	return u.refused.inForce(at) || u.heldByReadAt(at) || u.limited.Bars(at, shared)
}

// turnedAway reports whether the account's token is refused at now, holding
// back every request: the upstream's refusal of it is in force, or its last
// read was refused, as readRefused says. Only the upstream's refusal keeps
// it off the rounds and unprimed for a while: a read refused is lifted by
// the next read that comes back clean, so it's read on.
func (u *usage) turnedAway(now time.Time) bool {
	return u.refused.inForce(now) || u.readRefused()
}

// readRefused reports whether the API refused the account's last read, as
// status.RefusedRead judges its refusal: its subscription has ended, or its
// token is refused. Only a reading clears it, as take has it, or the
// account going out on another token, as probesAfresh has it: a read that
// fails otherwise after it keeps it, as failed says, and so does its token
// lost and back, as probesAfreshOnItsToken says.
func (u *usage) readRefused() bool {
	return status.RefusedRead(u.refusedRead) != 0
}

// readRefusedSaid says why the API refused the last read of the account with
// the given id, in the words ROUTING gives the cause, as status.StaleCause's
// Said has them, "" where it didn't, as readRefused says.
func (s *state) readRefusedSaid(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	said, _ := status.RefusedRead(s.usage[id].refusedRead).Said()
	return said
}

// heldByReadAt reports whether the account's read refused held it back at
// at, as a moment gone is judged, as seed judges the history: from when its
// read was first refused on, as refusedSince has it, never before. Routing,
// which judges now alone, holds it whatever the clock says, as turnedAway
// has it.
func (u *usage) heldByReadAt(at time.Time) bool {
	return u.readRefused() && !at.Before(u.refusedSince)
}

// failed notes err as why the account's last probe, ended at at, read
// nothing, and refused as why the API refused the read, where it did, but
// where its read was refused already, as readRefused says, and this read
// isn't refused too: a read that times out, or is answered otherwise, says
// nothing of whether the refusal has ended, so the account stays held till a
// read comes back clean. A refusal that follows none starts the hold, at at;
// one after another, as a token refused after a subscription ended, says why
// afresh, the hold running on from when it began. It reports whether it
// started the hold.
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

// spacedOff reports whether the account's read refused, as readRefused says,
// holds back its next probe at now that the rounds' backoff, as retryAfter
// has it, would: a choice or a prime gains nothing by reading it sooner, as
// it takes no request till a read comes back clean, and each read refused is
// another warning in the log.
func (u *usage) spacedOff(now time.Time) bool {
	return u.readRefused() && now.Sub(u.probed) < retryAfter(u.misses)
}

// spent reports whether the account's quota leaves it no room at now for a
// request of any model, as policy judges: a limit it reached holds back every
// request, or a window every model shares is spent, as last read, and hasn't
// reset since.
func (u *usage) spent(policy score.Policy, now time.Time) bool {
	windows := u.current(policy, now)
	return u.limited.Bars(now, policy.IsShared) || len(windows) > 0 && !score.Available(windows, 0, policy.IsShared, now)
}

// counting returns which windows count a request of model, by key: every
// window the policy shares between all models, and any other that has been
// seen on the model's family, or on none yet.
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

// take takes in windows read at a time off the answer to a request sent at
// sent, and taken in at the moment taken, each merged with the reading of its
// key before it, as mergeLater merges them, and lifts the account's limit
// when the windows merged show it lifted. Each reading counted is noted in
// its window's trail and fast rate, as note says. It returns the windows it
// took that read otherwise than before, as they now stand, and how far each
// window's trail rose, by its key, where it did; and reports whether it took
// any: windows that are all stale leave the account as it was.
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

// liftReached lifts each limit the account reached but the one it holds, that
// windows, read at at off the answer to a request sent at sent, show lifted, as
// liftedBy says: one a later limit took the place of, what's left of one that
// lifted off the windows its latest answer named, or one whose latest answer
// is over while its own windows run on. It holds no request back, the one it
// holds doing that, so lifting it changes nothing the router routes by; but
// lifted, it's never reached again, as lift has the one it holds, so its
// lifting is news, and a limit reached after it another.
func (u *usage) liftReached(windows []quota.Window, at time.Time, sent moment) {
	u.reached = slices.DeleteFunc(u.reached, func(l limit) bool {
		held := l.ID == u.limited.ID && u.limited.inForce(at)
		return !held && l.liftedBy(windows, at, sent)
	})
}

// fromBeforeReset reports whether w, a reading off the answer to a request sent
// at sent, is from before the reset made by hand held, the window as it now
// stands, was read to have had: it has held's reset, and its request was sent
// before the one whose answer showed the reset. Taken, it would put back the
// use the reset took away, as use only rises within a window.
func (u *usage) fromBeforeReset(held, w quota.Window, sent moment) bool {
	by, ok := u.resetBy[w.Key]
	return ok && !held.RestartedAt.IsZero() && w.ResetsAt.Equal(held.ResetsAt) && sent < by
}

// readsOtherwise reports whether kept, the reading a window now stands as,
// reads otherwise than held, the one it stood as before: its use, its reset
// or its status.
func readsOtherwise(held, kept quota.Window) bool {
	return kept.Utilization != held.Utilization || !kept.ResetsAt.Equal(held.ResetsAt) || kept.Status != held.Status
}

// admitted lifts the account's limit when a request sent at sent, answered
// with success at at, shows it lifted, as admits says.
func (u *usage) admitted(at time.Time, sent moment) {
	if u.limited.admits(at, sent) {
		u.lift()
	}
}

// fate is what becomes of a reading of a window merged with the one held.
type fate int

const (
	// stale is a reading of a window that's gone, which changes nothing.
	stale fate = iota
	// outweighed is a reading older than the one held, which stands as it
	// was.
	outweighed
	// counted is a reading the window now stands as, as far as it goes: what
	// the window is known to be was read no earlier than its request.
	counted
)

// mergeLater returns what to keep of a window, given held, as it was read
// before, and w, a reading of it taken later, and says what becomes of w.
// after says whether w's request was sent after held was taken in: then w
// counts, however it reads, as the upstream reckons use as it takes a request
// in, which it can only have done after held's, so a reset made by hand,
// which drops use but may keep the reset, is seen. The answer to a request
// sent before may have been overtaken, and unlike quota.MergeMax, which
// merges readings taken together, mergeLater can't just keep the higher use:
// the window may have reset in between, so the reset decides. A later reset
// is a new window, however little used. The same reset is the same window,
// whose use only rises, so a reading as high counts, and a lower one is from
// before held: it's outweighed, leaving held's higher use, so a slow response
// reporting it late can't pull it back. Either way, a rejection either
// reading holds stands, as the later may be the older. An earlier reset is a
// window that's gone, and w is stale. Without a reset to go by, the newest
// reading counts.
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

// startedAgain returns kept, the reading a window now stands as, taken in at
// a time, held being the one it stood as before, with when the window started
// again, as far as that's known: at, when kept shows it reset by hand since
// held, as score.ResetByHand says; held's, while kept goes on from held, a
// smaller dip included; and none for a new window, which runs a whole length
// before its reset.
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

// document is documentOf every account, as a config from before pools has
// them, those given pinned.
func (s *state) document(pinned ...string) status.Document {
	return s.documentOf(s.everyAccount(), pinned)
}

// documentOf reports the usage of every account of the pool rd reads as the
// router knows it, in the order configured, with how each stands under
// pressure, the accounts pinned spending their reserves, the best of them to
// use next, where a new session in the pool goes, as status.Best chooses it,
// the pool's primary, and the pool's use, as demand has it, where the read
// has a pool's, as demandOf says.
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

// statuses returns the status at now of every account of the pool rd reads,
// marked its primary where rd names one, with how it stands under pressure,
// those pinned spending their reserves, and how fast its windows have been
// used lately, the pools regrouped first, so an account that has moved pools
// gives no rate it had in the pool before.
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

// standings returns how every account with a token stands at now, in the
// order configured, each knowing its pool, as the pools stand, and the
// label a notification names it by.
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

// standing is how the account stands at now. Its quota leaves it no room for
// a request of any model while a limit holds such requests back, or while a
// window every model shares is spent, or has reached the account's reserve,
// as last read, and hasn't reset since; and those are the windows that hold
// it back, the limit's first, and never a model's own.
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

// status is the account as configured, with its usage as last read, standing
// as it does at now as policy judges, or why there's none, as where its token
// is another subscription's, and the limit and the refusal in force on it
// then, if any are.
func (u *usage) status(a account, policy score.Policy, now time.Time) status.Account {
	st, _ := u.statusOf(a, policy, now)
	return st
}

// statusOf is status, and the hash of the token whose year it gives: "" where
// it gives none.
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

// refusedStatus is the refusal the status document gives the account at now,
// zero when none is in force: its token's, which holds back every request,
// else the latest of those holding back a family's requests alone.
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

// latest returns the latest reading of each window, in quota.Sort's order, or
// nil when there's none.
func (u *usage) latest() []quota.Window {
	if len(u.windows) == 0 {
		return nil
	}
	windows := slices.Collect(maps.Values(u.windows))
	quota.Sort(windows)
	return windows
}

// current returns the latest reading of each window as it stands at now, as
// policy judges, in quota.Sort's order: one that has lapsed reads empty.
func (u *usage) current(policy score.Policy, now time.Time) []quota.Window {
	return policy.AsOf(u.latest(), now)
}

// saved is what the state file keeps of the accounts' usage: each account's,
// as its usage's saved has it, the model families each window has been
// reported on, the hold curve, and the pools each account has been in
// lately.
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

// saved is what the state file keeps of the account's usage: its windows as
// last read, and when, the account and each window, the windows retired, its
// extra usage, how its probes went, a read refused, why and when it began
// among it, which its token lost keeps, and the reserve the readings history
// last recorded each window under. It reports false where there's none of
// that to keep.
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

// windowsReadAt returns when each of the account's windows was last read, by
// its key, but those it isn't known for.
func (u *usage) windowsReadAt() map[string]time.Time {
	readAt := maps.Clone(u.readAt)
	maps.DeleteFunc(readAt, func(_ string, at time.Time) bool { return at.IsZero() })
	return readAt
}

// recall takes in what the state file kept of the accounts' usage, as the
// router starts, as each usage's recall has it, holding telling how an
// account holds the token it held then, the hold curve, and the pools each
// account has been in, as recallJoined has them; but for what it kept of
// accounts no longer configured. It reports whether it left out what it kept
// of an account no longer configured, took an account's probes otherwise
// than they were kept, or the pools it has been in otherwise, so the file is
// written again as it took them.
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

// recall takes in what the state file kept of the account, at now: its
// reading, the windows retired, as retire has them, each absent from before
// every moment, the reserve each window was last recorded under, none of one
// it kept none of, and, where it holds the token it held then, as token
// says, how its probes went, which a stopped router's probes count for as they
// would have, had it run on, but for its read refused alone where that token
// isn't usable now, as on its loss, as probesAfreshOnItsToken has it; and
// where it doesn't hold that one usable, its token's to be checked, as
// unchecked says. A window kept without when it was read, as a router from
// before kept them, wasn't read as far as is known. What a file edited by
// hand can hold is taken as the router would have kept it: a window kept
// both read and retired was read; one retired that shared says no model
// shares wasn't retired; a probe kept as ending after now, as before the
// clock was set back, ended now; a count of misses runs from none to
// backingOff; and an error has nothing shaped like a token in it. It reports
// whether it took the probes otherwise than they were kept, or left them out.
// Why a read was refused is as the file kept it, read as savedUsage's
// readRefusals reads it.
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

// liftsUntold are why the holds told before a restart were refused, by the
// ids of their accounts, where each account's token changed while the router
// was down, which lifted the hold, as recall keeps them, each handed on once,
// for room again to tell its lift.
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

// untold are the holds of the accounts' reads refused never told of, as a
// router from before kept them, each as ReadHeld tells it, from when it
// began, in the order of the accounts' ids; each told of from now on.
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

// refusalKept is when the account's read was first refused, as the state
// file kept it, at now, where it kept a read refused, as readRefused says:
// its RefusedSince, or, where the file kept none, as one edited by hand
// might, when its last probe ended, which is never before the refusal; none
// ending after now, as for a probe kept so. It's zero where it kept no read
// refused.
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
