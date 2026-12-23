package router

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/tokens"
)

type account struct {
	config.Account
	// Shared by every copy of the account.
	secret *secret
}

type secret struct {
	mu sync.Mutex
	// The last token the account had, while its file holds none it can use.
	// Zero if it has had none since the router started.
	token tokens.Token
	// The SHA-256 hash of the last token the account had, which the state file
	// keeps across restarts. "" for none.
	held string
	// nil while the account has a usable token.
	unusable error
	// The file held no usable token at the last look. The account loses its
	// token only if the next look finds none either.
	missed bool
	// The value of held if a probe found that token is another subscription's,
	// so nothing may go out on it. "" for none.
	foreign string
	// In the order they were replaced, with any taken up from accounts removed
	// from the config.
	former []formerToken
	// Set once the config drops the account and the primary has taken up its
	// tokens. The state file then keeps them as the primary's only.
	retired bool
	// taken is when the token that hashes to takenOf was taken. It's read again
	// with every read of the token, as a token can be read a moment before its
	// record lands. untaken is the last failure logged.
	taken   time.Time
	takenOf string
	untaken string
}

// TakenFunc fails with tokens.ErrUnrecorded if the token has no record.
type TakenFunc func(id string, token tokens.Token) (time.Time, error)

func unrecorded(string, tokens.Token) (time.Time, error) {
	return time.Time{}, tokens.ErrUnrecorded
}

// why is "" if there's no record at all, and set only if there's one that can't
// be used.
type takenNote struct {
	sum string
	at  time.Time
	why string
}

// Call it before taking the account's lock, as it reads a file.
func (a account) takenOf(token tokens.Token, taken TakenFunc) takenNote {
	n := takenNote{sum: hash(token.Reveal())}
	at, err := taken(a.ID, token)
	switch {
	case err == nil:
		n.at = at
	case !errors.Is(err, tokens.ErrUnrecorded):
		n.why = err.Error()
	}
	return n
}

// It returns why only if that has changed, as the files are read every few
// seconds and each reason is logged once. s.mu must be held.
func (s *secret) note(n takenNote) string {
	if n.sum != s.held {
		return ""
	}
	news := n.why != "" && n.why != s.untaken
	s.takenOf, s.taken, s.untaken = n.sum, n.at, n.why
	if !news {
		return ""
	}
	return n.why
}

func (s *secret) noteHeld(n takenNote) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.note(n)
}

func (a account) logUntaken(why string) {
	if why != "" {
		logger.Debug("not going by the record of when the token was taken", "account", a.ID, "error", why)
	}
}

func (s *secret) tokenTaken() (taken time.Time, of string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.taken.IsZero() || s.takenOf != s.held {
		return time.Time{}, "", false
	}
	return s.taken, s.held, true
}

func (s *secret) get() tokens.Token {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

func (s *secret) usable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unusable == nil && s.foreign == ""
}

func (s *secret) holding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unusable == nil
}

func (s *secret) lacks() (unusable error, foreign bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unusable, s.unusable == nil && s.foreign != ""
}

// A probe can end after the account has taken up another token, and says
// nothing about that one.
func (s *secret) disown(sum string, foreign bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sum != s.held || (s.foreign == sum) == foreign {
		return false
	}
	s.foreign = ""
	if foreign {
		s.foreign = sum
	}
	return true
}

// Compared in constant time, or response times could give the token away a byte
// at a time.
func (s *secret) sends(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unusable == nil && s.foreign == "" && subtle.ConstantTimeCompare([]byte(s.token.Reveal()), []byte(token)) == 1
}

func (s *secret) disowns(sum string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.foreign != "" && subtle.ConstantTimeCompare([]byte(s.foreign), []byte(sum)) == 1
}

func (a account) hasToken() bool {
	return a.secret.usable()
}

// Unlike hasToken, it counts a token found to be another subscription's: a
// client sending that is still routed, though nothing can go out on it.
func (a account) holdsToken() bool {
	return a.secret.holding()
}

func (a account) problem() string {
	problem, _ := a.lacks()
	return problem
}

func (a account) lacks() (problem string, foreign bool) {
	unusable, foreign := a.secret.lacks()
	switch {
	case unusable != nil:
		return unusable.Error(), false
	case foreign:
		return prose.ForeignTokenFix(a.ID), true
	}
	return "", false
}

// The account must have had a token since the router started.
func (a account) token() tokens.Token {
	return a.secret.get()
}

type accounts []account

func resolve(configured []config.Account, read func(id string) (tokens.Token, error), taken TakenFunc) accounts {
	resolved := make(accounts, len(configured))
	for i, c := range configured {
		token, err := read(c.ID)
		s := &secret{token: token, unusable: err}
		resolved[i] = account{Account: c, secret: s}
		if err == nil {
			s.held = hash(token.Reveal())
			resolved[i].logUntaken(s.noteHeld(resolved[i].takenOf(token, taken)))
		}
	}
	return resolved
}

func (as accounts) byID(id string) (account, bool) {
	i := slices.IndexFunc(as, func(a account) bool { return a.ID == id })
	if i < 0 {
		return account{}, false
	}
	return as[i], true
}

// formerly maps an id from before switchboard made ids to the account's id now.
// nil knows of none.
func (as accounts) idNow(formerly func(id string) (string, bool), id string) string {
	if _, ok := as.byID(id); ok || id == "" || formerly == nil {
		return id
	}
	if now, ok := formerly(id); ok {
		return now
	}
	return id
}

// removed is the id of the account that left the config whose token was sent,
// "" if none did.
type sender struct {
	account
	removed string
}

func (as accounts) byToken(token string, now time.Time) (account, bool) {
	s, ok := as.sender(token, now)
	return s.account, ok
}

// The first match wins. A token found to be another subscription's comes
// second, so its client is routed, never passed through on it. A replaced one
// still counts for a while, as a client that's running goes on sending it.
// Accounts that have left the config come last.
func (as accounts) sender(token string, now time.Time) (sender, bool) {
	if token == "" {
		return sender{}, false
	}
	sum := hash(token)
	had := func(left bool) func(account) (string, bool) {
		return func(a account) (string, bool) {
			if a.secret.left() != left || !a.holdsToken() {
				return "", false
			}
			f, ok := a.secret.formerOf(sum, now)
			return a.removedAs(f.From), ok
		}
	}
	for _, match := range []func(account) (removed string, ok bool){
		func(a account) (string, bool) { return "", !a.secret.left() && a.secret.sends(token) },
		func(a account) (string, bool) {
			if !a.secret.disowns(sum) {
				return "", false
			}
			return a.removedAs(""), true
		},
		had(false),
		had(true),
		func(a account) (string, bool) { return a.ID, a.secret.left() && a.secret.sends(token) },
	} {
		for _, a := range as {
			if removed, ok := match(a); ok {
				return sender{account: a, removed: removed}, true
			}
		}
	}
	return sender{}, false
}

func (a account) removedAs(from string) string {
	switch {
	case from != "":
		return from
	case a.secret.left():
		return a.ID
	}
	return ""
}

func (as accounts) sendable() accounts {
	return slices.DeleteFunc(slices.Clone(as), func(a account) bool { return !a.hasToken() })
}

func (as accounts) held(holds func(id string) bool) accounts {
	return slices.DeleteFunc(slices.Clone(as), func(a account) bool { return !holds(a.ID) })
}

func (as accounts) only(ids []string) accounts {
	return slices.DeleteFunc(slices.Clone(as), func(a account) bool { return !slices.Contains(ids, a.ID) })
}

func (as accounts) includes(id string) bool {
	_, ok := as.byID(id)
	return ok
}

func (as accounts) configured() config.Accounts {
	configured := make(config.Accounts, len(as))
	for i, a := range as {
		configured[i] = a.Account
	}
	return configured
}

func bearer(h http.Header) string {
	scheme, token, ok := strings.Cut(h.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}
