package router

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// The accounts in the request's pool, and no others.
type view struct {
	policy score.Policy
	now    time.Time
	// pool is "" in a config from before pools. members are its accounts, with
	// a token or not, in the order configured. apart is whether other pools can
	// be told from it.
	pool    string
	members []string
	apart   bool
	// Only those with a token, in the order configured.
	candidates []score.Candidate
	applies    func(key string) bool
	// No room, whatever their windows read: one refused the request lately, had
	// its last read refused, is at a limit that counts the request, or has been
	// tried.
	barred []string
	// The barred accounts whose limit the request met, with when the answer
	// said it ends, zero if it didn't say.
	met map[string]time.Time
	// The barred accounts that would only refuse the request again. readRefused
	// holds those whose last read the API refused, held back until one comes
	// back clean.
	refused     []string
	readRefused map[string]readRefusal
	// Whether or not the limit counts the request.
	limited map[string]limit
	// The accounts a pin names. A pin is the user's, so it runs an account to
	// its limit, while a reserve holds back the router's own choices.
	spending []string
}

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

func (v view) spend(ids ...string) view {
	v.spending = slices.Concat(v.spending, ids)
	return v
}

func (v view) candidate(id string) (score.Candidate, bool) {
	i := slices.IndexFunc(v.candidates, func(c score.Candidate) bool { return c.ID == id })
	if i < 0 {
		return score.Candidate{}, false
	}
	return v.found(v.candidates[i]), true
}

func (v view) found(c score.Candidate) score.Candidate {
	if slices.Contains(v.spending, c.ID) {
		c.Reserve = 0
	}
	return c
}

func (v view) pooled(id string) bool {
	return slices.Contains(v.members, id)
}

// A lone pool may have no name, so nothing has left it. An account out of the
// config is then one with no room, like any other.
func (v view) left(id string) bool {
	return v.apart && !v.pooled(id)
}

func (v view) has(id string) bool {
	_, ok := v.candidate(id)
	return ok
}

// Passes over an account held back by its reserve alone, which would take the
// request and spend the reserve.
func (v view) fallback(first ...string) (string, bool) {
	for _, id := range slices.Concat(first, v.ids()) {
		if v.has(id) && !slices.Contains(v.refused, id) && !v.reserved(id) {
			return id, true
		}
	}
	return "", false
}

func (v view) ids() []string {
	ids := make([]string, len(v.candidates))
	for i, c := range v.candidates {
		ids[i] = c.ID
	}
	return ids
}

// An account nothing has been read of has room, so a session on it stays and a
// pin to it holds.
func (v view) room(id string) bool {
	c, ok := v.candidate(id)
	if !ok || slices.Contains(v.barred, id) {
		return false
	}
	return len(c.Windows) == 0 || score.Available(c.Windows, c.Reserve, v.applies, v.now)
}

func (v view) reserved(id string) bool {
	c, ok := v.candidate(id)
	return ok && !slices.Contains(v.barred, id) && len(c.Windows) > 0 &&
		score.Available(c.Windows, 0, v.applies, v.now) && !score.Available(c.Windows, c.Reserve, v.applies, v.now)
}

func (v view) limit(id string) (limit, bool) {
	l := v.limited[id]
	return l, l.Bars(v.now, v.applies)
}

// Zero too if only spent windows leave no room, or if the last read was
// refused: unable says that first.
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

// why is what the request met there. Zero if that wasn't a limit or a refusal,
// such as a request left for a new token.
func (v view) tried(id, why string) (Hold, int) {
	switch limit, limited := v.limit(id); {
	case why == status.WhyLimit && limited:
		return HeldByLimit, limit.ID
	case why == status.WhyRefused && slices.Contains(v.refused, id):
		return HeldByRefusal, 0
	}
	return 0, 0
}

type readRefusal struct {
	cause status.StaleCause
	since time.Time
}

func (v view) heldByRead(id string) readRefusal {
	return v.readRefused[id]
}

func (v view) reserving() bool {
	return slices.ContainsFunc(v.ids(), v.reserved)
}

// Nil if it isn't known when any can.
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

// It reports false if it isn't known when c can take the request.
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

// last is "" if no window is named. While the limit the request met is in
// force, until is no sooner than its answer said, whatever else is known. A
// refusal has no known end: the router tries c again at a time it sets, but
// only a token or plan put right ends it.
func (v view) lifts(c score.Candidate) (until time.Time, last string, known bool) {
	switch {
	case slices.Contains(v.refused, c.ID):
		return time.Time{}, "", false
	case v.lifted(c):
		// The API gives resets in whole seconds, so this is the soonest that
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

// A limit reset by hand stops holding before the time its answer gave.
func (v view) lifted(c score.Candidate) bool {
	_, met := v.met[c.ID]
	return met && !v.meets(c.ID) &&
		!slices.ContainsFunc(c.Windows, func(w quota.Window) bool { return v.keeps(c, w) })
}

// A limit whose windows aren't known to count the request still holds it, as it
// did refuse it.
func (v view) meets(id string) bool {
	_, met := v.met[id]
	l := v.limited[id]
	return met && l.inForce(v.now) && (l.Bars(v.now, v.applies) || !slices.ContainsFunc(l.Windows, v.applies))
}

func (v view) keeps(c score.Candidate, w quota.Window) bool {
	return score.Keeps(w, c.Reserve, v.applies, v.now)
}

func (v view) pick(preferred string, pinned ...string) (score.Choice, bool) {
	return v.policy.Choose(v.open(), pinned, v.applies, preferred, v.now)
}

func (v view) pinned(ids []string) (score.Choice, bool) {
	return v.policy.PickPinned(v.open(), ids, v.applies, "", v.now)
}

func (v view) atCompaction(from string, pinned []string) (score.Choice, score.Move) {
	c, ok := v.pick("", pinned...)
	if !ok {
		return score.Choice{}, score.Move{}
	}
	own, _ := v.candidate(from)
	choice, _ := v.candidate(c.ID)
	return c, v.policy.AtCompaction(own, choice, v.now)
}

// Those a probe could find room on after all, if a window has reset unseen.
func (v view) full() []string {
	var ids []string
	for _, c := range v.open() {
		if len(c.Windows) > 0 && !score.Available(c.Windows, c.Reserve, v.applies, v.now) {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

func (v view) open() []score.Candidate {
	var open []score.Candidate
	for _, c := range v.candidates {
		if !slices.Contains(v.barred, c.ID) {
			open = append(open, v.found(c))
		}
	}
	return open
}
