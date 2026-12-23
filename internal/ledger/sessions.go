package ledger

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// It reads today's sessions and those with the given ids, each resting as rest says, or on its
// newest state that stands if rest is nil. take, which may be nil, gets every line read, of any
// session, not in time order. With in given, each rests on its state in that pool alone, but Lines
// are of every pool, for the caller to choose from.
func (f *Follower) Sessions(in RoutedIn, ids []string, rest func(id string) Rest, take func(date string, l Line)) map[string]SessionFrom {
	read, l, near := f.readingNear(in, take)
	read.days(f.days, near, nil)
	return f.asOf(l, near, wanting(read.today(dayfile.DayStart(read.now.Local(), 0)), ids), rest, read)
}

// The near days are read for these ids alone, so another session that ran today for weeks costs
// nothing.
func (f *Follower) SessionsOf(in RoutedIn, ids []string, rest func(id string) Rest, take func(date string, l Line)) map[string]SessionFrom {
	read, l, near := f.readingNear(in, take)
	return f.asOf(l, near, wanting(make(map[string]bool), ids), rest, read)
}

func (f *Follower) readingNear(in RoutedIn, take func(date string, l Line)) (*sessionsRead, *sessionsLookup, []string) {
	read, l := newSessionsRead(f.now(), take), f.lookup(in)
	return read, l, l.nearDays(read.now)
}

// No earlier day is looked at if no session is wanted.
func (f *Follower) asOf(l *sessionsLookup, near []string, wanted map[string]bool, rest func(id string) Rest, read *sessionsRead) map[string]SessionFrom {
	var dates []string
	if len(wanted) > 0 {
		dates = f.datesBefore(near[0], read.now)
	}
	return l.asOf(dates, near, wanted, rest, read)
}

// It adds to wanted itself.
func wanting(wanted map[string]bool, ids []string) map[string]bool {
	for _, id := range ids {
		wanted[id] = true
	}
	return wanted
}

func (f *Follower) datesBefore(date string, now time.Time) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	first, err := f.firstDay(now)
	return f.days.datesBefore(date, first, err, now)
}

// If the ledger can't be looked at, none.
func (d days) datesBefore(date string, first time.Time, err error, now time.Time) []string {
	began, _, err := Begins(first, err, now)
	if err != nil {
		d.logger.Warn("can't read the request ledger", "dir", d.files.Dir, "error", err)
		return nil
	}
	before, _, _ := dayfile.Day(date)
	return dayfile.Span(began, dayfile.DayStart(before, -1))
}

// held is by session. daysRead and failed are by date. No line arrived after now.
type sessionsRead struct {
	take     func(date string, l Line)
	now      time.Time
	held     map[string][]filed
	read     int
	daysRead map[string]bool
	failed   map[string]bool
}

func newSessionsRead(now time.Time, take func(date string, l Line)) *sessionsRead {
	return &sessionsRead{take: take, now: now, held: make(map[string][]filed), daysRead: make(map[string]bool), failed: make(map[string]bool)}
}

// place is among all the lines read, not the day's.
type filed struct {
	*Line
	date  string
	place int
}

// Days are read side by side, but taken in in the order given, as if one after another. Each day is
// read once: its first read must have kept every line a later one wants. A nil keep keeps every
// session's.
func (r *sessionsRead) days(d days, dates []string, keep map[string]bool) {
	var unread []string
	for _, date := range dates {
		if !r.daysRead[date] {
			r.daysRead[date] = true
			unread = append(unread, date)
		}
	}
	readAhead(unread, runtime.GOMAXPROCS(0), func(date string) dayRead { return r.day(d, date, keep) }, func(date string, read dayRead) {
		if read.failed {
			r.failed[date] = true
		}
		for _, l := range read.lines {
			if r.take != nil {
				r.take(date, *l)
			}
			if kept(l, keep) {
				r.held[l.Session] = append(r.held[l.Session], filed{Line: l, date: date, place: r.read})
			}
			r.read++
		}
	})
}

// No more than ahead days are held unread, so one slow day can't leave every day of a long keep in
// memory. ahead must be 1 or more.
func readAhead[T any](dates []string, ahead int, read func(date string) T, take func(date string, got T)) {
	got := make([]chan T, len(dates))
	var reads sync.WaitGroup
	defer reads.Wait()
	begin := func(i int) {
		if i < len(dates) {
			got[i] = make(chan T, 1)
			reads.Go(func() { got[i] <- read(dates[i]) })
		}
	}
	for i := range ahead {
		begin(i)
	}
	for i, date := range dates {
		day := <-got[i]
		begin(i + ahead)
		take(date, day)
	}
}

// failed is whether one of the day's files couldn't be read.
type dayRead struct {
	lines  []*Line
	failed bool
}

// Lines not kept are read for their sessions alone, unless take wants them. A day with no files
// isn't a failure.
func (r *sessionsRead) day(d days, date string, keep map[string]bool) dayRead {
	decode := lineIn
	if r.take == nil && keep != nil {
		decode = keptLineIn(keep)
	}
	var lines []*Line
	_, unread, err := dayfile.ReadDay(d.files, date, decode, func(l Line) bool {
		if !l.At.After(r.now) && (r.take != nil || kept(&l, keep)) {
			lines = append(lines, new(l))
		}
		return true
	})
	if unread > 0 {
		d.logger.Warn("request ledger lines unread", "day", date, "lines", unread)
	}
	failed := err != nil && !errors.Is(err, fs.ErrNotExist)
	if failed {
		d.logger.Warn("can't read the request ledger", "day", date, "error", err)
	}
	return dayRead{lines: lines, failed: failed}
}

// A nil keep keeps every session's.
func kept(l *Line, keep map[string]bool) bool {
	return l.Session != "" && (keep == nil || keep[l.Session])
}

// A line of another session gives an empty Line and true: decoding only the wanted ones is far
// quicker on a busy day.
func keptLineIn(keep map[string]bool) func(data []byte) (Line, bool) {
	return func(data []byte) (Line, bool) {
		var of struct {
			Session string `json:"session"`
		}
		if json.Unmarshal(data, &of) != nil {
			return Line{}, false
		}
		if !keep[of.Session] {
			return Line{}, true
		}
		return lineIn(data)
	}
}

func (r *sessionsRead) today(start time.Time) map[string]bool {
	sessions := make(map[string]bool)
	for id, lines := range r.held {
		if slices.ContainsFunc(lines, func(l filed) bool { return l.Counted() && !l.At.Before(start) }) {
			sessions[id] = true
		}
	}
	return sessions
}

// It sorts held in place.
func oldestFirst(held []filed) []Line {
	slices.SortFunc(held, func(a, b filed) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.date, b.date), cmp.Compare(a.place, b.place))
	})
	lines := make([]Line, len(held))
	for i, h := range held {
		lines[i] = *h.Line
	}
	return lines
}
