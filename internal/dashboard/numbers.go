package dashboard

import (
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/status"
)

type NumberKind int

const (
	NumberUsed NumberKind = iota + 1
	NumberAllowance
	NumberRoom
	NumberSessions
	NumberRate
	NumberStates
	// Figures of all accounts have kinds of their own: all accounts is never the pool.
	NumberAccountStates
	NumberAllUsed
	NumberAllRoom
	NumberRouted
	NumberYear
	NumberShareOfUse
	NumberTokens
	NumberTokensSplit
	NumberMoved
	// Of names the row and the figure, so a total never shares a number with the row of requests no
	// account answered, whose Account is "" too.
	NumberPeriod
	NumberPoints
)

// Account is "" for the pool's numbers and the router's own.
type Number struct {
	Kind    NumberKind
	Account string
	Of      string
}

func (k ink) numbered(n Number) ink {
	k.mark = unique.Make(mark{number: n})
	return k
}

func (k ink) unnumbered() ink {
	k.mark = unique.Handle[mark]{}
	return k
}

func (s span) numbered(n Number) span {
	s.ink = s.ink.numbered(n)
	return s
}

func (l line) numbered(n Number) line {
	numbered := make(line, len(l))
	for i, s := range l {
		numbered[i] = s.numbered(n)
	}
	return numbered
}

func (c cell) numbered() (Number, bool) {
	if c.mark == (unique.Handle[mark]{}) {
		return Number{}, false
	}
	n := c.mark.Value().number
	return n, n != Number{}
}

// StreamNumbered reports whether the page may draw a number the request stream changes. Only the
// Overview does, and not under a session's page.
func (f Frame) StreamNumbered() bool {
	return f.Shown() == Overview && (f.Sections.Has(SectionRouting) || f.Sections.Has(SectionSessions))
}

func (f Frame) Numbers(doc status.Document, now time.Time) map[Number]string {
	f = f.At(doc, now)
	return f.page(doc, now).numbers()
}

func (c *canvas) numbers() map[Number]string {
	drawn := make(map[Number]string)
	for _, row := range c.cells {
		for _, here := range row {
			if n, ok := here.numbered(); ok {
				drawn[n] += here.glyph
			}
		}
	}
	return drawn
}

func (c *canvas) brighten(brightened map[Number]float64, look Look) {
	if len(brightened) == 0 {
		return
	}
	for _, row := range c.cells {
		for x := range row {
			here := &row[x]
			n, ok := here.numbered()
			switch bright := brightened[n]; {
			case !ok || bright <= 0:
			case look.coloured:
				here.ink.glow = max(here.ink.glow, bright)
			default:
				here.ink.bold = true
			}
		}
	}
}
