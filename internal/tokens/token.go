package tokens

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"unicode"

	"github.com/leeovery/switchboard/internal/redact"
)

var (
	// ErrMissing is wrapped for a token file that isn't there or is blank.
	ErrMissing = errors.New("token missing")
	// ErrEmpty wraps ErrMissing, for a file that's there but blank, as a writer that empties it
	// first leaves it for a moment.
	ErrEmpty     = fmt.Errorf("%w", ErrMissing)
	ErrNotAToken = errors.New("more than a token")
)

// Token's secret shows as a placeholder when printed or logged. Only Reveal returns it.
type Token struct {
	// A pointer, not a string: where fmt bypasses String (%#v, %d, a Token in an unexported field)
	// it prints the field itself, and for a pointer that's only an address.
	secret *string
}

func Parse(text string) (Token, error) {
	secret := strings.TrimSpace(text)
	switch {
	case secret == "":
		return Token{}, ErrMissing
	// Either would end or break the header the token goes out in.
	case strings.ContainsFunc(secret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return Token{}, ErrNotAToken
	}
	return Token{secret: &secret}, nil
}

func ParseFrom(r io.Reader) (Token, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return Token{}, err
	}
	return parse(data)
}

func (t Token) Reveal() string {
	if t.secret == nil {
		return ""
	}
	return *t.secret
}

func (t Token) String() string {
	return redact.Placeholder
}

func (t Token) LogValue() slog.Value {
	return slog.StringValue(t.String())
}
