package setuptoken

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/tokens"
)

type drawing []line

type line []cell

func (l line) text() string {
	runes := make([]rune, len(l))
	for i, c := range l {
		runes[i] = c.r
	}
	return string(runes)
}

func (l line) first() int {
	first := 0
	for _, c := range l {
		if c.r != ' ' && (first == 0 || c.written < first) {
			first = c.written
		}
	}
	return first
}

func (l line) last() int {
	last := 0
	for _, c := range l {
		last = max(last, c.written)
	}
	return last
}

func (l line) drawnSince(at int) int {
	n := 0
	for _, c := range l {
		if c.r != ' ' && c.written >= at {
			n++
		}
	}
	return n
}

func (d drawing) text() string {
	texts := make([]string, len(d))
	for i, l := range d {
		texts[i] = l.text()
	}
	return strings.Join(texts, "\n")
}

func (d drawing) made() bool {
	return d.madeAt() >= 0
}

func (d drawing) madeAt() int {
	return slices.IndexFunc(d, func(l line) bool { return strings.Contains(l.text(), claude.SetupTokenMade) })
}

// How much of the frame saying it's made is drawn, -1 if none says so.
func (d drawing) drawnSinceMade() int {
	at := d.madeAt()
	if at < 0 {
		return -1
	}
	since, n := d[at].last(), 0
	for _, l := range d {
		n += l.drawnSince(since)
	}
	return n
}

// A token cut short, or wrapped to the next row, is shaped like one too, and a
// redraw in place can leave old characters below. So it's whole only once the line
// below is drawn after it. final says setup-token has drawn all it will.
func (d drawing) token(final bool) (tokens.Token, bool) {
	at := d.madeAt()
	if at < 0 {
		return tokens.Token{}, false
	}
	for i := at + 1; i < len(d); i++ {
		text := strings.TrimSpace(d[i].text())
		if !claude.IsSetupToken(text) {
			continue
		}
		if !d.endsAt(i, final) {
			return tokens.Token{}, false
		}
		token, err := tokens.Parse(text)
		return token, err == nil
	}
	return tokens.Token{}, false
}

// A renderer that writes only changed characters leaves some of the line below
// older than the token, but writes that row only after the token's.
func (d drawing) endsAt(at int, final bool) bool {
	for _, l := range d[at+1:] {
		text := strings.TrimSpace(l.text())
		switch {
		case text == "":
		case strings.HasPrefix(text, claude.SetupTokenBelow):
			return final || l.last() > d[at].last()
		default:
			return (final || l.first() > d[at].last()) && !claude.IsSetupTokenPart(text)
		}
	}
	return final
}

func (d drawing) failed() bool {
	return slices.ContainsFunc(d, func(l line) bool { return strings.Contains(l.text(), claude.SetupTokenRetry) })
}
