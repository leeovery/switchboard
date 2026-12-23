// Package tokenstest stands in for the token files, for tests that read tokens without files.
package tokenstest

import (
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/tokens"
)

// Files are token file contents by account id. An account not in it has no file, and a blank
// value is a file caught while it's rewritten.
type Files map[string]string

func (f Files) Read(id string) (tokens.Token, error) {
	secret, ok := f[id]
	if !ok {
		return tokens.Token{}, Missing(id)
	}
	token, err := tokens.Parse(secret)
	if errors.Is(err, tokens.ErrMissing) {
		return tokens.Token{}, Empty(id)
	}
	return token, err
}

// Taken are when tokens were taken, by account id. An account not in it has no record.
type Taken map[string]time.Time

func (t Taken) Read(id string, _ tokens.Token) (time.Time, error) {
	at, ok := t[id]
	if !ok {
		return time.Time{}, tokens.ErrUnrecorded
	}
	return at, nil
}

func Missing(id string) error {
	return fmt.Errorf("%w: write it to tokens/%s", tokens.ErrMissing, id)
}

func Empty(id string) error {
	return fmt.Errorf("%w: write it to tokens/%s, which is empty", tokens.ErrEmpty, id)
}
