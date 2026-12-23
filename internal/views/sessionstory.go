package views

import (
	"iter"
	"slices"
	"sort"
	"time"

	"github.com/leeovery/switchboard/internal/score"
)

type Story struct {
	Start, End time.Time
	Ended      bool
	Sent       SentTimes
	Folds      []Fold
	Moves      []SessionMove
	Stretches  []Stretch
}

// Sealed and open are each oldest first, and are held apart so a story told again copies none of
// those sealed.
type SentTimes struct {
	sealed upstreamTimes
	open   []time.Time
}

func SentAt(times ...time.Time) SentTimes {
	return SentTimes{open: times}
}

func (s SentTimes) Len() int {
	return s.sealed.len() + len(s.open)
}

func (s SentTimes) before(t time.Time) int {
	sealed := sort.Search(s.sealed.len(), func(i int) bool { return !s.sealed.at(i).Before(t) })
	return sealed + sort.Search(len(s.open), func(i int) bool { return !s.open[i].Before(t) })
}

func (s SentTimes) All() iter.Seq[time.Time] {
	return func(yield func(time.Time) bool) {
		i, j, sealed := 0, 0, s.sealed.len()
		for i < sealed || j < len(s.open) {
			var t time.Time
			if i < sealed {
				t = s.sealed.at(i)
			}
			if i == sealed || j < len(s.open) && s.open[j].Before(t) {
				t, j = s.open[j], j+1
			} else {
				i++
			}
			if !yield(t) {
				return
			}
		}
	}
}

type Fold struct {
	From, To time.Time
}

// Only main-thread requests begin a stretch, or all of them where none says its class, as from a
// Claude Code before they did. One the router answered itself goes to none.
type Stretch struct {
	Account string
	From    time.Time
}

func (h HeldPage) Story(page SessionPage, live PageLive) Story {
	return h.worked(live).story(page)
}

func (w worked) story(page SessionPage) Story {
	p, now := w.tally, w.live.Now
	if !p.begun {
		return Story{}
	}
	s := Story{
		Start: p.first, End: p.last.In(now.Location()), Ended: !page.Runs(), Sent: w.upstream(), Folds: p.folds, Moves: w.movesOf(page),
		Stretches: p.stretches(),
	}
	if !s.Ended {
		s.End = score.Later(s.End, now)
	}
	return s
}

func (w worked) movesOf(page SessionPage) []SessionMove {
	moves := page.modelMoves()
	for _, m := range w.live.Stream.Moves {
		if m.Session != w.h.id || m.Model != page.Model || w.rec.linedAt(m.Request, m.At) {
			continue
		}
		moves = append(moves, SessionMove{At: m.At.UTC(), Model: m.Model, From: m.From, To: m.To, Reason: m.Reason})
	}
	slices.SortStableFunc(moves, func(a, b SessionMove) int { return a.At.Compare(b.At) })
	return moves
}

// A request the stream told of counts only while the session holds no line of it, and once.
func (w worked) upstream() SentTimes {
	open := slices.Clone(w.tally.sentSince)
	told := make(map[string]bool)
	for _, t := range w.told {
		if _, ok := toldUpstream(t); !ok || told[t.Request] || w.rec.lined(t) {
			continue
		}
		told[t.Request] = true
		open = append(open, t.Sent)
	}
	slices.SortFunc(open, time.Time.Compare)
	return SentTimes{sealed: w.tally.upstream, open: open}
}
