package events

import (
	"cmp"
	"fmt"
	"io/fs"
	"iter"
	"log/slog"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// ChangesFor is how many days after it began an event can change and be filed
// again: a week's limit ends by its reset.
const ChangesFor = 8

type Reader struct {
	files  *dayfile.Files
	now    func() time.Time
	logger *slog.Logger
}

func NewReader(stateDir string, now func() time.Time, logger *slog.Logger) *Reader {
	return &Reader{files: Files(ledger.Dir(stateDir), logger), now: now, logger: logger}
}

// Between returns the events from from up to to, each as last filed, oldest
// first. Lines that can't be read are passed over and logged.
func (r *Reader) Between(from, to time.Time) iter.Seq[Line] {
	return func(yield func(Line) bool) {
		for h := range r.HeldBetween(from, to) {
			if !yield(h.Line) {
				return
			}
		}
	}
}

func (r *Reader) HeldBetween(from, to time.Time) iter.Seq[Held] {
	return r.HeldTailing(from, to, Tailed{})
}

// FirstDay fails with fs.ErrNotExist if the files hold no day.
func (r *Reader) FirstDay() (time.Time, error) {
	dates, err := r.files.All()
	switch {
	case err != nil:
		return time.Time{}, fmt.Errorf("list the router's events: %w", err)
	case len(dates) == 0:
		return time.Time{}, fs.ErrNotExist
	}
	start, _, _ := dayfile.Day(dates[0])
	return start, nil
}

// Tailed is a local day read by a follower's tail of its files: Read hands take
// each line and returns how many were unread.
type Tailed struct {
	Date string
	Read func(take func(Held)) (unread int)
}

// HeldTailing is HeldBetween, reading tailed's day through its Read and no later
// day, so the follower goes on from exactly where this ended, missing and
// repeating no line. With no Read it is HeldBetween.
func (r *Reader) HeldTailing(from, to time.Time, tailed Tailed) iter.Seq[Held] {
	return func(yield func(Held) bool) {
		last := to.AddDate(0, 0, ChangesFor)
		if now := r.now(); now.Before(last) {
			last = now
		}
		m := merge{from: from, to: to, held: make(map[key]Held), yield: yield}
		unread := r.read(dayfile.Dates(from, last), tailed, &m)
		if !m.stopped {
			m.handOn(func(Held) bool { return true })
		}
		if unread > 0 {
			r.logger.Warn("lines of the router's events unread", "lines", unread)
		}
	}
}

func (r *Reader) read(dates []string, tailed Tailed, m *merge) (unread int) {
	i := slices.Index(dates, tailed.Date)
	if tailed.Read == nil || i < 0 {
		return dayfile.ReadFiled(r.files, dates, HeldIn, m.hold, m.dayRead)
	}
	unread = dayfile.ReadFiled(r.files, dates[:i], HeldIn, m.hold, m.dayRead)
	if m.stopped {
		return unread
	}
	return unread + tailed.Read(func(h Held) { m.hold(h) })
}

type key struct {
	run int64
	id  int
}

func keyOf(line Line) key {
	return key{run: line.Run.UnixNano(), id: line.ID}
}

type merge struct {
	from, to time.Time
	held     map[key]Held
	yield    func(Held) bool
	// Events before settled have been handed on: no file left can hold a version.
	settled time.Time
	stopped bool
}

func (m *merge) hold(h Held) bool {
	if h.At.Before(m.from) || !h.At.Before(m.to) || h.At.Before(m.settled) {
		return true
	}
	m.held[keyOf(h.Line)] = h
	return true
}

// A later day's file can hold lines from the day before it, after a change of
// time zone, so settled allows for that.
func (m *merge) dayRead(date string) bool {
	start, _, ok := dayfile.Day(date)
	if !ok {
		return true
	}
	m.settled = dayfile.DayStart(start, -ChangesFor)
	return m.handOn(func(h Held) bool { return h.At.Before(m.settled) })
}

func (m *merge) handOn(settled func(Held) bool) bool {
	var ready []Held
	for k, h := range m.held {
		if settled(h) {
			ready = append(ready, h)
			delete(m.held, k)
		}
	}
	slices.SortFunc(ready, oldestFirst)
	for _, h := range ready {
		if !m.yield(h) {
			m.stopped = true
			return false
		}
	}
	return true
}

func oldestFirst(a, b Held) int {
	return cmp.Or(a.At.Compare(b.At), a.Run.Compare(b.Run), cmp.Compare(a.ID, b.ID))
}

// Empty reads as no events, for where there are none to find.
type Empty struct{}

func (Empty) Between(time.Time, time.Time) iter.Seq[Line] {
	return func(func(Line) bool) {}
}

func (Empty) FirstDay() (time.Time, error) {
	return time.Time{}, fs.ErrNotExist
}
