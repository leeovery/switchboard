package prose

import (
	"strings"
	"time"
)

// TokenEnding is a token's year ending. DaysLeft is 0 on its last day, and means nothing once Up.
type TokenEnding struct {
	Now, Until time.Time
	Up         bool
	DaysLeft   int
}

type TokenPart struct {
	Text string
	Kind TokenPartKind
}

type TokenPartKind int

const (
	TokenWords TokenPartKind = iota
	TokenWarning
	TokenCommand
)

const newToken = " makes a new one"

const tokenCommand = "switchboard setup"

// News is "token expires 17 Nov 2026 · 21 days left", or "token expired 17 Nov 2026".
func (e TokenEnding) News() []TokenPart {
	left, ok := e.Left()
	if !ok {
		verb, date := e.Dated()
		return []TokenPart{{"token ", TokenWords}, {verb, TokenWarning}, {" " + date, TokenWords}}
	}
	return []TokenPart{{"token " + e.Expires() + " · ", TokenWords}, {left, TokenWarning}}
}

func (e TokenEnding) Dated() (verb, date string) {
	return expiresVerb(e.Up), DayMonthYear(e.Until.In(e.Now.Location()))
}

func (e TokenEnding) Expires() string {
	verb, date := e.Dated()
	return verb + " " + date
}

func (e TokenEnding) Left() (string, bool) {
	if e.Up {
		return "", false
	}
	return DaysLeft(e.DaysLeft), true
}

// Told is News, then how to make a new token.
func (e TokenEnding) Told() []TokenPart {
	return append(e.News(), TokenPart{" — ", TokenWords}, TokenPart{tokenCommand, TokenCommand}, TokenPart{newToken, TokenWords})
}

// Short is "token: 21 days left", "token: last day" or "token expired".
func (e TokenEnding) Short() []TokenPart {
	if e.Up {
		return []TokenPart{{"token ", TokenWords}, {expiresVerb(true), TokenWarning}}
	}
	return []TokenPart{{"token: ", TokenWords}, {DaysLeft(e.DaysLeft), TokenWarning}}
}

func TokenSaid(parts []TokenPart) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}
