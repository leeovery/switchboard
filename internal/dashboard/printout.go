package dashboard

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type By int

const (
	ByWindow By = iota
	ByAccount
)

const headerGap = 2

const readApart = 2

// The printout is printed once and never redrawn, so the header's form follows the status as read,
// its free text too.
func headerParts(full line) []flex.Part {
	badge := readLine(prose.DayWidest(), prose.TimeOfDayWidest()).width()
	return []flex.Part{{Least: badge, Natural: badge}, {Least: full.width(), Natural: full.width(), Gap: headerGap}}
}

func readLine(day, at string) line {
	return slices.Concat(pill, line{spaces(readApart), {day + strings.Repeat(" ", readApart) + at, titleInk}})
}

type Printout struct {
	Width int
	Look  Look
	By    By
	// In the order of care. None prints every one the moment lists.
	Windows []string
	// nil names a window by its label in the document.
	Name func(key string) string
}

func (p Printout) Draw(m status.Moment) []string {
	c := growing(p.Width)
	y := p.header(c, m) + 2
	block := newUsageBlock(m, p.Width, p.Look, p.By, usageWindows(p.windows(m), p.namer(m)))
	block.key(c, block.draw(c, y)+1)
	p.tokens(c, m, block, c.height()+1)
	return c.rows(p.Look)
}

func (p Printout) tokens(c *canvas, m status.Moment, block usageBlock, y int) {
	for i, a := range m.Accounts {
		note, noted := views.TokenNoteOf(a)
		if !noted {
			continue
		}
		at := c.line(block.nameAt(), y, block.rows[i].standalone) + nameGap
		for _, l := range tokenNoteLines(note, noted, p.Width-at) {
			c.line(at, y, l)
			y++
		}
	}
}

func (p Printout) windows(m status.Moment) []string {
	if len(p.Windows) > 0 {
		return p.Windows
	}
	return m.Listed()
}

func (p Printout) namer(m status.Moment) func(key string) string {
	if p.Name != nil {
		return p.Name
	}
	return labelsOf(m)
}

// header uses one line only where the status fits in full, so it never says less than on two.
func (p Printout) header(c *canvas, m status.Moment) int {
	at := prose.TimeOfDay(m.Now, m.ReadAt)
	gap, clock := line{spaces(readApart)}, line{{at, titleInk}}
	c.line(0, 0, firstFit(p.Width,
		readLine(prose.Day(m.ReadAt.In(m.Now.Location())), at),
		slices.Concat(pill, gap, clock),
		clock))
	s := newStatusLine(m)
	if full := s.forms()[0]; fitsBeside(p.Width, full) {
		c.right(p.Width, 0, full)
		return 0
	}
	c.line(0, 2, s.fit(p.Width))
	return 2
}

func fitsBeside(width int, full line) bool {
	_, fits := flex.Lay(width, headerParts(full)...)
	return fits
}
