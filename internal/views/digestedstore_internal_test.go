package views

import (
	"errors"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

type datesTaken struct {
	Ledger
	dates map[string]bool
	parts map[string][]string
}

func takingDates(l Ledger) datesTaken {
	return datesTaken{Ledger: l, dates: make(map[string]bool), parts: make(map[string][]string)}
}

func (c datesTaken) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return c.gave(c.Ledger.Sessions(in, ids, rest, c.taking(take)))
}

func (c datesTaken) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return c.gave(c.Ledger.SessionsOf(in, ids, rest, c.taking(take)))
}

func (c datesTaken) gave(sessions map[string]ledger.SessionFrom) map[string]ledger.SessionFrom {
	for id, from := range sessions {
		if dates := partDates(from); len(dates) > 0 {
			c.parts[id] = append(c.parts[id], dates...)
		}
	}
	return sessions
}

func partDates(from ledger.SessionFrom) []string {
	var dates []string
	for _, p := range from.Parts {
		dates = append(dates, p.Date)
	}
	return dates
}

func (c datesTaken) taking(take func(string, ledger.Line)) func(string, ledger.Line) {
	return func(date string, l ledger.Line) {
		c.dates[date] = true
		if take != nil {
			take(date, l)
		}
	}
}

func (c datesTaken) datesRead() []string {
	return slices.Sorted(maps.Keys(c.dates))
}

type nineDays struct {
	chain        *digestChain
	first, today LedgerDay
	now          time.Time
	running      []status.Session
}

func newNineDays(t *testing.T, ids []string, leftOut ...string) nineDays {
	t.Helper()
	return newRoutedNineDays(t, ids, func(*ledger.Line, int) {}, leftOut...)
}

func newRoutedNineDays(t *testing.T, ids []string, route func(l *ledger.Line, day int), leftOut ...string) nineDays {
	t.Helper()
	first, today := Today(foldDays[0]), Today(dayfile.DayStart(foldDays[0], 9))
	var lines []ledger.Line
	for i, id := range ids {
		session := renamed(generatedSession(uint64(i)), id)
		early := session[0]
		early.Request, early.At = "today-"+id, today.Start.Add(time.Duration(30+i)*time.Minute)
		lines = append(lines, dayAfterDay(session, 9)...)
		lines = append(lines, early)
	}
	r, dates := rand.New(rand.NewPCG(9, 9)), dayfile.Span(first.Start, today.Start)
	for i := range lines {
		limitedOf(&lines[i], r, time.Time{})
		route(&lines[i], slices.Index(dates, dayfile.DateOf(lines[i].At)))
	}
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	c := newDigestChain(t, "nine days", 0, lines)
	yesterday := yesterdayOf(today)
	c.digests.alter = func(date string, folded map[string]ledger.Folded) {
		if date == yesterday {
			for _, id := range leftOut {
				delete(folded, id)
			}
		}
	}
	now := today.Start.Add(90 * time.Minute)
	c.at = now
	c.ledger.SummariseEnded(now)
	c.ledger.DigestEnded(t.Context(), now)
	running := make([]status.Session, len(ids))
	for i, id := range ids {
		running[i] = status.Session{ID: id, Assignments: []status.Assignment{{Model: foldOpus, Account: "work", LastSeen: now}}}
	}
	return nineDays{chain: c, first: first, today: today, now: now, running: running}
}

func (n nineDays) follower(version int) *ledger.Follower {
	return ledger.NewFollower(n.chain.state, func() time.Time { return n.now }, ledger.CapsOf(nil, nil), version, quiet)
}

func (n nineDays) list(l Ledger) SessionList {
	return ListSessions(SessionSources{Running: n.running, Ledger: l, Prices: ledger.Pricing, Now: n.now})
}

func TestAListOverDigestsReadsTheNearDaysFilesAlone(t *testing.T) {
	ids := []string{"a", "b", "c"}
	n := newNineDays(t, ids)
	yesterday := yesterdayOf(n.today)
	for id, from := range n.follower(DigestVersion).SessionsOf(nil, ids, nil, nil) {
		if from.Base == nil || from.Base.Date != yesterday {
			t.Fatalf("session %s rests on %+v, want its state at the end of %s", id, from.Base, yesterday)
		}
	}
	tests := []struct {
		name    string
		version int
		read    []string
	}{
		{name: "over digests", version: DigestVersion, read: []string{n.today.Date}},
		{name: "read raw", version: DigestVersion + 1, read: dayfile.Span(n.first.Start, n.today.Start)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := takingDates(n.follower(tt.version))

			list := n.list(l)

			if len(list.Sessions) != len(ids) {
				t.Errorf("the List lists %d sessions, want %d", len(list.Sessions), len(ids))
			}
			if dates := l.datesRead(); !slices.Equal(dates, tt.read) {
				t.Errorf("the List read the lines of %v, want those of %v", dates, tt.read)
			}
		})
	}
}

func TestAListOverDigestsOfAnotherVersionIsTheListReadRaw(t *testing.T) {
	n := newNineDays(t, []string{"a", "b", "c"})
	newer := DigestVersion + 1
	outdated := n.list(n.follower(newer))
	for _, date := range dayfile.Span(n.first.Start, n.today.Start) {
		if err := os.Remove(n.chain.digestPath(date)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}

	raw := n.list(n.follower(newer))

	if len(raw.Sessions) == 0 || !reflect.DeepEqual(outdated, raw) {
		t.Errorf("over digests of another version, the List is\n%+v\nwant it as read with no digest, of sessions\n%+v", outdated, raw)
	}
}
