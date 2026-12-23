package router

import (
	"context"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

type Chooser interface {
	// Choose also remembers req's session on the account picked, which may be
	// none.
	Choose(ctx context.Context, req Request) Choice
	// Answered is called as an answer with success comes, so the session's
	// start is told of only once. reason is why req went to account.
	Answered(req Request, account, reason string)
	// Forget puts req's session back on the account it had before req, unless a
	// request since has moved it. It returns the account the session is now on,
	// "" if none, and reports whether it was put back.
	Forget(req Request) (string, bool)
	// Zero if the session isn't remembered on the account.
	OnAccount(req Request, account string, now time.Time) time.Duration
}

// ID is never "". Any other string is "" if the request doesn't say.
type Request struct {
	ID      string
	Session string
	// In the form the request ledger gives them.
	Dir     string
	Project string
	Name    string
	// "" from a session started before pools. Only the choice finds which pool
	// that is, so no choice mixes two readings of the pools.
	Pool  string
	Model string
	// The client's quota check asks nothing of the model, so its session is
	// never remembered for it.
	Check bool
	// The model's thinking works only on the account that produced it, so a
	// move loses it.
	Bound bool
	// The first request of the session's main conversation after Claude Code
	// compacted it. Little of its cache or thinking is left to lose, even if
	// Bound.
	Compacted bool
	// The account the session was launched with, always one with a token. A pin
	// given while the session runs overrides it.
	Pin string
	// The account whose token the client sent.
	Client string
	// In the order tried.
	Tried []Attempt
}

type Attempt struct {
	Account string
	// Worded to follow the account's name, such as "hit its limit".
	Why string
	// When a limit ends, zero if the answer didn't say.
	Until time.Time
}

func (r Request) remembered(account string) bool {
	return r.Session != "" && account != "" && !r.Check
}

func (r Request) tried() []string {
	ids := make([]string, len(r.Tried))
	for i, a := range r.Tried {
		ids[i] = a.Account
	}
	return ids
}

func (r Request) attempt(id string) (Attempt, bool) {
	i := slices.IndexFunc(r.Tried, func(a Attempt) bool { return a.Account == id })
	if i < 0 {
		return Attempt{}, false
	}
	return r.Tried[i], true
}

// Of are the ids of the accounts that have room then.
type Soonest struct {
	quota.Limit
	Of []string
}

// A sooner time always wins. A later one wins only if the account is among s's,
// as its own answer then gives its time too soon.
func (s *Soonest) replaces(account string, own time.Time) bool {
	return s.Until.Before(own) || s.Until.After(own) && slices.Contains(s.Of, account)
}

type Choice struct {
	Account string
	Reason  string
	// "" in a config from before pools.
	Pool string
	// No account has room, so Account is only where the upstream will refuse
	// it.
	NoRoom bool
	// Goes out on no account: only reserves hold back those it could fall back
	// to, and the router never spends a reserve.
	Reserved bool
	// Set only with NoRoom, nil if it isn't known.
	Soonest *Soonest
	// Goes out on no account: none in its pool will take it, and its client's
	// account is in another.
	Closed bool
	// The session's first account for the model.
	New bool
	// The account the session was moved off, "" if it wasn't moved. A session
	// new to the pool wasn't, whatever it has in another.
	From string
}
