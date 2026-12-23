package router

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// view is what a choice of account for a request knows of the accounts it
// can go out on: those in the request's pool, and no others.
type view struct {
	policy score.Policy
	now    time.Time
	// pool is the id of the request's pool, as the pools the view was made
	// from have it: "" in a config from before pools. members are the ids of
	// its accounts, with a token or not, in the order configured. apart
	// reports whether the pools have others to tell the request's apart from,
	// as their apart says.
	pool    string
	members []string
	apart   bool
	// candidates are the accounts of the pool with a token, in the order
	// configured, with their windows as last read and their reserves.
	candidates []score.Candidate
	// applies reports whether the window named key counts the request.
	applies func(key string) bool
	// barred are the accounts that have no room whatever their windows say,
	// by id: they refused the request lately, or their last read was refused,
	// a limit they reached holds the request back, or the request has been
	// tried on them.
	barred []string
	// met holds, by id, the accounts, of those barred, whose limit the request
	// has met, each with when its answer said it has room again, as Attempt's
	// Until has it.
	met map[string]time.Time
	// refused are the accounts, of those barred, that refused the request
	// lately, or whose last read was refused, by id: they'd only refuse it
	// again. readRefused holds, by id, why the API refused the last read of
	// each of them whose last read it refused, which holds them back till a
	// read comes back clean, and since when.
	refused     []string
	readRefused map[string]readRefusal
	// limited holds, by id, the limit in force on each account under one,
	// whether or not it counts the request, as limit says.
	limited map[string]limit
	// spending are the accounts, by id, whose reserve the request may spend,
	// as a pin names them: a pin is the user's, and runs its account to its
	// limit, where the reserve holds back the router's own choices.
	spending []string
}

// without returns the view with the accounts the request has been tried on
// barred as well.
func (v view) without(tried []Attempt) view {
	met := make(map[string]time.Time)
	maps.Copy(met, v.met)
	v.barred, v.met = slices.Clone(v.barred), met
	for _, a := range tried {
		v.barred = append(v.barred, a.Account)
		if a.Why == whyLimit {
			v.met[a.Account] = a.Until
		}
	}
	return v
}

// spend returns the view with the request able to spend the reserves of the
// accounts given, as pins name them.
func (v view) spend(ids ...string) view {
	v.spending = slices.Concat(v.spending, ids)
	return v
}

// candidate returns the account with the given id as the request finds it.
// It reports false when the request can't go out on the account.
func (v view) candidate(id string) (score.Candidate, bool) {
	i := slices.IndexFunc(v.candidates, func(c score.Candidate) bool { return c.ID == id })
	if i < 0 {
		return score.Candidate{}, false
	}
	return v.found(v.candidates[i]), true
}

// found is c as the request finds it: without its reserve, when the request
// may spend it.
func (v view) found(c score.Candidate) score.Candidate {
	if slices.Contains(v.spending, c.ID) {
		c.Reserve = 0
	}
	return c
}

// pooled reports whether the account with the given id is in the request's
// pool, with a token or not.
func (v view) pooled(id string) bool {
	return slices.Contains(v.members, id)
}

// left reports whether the account with the given id has left the request's
// pool, one of pools to tell apart: it isn't one of the pool's, as one moved
// to another, or out of the config, isn't. Of one pool alone, which nothing
// names, none has: one out of the config is one the request can't go out on,
// as any other with no room.
func (v view) left(id string) bool {
	return v.apart && !v.pooled(id)
}

// has reports whether the request can go out on the account with the given id.
func (v view) has(id string) bool {
	_, ok := v.candidate(id)
	return ok
}

// fallback returns the account a request goes to when none has room, for the
// upstream to refuse it there, saying why: the first of those with the ids
// given, else of the rest, in the order configured, that the request can go
// out on, that hasn't refused it lately, which would only refuse it again,
// and that isn't held back by its reserve alone, which would take it and
// spend the reserve. It reports false when every account is passed over.
func (v view) fallback(first ...string) (string, bool) {
	for _, id := range slices.Concat(first, v.ids()) {
		if v.has(id) && !slices.Contains(v.refused, id) && !v.reserved(id) {
			return id, true
		}
	}
	return "", false
}

// ids returns the ids of the accounts the request can go out on, in the
// order configured.
func (v view) ids() []string {
	ids := make([]string, len(v.candidates))
	for i, c := range v.candidates {
		ids[i] = c.ID
	}
	return ids
}

// room reports whether the account with the given id can take the request:
// it's one the request can go out on, it isn't barred, and no window that
// counts the request has reached the account's reserve, or its limit when the
// request may spend the reserve. An account nothing has been read of has room
// as far as anyone knows, so a session on it stays and a pin to it holds.
func (v view) room(id string) bool {
	c, ok := v.candidate(id)
	if !ok || slices.Contains(v.barred, id) {
		return false
	}
	return len(c.Windows) == 0 || score.Available(c.Windows, c.Reserve, v.applies, v.now)
}

// reserved reports whether the account with the given id is held back from
// the request by its reserve alone: it would take the request up to its
// limit, but its windows have reached its reserve, which the request may not
// spend.
func (v view) reserved(id string) bool {
	c, ok := v.candidate(id)
	return ok && !slices.Contains(v.barred, id) && len(c.Windows) > 0 &&
		score.Available(c.Windows, 0, v.applies, v.now) && !score.Available(c.Windows, c.Reserve, v.applies, v.now)
}

// limit returns the limit that holds the request back on the account with
// the given id, reporting false where none does.
func (v view) limit(id string) (limit, bool) {
	l := v.limited[id]
	return l, l.Bars(v.now, v.applies)
}

// holding returns what holds the request back on the account with the given
// id, and the identity of the limit, where that's what does: a limit it
// reached, else its refusing the request lately, else its reserve alone. It
// returns zero where the account can take the request, and where only its
// windows leave it no room. A hold of its read refused is unable's to put
// first, as it says why.
func (v view) holding(id string) (Hold, int) {
	switch limit, limited := v.limit(id); {
	case limited:
		return HeldByLimit, limit.ID
	case slices.Contains(v.refused, id):
		return HeldByRefusal, 0
	case v.reserved(id):
		return HeldByReserve, 0
	}
	return 0, 0
}

// tried returns what held the request back on the account with the given
// id it went out on, as why, what it met there, says, and the identity of
// the limit, where that's what did: its limit, where the view has it
// limited; its refusing the request, where the view has it refusing; and
// nothing otherwise, as of a request left for a new token.
func (v view) tried(id, why string) (Hold, int) {
	switch limit, limited := v.limit(id); {
	case why == status.WhyLimit && limited:
		return HeldByLimit, limit.ID
	case why == status.WhyRefused && slices.Contains(v.refused, id):
		return HeldByRefusal, 0
	}
	return 0, 0
}

// readRefusal is why the API refused an account's last read, and when the
// refusals in a row that hold it began, as the state's refusedSince has it.
type readRefusal struct {
	cause status.StaleCause
	since time.Time
}

// heldByRead is why the API refused the last read of the account with the
// given id, where that holds it back from the request, and since when, as
// readRefused has it: zero where it doesn't.
func (v view) heldByRead(id string) readRefusal {
	return v.readRefused[id]
}

// reserving reports whether any account is held back from the request by its
// reserve alone.
func (v view) reserving() bool {
	return slices.ContainsFunc(v.ids(), v.reserved)
}

// soonest returns the limit of the account that can take the request soonest,
// as limitOf has each, the first configured of those that can at once, with
// the ids of every account it's known of. It's nil where it's known of none.
func (v view) soonest() *Soonest {
	var soonest Soonest
	for _, c := range v.candidates {
		l, known := v.limitOf(v.found(c))
		if !known {
			continue
		}
		if len(soonest.Of) == 0 || l.Until.Before(soonest.Until) {
			soonest.Limit = l
		}
		soonest.Of = append(soonest.Of, c.ID)
	}
	if len(soonest.Of) == 0 {
		return nil
	}
	return &soonest
}

// limitOf returns what keeps the request from c, as the request finds it,
// whether it has been tried there or not. It reports false where it isn't
// known when c can take it.
func (v view) limitOf(c score.Candidate) (quota.Limit, bool) {
	until, last, known := v.lifts(c)
	l := quota.Limit{Until: until, Window: last}
	for _, w := range c.Windows {
		switch {
		case !v.applies(w.Key) || w.ResetBy(v.now):
			continue
		case w.Key == last:
			w.ResetsAt, w.Status = until, quota.StatusRejected
		case v.keeps(c, w):
			w.Status = quota.StatusRejected
		}
		l.Windows = append(l.Windows, w)
	}
	return l, known
}

// lifts returns when the last lifts of what keeps the request from c, a limit
// it reached and the windows that leave it no room, and the key of the window
// that does, "" where none is named. While the limit the request met there
// holds it still, that's no sooner than its answer said, whatever else is
// known. It reports false where that isn't known. It never is of a refusal:
// the router tries c again at a time it sets, but only c's token or its plan
// put right ends it.
func (v view) lifts(c score.Candidate) (until time.Time, last string, known bool) {
	switch {
	case slices.Contains(v.refused, c.ID):
		return time.Time{}, "", false
	case v.lifted(c):
		// The API gives a reset in whole seconds: the next is the soonest that
		// isn't past.
		return v.now.Truncate(time.Second).Add(time.Second), "", true
	}
	if reached, limited := v.limit(c.ID); limited {
		until, last = reached.Lifts(v.applies)
		known = !until.Equal(reached.guessed)
	}
	for _, w := range c.Windows {
		switch {
		case !v.keeps(c, w):
		case w.ResetsAt.IsZero():
			return time.Time{}, "", false
		case !w.ResetsAt.Before(until):
			until, last, known = w.ResetsAt, w.Key, true
		}
	}
	if told := v.met[c.ID]; v.meets(c.ID) && told.After(score.Later(until, v.now)) {
		until, known = told, true
	}
	return until, last, known
}

// lifted reports whether c has room for the request after all, the limit the
// request met there holding it no longer, as one reset by hand doesn't.
func (v view) lifted(c score.Candidate) bool {
	_, met := v.met[c.ID]
	return met && !v.meets(c.ID) &&
		!slices.ContainsFunc(c.Windows, func(w quota.Window) bool { return v.keeps(c, w) })
}

// meets reports whether the limit the request met on the account with the
// given id holds it there still. One in windows none of which is known to
// count the request does while it's in force, as it refused the request.
func (v view) meets(id string) bool {
	_, met := v.met[id]
	l := v.limited[id]
	return met && l.inForce(v.now) && (l.Bars(v.now, v.applies) || !slices.ContainsFunc(l.Windows, v.applies))
}

// keeps reports whether w, a window of c's, leaves c no room for the request.
func (v view) keeps(c score.Candidate, w quota.Window) bool {
	return score.Keeps(w, c.Reserve, v.applies, v.now)
}

// pick returns the account a request chosen afresh goes to, of those known to
// have room for it, as score.Policy.Choose chooses: the best of those pinned
// while one has room, else of them all, its quota most needing using, passing
// over those under pressure while another isn't, and keeping to preferred
// unless another is well ahead of it. It reports false when none has room.
func (v view) pick(preferred string, pinned ...string) (score.Choice, bool) {
	return v.policy.Choose(v.open(), pinned, v.applies, preferred, v.now)
}

// pinned returns the best of the accounts pinned, of those known to have room
// for the request, as score.Policy.PickPinned chooses. It reports false when
// none of them has room.
func (v view) pinned(ids []string) (score.Choice, bool) {
	return v.policy.PickPinned(v.open(), ids, v.applies, "", v.now)
}

// atCompaction returns the account a new session would go to, as pick
// chooses it, those pinned first, preferring none, and how moving a session
// there from the account with the given id, at the first request after its
// compaction, is judged, as score.Policy.AtCompaction judges it: where none
// is chosen, it stays, as nothing is known to judge by.
func (v view) atCompaction(from string, pinned []string) (score.Choice, score.Move) {
	c, ok := v.pick("", pinned...)
	if !ok {
		return score.Choice{}, score.Move{}
	}
	own, _ := v.candidate(from)
	choice, _ := v.candidate(c.ID)
	return c, v.policy.AtCompaction(own, choice, v.now)
}

// full returns the ids of the accounts whose windows as last read leave no
// room for the request, and that aren't barred: a probe could find room on
// them after all, were a window to have reset unseen.
func (v view) full() []string {
	var ids []string
	for _, c := range v.open() {
		if len(c.Windows) > 0 && !score.Available(c.Windows, c.Reserve, v.applies, v.now) {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// open returns the candidates that aren't barred, as the request finds them.
func (v view) open() []score.Candidate {
	var open []score.Candidate
	for _, c := range v.candidates {
		if !slices.Contains(v.barred, c.ID) {
			open = append(open, v.found(c))
		}
	}
	return open
}
