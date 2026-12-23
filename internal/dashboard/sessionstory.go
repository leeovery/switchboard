package dashboard

import (
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// At most: sessionLayout gives the last row back if the page runs short.
const storyColumnRows = 5

const storyLit = 0.05

const (
	moveMarker   = "┊"
	foldDrawn    = "╱ ╱"
	stretchStart = "├"
	stretchEnd   = "┤"
)

const (
	storyHeading = "STORY"
	storySays    = "requests a minute"
)

const storyRuleShort = 2

const moveLabelGap = 2

// In cells, the time and marker among them.
const leastLabel = 12

func (f Frame) sessionStory(c *canvas, m status.Moment, l sessionLayout, story views.Story, chosen views.Turn) {
	switch {
	case l.chrome || l.storyLeft:
		return
	case l.wide && !l.story:
		f.storyHeading(c, l.storyAt, f.noRoom())
	case l.wide:
		f.storyHeading(c, l.storyAt, line{{storySays, faintInk}})
		f.drawStory(c, m, bounds{y: l.storyAt + 1, width: f.Width, rows: l.body}, story, chosen)
	case l.story:
		f.drawStory(c, m, bounds{y: l.storyAt, width: f.Width, rows: l.body}, story, chosen)
	}
}

func (f Frame) storyHeading(c *canvas, y int, says line) {
	x := c.line(0, y, line{{storyHeading, headingInk}})
	x = c.line(x+headingGap, y, says)
	c.text(x+1, y, rule(f.Width-storyRuleShort-x-1), borderInk)
}

func (f Frame) drawStory(c *canvas, m status.Moment, at bounds, story views.Story, chosen views.Turn) {
	cols := story.Columns(f.Width)
	if len(cols.Rates) == 0 {
		return
	}
	d := storyDrawn{StoryColumns: cols, end: story.End, label: at.y, in: bounds{y: at.y + 1, width: at.width, rows: at.rows}, m: m}
	d.eighths = f.storyEighths(c, d)
	f.storyColumns(c, d, d.lit(chosen))
	d.folds(c)
	d.markers(c)
	for _, l := range d.labels(f.Width) {
		c.line(l.x, d.label, l.said)
	}
	d.ribbon(c)
	d.axis(c)
}

type storyDrawn struct {
	views.StoryColumns
	end     time.Time
	label   int
	in      bounds
	eighths []int
	m       status.Moment
}

func (f Frame) storyEighths(c *canvas, d storyDrawn) []int {
	scale := f.traceScale([]tracing{{on: c, cells: d.Rates, at: d.in}})
	eighths := make([]int, len(d.Rates))
	for i, v := range d.Rates {
		eighths[i] = traceEighths(v, scale, d.in.rows)
	}
	return eighths
}

func (d storyDrawn) lit(chosen views.Turn) func(column int) bool {
	if chosen.Turn == 0 {
		return func(int) bool { return false }
	}
	first, last := d.At(chosen.Started), len(d.Rates)-1
	if !chosen.Ended.IsZero() {
		last = d.At(chosen.Ended)
	}
	return func(column int) bool { return column >= first && column <= last }
}

func (f Frame) storyColumns(c *canvas, d storyDrawn, lit func(column int) bool) {
	fill, lane := traceInks(false)
	shining := ink{token: theme.AccentKey, fade: storyLit}
	for i, eighths := range d.eighths {
		if d.foldsMiddle(i) {
			continue
		}
		k := fill
		if lit(i) {
			k = shining
		}
		f.paintColumn(c, i, d.in, eighths, k, lane)
	}
}

func (d storyDrawn) foldsMiddle(column int) bool {
	return d.Folded(column) && d.Folded(column-1) && d.Folded(column+1)
}

func (d storyDrawn) folds(c *canvas) {
	for _, first := range d.Folds {
		for y := d.in.y; y < d.in.y+d.in.rows; y++ {
			c.text(first+1, y, foldDrawn, faintInk)
		}
	}
}

func (d storyDrawn) markers(c *canvas) {
	floor := d.in.y + d.in.rows - 1
	for _, m := range d.Moves {
		c.text(m.Column, d.label, moveMarker, warningInk)
		filled := (d.eighths[m.Column] + 7) / 8
		for y := d.label + 1; y <= floor-filled; y++ {
			c.text(m.Column, y, moveMarker, warningInk)
		}
	}
}

type moveLabel struct {
	x    int
	said line
}

func (d storyDrawn) labels(width int) []moveLabel {
	var labels []moveLabel
	limit := width
	for _, m := range slices.Backward(d.Moves) {
		if m.Column >= limit {
			continue
		}
		l, ok := d.labelOf(m, limit)
		if !ok {
			limit = m.Column - moveLabelGap
			continue
		}
		labels, limit = append(labels, l), l.x-moveLabelGap
	}
	return labels
}

func (d storyDrawn) labelOf(m views.StoryMove, limit int) (moveLabel, bool) {
	at := prose.TimeOfDay(d.end, m.At)
	rest := moveLabelGap + ansi.StringWidth(at) + 1 + ansi.StringWidth(moveMarker)
	left, right := m.Column+1-rest, limit-m.Column-rest
	for _, form := range []views.MoveForm{views.MoveWide, views.MoveShort} {
		words := d.said(m.Said(form), form)
		switch {
		case words.width() <= left:
			return moveLabelAt(m.Column, words, at, true), true
		case words.width() <= right:
			return moveLabelAt(m.Column, words, at, false), true
		}
	}
	if max(left, right)+rest < leastLabel {
		return moveLabel{}, false
	}
	names := moveNames(d.named(m.From), d.named(m.To), max(left, right), secondaryInk)
	return moveLabelAt(m.Column, names, at, left >= right), true
}

func moveLabelAt(column int, words line, at string, left bool) moveLabel {
	if !left {
		return moveLabel{x: column, said: slices.Concat(line{{moveMarker + " " + at, warningInk}, spaces(moveLabelGap)}, words)}
	}
	said := slices.Concat(words, line{spaces(moveLabelGap), {at + " " + moveMarker, warningInk}})
	return moveLabel{x: column + 1 - said.width(), said: said}
}

func (d storyDrawn) said(words status.Words, form views.MoveForm) line {
	figure := alertInk
	if form == views.MoveShort {
		figure = warningInk
	}
	l := make(line, len(words))
	for i, p := range words {
		l[i] = span{p.Text, mutedInk}
		switch p.Kind {
		case status.PartAccount:
			l[i] = span{d.named(p.Text), secondaryInk}
		case status.PartFigure:
			l[i].ink = figure
		}
	}
	return l
}

// Cut as a move's label cuts it, so the ribbon and the label agree.
func (d storyDrawn) named(id string) string {
	return asLabelled(named(d.m, id))
}

func (d storyDrawn) ribbon(c *canvas) {
	y := d.in.y + d.in.rows
	for _, s := range d.Stretches {
		inside, name := s.Last-s.First-1, " "+d.named(s.Account)+" "
		cells := ansi.StringWidth(name)
		if cells > inside {
			c.text(s.First, y, stretchStart+rule(inside)+stretchEnd, faintInk)
			continue
		}
		before := (inside - cells + 1) / 2
		c.line(s.First, y, line{{stretchStart + rule(before), faintInk}, {name, secondaryInk},
			{rule(inside-before-cells) + stretchEnd, faintInk}})
	}
}

func (d storyDrawn) axis(c *canvas) {
	y := d.in.y + d.in.rows + 1
	for _, a := range d.Axis {
		k := faintInk
		if a.End {
			k = dimInk
		}
		c.text(a.Column, y, a.Text, k)
	}
}
