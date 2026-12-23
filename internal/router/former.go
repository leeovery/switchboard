package router

import (
	"cmp"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/tokens"
)

// A running session carries on sending the token it started with, and every
// session holds the primary's.
const formerFor = 7 * 24 * time.Hour

// Keeps only the token's hash, never the token.
type formerToken struct {
	SHA256     string    `json:"sha256"`
	ReplacedAt time.Time `json:"replaced_at"`
	// The account it was a token of, if that has left the config. "" for this
	// account's own.
	From string `json:"from,omitempty"`
}

func (f formerToken) counts(now time.Time) bool {
	return now.Sub(f.ReplacedAt) < formerFor
}

func (f formerToken) equal(g formerToken) bool {
	return f.SHA256 == g.SHA256 && f.ReplacedAt.Equal(g.ReplacedAt) && f.From == g.From
}

// What the state file keeps, never a token itself. SHA256 is the token held
// last, so the router can tell on starting if it was replaced meanwhile.
// Foreign is that hash again if a probe found the token to be another
// subscription's, so nothing goes out on it before the first probe.
type savedTokens struct {
	SHA256  string        `json:"sha256,omitempty"`
	Foreign string        `json:"foreign,omitempty"`
	Former  []formerToken `json:"former,omitempty"`
}

func (s savedTokens) equal(t savedTokens) bool {
	return s.SHA256 == t.SHA256 && s.Foreign == t.Foreign && slices.EqualFunc(s.Former, t.Former, formerToken.equal)
}

func (s savedTokens) empty() bool {
	return s.SHA256 == "" && s.Foreign == "" && len(s.Former) == 0
}

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// It reports false if a request refused at the same time has already replaced
// the token with this one. untaken is why the token's record can't be trusted.
func (s *secret) replace(token tokens.Token, taken takenNote, now time.Time) (replaced bool, untaken string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	replaced = s.swap(token, now)
	return replaced, s.note(taken)
}

// A finding that the old token was another subscription's goes with it. s.mu
// must be held.
func (s *secret) swap(token tokens.Token, now time.Time) bool {
	s.token = token
	was := s.held
	s.held = hash(token.Reveal())
	if was == s.held {
		return false
	}
	s.foreign = ""
	if was == "" {
		return false
	}
	s.former = append(s.former, formerToken{SHA256: was, ReplacedAt: now.UTC()})
	return true
}

// A token from had itself taken up from an earlier account stays marked as that
// account's: its sessions are judged by that account's pool, and it goes back
// to that account if it's configured again.
func (s *secret) adopt(from string, removed savedTokens, now time.Time) bool {
	adopted := append(slices.Clone(removed.Former), formerToken{SHA256: removed.SHA256, ReplacedAt: now.UTC()})
	for i := range adopted {
		adopted[i].From = cmp.Or(adopted[i].From, from)
	}
	return s.take(adopted, now)
}

func (s *secret) take(tokens []formerToken, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	took := false
	for _, f := range tokens {
		if f.SHA256 == "" || !f.counts(now) || s.knows(f.SHA256) {
			continue
		}
		s.former = append(s.former, f)
		took = true
	}
	return took
}

// same is also set if the account has no usable token and held this one last.
type tokenKept struct {
	same, usable bool
}

func (t tokenKept) held() bool {
	return t.same && t.usable
}

func (s *secret) keeps(sum string) tokenKept {
	s.mu.Lock()
	defer s.mu.Unlock()
	return tokenKept{same: sameToken(sum, s.held), usable: s.unusable == nil}
}

// "" kept never matches.
func sameToken(kept, held string) bool {
	return kept != "" && kept == held
}

// s.mu must be held.
func (s *secret) knows(sum string) bool {
	return sum == s.held || slices.ContainsFunc(s.former, func(f formerToken) bool { return f.SHA256 == sum })
}

func (s *secret) giveBack(from string) []formerToken {
	s.mu.Lock()
	defer s.mu.Unlock()
	var back, kept []formerToken
	for _, f := range s.former {
		if f.From != from {
			kept = append(kept, f)
			continue
		}
		f.From = ""
		back = append(back, f)
	}
	s.former = kept
	return back
}

func (s *secret) leaving() savedTokens {
	s.mu.Lock()
	defer s.mu.Unlock()
	return savedTokens{SHA256: s.held, Former: slices.Clone(s.former)}
}

// Call it after the primary has taken the tokens up. None the account gets
// later are the primary's.
func (s *secret) retire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retired = true
}

func (s *secret) unretire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.retired
	s.retired = false
	return was
}

// Its tokens then count as another account's.
func (s *secret) left() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retired
}

func (s *secret) was(sum string, now time.Time) bool {
	_, ok := s.formerOf(sum, now)
	return ok
}

// Compared in constant time, as the hash is of what a client sent.
func (s *secret) formerOf(sum string, now time.Time) (formerToken, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.former, func(f formerToken) bool {
		return f.counts(now) && subtle.ConstantTimeCompare([]byte(f.SHA256), []byte(sum)) == 1
	})
	if i < 0 {
		return formerToken{}, false
	}
	return s.former[i], true
}

// Empty while retired, as the primary keeps them then.
func (s *secret) kept() savedTokens {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retired {
		return savedTokens{}
	}
	return savedTokens{SHA256: s.held, Foreign: s.foreign, Former: slices.Clone(s.former)}
}

// If the account has no usable token now, whether it was replaced can't be told
// yet, so the saved hash is kept to compare its next token with.
func (s *secret) recall(saved savedTokens, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.former = slices.DeleteFunc(slices.Clone(saved.Former), func(f formerToken) bool { return !f.counts(now) })
	replaced := s.held != "" && saved.SHA256 != "" && saved.SHA256 != s.held
	switch {
	case s.held == "":
		s.held = saved.SHA256
	case replaced:
		s.former = append(s.former, formerToken{SHA256: saved.SHA256, ReplacedAt: now.UTC()})
	}
	if sameToken(saved.Foreign, s.held) {
		s.foreign = saved.Foreign
	}
	return replaced
}

// Reports whether any went.
func (s *secret) forget(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := len(s.former)
	s.former = slices.DeleteFunc(s.former, func(f formerToken) bool { return !f.counts(now) })
	return len(s.former) < held
}

func (as accounts) kept() map[string]savedTokens {
	kept := make(map[string]savedTokens)
	for _, a := range as {
		if saved := a.secret.kept(); !saved.empty() {
			kept[a.ID] = saved
		}
	}
	return kept
}

// An account with a new token goes out afresh, as what the file kept of its
// probes is about the old one.
func (as accounts) holding(saved map[string]savedTokens) func(id string) tokenKept {
	return func(id string) tokenKept {
		a, ok := as.byID(id)
		if !ok {
			return tokenKept{}
		}
		return a.secret.keeps(saved[id].SHA256)
	}
}

// Adopting comes before reclaiming: an account removed while the router was
// away may hold tokens of one now configured again. It reports whether what's
// kept has changed.
func (as accounts) recall(saved map[string]savedTokens, h heirs, now time.Time) bool {
	for _, a := range as {
		if a.secret.recall(saved[a.ID], now) {
			logger.Info("token replaced while the router was away; the one before still counts as the account's", "account", a.ID)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(saved)) {
		if as.includes(id) {
			continue
		}
		if heir, ok := as.heir(h, id); ok {
			adopt(heir, id, saved[id], now)
		}
	}
	for _, a := range as {
		if as.reclaim(a, now) {
			logger.Info("account configured again; its tokens are its own again", "account", a.ID)
		}
	}
	return !maps.EqualFunc(as.kept(), saved, savedTokens.equal)
}

// The router takes a config up only on restarting, which can be hours away, so
// a removed account's tokens go to its heir at once and its sessions stay
// routed. h has no accounts until the config file has changed. It reports
// whether what's kept has changed.
func (as accounts) retire(h heirs, now time.Time) bool {
	if len(h.accounts) == 0 {
		return false
	}
	ids := h.accounts.IDs()
	changed := false
	for _, a := range as {
		if slices.Contains(ids, a.ID) {
			changed = as.restore(a, now) || changed
		} else {
			changed = as.leave(h, a, now) || changed
		}
	}
	return changed
}

// The heir adopts the tokens before the account is marked retired, so a
// client's token always counts as some account's. It reports false if no heir
// is routed yet, and the next start settles it.
func (as accounts) leave(h heirs, a account, now time.Time) bool {
	if a.secret.left() {
		return false
	}
	heir, ok := as.heir(h, a.ID)
	if !ok {
		return false
	}
	adopt(heir, a.ID, a.secret.leaving(), now)
	a.secret.retire()
	return true
}

// Reports whether it had left.
func (as accounts) restore(a account, now time.Time) bool {
	if !a.secret.unretire() {
		return false
	}
	as.reclaim(a, now)
	logger.Info("account configured again; its tokens are its own again", "account", a.ID)
	return true
}

// Reports whether any account had taken some up.
func (as accounts) reclaim(a account, now time.Time) bool {
	reclaimed := false
	for _, b := range as {
		if back := b.secret.giveBack(a.ID); len(back) > 0 {
			a.secret.take(back, now)
			reclaimed = true
		}
	}
	return reclaimed
}

func adopt(primary account, id string, tokens savedTokens, now time.Time) {
	if primary.secret.adopt(id, tokens, now) {
		logger.Info("account no longer configured; its tokens count as the primary's for a week", "account", id, "primary", primary.ID)
	}
}

// It skips an heir the config added since the router started, as the router
// doesn't know that one until it restarts.
func (as accounts) heir(h heirs, id string) (account, bool) {
	for c := range h.candidates(id) {
		if a, ok := as.byID(c.ID); ok {
			return a, true
		}
	}
	return account{}, false
}

// In turn: the primary of the pool the account was in, so its sessions stay in
// their pool; the first pool's; and without pools, the primary.
type heirs struct {
	accounts config.Accounts
	pools    config.Pools
	// Each returns "" if it isn't known, and is called only if needed.
	first   func() string
	poolWas func(id string) string
}

func (h heirs) candidates(id string) iter.Seq[config.Account] {
	return func(yield func(config.Account) bool) {
		if len(h.accounts) == 0 {
			return
		}
		if len(h.pools) > 0 {
			pools := []func() string{
				func() string { return h.poolWas(id) },
				func() string { return h.pools.First(h.first()) },
			}
			for _, pool := range pools {
				if primary, ok := h.accounts.PrimaryOf(pool()); ok && !yield(primary) {
					return
				}
			}
		}
		yield(h.accounts.Primary())
	}
}

// Reports whether any went.
func (as accounts) forget(now time.Time) bool {
	forgot := false
	for _, a := range as {
		forgot = a.secret.forget(now) || forgot
	}
	return forgot
}
