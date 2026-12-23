// Package graphemes splits text into characters as a terminal draws them. The
// canvas draws by it and a text field edits by it, so both agree.
package graphemes

import (
	"iter"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// In gives each character its cells: 0, as a stray combining mark, 1 or 2.
// Ranging over it allocates nothing.
func In(text string) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		for text != "" {
			g, width := first(text)
			text = text[len(g):]
			if !yield(g, min(width, 2)) {
				return
			}
		}
	}
}

// A plain character followed by another, or by nothing, can't be joined, so it
// skips the cluster rules, which take many times longer.
func first(text string) (string, int) {
	r, size := utf8.DecodeRuneInString(text)
	if plain(r) && (size == len(text) || plainNext(text[size:])) {
		return text[:size], 1
	}
	return ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
}

func plainNext(text string) bool {
	if text[0] < utf8.RuneSelf {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text)
	return plain(r)
}

func plain(r rune) bool {
	return ' ' <= r && r <= '~' || boxFirst <= r && r <= boxLast && boxOneCell[r-boxFirst]
}

const (
	boxFirst = '─'
	boxLast  = '▟'
)

// Most are East Asian Ambiguous, two cells where RUNEWIDTH_EASTASIAN is set as
// ansi starts, so ansi is asked rather than assumed.
var boxOneCell = func() (one [boxLast - boxFirst + 1]bool) {
	for r := boxFirst; r <= boxLast; r++ {
		_, width := ansi.FirstGraphemeCluster(string(r), ansi.GraphemeWidth)
		one[r-boxFirst] = width == 1
	}
	return one
}()
