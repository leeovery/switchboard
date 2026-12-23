package status_test

import (
	"math"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/status/statustest"
)

// Not an account without a usable token: the moment counts its windows as read,
// and RoomThen, as Runway draws it, gives none.
func TestRoomThenAtNowIsTheRoomThePoolCountsAsTheMomentHasIt(t *testing.T) {
	for _, hm := range statustest.HardMoments(policy) {
		t.Run(hm.Name, func(t *testing.T) {
			m := hm.Doc.At(hm.Now, policy)
			for i, a := range m.Accounts {
				if !a.TokenSet {
					continue
				}
				for _, w := range a.Windows {
					got, _ := m.RoomThen(a, status.Index(readingsOf(hm.Doc.Accounts[i])), m.Told(a.ID), w.Key, m.Now)
					if math.Abs(got-w.Room) > 1e-9 {
						t.Errorf("RoomThen(%s, %s, Now) = %v, want %v, as the moment has the pool count it", a.ID, w.Key, got, w.Room)
					}
				}
			}
		})
	}
}

func TestTheRoomAnAccountHadLeftInAWindowAtAMomentGone(t *testing.T) {
	// Work keeps a tenth back, so runs out at 0.9. It was idle from Monday
	// until its session started at 13:00.
	monday := readOf(at(1, 13, 0).AddDate(0, 0, -3), "5h", 0.6, at(1, 16, 0).AddDate(0, 0, -3))
	week := readOf(at(1, 13, 0).AddDate(0, 0, -3), "7d", 0.3, at(5, 21, 0))
	session := readOf(at(1, 13, 30), "5h", 0.2, at(1, 18, 0))
	idle := []readings.Reading{monday, week, session}
	capped := append(idle[:3:3], readOf(at(1, 14, 10), "5h", 0.92, at(1, 18, 0)))
	rejectedAt := append(capped[:4:4], rejected(readOf(at(1, 14, 30), "5h", 0.95, at(1, 18, 0))))
	weekSpent := append(idle[:3:3], readOf(at(1, 14, 20), "7d", 1, at(5, 21, 0)))
	fable := readOf(at(1, 13, 30), "7d_oi", 0.25, at(5, 21, 0))
	refusal := status.Span{Kind: status.WasRefused, From: at(1, 14, 0), Until: at(1, 15, 0)}
	fableResetting := func(resets time.Time) readings.Reading {
		return readOf(at(1, 13, 30), "7d_oi", 0.25, resets)
	}
	// The limit on the session lifts at 15:00, but the cap on the week holds
	// until Sunday, past the Fable week's reset on Saturday.
	limitAndCap := []readings.Reading{
		readOf(at(1, 14, 20), "5h", 1, at(1, 15, 0)), readOf(at(1, 14, 20), "7d", 0.92, at(4, 21, 0)), fableResetting(at(3, 21, 0)),
	}

	reserved := workAt(func(d *status.Document) { d.Accounts[0].Reserve = 0.1 })
	tokenless := workAt(func(d *status.Document) { d.Accounts[0] = status.Account{ID: "work", Label: "work"} })
	tests := []struct {
		name   string
		moment status.Moment
		read   []readings.Reading
		told   []status.Span
		key    string
		t      time.Time
		want   float64
		known  bool
	}{
		{name: "idle before its session, its last long reset", moment: reserved, read: idle, key: "5h", t: at(1, 11, 0), want: 0.9, known: true},
		{name: "its session started", moment: reserved, read: idle, key: "5h", t: at(1, 14, 0), want: 0.7, known: true},
		{name: "idle, its week as last read", moment: reserved, read: idle, key: "7d", t: at(1, 11, 0), want: 0.6, known: true},
		{name: "at its cap, its session", moment: reserved, read: capped, key: "5h", t: at(1, 14, 15), want: 0, known: true},
		{name: "at its cap, its week", moment: reserved, read: capped, key: "7d", t: at(1, 14, 15), want: 0.6, known: true},
		{name: "before its cap", moment: reserved, read: capped, key: "5h", t: at(1, 14, 5), want: 0.7, known: true},
		{name: "its session read rejected short of its limit", moment: reserved, read: rejectedAt, key: "5h", t: at(1, 14, 35), want: 0, known: true},
		{name: "its week read spent, its session held by it", moment: reserved, read: weekSpent, key: "5h", t: at(1, 14, 25), want: 0, known: true},
		{name: "its week read spent", moment: reserved, read: weekSpent, key: "7d", t: at(1, 14, 25), want: 0, known: true},
		{name: "its token refused", moment: reserved, read: idle, told: []status.Span{refusal}, key: "7d", t: at(1, 14, 30), want: 0, known: true},
		{name: "its token no longer usable", moment: tokenless, read: idle, key: "5h", t: at(1, 14, 0), want: 0, known: true},
		{name: "nothing read by then", moment: reserved, read: idle, key: "5h", t: at(1, 9, 0).AddDate(0, 0, -3), want: 0, known: false},
		{name: "a model's own week", moment: reserved, read: append(idle[:3:3], fable), key: "7d_oi", t: at(1, 14, 0), want: 0.65, known: true},
		{name: "a model's own week not read", moment: reserved, read: idle, key: "7d_oi", t: at(1, 14, 0), want: 0, known: true},
		{name: "its week read spent, a model's own week resetting before it: none", moment: reserved, read: append(weekSpent[:4:4], fableResetting(at(4, 21, 0))), key: "7d_oi", t: at(1, 14, 25), want: 0, known: true},
		{name: "its week read spent, a model's own week resetting with it: none", moment: reserved, read: append(weekSpent[:4:4], fableResetting(at(5, 21, 0))), key: "7d_oi", t: at(1, 14, 25), want: 0, known: true},
		{name: "its week read spent, a model's own week resetting after it: its room", moment: reserved, read: append(weekSpent[:4:4], fableResetting(at(6, 21, 0))), key: "7d_oi", t: at(1, 14, 25), want: 0.65, known: true},
		{name: "its session spent till 15:00, its week at its cap till Sunday, a model's own week resetting Saturday: none, as the cap lifts last", moment: reserved, read: limitAndCap, key: "7d_oi", t: at(1, 14, 25), want: 0, known: true},
	}
	for _, tt := range tests {
		a := tt.moment.Accounts[0]
		got, known := tt.moment.RoomThen(a, status.Index(tt.read), tt.told, tt.key, tt.t)
		if math.Abs(got-tt.want) > 1e-9 || known != tt.known {
			t.Errorf("%s: RoomThen(%s, %s) = %v, %v, want %v, %v", tt.name, tt.key, onDay(tt.t), got, known, tt.want, tt.known)
		}
	}
}

func TestRoomThenCountsToTheFloorTheReserveEachReadingRecordedGives(t *testing.T) {
	week := at(5, 21, 0)
	underAFifth := under(readOf(at(1, 13, 0), "7d", 0.5, week), 0.2)
	underATenth := restated(underAFifth, at(1, 14, 0), 0.1)
	pinnedThen := under(readOf(at(1, 13, 0), "7d", 0.5, week), 0)
	recordedNone := readOf(at(1, 13, 0), "7d", 0.5, week)
	fable := under(readOf(at(1, 13, 0), "7d_oi", 0.25, week), 0.2)

	tenth := workAt(func(*status.Document) {})
	pinnedNow := workAt(func(d *status.Document) { d.Pin = status.Pin{Accounts: []string{"work"}} })
	tests := []struct {
		name   string
		moment status.Moment
		read   []readings.Reading
		key    string
		t      time.Time
		want   float64
	}{
		{name: "under a fifth then", moment: tenth, read: []readings.Reading{underAFifth, underATenth}, key: "7d", t: at(1, 13, 30), want: 0.3},
		{name: "under a tenth, once it changed", moment: tenth, read: []readings.Reading{underAFifth, underATenth}, key: "7d", t: at(1, 14, 30), want: 0.4},
		{name: "under a pin then, which spent its reserve", moment: tenth, read: []readings.Reading{pinnedThen}, key: "7d", t: at(1, 13, 30), want: 0.5},
		{name: "a reserve recorded, pinned now", moment: pinnedNow, read: []readings.Reading{underAFifth}, key: "7d", t: at(1, 13, 30), want: 0.3},
		{name: "a line that recorded none, by today's reserve", moment: tenth, read: []readings.Reading{recordedNone}, key: "7d", t: at(1, 13, 30), want: 0.4},
		{name: "a line that recorded none, pinned now", moment: pinnedNow, read: []readings.Reading{recordedNone}, key: "7d", t: at(1, 13, 30), want: 0.5},
		{name: "a model's own week under a fifth then", moment: tenth, read: []readings.Reading{underATenth, fable}, key: "7d_oi", t: at(1, 14, 30), want: 0.55},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := tt.moment.RoomThen(tt.moment.Accounts[0], status.Index(tt.read), nil, tt.key, tt.t)
			if math.Abs(got-tt.want) > 1e-9 || !known {
				t.Errorf("RoomThen(%s, %s) = %v, %v, want %v, known", tt.key, onDay(tt.t), got, known, tt.want)
			}
		})
	}
}
