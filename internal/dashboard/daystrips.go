package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	swatchCells    = 2
	weekCells      = 7*swatchCells + 1
	daysCountGap   = 2
	daysCountCells = 4
)

const stripStride = 2

const (
	byModelSays    = "every account, weighed at API prices, on one scale"
	daysShadesNote = "each shade a quarter of the active days"
	daysLimitNote  = "a day it hit a 5-hour limit"
	daysToComeNote = "days to come"
	toCome         = "··"
	limitMark      = "▪"
)

// designedCountWords is words no strip says any more. The signed-off design sized
// the count's column by them: by ofUse alone, the narrow form's shares move 7
// cells right.
const (
	ofUse              = " of use"
	designedCountWords = " 5-hour limits"
)

func (f Frame) familyStrips(c *canvas, l daysLayout) {
	for i, s := range l.page.ByModel {
		hue := familyHue(s.Of)
		named := familyDot(s.Of, secondaryInk)
		f.daysStrip(c, l, l.familyRow(i), func(room int) line { return named.fit(room) }, shareOfUse(s), func(level int) ink { return stepInk(hue, level) }, s.Days)
	}
}

type daysLayout struct {
	page    views.DaysPage
	narrow  bool
	top     int
	row     daysRow
	first   int
	strips  int
	keyRow  int
	keyRows int
}

type daysRow struct {
	labels flex.Span
	name   flex.Span
	weeks  []flex.Span
	count  flex.Span
}

func (f Frame) daysWideFits(p views.DaysPage, key line) bool {
	keyed := key.width()
	_, strips := flex.Lay(f.edge(), daysParts(p, false)...)
	_, held := flex.Lay(f.edge(), flex.Part{Least: keyed, Natural: keyed})
	return strips && held
}

func (f Frame) daysStripped(p views.DaysPage, top int, narrow bool, strips int) daysLayout {
	l := daysLayout{page: p, narrow: narrow, top: top, row: f.daysRowOf(p, narrow), strips: strips}
	l.first = max(len(p.Weeks)-len(l.row.weeks), 0) * 7
	return l
}

// The narrow form lays a cell more, as nothing follows the blank after the last
// week's days.
func (f Frame) daysRowOf(p views.DaysPage, narrow bool) daysRow {
	if narrow {
		spans, fits := flex.Lay(f.edge()+1, daysParts(p, true)...)
		weeks := spansShown(spans, fits)
		name, count := f.narrowNamed(weeks)
		return daysRow{name: name, weeks: weeks, count: count}
	}
	spans, fits := flex.Lay(f.edge(), daysParts(p, false)...)
	last := len(spans) - 1
	return daysRow{
		labels: spans[0], name: flex.Span{Size: spans[0].Size - nameGap},
		weeks: spansShown(spans[1:last], fits), count: spans[last],
	}
}

func spansShown(spans []flex.Span, fit bool) []flex.Span {
	if !fit {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(spans), func(s flex.Span) bool { return s.Left })
}

func (f Frame) narrowNamed(weeks []flex.Span) (name, count flex.Span) {
	end := 0
	if len(weeks) > 0 {
		last := weeks[len(weeks)-1]
		end = last.At + last.Size - 1
	}
	counted := daysCount()
	counted.Gap = 1
	parts := []flex.Part{{Least: narrowNameLeast, Natural: narrowNameLeast, Grows: true}, counted}
	s, fits := flex.Lay(end, parts...)
	if !fits {
		s, _ = flex.Lay(f.edge(), parts...)
	}
	s[0].Size = min(s[0].Size, max(f.edge(), 0))
	return s[0], s[1]
}

const narrowNameLeast = 2

func daysParts(p views.DaysPage, narrow bool) []flex.Part {
	weeks := make([]flex.Part, len(p.Weeks))
	for i := range weeks {
		weeks[i] = flex.Part{Least: weekCells, Natural: weekCells}
		if i < len(weeks)-1 {
			weeks[i].Leaves = i + 1
		}
	}
	if narrow {
		return weeks
	}
	count := daysCount()
	count.Gap = daysCountGap
	return slices.Concat([]flex.Part{daysLabels(p, len(weeks))}, weeks, []flex.Part{count})
}

func daysCount() flex.Part {
	cells := daysCountCells + max(ansi.StringWidth(ofUse), ansi.StringWidth(designedCountWords))
	return flex.Part{Least: cells, Natural: cells}
}

func daysLabels(p views.DaysPage, weeks int) flex.Part {
	var names []columnName
	for _, s := range p.ByModel {
		names = append(names, columnName{label: familyDot(s.Of, secondaryInk).width()})
	}
	labels := namesColumn(nameGap, names...)
	labels.Narrows = weeks
	return labels
}

func (l daysLayout) named(y int) []headed {
	if !l.narrow {
		return nil
	}
	return []headed{{at: y, first: y + 1}}
}

func (l daysLayout) familyRow(i int) int {
	return l.top + l.strips + stripStride*i
}

func (f Frame) daysWeeks(c *canvas, l daysLayout) {
	weeks := l.page.Weeks[l.first/7:]
	for i, week := range weeks {
		at, this := l.row.weeks[i], i == len(weeks)-1
		c.line(at.At, l.top, fitParts(at.Size-1, figurePart(weekHead(week, this), Number{})))
		if day, ok := dayfile.Civil(week); ok && this {
			initials(c, day, at.At, l.top+1)
		}
	}
}

func initials(c *canvas, from time.Time, x, y int) {
	for d := range 7 {
		c.text(x+d*swatchCells, y, prose.WeekdayInitial(from.AddDate(0, 0, d).Weekday()), faintInk)
	}
}

func (f Frame) daysStrip(c *canvas, l daysLayout, y int, name func(room int) line, count []part, shade func(level int) ink, days []views.StripDay) {
	strip := l.stripRow(y)
	c.line(0, y, name(l.row.name.Size))
	at := l.row.count.At + daysCountCells - partsWidth(count[:1])
	c.line(at, y, fitParts(f.edge()-at, count...))
	coming := len(days) - l.page.ToCome
	for i := l.first; i < min(len(days), l.first+7*len(l.row.weeks)); i++ {
		x := l.dayAt(i)
		if i >= coming {
			c.text(x, strip, toCome, faintInk)
			continue
		}
		c.line(x, strip, f.swatch(shade(days[i].Level), days[i].Level, days[i].Limit))
	}
}

func (l daysLayout) stripRow(y int) int {
	if l.narrow {
		return y + 1
	}
	return y
}

func (l daysLayout) dayAt(i int) int {
	shown := i - l.first
	return l.row.weeks[shown/7].At + shown%7*swatchCells
}

func (f Frame) swatch(k ink, level int, limited bool) line {
	return f.daySwatch(k, level, limited, swatchCells)
}

func (f Frame) daySwatch(k ink, level int, limited bool, cells int) line {
	glyph, drawn := " ", ink{on: k.hue()}
	if !f.Look.blends() {
		glyph, drawn = shadeGlyph(level), k
	}
	if !limited {
		return line{{strings.Repeat(glyph, cells), drawn}}
	}
	before := (cells - 1) / 2
	marked := line{{limitMark, ink{token: theme.StateDestructive, on: drawn.on}}}
	if after := cells - 1 - before; after > 0 {
		marked = append(marked, span{strings.Repeat(glyph, after), drawn})
	}
	if before == 0 {
		return marked
	}
	return append(line{{strings.Repeat(glyph, before), drawn}}, marked...)
}

func shareOfUse(s views.DaysStrip) []part {
	return []part{figurePart(shareSaid(s.Share, strongInk), Number{Kind: NumberShareOfUse, Of: s.Of}), wordsIn(ofUse, dimInk)}
}

func (f Frame) daysShades() line {
	shades := line{{"less ", dimInk}}
	for level := range shadeLevels {
		if level > 0 {
			shades = append(shades, span{" ", ink{}})
		}
		shades = append(shades, f.swatch(dayInk(level), level, false)...)
	}
	return append(shades, span{" more", dimInk})
}

func (f Frame) daysShadesSaid() line {
	return append(f.daysShades(), span{"  " + daysShadesNote, faintInk})
}

func daysToCome() line {
	return line{{toCome, faintInk}, {" " + daysToComeNote, dimInk}}
}
