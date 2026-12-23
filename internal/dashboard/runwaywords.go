package dashboard

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const phraseGap = 2

type placed struct {
	x    int
	said line
}

// phrase's col counts from the lanes' first column, and is where it ends if
// ends is set. at is zero where not known.
type phrase struct {
	parts []line
	col   int
	ends  bool
	at    time.Time
}

type laneView struct {
	timeline views.Timeline
}

func (r RunwayShown) view() laneView {
	return laneView{timeline: r.Timeline}
}

func (f Frame) runwayWords(c *canvas, laid runwayLaid) {
	v := f.Runway.view()
	for _, ln := range laid.lanes {
		from := f.wordsFrom(ln)
		words := v.wordsUnder(ln, laid.m.Now, from)
		for _, w := range words {
			c.line(laid.x+w.x, ln.row+1, w.said)
		}
		if said, ok := newSaid(ln, laid.m.Now, from, words); ok {
			c.line(laid.x+said.x, ln.row+1, said.said)
		}
		if fade, ok := f.wordsCue(ln.reaching(), v.timeline.NowColumn()); ok && len(words) > 0 {
			first, last := words[0], words[len(words)-1]
			cue(c, f.Look, laid.x+first.x, ln.row+1, last.x+last.said.width()-first.x, fade)
		}
	}
}

func newSaid(ln laidLane, now time.Time, from int, words []placed) (placed, bool) {
	if ln.New.Columns == 0 {
		return placed{}, false
	}
	end := ln.New.Columns
	if len(words) > 0 {
		end = min(end, words[0].x-phraseGap)
	}
	parts := []line{{{newMeans, mutedInk}}, {{" since " + prose.Dated(now, ln.New.Since), mutedInk}}}
	said := wholeParts(parts, end-from)
	if said == nil {
		return placed{}, false
	}
	return placed{x: from, said: said}, true
}

func (f Frame) wordsFrom(ln laidLane) int {
	if !f.Runway.Collapsed {
		return 0
	}
	return line{ln.collapsedUse()}.width() + phraseGap
}

func (v laneView) wordsUnder(ln laidLane, now time.Time, from int) []placed {
	cols := v.timeline.Columns
	says := v.said(ln, now)
	if words := placeAlong(cols, from, says.phrases...); words != nil {
		return words
	}
	return placeAlong(cols, from, says.instead...)
}

type laneSays struct {
	phrases, instead []phrase
}

func (v laneView) said(ln laidLane, now time.Time) laneSays {
	tl := v.timeline
	_, _, named := tl.Named()
	switch {
	case ln.Use.Unread && ln.account.Error != "" && tl.NowColumn() >= 0:
		return laneSays{phrases: []phrase{{parts: []line{{{unreadable(ln.account.Routing), dimInk}}}}}}
	case named && tl.Now.IsZero() && !slices.ContainsFunc(ln.Cells, func(c views.Cell) bool { return c != views.CellUnknown }):
		return laneSays{phrases: []phrase{{parts: []line{{{"nothing read that " + runwayWeek, faintInk}}}}}}
	}
	says := laneSays{phrases: v.phrasesOf(ln, now)}
	if ln.Room {
		from := tl.NowColumn() + 1
		if named {
			from = 0
		}
		says.instead = []phrase{{parts: []line{{{"room all " + runwayWeek, dimInk}}}, col: from}}
	}
	return says
}

func unreadable(r status.Routing) string {
	if len(r.Clauses) == 0 {
		return r.Says
	}
	return r.Says + ": " + strings.Join(r.Clauses, " · ")
}

func (ln laidLane) reaching() laidLane {
	ln.Stretches = slices.Concat(ln.Stretches, ln.Beyond)
	return ln
}

func (v laneView) phrasesOf(ln laidLane, against time.Time) []phrase {
	var phrases []phrase
	for _, s := range ln.reaching().Stretches {
		if !s.Over {
			phrases = append(phrases, v.stretchPhrase(s, ln.account, against))
		}
	}
	for _, r := range ln.Resets {
		if !r.Back {
			phrases = append(phrases, phrase{parts: []line{{{"resets " + prose.Dated(against, r.At), mutedInk}}}, col: r.Column, ends: true, at: r.At})
		}
	}
	slices.SortStableFunc(phrases, func(a, b phrase) int { return cmp.Compare(a.col, b.col) })
	return phrases
}

func (v laneView) stretchPhrase(s views.LaneStretch, a status.AccountNow, against time.Time) phrase {
	return phrase{parts: v.stretchParts(s, a, against), col: s.Column, at: s.Start}
}

func (v laneView) stretchParts(s views.LaneStretch, a status.AccountNow, against time.Time) []line {
	head, k, resets := headOf(s, a, v.timeline, against)
	parts := []line{{{head, k}}}
	ends, lifts := s.Ends()
	if ends.IsZero() {
		return parts
	}
	said := "back "
	switch {
	case lifts:
		said = "lifts "
	case resets && s.AsItResets:
		said = "resets "
	}
	return append(parts, line{{prose.Separator + said + prose.Dated(against, ends), mutedInk}})
}

func headOf(s views.LaneStretch, a status.AccountNow, tl views.Timeline, against time.Time) (string, ink, bool) {
	when := ""
	if !s.Start.IsZero() {
		when = " " + prose.Dated(against, s.Start)
	}
	if s.Projected {
		when = " ~" + prose.RunOut(tl.Now, s.Start)
	}
	switch {
	case s.Cell == views.CellCapped && s.Projected:
		return "caps" + when, alertInk, true
	case s.Cell == views.CellCapped:
		return "capped" + when, alertInk, true
	case s.Cell == views.CellLimited && s.Projected:
		return "out" + when, alertInk, true
	case s.Cell == views.CellLimited:
		return "out" + when, exhaustedInk, false
	case s.Cell == views.CellRefused:
		return "token refused" + refusedWith(s, a, tl.NowColumn()) + when, exhaustedInk, false
	}
	return prose.Tokenless(a.TokenForeign), exhaustedInk, false
}

// The moment keeps the status of the refusal holding now only, so a refusal
// gone is said without one.
func refusedWith(s views.LaneStretch, a status.AccountNow, now int) string {
	if !a.TokenRefused || a.Refusal.Status == 0 || now < 0 || s.Last < now {
		return ""
	}
	return " (" + strconv.Itoa(a.Refusal.Status) + ")"
}

func placeAlong(cols, from int, phrases ...phrase) []placed {
	var words []placed
	next := from
	for _, p := range phrases {
		said := slices.Concat(p.parts...)
		start := max(next, min(p.col, cols-said.width()))
		if p.ends {
			if start = p.col - said.width() + 1; start < next {
				continue
			}
		} else if said = wholeParts(p.parts, cols-start); said == nil {
			break
		}
		words = append(words, placed{x: start, said: said})
		next = start + said.width() + phraseGap
	}
	return words
}

func wholeParts(parts []line, cells int) line {
	var l line
	for _, p := range parts {
		if l.width()+p.width() > cells {
			break
		}
		l = append(l, p...)
	}
	return l
}

func (f Frame) wordsCue(ln laidLane, now int) (float64, bool) {
	fade, cued := 1.0, false
	if c, ok := f.Changed[ln.ID]; ok && ln.heldAt(now) {
		fade, cued = c, true
	}
	if !slices.ContainsFunc(ln.Stretches, func(s views.LaneStretch) bool { return s.Projected }) {
		return fade, cued
	}
	for _, w := range ln.account.Windows {
		if c, ok := f.TurnedOut[Ref{Account: ln.ID, Window: w.Key}]; ok && w.Shared {
			fade, cued = min(fade, c), true
		}
	}
	return fade, cued
}

func (ln laidLane) heldAt(col int) bool {
	if col < 0 || col >= len(ln.Cells) {
		return false
	}
	return slices.Contains([]views.Cell{views.CellCapped, views.CellLimited, views.CellRefused}, ln.Cells[col])
}
