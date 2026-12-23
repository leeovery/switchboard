package prose

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const (
	zeroWidthNonJoiner = '\u200c'
	zeroWidthJoiner    = '\u200d'
	emojiPresentation  = '\ufe0f'
	keycap             = '\u20e3'
	blackFlag          = '\U0001f3f4'
	firstTag           = '\U000e0020'
	lastTag            = '\U000e007e'
	cancelTag          = '\U000e007f'
)

// A black flag before any other run of tags draws as the flag alone, so the tags could carry
// text unseen.
var subdivisionFlags = []string{"gbeng", "gbsct", "gbwls"}

// Scripts that never shape with joiners.
var unjoined = []*unicode.RangeTable{
	unicode.Latin, unicode.Greek, unicode.Cyrillic, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
}

// Scripts whose letters have no variants a variation selector picks.
var unselected = []*unicode.RangeTable{unicode.Latin, unicode.Greek, unicode.Cyrillic}

// Unseen reports whether r is drawn as nothing. The prepended concatenation marks are format
// characters that do draw.
func Unseen(r rune) bool {
	return (unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
		unicode.Is(unicode.Variation_Selector, r)) &&
		!unicode.IsSpace(r) && !Prepends(r)
}

// Prepends reports a mark that joins the next character, the two then taking no cells as the
// dashboard measures them.
func Prepends(r rune) bool {
	return unicode.Is(unicode.Prepended_Concatenation_Mark, r)
}

// Reorders reports a bidirectional embedding, override or isolate, which can reorder the line.
func Reorders(r rune) bool {
	return (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069')
}

func DirectionMark(r rune) bool {
	return r == '\u200e' || r == '\u200f' || r == '\u061c'
}

// MapUnseen replaces each prepended mark, and each unseen character that does nothing that shows,
// with what replace makes of it, "" to drop it. The character before one is the last kept, and
// the one after is the first seen.
func MapUnseen(text string, replace func(r rune) string) string {
	runes := []rune(text)
	flagged, next := flagTags(runes), seenAfter(runes)
	var b strings.Builder
	var kept recent
	for i, r := range runes {
		if !Unseen(r) && !Prepends(r) || flagged[i] || kept.owns(r, next[i]) {
			b.WriteRune(r)
			kept.add(r)
			continue
		}
		s := replace(r)
		b.WriteString(s)
		switch s {
		case string(r):
			kept.add(r)
		case "":
		default:
			kept.add(shown)
		}
	}
	return b.String()
}

// shown stands for text put in place of an unseen character: it ends any sequence.
const shown rune = 0

// shown also stands for none, as at the start.
type recent struct {
	last, before rune
}

func (k *recent) add(r rune) {
	k.last, k.before = r, k.last
}

func (k recent) owns(r, next rune) bool {
	switch {
	case r == zeroWidthJoiner:
		return k.afterPictograph() && pictograph(next) || joins(k.last) && joins(next)
	case r == zeroWidthNonJoiner:
		return joins(k.last) && joins(next)
	case selector(r):
		return selects(k.last, next)
	}
	return false
}

func (k recent) afterPictograph() bool {
	return pictograph(k.last) || k.last == emojiPresentation && pictograph(k.before)
}

// ASCII's symbols, such as + and =, join nothing.
func pictograph(r rune) bool {
	return unicode.IsSymbol(r) && r > unicode.MaxASCII
}

func joins(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsMark(r)) && !Unseen(r) && !unicode.In(r, unjoined...)
}

func selector(r rune) bool {
	return (r >= '\ufe00' && r <= '\ufe0f') || (r >= '\U000e0100' && r <= '\U000e01ef')
}

func selects(last, next rune) bool {
	switch {
	case unicode.IsSymbol(last):
		return true
	case unicode.IsPunct(last):
		return last > unicode.MaxASCII || (last == '#' || last == '*') && next == keycap
	case unicode.IsLetter(last):
		return !unicode.In(last, unselected...)
	}
	return last >= '0' && last <= '9' && next == keycap
}

func flagTags(runes []rune) []bool {
	flagged := make([]bool, len(runes))
	for i, r := range runes {
		if r != blackFlag {
			continue
		}
		end := i + 1
		for end < len(runes) && runes[end] >= firstTag && runes[end] <= lastTag {
			end++
		}
		if end == len(runes) || runes[end] != cancelTag || !slices.Contains(subdivisionFlags, spelt(runes[i+1:end])) {
			continue
		}
		for j := i + 1; j <= end; j++ {
			flagged[j] = true
		}
	}
	return flagged
}

func spelt(tags []rune) string {
	ascii := make([]rune, len(tags))
	for i, t := range tags {
		ascii[i] = t - firstTag + ' '
	}
	return string(ascii)
}

func seenAfter(runes []rune) []rune {
	next := make([]rune, len(runes))
	var seen rune
	for i := len(runes) - 1; i >= 0; i-- {
		next[i] = seen
		if !Unseen(runes[i]) {
			seen = runes[i]
		}
	}
	return next
}

func escaped(r rune) string {
	if r > 0xffff {
		return fmt.Sprintf(`\U%08X`, r)
	}
	return fmt.Sprintf(`\u%04X`, r)
}
