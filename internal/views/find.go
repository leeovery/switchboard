package views

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

type FindSources struct {
	Typed     string
	Today     []LogSession
	Read      map[string][]DaySession
	Summaries []ledger.Summary
	// The find goes back no further than this, and not at all if it isn't known.
	Oldest OldestDay
	Now    time.Time
}

type Found struct {
	Sessions []FoundSession
	// Next is the day whose lines to read next, "" once the find is done.
	Next string
}

func (f Found) Done() bool {
	return f.Next == ""
}

type FoundSession struct {
	// Dir and Name are "" for a day not read yet, and Name where there was none.
	ID, Dir, Name string
	Day           LedgerDay
	Ended         bool
	// Zero for a day not read yet.
	Last time.Time
}

// FindSessions judges each session once, on its newest day: by id, directory
// name or shown name. One only a summary names is found by id alone until its
// day's lines are read.
func FindSessions(src FindSources) Found {
	today := Today(src.Now)
	f := finder{typed: strings.ToLower(src.Typed), judged: make(map[string]bool)}
	for _, s := range src.Today {
		f.judge(foundToday(s, today))
	}
	var next string
	for _, summary := range slices.Backward(src.Summaries) {
		if summary.Day >= today.Date {
			continue
		}
		day := dayOf(summary.Day)
		if !src.Oldest.keeps(day) {
			break
		}
		if toRead := f.judgeDay(summary, day, src.Read); toRead && next == "" {
			next = summary.Day
		}
	}
	return Found{Sessions: f.found, Next: next}
}

func foundToday(s LogSession, today LedgerDay) FoundSession {
	found := FoundSession{ID: s.ID, Dir: s.Dir, Name: s.Name, Day: today}
	if s.Activity.Doing == Ended {
		found.Ended, found.Last = true, s.Activity.Since
	}
	return found
}

type finder struct {
	typed  string
	judged map[string]bool
	found  []FoundSession
}

// True means the day's lines are still to be read: they haven't been, and its
// summary names a session or might.
func (f *finder) judgeDay(summary ledger.Summary, day LedgerDay, read map[string][]DaySession) (toRead bool) {
	sessions, isRead := read[summary.Day]
	for _, s := range sessions {
		f.judge(FoundSession{ID: s.ID, Dir: s.Dir, Name: s.Name, Day: day, Ended: true, Last: s.Last})
	}
	ids, might := sessionsNamed(summary)
	for _, id := range ids {
		f.judge(FoundSession{ID: id, Day: day, Ended: true})
	}
	return !isRead && (len(ids) > 0 || might)
}

func (f *finder) judge(s FoundSession) {
	if f.judged[s.ID] {
		return
	}
	f.judged[s.ID] = true
	dir := strings.ToLower(status.DirName(s.Dir, math.MaxInt))
	name := strings.ToLower(ListedSession{Session: s.ID, Dir: s.Dir, Name: s.Name}.ShownName().Name)
	if strings.HasPrefix(strings.ToLower(s.ID), f.typed) || strings.Contains(dir, f.typed) || strings.Contains(name, f.typed) {
		f.found = append(f.found, s)
	}
}

func sessionsNamed(s ledger.Summary) (ids []string, might bool) {
	for _, a := range s.Accounts {
		ids = append(ids, a.SessionIDs...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), s.Unnamed() > 0
}

func dayOf(date string) LedgerDay {
	start, _, _ := dayfile.Day(date)
	return Today(start)
}
