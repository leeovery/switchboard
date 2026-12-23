package dashboard

import (
	"slices"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// Each figure's bounded parts get a row's width, so they're never cut. It's the
// same for every choice in the list, so nothing moves as the choice does.
func (f Frame) thisWeekCells(m status.Moment) int {
	figures, n := thisWeekFigures, len(f.Accounts.Accounts)
	if n > 1 {
		figures = max(figures, partsWidth(extraShort(status.AllExtra{State: status.ExtraOn, On: n - 1, Of: n}, secondaryInk)))
	}
	short := shortWindows(f.windowNamer(m))
	for _, key := range f.limitedWindows(m) {
		hit := views.LimitsHit(map[string]int{key: views.LimitsHitMost(key)}, short)
		figures = max(figures, partsWidth([]part{figureIn(hit[0], errorInk)}))
	}
	return thisWeekLabels + figures
}

func (f Frame) limitedWindows(m status.Moment) []string {
	keys := m.Reported()
	if page := f.Accounts.Page; page != nil {
		keys = append(keys, page.LimitedWindows()...)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

type thisWeekSaid struct {
	label string
	parts []partForms
	apart part
}

func figure(label string, said []part) thisWeekSaid {
	return thisWeekSaid{label: label, parts: []partForms{{said}}}
}

func (s thisWeekSaid) rows(cells int) [][]part {
	var rows [][]part
	for i, forms := range s.parts {
		if i > 0 {
			last := len(rows) - 1
			if with := slices.Concat(rows[last], []part{s.apart}, forms[0]); partsWidth(with) <= cells {
				rows[last] = with
				continue
			}
		}
		rows = append(rows, forms.fitting(cells))
	}
	return rows
}

func (d detailDrawn) thisWeekSaid() []thisWeekSaid {
	totals, page := d.row.Totals, *d.page
	limits, worth := d.limitsSaid(), d.worthSaid()
	if !page.Recorded {
		limits, worth = figure("limits", noneOf(noFigure.text, secondaryInk)), figure("worth", noneOf(noFigure.text, secondaryInk))
	}
	return []thisWeekSaid{
		figure("requests", periodParts(page, []part{figureIn(prose.Grouped(totals.Requests), secondaryInk)}, secondaryInk)),
		limits,
		figure("plan", planNamed(d.row, secondaryInk)),
		worth,
		figure("extra use", extraShort(d.extra(), secondaryInk)),
	}
}

func (d detailDrawn) limitsSaid() thisWeekSaid {
	totals, name := d.row.Totals, d.f.windowNamer(d.m)
	if totals.All || totals.LimitCount() == 0 {
		return figure("limits", limitsParts(totals, name, secondaryInk))
	}
	full, short := totals.LimitsHit(name), totals.LimitsHit(shortWindows(name))
	said := thisWeekSaid{label: "limits", apart: wordsIn(accountsApart, faintInk)}
	for i := range full {
		said.parts = append(said.parts, partForms{{figureIn(full[i], errorInk)}, {figureIn(short[i], errorInk)}})
	}
	return said
}

func (d detailDrawn) worthSaid() thisWeekSaid {
	worth := worthParts(d.row, secondaryInk)
	if d.row.Plan.Ratio == nil {
		return figure("worth", worth)
	}
	said := thisWeekSaid{
		label: "worth", apart: wordsIn(accountsApart, dimInk),
		parts: []partForms{{slices.Concat(worth, []part{wordsIn("  ", secondaryInk)}, againstShort(d.row))}},
	}
	if known := d.row.Plan.Plans; known.Said() != "" {
		said.parts = append(said.parts, partForms{
			{wordsIn(known.Said(), dimInk)}, {wordsIn(known.SaidShort(), dimInk)}, {wordsIn(known.SaidCompact(), dimInk)},
		})
	}
	return said
}

func (d detailDrawn) thisWeekRows() int {
	if d.page == nil {
		return thisWeekLeastRows
	}
	rows, cells := 0, d.thisWeekFigureCells()
	for _, item := range d.thisWeekSaid() {
		rows += len(item.rows(cells))
	}
	return rows
}

func (d detailDrawn) thisWeekFigureCells() int {
	return d.l.edge() - d.l.thisWeekAt() - thisWeekLabels
}

func (d detailDrawn) thisWeekTitleAt() int {
	return min(d.l.thisWeekAt(), d.l.edge()-ansi.StringWidth(d.f.Dial.Title()))
}

func (d detailDrawn) thisWeek(c *canvas, y int) {
	x, cells := d.l.thisWeekAt(), d.thisWeekFigureCells()
	c.line(d.thisWeekTitleAt(), y, line{{d.f.Dial.Title(), headingInk}})
	for _, item := range d.thisWeekSaid() {
		for i, row := range item.rows(cells) {
			y++
			if i == 0 {
				c.line(x, y, line{{padded(item.label, thisWeekLabels), dimInk}})
			}
			c.line(x+thisWeekLabels, y, fitParts(cells, periodNumbered(row, d.id, item.label)...))
		}
	}
}
