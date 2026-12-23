package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
)

// PoolStack is Graphs' POOL, each account's room over Runway's week. Accounts
// are empty where there's no pool or no such window.
type PoolStack struct {
	Timeline Timeline
	Key      string
	Accounts []PoolStackAccount

	then roomJudge
	past heldRoom
}

// Room is counted up to the account's Floor, its cap where the reserve holds,
// as the pool counts it.
type PoolStackAccount struct {
	ID, Label string
	Rooms     []AccountRoom
}

type AccountRoom struct {
	Room  float64
	Known bool
}

type PoolStackFrom struct {
	Moment      status.Moment
	Readings    []readings.Reading
	ReadThrough time.Time
	Columns     int
}

func (p PoolStack) Look(from PoolStackFrom) PoolStack {
	m := from.Moment
	tl, key := LiveTimeline(m.Now, from.Columns), RunwayWeek.KeyIn(m)
	accounts, past, ok := p.past.stacked(pastFrom{moment: m, readings: from.Readings, through: from.ReadThrough, key: key}, tl, p.then.orRoomThen())
	if !ok {
		return PoolStack{then: p.then, past: p.past}
	}
	return PoolStack{Timeline: tl, Key: key, Accounts: accounts, then: p.then, past: past}
}

func (h heldRoom) stacked(from pastFrom, tl Timeline, then roomJudge) ([]PoolStackAccount, heldRoom, bool) {
	m := from.moment
	if _, ok := poolWindow(m, from.key); tl.Columns < 1 || !ok {
		return nil, h, false
	}
	from.step, from.at = tl.Step(), make([]time.Time, max(tl.NowColumn(), 0))
	for c := range from.at {
		from.at[c] = tl.Moment(c)
	}
	past := h.judged(from, then)
	accounts := make([]PoolStackAccount, len(past.accounts))
	for i, of := range past.accounts {
		a, _ := m.Account(of.id)
		accounts[i] = PoolStackAccount{ID: a.ID, Label: a.Label, Rooms: stackedRooms(a, from.key, tl, past.columns, i)}
	}
	return accounts, past, true
}

func poolWindow(m status.Moment, key string) (status.PoolWindowNow, bool) {
	windows := m.Pool().Windows
	i := slices.IndexFunc(windows, func(w status.PoolWindowNow) bool { return w.Key == key })
	if i < 0 {
		return status.PoolWindowNow{}, false
	}
	return windows[i], true
}

func stackedRooms(a status.AccountNow, key string, tl Timeline, past []heldColumn, i int) []AccountRoom {
	w, _ := a.Window(key)
	now := tl.NowColumn()
	rooms := make([]AccountRoom, tl.Columns)
	for c := range rooms {
		switch {
		case c < now:
			if past[c].judged {
				rooms[c] = past[c].rooms[i]
			}
		case c == now:
			rooms[c] = AccountRoom{Room: w.Room, Known: true}
		default:
			rooms[c] = AccountRoom{Room: roomAhead(a, key, tl.Moment(c), w.Room), Known: true}
		}
	}
	return rooms
}

// RoomAhead counts from none used, so what the floor keeps back comes off, to
// meet the room now.
func roomAhead(a status.AccountNow, key string, t time.Time, now float64) float64 {
	room, ok := a.RoomAhead(key, t)
	if !ok {
		return now
	}
	return max(room-(1-a.Floor), 0)
}
