package router

import (
	"time"

	"github.com/leeovery/switchboard/internal/tokens"
)

// An account loses its token only if two looks in a row find none in its file,
// as a writer can empty the file for a moment before it writes the token.
type tokenFiles struct {
	accounts accounts
	read     func(id string) (tokens.Token, error)
	taken    TakenFunc
	now      func() time.Time
	// kept is called if what the state file keeps of the tokens has changed,
	// and sendable if the accounts that requests can go out on have.
	kept, sendable         func()
	replaced, gained, lost func(id string)
}

func (f *tokenFiles) look() {
	now := f.now()
	var kept, sendable bool
	for _, a := range f.accounts {
		token, err := f.read(a.ID)
		var taken takenNote
		if err == nil {
			taken = a.takenOf(token, f.taken)
		}
		r := a.secret.reload(token, err, taken, now)
		r.log(a, err)
		if r.replaced {
			f.replaced(a.ID)
		}
		if r.gained {
			f.gained(a.ID)
		}
		if r.lost {
			f.lost(a.ID)
		}
		kept = kept || r.replaced || r.gained || r.lost
		sendable = sendable || r.gained || r.lost
	}
	if kept {
		f.kept()
	}
	if sendable {
		f.sendable()
	}
}

func (f *tokenFiles) retire(h heirs) {
	if f.accounts.retire(h, f.now()) {
		f.kept()
	}
}

type reloaded struct {
	replaced     bool
	gained, lost bool
	missed       bool
	untaken      string
}

func (r reloaded) log(a account, err error) {
	id := a.ID
	a.logUntaken(r.untaken)
	if r.replaced {
		logger.Info("token replaced; the one before still counts as the account's", "account", id)
	}
	switch {
	case r.gained:
		logger.Info("account has a usable token; requests can go out on it", "account", id)
	case r.lost:
		logger.Info("account has no usable token; nothing will go out on it until it's back", "account", id, "error", err)
	case r.missed:
		logger.Debug("token file holds no usable token; the account keeps its own unless the next look finds none either", "account", id, "error", err)
	}
}

func (s *secret) reload(token tokens.Token, err error, taken takenNote, now time.Time) reloaded {
	s.mu.Lock()
	defer s.mu.Unlock()
	had := s.unusable == nil
	switch {
	case err == nil:
		s.unusable, s.missed = nil, false
		replaced := s.swap(token, now)
		return reloaded{replaced: replaced, gained: !had, untaken: s.note(taken)}
	case had && !s.missed:
		s.missed = true
		return reloaded{missed: true}
	}
	s.unusable, s.missed = err, false
	return reloaded{lost: had}
}
