package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type latelyPlace int

const (
	comingAlone latelyPlace = iota
	latelyStacked
	latelySideBySide
)

const latelyLeastLines = 2

const agoGap = 2

func runwayLatelyLeast() int {
	return prose.BefellWidth() + len(afterTime) + nameLeast() + len(" "+views.OpenAgain) + agoGap + len(prose.AgoWidest())
}

func latelyColumn() flex.Part {
	least := runwayLatelyLeast()
	return flex.Part{Least: least, Natural: least, Grows: true}
}

func (f Frame) latelyPlaceOf() latelyPlace {
	lately := latelyColumn()
	_, comingBeside := flex.Lay(comingWidth(f.Width), comingColumn)
	_, latelyBeside := flex.Lay(f.Width-latelyAt(f.Width), lately)
	_, latelyUnder := flex.Lay(f.Width, lately)
	switch {
	case comingBeside && latelyBeside:
		return latelySideBySide
	case latelyUnder:
		return latelyStacked
	}
	return comingAlone
}

func (f Frame) runwayColumns(fit runwayFit) (coming []flex.Span, lately flex.Span) {
	switch fit.place {
	case latelySideBySide:
		width := comingWidth(f.Width)
		return []flex.Span{{At: f.Width - width, Size: width}}, flex.Span{Size: f.Width - latelyAt(f.Width)}
	case latelyStacked:
		return f.comingColumns(), flex.Span{Size: f.Width}
	}
	return f.comingColumns(), flex.Span{}
}

func (f Frame) latelyShown(fit runwayFit) []views.Sentence {
	return f.Runway.Lately[:min(max(fit.latelyLines, 0), len(f.Runway.Lately))]
}

func (f Frame) runwayLately(c *canvas, laid runwayLaid) {
	fit, column := laid.fit, laid.lately
	if !fit.draws(fit.lately) {
		return
	}
	c.line(column.At, fit.lately, line{{SectionLately.heading(), headingInk}})
	if fit.latelyLines == 0 {
		return
	}
	m, sentences := laid.m, f.latelyShown(fit)
	if len(sentences) == 0 {
		f.quietly(c, m, column.At, fit.lately+1, column.At+column.Size)
		return
	}
	for i, l := range runwayLatelyLines(m, sentences, column.Size) {
		c.line(column.At, fit.lately+1+i, l)
	}
}

type latelyParts struct {
	full, short, ago line
}

func runwayLatelyParts(m status.Moment, sentences []views.Sentence) []latelyParts {
	names, column := namesOf(m), 0
	for _, s := range sentences {
		column = max(column, len(prose.Befell(m.Now, s.At)))
	}
	parts := make([]latelyParts, len(sentences))
	for i, s := range sentences {
		lead := line{{padded(prose.Befell(m.Now, s.At), column) + afterTime, secondaryInk}}
		led := func(said views.Said) line { return slices.Concat(lead, saidLine(m, names, said)) }
		parts[i] = latelyParts{full: led(s.Full), short: led(s.Short), ago: line{{prose.Ago(m.Now, s.At), dimInk}}}
	}
	return parts
}

func runwayLatelyLines(m status.Moment, sentences []views.Sentence, cells int) []line {
	parts := runwayLatelyParts(m, sentences)
	lines := make([]line, len(parts))
	for i, l := range parts {
		words := firstFit(cells-l.ago.width()-agoGap, l.full, l.short)
		lines[i] = slices.Concat(words, line{spaces(cells - words.width() - l.ago.width())}, l.ago)
	}
	return lines
}
