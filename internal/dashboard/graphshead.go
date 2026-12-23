package dashboard

import (
	"cmp"
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type WindowLanes struct {
	Window   views.RunwayWindow
	Timeline views.Timeline
	Lanes    *views.Lanes
}

func (w WindowLanes) view() laneView {
	return laneView{timeline: w.Timeline}
}

const (
	headWordsTurn = iota + 1
	headLabelTurn
	headWordsLeave
)

// row is the words' row, 0 the label's or 1 under it.
type cardHead struct {
	label line
	words placed
	row   int
	cue   float64
	cued  bool
}

func (f Frame) cardHeadOf(v laneView, ln laidLane, width int, beside bool, now time.Time) cardHead {
	words := v.cardWords(ln, now)
	h := cardHead{label: ln.name.within(width), words: placed{said: partsIn(words, width)}, row: 1}
	if beside && len(words) > 0 {
		label := ln.name.alone()
		label.Narrows = headLabelTurn
		said := slices.Concat(words...)
		spans, _ := flex.Lay(width, label, flex.Part{Least: words[0].width(), Natural: said.width(), Narrows: headWordsTurn, Leaves: headWordsLeave})
		said = wholeParts(words, spans[1].Size)
		if len(said) > 0 {
			h.label = ln.name.fitted(min(spans[0].Size, width))
		}
		h.words, h.row = placed{x: width - said.width(), said: said}, 0
	}
	h.cue, h.cued = f.wordsCue(ln.reaching(), v.timeline.NowColumn())
	return h
}

// No cells are kept for a ▲ it hasn't, as a card stands alone. Runway's column
// keeps them so its lanes hold still as ▲ moves.
func (n accountName) alone() flex.Part {
	return namesColumn(nameGap, columnName{label: ansi.StringWidth(n.label), beside: n.besideCells()})
}

func (n accountName) within(cells int) line {
	return n.labelIn(cells - n.besideCells())
}

func partsIn(parts []line, cells int) line {
	if said := wholeParts(parts, cells); said != nil || len(parts) == 0 {
		return said
	}
	return parts[0].fit(cells)
}

func (h cardHead) draw(c *canvas, look Look, x, y int) {
	c.line(x, y, h.label)
	said := h.words.said
	c.line(x+h.words.x, y+h.row, said)
	if h.cued && said.width() > 0 {
		cue(c, look, x+h.words.x, y+h.row, said.width(), h.cue)
	}
}

func (v laneView) cardWords(ln laidLane, now time.Time) []line {
	out := ln.account.OutOfPool
	var phrases [][]line
	if ln.Use.Read {
		phrases = append(phrases, []line{ln.roomLeft()})
	}
	for _, p := range v.cardPhrases(ln, now) {
		if out {
			p = fainted(p)
		}
		phrases = append(phrases, p)
	}
	separator := span{prose.Separator, mutedInk}
	if out {
		separator.ink = faintInk
	}
	var words []line
	for i, p := range phrases {
		if i > 0 {
			p = append([]line{append(line{separator}, p[0]...)}, p[1:]...)
		}
		words = append(words, p...)
	}
	return words
}

// Phrases sharing a column go in the order what each says of begins: placeAlong
// keeps both of two stretches there, so a card never says it has room all along
// where it runs out first.
func (v laneView) cardPhrases(ln laidLane, now time.Time) [][]line {
	says := v.said(ln, now)
	said := slices.SortedStableFunc(slices.Values(says.phrases), func(a, b phrase) int {
		return cmp.Or(cmp.Compare(a.col, b.col), a.at.Compare(b.at))
	})
	if len(said) == 0 {
		said = says.instead
	}
	var phrases [][]line
	if stale, ok := ln.staleSaid(now); ok {
		phrases = append(phrases, []line{stale})
	}
	for _, p := range said {
		phrases = append(phrases, p.parts)
	}
	if len(phrases) == 0 && !ln.Use.Read {
		phrases = append(phrases, []line{ln.useWords(runwayWeek, now).short})
	}
	return phrases
}

// A refused token the router refused too is left to its stretch, which says so.
func (ln laidLane) staleSaid(now time.Time) (line, bool) {
	u := ln.Use
	if !u.Stale || u.StaleCause == status.StaleRefused && ln.account.TokenRefused {
		return nil, false
	}
	return staleWords(u.StaleCause, u.ReadAt, now).full, true
}

func fainted(parts []line) []line {
	faint := make([]line, len(parts))
	for i, p := range parts {
		faint[i] = inFaint(p)
	}
	return faint
}

func (ln laidLane) roomLeft() line {
	u, out := ln.Use, ln.account.OutOfPool
	left := span{" left", mutedInk}
	if out {
		left.ink = faintInk
	}
	return line{roomFigure(Ref{Account: ln.ID, Window: u.Key}, u.Used, out, u.Stale), left}
}

func roomFigure(ref Ref, used float64, out, stale bool) span {
	return span{prose.PercentLeft(used), figureInk(used, out, stale)}.numbered(Number{Kind: NumberRoom, Account: ref.Account, Of: ref.Window})
}
