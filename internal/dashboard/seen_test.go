package dashboard

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

type seen struct {
	glyph  rune
	fg, bg shade
	bold   bool
}

func (s seen) String() string {
	weight := ""
	if s.bold {
		weight = " bold"
	}
	return fmt.Sprintf("%q %s on %s%s", s.glyph, s.fg, s.bg, weight)
}

type shade struct {
	r, g, b uint8
	set     bool
}

func shadeOf(c color.Color) shade {
	if c == nil {
		return shade{}
	}
	r, g, b, _ := c.RGBA()
	return shade{r: uint8(r >> 8), g: uint8(g >> 8), b: uint8(b >> 8), set: true}
}

func (s shade) String() string {
	if !s.set {
		return "default"
	}
	return fmt.Sprintf("#%02X%02X%02X", s.r, s.g, s.b)
}

// The frames' generator rounds a half to even, and Go's mixing away from zero,
// so a channel may be one apart.
func (s shade) near(o shade) bool {
	apart := func(x, y uint8) bool { return max(x, y)-min(x, y) <= 1 }
	return s.set == o.set && apart(s.r, o.r) && apart(s.g, o.g) && apart(s.b, o.b)
}

func (s shade) or(o shade) shade {
	if s.set {
		return s
	}
	return o
}

func screenOf(t *testing.T, rows []string) [][]seen {
	t.Helper()
	cells := make([][]seen, len(rows))
	var pen seen
	for y, row := range rows {
		for i := 0; i < len(row); {
			r, size := utf8.DecodeRuneInString(row[i:])
			if r == '\x1b' {
				size = pen.apply(t, row[i:])
			} else {
				if w := ansi.StringWidth(string(r)); w != 1 {
					t.Fatalf("row %d: %q is %d cells wide, where a cell is one", y+1, r, w)
				}
				pen.glyph = r
				cells[y] = append(cells[y], pen)
			}
			i += size
		}
	}
	return cells
}

func (s *seen) apply(t *testing.T, sgr string) int {
	t.Helper()
	end := strings.IndexByte(sgr, 'm')
	if !strings.HasPrefix(sgr, "\x1b[") || end < 0 {
		t.Fatalf("escape %q isn't SGR", sgr[:min(len(sgr), 8)])
	}
	codes := strings.Split(sgr[2:end], ";")
	for i := 0; i < len(codes); i++ {
		switch codes[i] {
		case "", "0":
			*s = seen{}
		case "1":
			s.bold = true
		case "22":
			s.bold = false
		case "39":
			s.fg = shade{}
		case "49":
			s.bg = shade{}
		case "38", "48":
			if len(codes) < i+5 || codes[i+1] != "2" {
				t.Fatalf("SGR %q: its colour isn't 24-bit", sgr[:end+1])
			}
			c := shade{r: channel(t, codes[i+2]), g: channel(t, codes[i+3]), b: channel(t, codes[i+4]), set: true}
			if codes[i] == "38" {
				s.fg = c
			} else {
				s.bg = c
			}
			i += 4
		default:
			t.Fatalf("SGR %q: attribute %s isn't read", sgr[:end+1], codes[i])
		}
	}
	return end + 1
}

func channel(t *testing.T, code string) uint8 {
	t.Helper()
	n, err := strconv.ParseUint(code, 10, 8)
	if err != nil {
		t.Fatalf("channel %q: %v", code, err)
	}
	return uint8(n)
}

func seenAt(cells [][]seen, x, y int) seen {
	if y >= len(cells) || x >= len(cells[y]) {
		return seen{glyph: ' '}
	}
	return cells[y][x]
}
