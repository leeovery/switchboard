package views

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

type roomJudge func(m status.Moment, a status.AccountNow, read status.Readings, told []status.Span, key string, t time.Time) (float64, bool)

// Room is in accounts' worth, Used a share of all of theirs. Known is false
// where no account's state is known, or the column isn't judged yet.
type PoolRoomColumn struct {
	Room, Used float64
	Known      bool
}

type PoolRoomFrom struct {
	Moment   status.Moment
	Readings []readings.Reading
	// When the read that gave Readings was asked, zero where none has been read.
	ReadThrough time.Time
	Key         string
	Columns     int
}

func poolRoomOf(rooms []AccountRoom) PoolRoomColumn {
	var col PoolRoomColumn
	for _, r := range rooms {
		if r.Known {
			col.Room, col.Known = col.Room+r.Room, true
		}
	}
	return col
}

func (j roomJudge) orRoomThen() roomJudge {
	if j == nil {
		return status.Moment.RoomThen
	}
	return j
}

// heldRoom is the judged past, reused from look to look. alike compares every
// input roomsAt reads but the readings and moments, so a new input goes in it.
type heldRoom struct {
	key      string
	step     time.Duration
	policy   score.Policy
	accounts []roomOf
	columns  []heldColumn
}

type heldColumn struct {
	at     time.Time
	read   heldReadings
	judged bool
	rooms  []AccountRoom
}

type roomOf struct {
	id           string
	tokenSet     bool
	reserve      float64
	reserveHolds bool
	floor        float64
	told         []status.Span
}

func roomsOf(m status.Moment) []roomOf {
	var of []roomOf
	for _, id := range m.Pool().Accounts {
		if a, ok := m.Account(id); ok {
			of = append(of, roomOf{id: a.ID, tokenSet: a.TokenSet, reserve: a.Reserve, reserveHolds: a.ReserveHolds, floor: a.Floor, told: m.Told(a.ID)})
		}
	}
	return of
}

func (o roomOf) is(r roomOf) bool {
	return o.id == r.id && o.tokenSet == r.tokenSet && o.reserve == r.reserve && o.reserveHolds == r.reserveHolds && o.floor == r.floor &&
		slices.EqualFunc(o.told, r.told, sameSpan)
}

type pastFrom struct {
	moment   status.Moment
	readings []readings.Reading
	through  time.Time
	key      string
	step     time.Duration
	at       []time.Time
}

// A column is reused only if the readings by its moment are the same. One after
// the readings were read through is left unjudged.
func (h heldRoom) judged(from pastFrom, then roomJudge) heldRoom {
	m := from.moment
	past := heldRoom{key: from.key, step: from.step, policy: m.Policy(), accounts: roomsOf(m), columns: make([]heldColumn, len(from.at))}
	alike := h.alike(past)
	// A moment after from.through is left unjudged: a later read may yet give
	// readings before it.
	read := sync.OnceValue(func() status.Readings { return status.Index(from.readings) })
	for c, at := range from.at {
		col := heldColumn{at: at, read: readBy(from.readings, at)}
		switch held, ok := h.columnAt(at); {
		case alike && ok && held.judged && held.read == col.read:
			col = held
		case !at.After(from.through):
			col.rooms, col.judged = past.roomsAt(m, read(), then, at), true
		}
		past.columns[c] = col
	}
	return past
}

func (h heldRoom) alike(past heldRoom) bool {
	return h.key == past.key && h.step == past.step && h.policy.Equal(past.policy) && slices.EqualFunc(h.accounts, past.accounts, roomOf.is)
}

func (h heldRoom) columnAt(t time.Time) (heldColumn, bool) {
	c, ok := slices.BinarySearchFunc(h.columns, t, func(col heldColumn, t time.Time) int { return col.at.Compare(t) })
	if !ok {
		return heldColumn{}, false
	}
	return h.columns[c], true
}

func (h heldRoom) roomsAt(m status.Moment, read status.Readings, then roomJudge, t time.Time) []AccountRoom {
	rooms := make([]AccountRoom, len(h.accounts))
	for i, of := range h.accounts {
		a, _ := m.Account(of.id)
		rooms[i].Room, rooms[i].Known = then(m, a, read, of.told, h.key, t)
	}
	return rooms
}

func readBy(read []readings.Reading, t time.Time) heldReadings {
	return heldReadingsOf(read[:sort.Search(len(read), func(i int) bool { return read[i].At.After(t) })])
}
