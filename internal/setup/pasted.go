package setup

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/tokens"
)

// What a paste fails with never quotes what was pasted.
var (
	errNothingPasted = errors.New("nothing's pasted: paste the token claude setup-token created")
	errMoreThanToken = errors.New("what's pasted holds more than the token: paste the token alone, as claude setup-token showed it")
)

// pastedToken takes text with box-drawing characters as copied off setup's token card. The
// screen's field drops line breaks, so neither form relies on them.
func pastedToken(pasted string) (tokens.Token, error) {
	if strings.TrimFunc(pasted, func(r rune) bool { return unicode.IsSpace(r) || boxDrawing(r) }) == "" {
		return tokens.Token{}, errNothingPasted
	}
	joined, ok := fromText(pasted)
	if strings.ContainsFunc(pasted, boxDrawing) {
		joined, ok = fromCard(pasted)
	}
	if !ok || strings.Count(joined, redact.TokenPrefix) > 1 {
		return tokens.Token{}, errMoreThanToken
	}
	token, err := tokens.Parse(joined)
	if err != nil {
		return tokens.Token{}, errMoreThanToken
	}
	return token, nil
}

// One word is taken whatever its shape, as accounts add takes one typed. Several must join to
// a whole setup token, as nothing else tells its parts from the words round it.
func fromText(text string) (string, bool) {
	words := strings.Fields(text)
	joined := strings.Join(words, "")
	return joined, len(words) == 1 || claude.IsSetupToken(joined)
}

// The card wraps the token after its │ gutter. A segment with inner spaces is the page's words.
// A blank segment between others means it was copied a line at a time, across the card's edges:
// then a part is only the one the token starts in, or one right after a blank.
func fromCard(text string) (string, bool) {
	segments := splitAt(text, boxDrawing)
	lineWise := blankBetween(segments)
	var parts []string
	for i, segment := range segments {
		word := strings.TrimSpace(segment)
		if word == "" || strings.ContainsFunc(word, unicode.IsSpace) {
			continue
		}
		if !lineWise || strings.HasPrefix(word, redact.TokenPrefix) || i > 0 && blank(segments[i-1]) {
			parts = append(parts, word)
		}
	}
	joined := strings.Join(parts, "")
	return joined, claude.IsSetupToken(joined)
}

// splitAt keeps empty segments, which fromCard reads.
func splitAt(text string, at func(rune) bool) []string {
	var segments []string
	from := 0
	for i, r := range text {
		if at(r) {
			segments = append(segments, text[from:i])
			from = i + utf8.RuneLen(r)
		}
	}
	return append(segments, text[from:])
}

func blankBetween(segments []string) bool {
	seen, gap := false, false
	for _, segment := range segments {
		switch {
		case !blank(segment) && gap:
			return true
		case !blank(segment):
			seen = true
		case seen:
			gap = true
		}
	}
	return false
}

func blank(segment string) bool {
	return strings.TrimSpace(segment) == ""
}

func boxDrawing(r rune) bool {
	return r >= '─' && r <= '╿'
}

func pastedUnanswered(why string) string {
	return "the API didn't answer (" + why + "), so it isn't saved: paste it again in a moment"
}

// A refused paste is likelier a bad copy than a token gone bad.
func pastedRefused(err error) string {
	said := accounts.ErrRefused.Error()
	if refused, ok := errors.AsType[*accounts.RefusedError](err); ok {
		said += " (" + refused.Why + ")"
	}
	return said + ", so it isn't saved: check it was copied whole"
}
