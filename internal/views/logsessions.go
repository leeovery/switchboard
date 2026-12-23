package views

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

const SessionDirCells = 12

const SessionDirMost = 24

func SessionDirName(dir string) string {
	return status.DirName(dir, SessionDirCells)
}

type LogSessionSources struct {
	Read          LogRead
	Held          HeldSessions
	Lines, Events map[string]int
	// Ticked sessions are listed though nothing counts them today, so a session the
	// filter keeps always has a tick.
	Ticked []string
	Found  []FoundSession
	// Empty without the router.
	Running  []status.Session
	Unlisted bool
	Stream   Stream
	Projects status.Projects
	Now      time.Time
}

type LogSession struct {
	ID, Dir, Name string
	// Account follows its main thread. It's "" where none is known.
	Account       string
	Lines, Events int
	Activity      Activity
	// Zero where no line has come today.
	Started time.Time
}

type LogDoing int

const (
	LogBusy LogDoing = iota
	LogAsking
	LogStarted
	LogIdle
	LogEnded
)

// since is zero but for started, idle and ended. Call it as drawn: idle comes
// with time alone, with nothing read.
func (s LogSession) Doing(now time.Time) (doing LogDoing, since time.Time) {
	a := s.Activity
	switch {
	case a.Waiting():
		return LogAsking, time.Time{}
	case !s.Started.IsZero() && now.Sub(s.Started) < busyWithin:
		return LogStarted, s.Started
	case a.Busy(now) || a.InFlight():
		return LogBusy, time.Time{}
	case a.Doing == Ended:
		return LogEnded, a.Since
	}
	return LogIdle, a.Since
}

func LogSessions(src LogSessionSources) []LogSession {
	by := newLister(src.Running, src.Unlisted, src.Stream, src.Projects, src.Now)
	counted := countedIDs(src.Lines, src.Events)
	firsts := src.Read.firstsOn(Today(src.Now))
	held := src.Held.at(src.Now)
	var sessions []LogSession
	for _, id := range counted {
		listed := by.listed(id, held.storyOf(id))
		sessions = append(sessions, LogSession{
			ID: id, Dir: listed.Dir, Name: listed.Name, Account: listed.Account, Lines: src.Lines[id], Events: src.Events[id],
			Activity: listed.Activity, Started: firsts[id],
		})
	}
	for _, id := range notAmong(src.Ticked, counted) {
		sessions = append(sessions, tickedSession(by, id, src.Found, held.storyOf(id)))
	}
	slices.SortFunc(sessions, inLogOrder)
	return sessions
}

func tickedSession(by lister, id string, found []FoundSession, s *story) LogSession {
	listed := by.listed(id, s)
	ticked := LogSession{ID: id, Dir: listed.Dir, Name: listed.Name, Account: listed.Account, Activity: listed.Activity}
	i := slices.IndexFunc(found, func(f FoundSession) bool { return f.ID == id })
	if i < 0 {
		return ticked
	}
	ticked.Dir, ticked.Name = cmp.Or(ticked.Dir, found[i].Dir), cmp.Or(ticked.Name, found[i].Name)
	if !s.begun {
		ticked.Activity = Activity{Doing: Ended, Since: found[i].Last, LastSeen: found[i].Last}
	}
	return ticked
}

func notAmong(ids, among []string) []string {
	not := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == "" || slices.Contains(among, id) })
	slices.Sort(not)
	return slices.Compact(not)
}

func countedIDs(counts ...map[string]int) []string {
	var ids []string
	for _, c := range counts {
		for id, n := range c {
			if id != "" && n > 0 {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func inLogOrder(a, b LogSession) int {
	if ae, be := a.Activity.Doing == Ended, b.Activity.Doing == Ended; ae != be {
		if ae {
			return 1
		}
		return -1
	}
	return cmp.Or(b.Activity.LastSeen.Compare(a.Activity.LastSeen), strings.Compare(a.ID, b.ID))
}
