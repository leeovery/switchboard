package dashboard

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
)

type span struct {
	text string
	ink  ink
}

// Widths are measured on the text alone, and colour is decided only when the frame is drawn.
type line []span

func (l line) width() int {
	n := 0
	for _, s := range l {
		n += ansi.StringWidth(s.text)
	}
	return n
}

func (l line) plain() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.text)
	}
	return b.String()
}

func (l line) draw(b *strings.Builder, look Look) {
	for _, s := range l {
		b.WriteString(look.render(s.text, s.ink))
	}
}

func (l line) fit(width int) line {
	return fitParts(width, wordsPart(l))
}

// So a cut after a name already cut ends there, rather than reading "……".
func (l line) endsCut() bool {
	return len(l) > 0 && strings.HasSuffix(l[len(l)-1].text, prose.Ellipsis)
}

func (l line) inked() line {
	var runs line
	for _, s := range l {
		if n := len(runs); n > 0 && runs[n-1].ink == s.ink {
			runs[n-1].text += s.text
			continue
		}
		runs = append(runs, s)
	}
	return runs
}

// No number: the figure isn't shown, so its changes can't be.
func (l line) elided() line {
	return line{{prose.Ellipsis, l[0].ink.unnumbered()}}
}

// A figure is never cut part-way: $1,234,5… would read as a smaller sum.
type part struct {
	said   line
	figure bool
	number Number
}

func wordsPart(said line) part {
	return part{said: said}
}

func figurePart(said line, n Number) part {
	return part{said: said, figure: true, number: n}
}

func (p part) drawn() line {
	if !p.figure || p.number == (Number{}) {
		return p.said
	}
	return p.said.numbered(p.number)
}

func fitParts(width int, parts ...part) line {
	room, cutting := width, partsWidth(parts) > width
	if cutting && width < 1 {
		return nil
	}
	var kept line
	for _, p := range pieces(parts) {
		w := p.said.width()
		switch {
		case !cutting || w < room:
			kept, room = append(kept, p.drawn()...), room-w
		case !p.figure:
			cut := prose.CutShort(p.said[0].text, room)
			if cut == prose.Ellipsis && kept.endsCut() {
				return kept
			}
			return append(kept, span{cut, p.said[0].ink})
		case w == room:
			return append(kept, p.drawn()...)
		case kept.endsCut():
			return kept
		default:
			return append(kept, p.said.elided()...)
		}
	}
	return kept
}

func partsWidth(parts []part) int {
	n := 0
	for _, p := range parts {
		n += p.said.width()
	}
	return n
}

func pieces(parts []part) []part {
	var split []part
	for _, p := range parts {
		if p.figure {
			split = append(split, p)
			continue
		}
		for _, s := range p.said {
			split = append(split, wordsPart(line{s}))
		}
	}
	return split
}

func wordsIn(text string, k ink) part {
	return wordsPart(line{{text, k}})
}

func figureIn(text string, k ink) part {
	return figurePart(line{{text, k}}, Number{})
}

func joinedParts(apart span, groups ...[]part) []part {
	var joined []part
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		if joined != nil {
			joined = append(joined, wordsPart(line{apart}))
		}
		joined = append(joined, g...)
	}
	return joined
}

func (l line) wrap(width int) []line {
	return wrapParts(width, wordsPart(l))
}

func wrapParts(width int, parts ...part) []line {
	var lines []line
	var row []part
	for i, w := range partWords(parts) {
		switch {
		case i == 0:
			row = w.word
		case partsWidth(row)+1+partsWidth(w.word) <= width:
			row = slices.Concat(row, []part{wordsPart(line{w.gap})}, w.word)
		default:
			lines, row = append(lines, fitParts(width, row...)), w.word
		}
	}
	if row != nil {
		lines = append(lines, fitParts(width, row...))
	}
	return lines
}

type worded struct {
	word []part
	gap  span
}

func partWords(parts []part) []worded {
	var words []worded
	var w worded
	for _, p := range parts {
		if p.figure {
			w.word = append(w.word, p)
			continue
		}
		for _, s := range p.said {
			for i, piece := range strings.Split(s.text, " ") {
				if i > 0 && len(w.word) > 0 {
					words, w = append(words, w), worded{}
				}
				if i > 0 {
					w.gap = span{" ", s.ink}
				}
				if piece != "" {
					w.word = append(w.word, wordsIn(piece, s.ink))
				}
			}
		}
	}
	if len(w.word) > 0 {
		words = append(words, w)
	}
	return words
}

func (l line) fitWhole(width int) line {
	for n := len(l); n > 0; n-- {
		if l[:n].width() <= width {
			return l[:n]
		}
	}
	return l[:min(len(l), 1)].fit(width)
}

// Items are parted by spans of blanks alone.
func (l line) fitItems(width int) line {
	if l.width() <= width {
		return l
	}
	for i := len(l) - 1; i > 0; i-- {
		if l[i].blank() && l[:i].width() <= width {
			return l[:i]
		}
	}
	first := slices.IndexFunc(l, span.blank)
	if first < 0 {
		first = len(l)
	}
	return l[:first].fit(width)
}

func (s span) blank() bool {
	return s.text != "" && strings.TrimSpace(s.text) == ""
}

// No form may be wider than the one before it.
func firstFit(width int, forms ...line) line {
	for _, l := range forms {
		if l.width() <= width {
			return l
		}
	}
	return forms[len(forms)-1].fit(width)
}

func spread(left, right line, width int) line {
	left = left.fit(width - right.width() - 1)
	return slices.Concat(left, line{spaces(width - left.width() - right.width())}, right)
}

func spaces(n int) span {
	return span{text: strings.Repeat(" ", max(n, 0))}
}

func padded(text string, cells int) string {
	return text + strings.Repeat(" ", max(cells-ansi.StringWidth(text), 0))
}

func rule(n int) string {
	return strings.Repeat("─", max(n, 0))
}
