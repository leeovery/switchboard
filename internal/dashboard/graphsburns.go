package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func (f Frame) burnCards(c *canvas, m status.Moment, laid graphsLaid, placed graphsPlaced) {
	key := GraphsWindow.KeyIn(m)
	if key == "" {
		return
	}
	s := burnSection{key: key, lanes: f.Graphs.Lanes[GraphsWindow], beside: !laid.apart, now: m.Now}
	accounts, names := graphsNamed(m, laid.accounts)
	for i, at := range laid.cards(placed) {
		l, built := s.lanes.lane(accounts[i].ID)
		f.burnCardDrawn(c, s, laneLaid(l, accounts[i], names[i]), built, at)
	}
}

type burnSection struct {
	key    string
	lanes  WindowLanes
	beside bool
	now    time.Time
}

func (f Frame) burnCardDrawn(c *canvas, s burnSection, ln laidLane, built bool, at cardLaid) {
	width := at.chart.width
	if built {
		f.cardHeadOf(s.lanes.view(), ln, width, s.beside, s.now).draw(c, f.Look, at.chart.x, at.label)
	} else {
		c.line(at.chart.x, at.label, ln.name.within(width))
	}
	card := burnCardOf(ln.account, s.key, f.Trails[Ref{Account: ln.ID, Window: s.key}], s.now)
	card.heldSince = ln.HeldSince(ln.account, s.key, s.lanes.Timeline)
	card.draw(c, f.Look, at.chart)
}

func (w WindowLanes) lane(id string) (views.Lane, bool) {
	if w.Lanes != nil {
		if i := slices.IndexFunc(w.Lanes.Accounts, func(l views.Lane) bool { return l.ID == id }); i >= 0 {
			return w.Lanes.Accounts[i], true
		}
	}
	return views.Lane{ID: id}, false
}
