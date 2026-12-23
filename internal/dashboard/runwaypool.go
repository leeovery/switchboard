package dashboard

import (
	"slices"
	"strconv"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func (f Frame) runwayPool(c *canvas, laid runwayLaid) {
	fit := laid.fit
	if !fit.draws(fit.pool) || len(laid.m.Accounts) == 0 {
		return
	}
	f.poolColumns(c, laid, f.Runway.Lanes.Pool)
	if !f.Runway.Collapsed {
		c.line(0, fit.pool, poolNamed)
	}
	if x, room := f.roomSaid(laid); room != nil {
		left := f.Width - x - room.width() - f.outCells(laid)
		c.line(x, fit.room, slices.Concat(room, f.marginSaid(laid.m, left)))
	}
}

// Only the week the forecast plays, the policy's Perishable, has a margin.
func (f Frame) marginSaid(m status.Moment, cells int) line {
	if f.Runway.Lanes.Pool.Key != f.Policy.Perishable {
		return nil
	}
	margin := m.PoolMargin()
	forms := []status.Words{margin.Words(), margin.ShortWords()}
	if f.Runway.Collapsed {
		forms = forms[1:]
	}
	for _, words := range forms {
		if said := marginLine(words); said != nil && said.width() <= cells {
			return said
		}
	}
	return nil
}

func marginLine(words status.Words) line {
	if len(words) == 0 {
		return nil
	}
	said := line{{" · ", mutedInk}}
	for _, p := range words {
		k := mutedInk
		switch p.Kind {
		case status.PartFigure:
			k = strongInk
		case status.PartTime:
			k = alertInk
		}
		said = append(said, span{p.Text, k})
	}
	return said
}

func (f Frame) roomSaid(laid runwayLaid) (int, line) {
	fit := laid.fit
	if !fit.draws(fit.pool) || !fit.draws(fit.room) || len(laid.m.Accounts) == 0 {
		return 0, nil
	}
	room, ok := runwayRoom(laid.m, f.Runway.Lanes.Pool.Key)
	switch {
	case !ok:
		return 0, nil
	case f.Runway.Collapsed:
		return 0, poolShort(room)
	}
	return runwayUseFrom, f.poolRoom(room)
}

type runwayPoolRoom struct {
	key      string
	room     float64
	accounts int
	pinned   bool
}

func runwayRoom(m status.Moment, key string) (runwayPoolRoom, bool) {
	pool := m.Pool()
	i := slices.IndexFunc(pool.Windows, func(w status.PoolWindowNow) bool { return w.Key == key })
	if i < 0 {
		return runwayPoolRoom{}, false
	}
	w := pool.Windows[i]
	return runwayPoolRoom{key: key, room: w.Room, accounts: w.Of, pinned: pool.Pinned}, true
}

func poolShort(r runwayPoolRoom) line {
	return line{
		span{prose.Tenths(r.room), strongInk}.numbered(Number{Kind: NumberRoom, Of: r.key}),
		{"/" + strconv.Itoa(r.accounts), mutedInk},
	}
}

func (f Frame) poolColumns(c *canvas, laid runwayLaid, pool views.Pool) {
	now, floor := f.Runway.Timeline.NowColumn(), laid.fit.pool+runwayPoolRows-1
	for i, col := range pool.Columns {
		if col.Limited() {
			mark := f.Look.poolLimitMark()
			c.text(laid.x+i, floor, mark.text, laneInk(mark.ink, i < now, 0))
			continue
		}
		share := float64(col.With) / float64(pool.Of)
		tone := usedInk(1-share, ink{token: theme.VizRamp1})
		if i < now {
			tone.fade = pastFade
		}
		fillUp(c, f.Look, laid.x+i, floor, poolFill(share), func(int) ink { return tone })
	}
}

// Any room fills ▃ at least, so it never reads as poolLimitCell's ▂.
const leastPoolFill = 3

func poolFill(share float64) int {
	if share <= 0 {
		return 0
	}
	return max(halfEven(share*8*runwayPoolRows), leastPoolFill)
}

// A quarter cell, so it steps down from a half-cell column beside it, where ━
// would sit level with the top.
const poolLimitCell = "▂"

func (l Look) poolLimitMark() span {
	mark := l.laneMark(views.CellLimited)
	mark.text = poolLimitCell
	return mark
}

func (f Frame) poolRoom(r runwayPoolRoom) line {
	name := line{{runwayWeek + " ", dimInk}}
	g := gauge{of: Ref{Window: r.key}, words: poolWords(r.room, r.accounts, r.pinned)}
	return slices.Concat(name, g.said(f.Width, f.Width-runwayUseFrom-name.width()))
}
