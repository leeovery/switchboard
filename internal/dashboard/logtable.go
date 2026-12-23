package dashboard

import (
	"slices"
	"strconv"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

var (
	accountInk  = ink{token: theme.TextPrimary}
	countingInk = ink{token: theme.AccentKey}
	litInk      = hue{token: theme.BgSelection}
)

var rowPartInks = map[views.RowPartKind]ink{
	views.RowSaid: mutedInk, views.RowBetween: faintInk, views.RowNamed: secondaryInk, views.RowDoing: keyInk, views.RowCost: warningInk,
	views.RowAccount: secondaryInk,
}

type requestLines struct {
	table views.LogTable
	empty bool
}

func (r requestLines) len() int {
	if r.empty {
		return r.table.Len() + 1
	}
	return r.table.Len()
}

func (r requestLines) at(i int) logLine {
	if i == r.table.Len() {
		return logLine{key: LogKey{other: emptyKey}, empty: noRequestsToday}
	}
	l := r.table.Line(i)
	drawn := logLine{key: LogKey{request: l.Key()}, rule: l.Rule, oldest: l.Oldest}
	if l.IsRow() {
		drawn.row, drawn.at = &l.Row, l.Row.At
	}
	return drawn
}

func (p LogPage) requestsEmpty() bool {
	return p.today().Shown == 0
}

func (f Frame) log(c *canvas, doc status.Document, now time.Time, top int) {
	p := f.Log
	if !p.Read {
		return
	}
	m := f.Moment(doc, now)
	var draw func(c *canvas, y int, l logLine)
	if p.Shown == LogRequests {
		layout := f.requestsLayout(m)
		logHeads(c, top, layout, dimInk)
		draw = f.logRequest(m, now, layout)
	} else {
		columns := eventsLaid(f.Width, eventsAccountCells(m))
		eventsHeads(c, top, columns)
		draw = logEvent(m, now, columns)
	}
	lines, s := p.lines(), p.stand()
	first, last := p.window(lines, s, f.LogRows())
	lit, isLit := p.lit(lines, s)
	for i := first; i <= last; i++ {
		y := top + 1 + i - first
		f.logLine(c, y, lines.at(i), draw)
		if isLit && i == lit {
			c.surface(0, y, f.Width, litInk)
		}
	}
}

func (f Frame) logLine(c *canvas, y int, l logLine, draw func(c *canvas, y int, l logLine)) {
	room := f.Width - logLeft
	switch {
	case l.rule != nil:
		c.line(logLeft, y, logDayRule(*l.rule, room))
	case l.oldest != nil:
		c.line(logLeft, y, oldestDay(l.oldest.Keep, room))
	case l.empty != nil:
		c.line(logLeft, y, l.empty.fit(room))
	default:
		draw(c, y, l)
	}
}

func logHeads(c *canvas, y int, l logLayout, k ink) {
	for _, p := range l.places {
		head := line{{p.column.Name(), k}}
		if p.aligned == alignRight {
			c.right(p.x+p.width, y, head)
			continue
		}
		c.line(p.x, y, head)
	}
}

func (f Frame) requestsLayout(m status.Moment) logLayout {
	return logColumns(f.Width, f.Log.Columns, widestLabel(m))
}

func (f Frame) logRequest(m status.Moment, now time.Time, layout logLayout) func(c *canvas, y int, l logLine) {
	return func(c *canvas, y int, l logLine) {
		requestRow(c, y, l.row.Live(f.Log.Stream, now), layout, func(id string) string { return named(m, id) }, now)
	}
}

func requestRow(c *canvas, y int, r views.RequestRow, layout logLayout, name func(id string) string, now time.Time) {
	if len(layout.places) == 0 {
		return
	}
	if mark := rowMark(r); mark.text != "" {
		c.line(layout.places[0].x-logColumnGap, y, line{mark})
	}
	for _, p := range layout.places {
		said := requestCell(r, p.column, layout, name, now).fit(p.width)
		if p.column == LogStopped || p.column == LogRouting {
			said = rowWordsIn(requestWords(r, p.column, layout), name, p.width)
		}
		if p.aligned == alignRight {
			c.right(p.x+p.width, y, said)
			continue
		}
		c.line(p.x, y, said)
	}
}

var rowMarkInks = map[views.RowMark]ink{
	views.MarkAsking: keyInk, views.MarkAnswering: keyInk, views.MarkFailed: exhaustedInk, views.MarkMoved: keyInk,
	views.MarkNew: nameInk, views.MarkHidden: {token: theme.TextFaint, bold: true},
}

func rowMark(r views.RequestRow) span {
	return span{r.Mark.String(), rowMarkInks[r.Mark]}
}

func requestCell(r views.RequestRow, column LogColumn, layout logLayout, name func(id string) string, now time.Time) line {
	switch column {
	case LogAt:
		return line{{prose.ToTheSecond(now, r.At), mutedInk}}
	case LogSession:
		return sessionCell(r.Session, r.Dir, layout.named)
	case LogModel:
		return line{{modelNamed(r.Model), mutedInk}}
	case LogOn:
		return line{{name(r.Account), accountInk}}
	case LogStatus:
		return statusCell(r)
	case LogFirst:
		return seconds(r.First, mutedInk)
	case LogTook:
		if r.Stage.InFlight() {
			return seconds(r.Took, countingInk)
		}
		return seconds(r.Took, mutedInk)
	case LogWorth:
		return lined(r, r.Worth.Cents())
	case LogAgent:
		return lined(r, prose.Clean(r.Agent))
	case LogRequestID:
		return line{{prose.Clean(r.Request), mutedInk}}
	}
	return countCell(r, column)
}

func countCell(r views.RequestRow, column LogColumn) line {
	switch column {
	case LogRead:
		return tokens(r, r.Read, mutedInk)
	case LogWritten:
		if r.Rewrote {
			return tokens(r, r.Written, alertInk)
		}
		return tokens(r, r.Written, mutedInk)
	case LogOut:
		return tokens(r, r.Out, mutedInk)
	case LogInput:
		return tokens(r, r.Input, mutedInk)
	case LogAttempts:
		return given(r.Attempts, strconv.Itoa)
	case LogSize:
		return given(r.Size, prose.Bytes)
	case LogMessages:
		return given(r.Messages, strconv.Itoa)
	case LogTools:
		return given(r.Tools, strconv.Itoa)
	case LogThinking:
		return given(r.Thinking, prose.Tokens)
	}
	return nil
}

func sessionCell(id, dir string, withDir bool) line {
	if prose.Clean(id) == "" {
		return line{{"—", faintInk}}
	}
	if !withDir {
		dir = ""
	}
	return sessionIn(id, dir, secondaryInk, sessionColumnCells)
}

func statusCell(r views.RequestRow) line {
	if r.Stage != views.RowLined && r.Stage != views.RowEnded {
		return nil
	}
	if r.Failed {
		return line{{strconv.Itoa(r.Status), exhaustedInk}}
	}
	return line{{strconv.Itoa(r.Status), mutedInk}}
}

func seconds(d *time.Duration, k ink) line {
	if d == nil {
		return nil
	}
	return line{{prose.Seconds(*d), k}}
}

func tokens(r views.RequestRow, n int, k ink) line {
	switch {
	case !r.Metered:
		return nil
	case n == 0:
		return line{{"—", faintInk}}
	}
	return line{{prose.Tokens(n), k}}
}

func given(n int, said func(int) string) line {
	if n == 0 {
		return nil
	}
	return line{{said(n), mutedInk}}
}

func lined(r views.RequestRow, said string) line {
	if r.Stage != views.RowLined || said == "" {
		return nil
	}
	return line{{said, mutedInk}}
}

func requestWords(r views.RequestRow, column LogColumn, layout logLayout) views.RowWords {
	switch {
	case column == LogRouting:
		return r.Routing.Said()
	case layout.brief:
		return r.BriefStopped()
	case layout.folded:
		return r.Folded()
	}
	return r.Stopped()
}

func rowWordsIn(w views.RowWords, name func(id string) string, cells int) line {
	return costKept(rowLine(w, name), len(w) > 1 && w[len(w)-1].Kind == views.RowCost, cells)
}

func rowLine(w views.RowWords, name func(id string) string) line {
	said := make(line, len(w))
	for i, p := range w {
		said[i] = span{p.Text, rowPartInks[p.Kind]}
		if p.Kind == views.RowAccount {
			said[i].text = asLabelled(name(p.Text))
		}
	}
	return said
}

// A cell of the words and the ellipsis.
const costCut = 2

// costs says said ends in a cost: its last two spans are the gap before it and the cost.
func costKept(said line, costs bool, cells int) line {
	if !costs || said.width() <= cells {
		return said.fit(cells)
	}
	words, kept := said[:len(said)-2], said[len(said)-2:]
	spans, fits := flex.Lay(cells, flex.Part{Least: costCut, Natural: words.width()}, flex.Part{Least: kept.width(), Natural: kept.width()})
	if !fits {
		return said.fit(cells)
	}
	return slices.Concat(words.fit(spans[0].Size), kept)
}
