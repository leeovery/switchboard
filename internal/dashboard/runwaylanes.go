package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// runsOutCell is used only without colour. The held cell is heavy so it holds
// its own beside room, and newCell is dotted so its shape alone tells it from
// ━. Room fills the cell, so a ━ meets it at its middle and a │ at its ends.
const (
	roomCell    = "█"
	runsOutCell = "▒"
	heldCell    = "━"
	resetCell   = "│"
	newCell     = "┈"
)

const newMeans = "new"

const (
	// 45% of the colour shows.
	pastFade = 0.55
	// The use under each name and the pool's room under Σ pool both start here.
	runwayUseFrom = 2
)

type laidLane struct {
	views.Lane
	account status.AccountNow
	name    accountName
	row     int
}

func (f Frame) laidLanes(m status.Moment, fit runwayFit) []laidLane {
	if f.Runway.Lanes == nil {
		return nil
	}
	names := namesOf(m)
	var lanes []laidLane
	for n, l := range f.Runway.Lanes.Accounts {
		row, shown := fit.laneRow(n)
		if ln, ok := laneOf(l, m, names); shown && ok {
			ln.row = row
			lanes = append(lanes, ln)
		}
	}
	return lanes
}

func laneOf(l views.Lane, m status.Moment, names []accountName) (laidLane, bool) {
	i := slices.IndexFunc(m.Accounts, func(a status.AccountNow) bool { return a.ID == l.ID })
	if i < 0 {
		return laidLane{}, false
	}
	return laneLaid(l, m.Accounts[i], names[i]), true
}

func laneLaid(l views.Lane, a status.AccountNow, name accountName) laidLane {
	return laidLane{Lane: l, account: a, name: name}
}

func (f Frame) runwayLanes(c *canvas, laid runwayLaid) {
	for _, ln := range laid.lanes {
		if f.Runway.Collapsed {
			c.line(0, ln.row+1, line{ln.collapsedUse()})
		} else {
			c.line(0, ln.row, ln.name.line(laid.x))
			c.line(runwayUseFrom, ln.row+1, ln.useLine(runwayWeek, laid.m.Now, laid.x-runwayUseFrom-1))
		}
		f.drawLane(c, ln, laid.x)
	}
}

// ▲'s cells are kept on every account, so the lanes hold still as ▲ moves.
func runwayLabelsOf(names []accountName) flex.Part {
	return accountsColumn(nameGap, names)
}

const widestFigure = len("100%")

func (ln laidLane) collapsedUse() span {
	u := ln.Use
	switch {
	case u.Stale || u.Tokenless || u.Unread:
		return noFigure
	case ln.account.OutOfPool:
		return span{ln.useFigure().text, faintInk}
	}
	return ln.useFigure()
}

func (f Frame) drawLane(c *canvas, ln laidLane, x int) {
	now, fade, dotted := f.Runway.Timeline.NowColumn(), ln.fade(), f.Look.laneNewMark()
	for col := range ln.New.Columns {
		c.text(x+col, ln.row, dotted.text, laneInk(dotted.ink, false, fade))
	}
	for col, cell := range ln.Cells {
		if cell != views.CellUnknown {
			mark := f.Look.laneMark(cell)
			c.text(x+col, ln.row, mark.text, laneInk(mark.ink, col < now, fade))
		}
	}
	for _, r := range ln.Resets {
		c.text(x+r.Column, ln.row, resetCell, laneInk(dimInk, r.Column < now, fade))
	}
}

func (l Look) laneMark(c views.Cell) span {
	switch c {
	case views.CellRoom:
		return span{roomCell, ink{token: theme.VizRamp1}}
	case views.CellRunsOut:
		if !l.coloured {
			return span{runsOutCell, warningInk}
		}
		return span{roomCell, warningInk}
	case views.CellCapped:
		return span{heldCell, warningInk}
	case views.CellLimited, views.CellRefused, views.CellTokenless:
		if !l.coloured {
			return span{heldCell, exhaustedInk}
		}
		return span{heldCell, errorInk}
	}
	return spaces(1)
}

func (l Look) laneNewMark() span {
	return span{newCell, faintInk}
}

func laneInk(k ink, past bool, fade float64) ink {
	keep := 1 - fade
	if past {
		keep *= 1 - pastFade
	}
	k.fade, k.dim = 1-keep, fade > 0
	return k
}

func (ln laidLane) fade() float64 {
	return accountFade(ln.account, ln.Use.Stale)
}

// Graphs' cards fade as the lanes do. A refused token isn't faded for stale use,
// as what's drawn says it's refused.
func accountFade(a status.AccountNow, stale bool) float64 {
	keep := 1.0
	if stale && !a.TokenRefused {
		keep *= 1 - staleFade
	}
	if a.OutOfPool {
		keep *= 1 - staleFade
	}
	return 1 - keep
}

// The short words always, as the label column is never widened, so it holds
// still as an account goes stale.
func (ln laidLane) useLine(window string, now time.Time, cells int) line {
	words := ln.useWords(window, now)
	if ln.account.OutOfPool {
		words = words.faint()
	}
	return words.short.fitWhole(cells)
}

func (ln laidLane) useWords(window string, now time.Time) usageWords {
	u := ln.Use
	switch {
	case u.Stale:
		return staleWords(u.StaleCause, u.ReadAt, now)
	case u.Tokenless:
		return wordsOf(status.WindowNow{Kind: status.WindowTokenless, TokenForeign: u.TokenForeign}, now)
	case u.Unread:
		return wordsOf(status.WindowNow{Kind: status.WindowUnread}, now)
	}
	return alikeLine(line{{window + " ", dimInk}, ln.useFigure()})
}

func (ln laidLane) useFigure() span {
	u := ln.Use
	if !u.Read {
		return noFigure
	}
	used := span{prose.Percent(u.Used), usedInk(u.Used, ink{token: theme.VizRamp1, bold: true})}
	return used.numbered(Number{Kind: NumberUsed, Account: ln.ID, Of: u.Key})
}

func (r runwayFit) nowTo() int {
	if r.draws(r.pool) {
		return r.pool + runwayPoolRows - 1
	}
	return r.lanes + (r.shown-1)*r.apart + 1
}

func alikeLine(l line) usageWords {
	return usageWords{full: l, short: l}
}

func (f Frame) runwayNow(c *canvas, laid runwayLaid) {
	tl, fit := f.Runway.Timeline, laid.fit
	col := tl.NowColumn()
	if !fit.fits || col < 0 || col >= tl.Columns || !f.Look.blends() {
		return
	}
	for y := fit.axis; y <= fit.nowTo(); y++ {
		if here := c.at(laid.x+col, y); here != nil && here.ink.on == (hue{}) {
			here.ink.on = hue{token: theme.BgSubtle}
		}
	}
}
