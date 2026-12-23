package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/readings"
)

// It reads the ledger from its files, with no router. A day not summarised, as today, is summarised
// as it's read, never written.
type Reader struct {
	days     days
	now      func() time.Time
	unlisted failing
}

func NewReader(stateDir string, now func() time.Time, caps Caps, logger *slog.Logger, opts ...Option) *Reader {
	d, _ := daysIn(stateDir, caps, logger)
	d.firstPool = optionsOf(opts).firstPool
	return &Reader{days: d, now: now}
}

func daysIn(stateDir string, caps Caps, logger *slog.Logger) (d days, history *dayfile.Files) {
	history = readings.Files(readings.Dir(stateDir), logger)
	return days{files: Files(Dir(stateDir), logger), history: HistoryIn(history), caps: caps, logger: logger}, history
}

// files may be nil, as before the router opens its history: it then holds no readings.
func HistoryIn(files *dayfile.Files) History {
	return filedHistory{files: files}
}

type filedHistory struct {
	files *dayfile.Files
}

func (h filedHistory) Between(from, to time.Time, faults *dayfile.Faults) iter.Seq[readings.Reading] {
	if h.files == nil {
		return readNone
	}
	return readings.Between(h.files, from, to, faults)
}

func (h filedHistory) Dates() ([]string, error) {
	if h.files == nil {
		return nil, nil
	}
	return h.files.All()
}

// It lists the history once, when first asked, which mustn't be while a read of it is under way. If
// it can't be listed, every day is taken as held.
func (d days) reaching(list func() ([]string, error), unlisted *failing) func(date string) reach {
	listing := sync.OnceValue(func() func(date string) reach {
		dates, err := list()
		unlisted.note(d.logger, "can't read the readings history", err)
		if err != nil {
			return func(string) reach { return everyReach }
		}
		return readingsHeld(dates).reach
	})
	return func(date string) reach { return listing()(date) }
}

// A failure is warned of once, until one succeeds. It's safe for concurrent use.
type failing struct {
	warned atomic.Bool
}

// err is nil for a success.
func (f *failing) note(logger *slog.Logger, msg string, err error, args ...any) {
	if err == nil {
		f.warned.Store(false)
		return
	}
	if !f.warned.Swap(true) {
		logger.Warn(msg, slices.Concat(args, []any{"error", err})...)
	}
}

// JSON is the line as written, with any field a later release added. It's nil from a Follower's
// Today and Day.
type Held struct {
	Line
	JSON json.RawMessage
}

// under is the date of the file it's in, which may be a day off the one it arrived on.
type filedHeld struct {
	Held
	under string
}

// Oldest first by arrival. Lines are written as requests end, so a file isn't in this order.
func (r *Reader) Lines(from time.Time) iter.Seq[Held] {
	return func(yield func(Held) bool) {
		now := r.now()
		within := func(h filedHeld) bool { return !h.At.Before(from) && !h.At.After(now) }
		r.days.lines(dayfile.Dates(r.days.start(from, now), now), heldIn, within, func(h filedHeld) bool { return yield(h.Held) }, nil)
	}
}

// dates must be oldest first. faults may be nil. args are logged before the count of unread lines.
func (d days) lines(dates []string, decode func([]byte) (Held, bool), within, take func(filedHeld) bool, faults *dayfile.Faults, args ...any) {
	filed := func(date string, data []byte) (filedHeld, bool) {
		h, ok := decode(data)
		return filedHeld{Held: h, under: date}, ok
	}
	if unread := dayfile.ReadDated(d.files, dates, filed, arrived, within, take, faults); unread > 0 {
		d.logger.Warn("request ledger lines unread", slices.Concat(args, []any{"lines", unread})...)
	}
}

// Never before the ledger's first day. If that can't be told, from.
func (d days) start(from, now time.Time) time.Time {
	first, err := d.first()
	return d.startFrom(first, err, from, now)
}

func (d days) startFrom(first time.Time, err error, from, now time.Time) time.Time {
	began, _, err := Begins(first, err, now)
	switch {
	case err != nil:
		d.logger.Warn("can't read the request ledger", "dir", d.files.Dir, "error", err)
		return from
	case began.After(from):
		return began
	}
	return from
}

// Every reader must take the ledger to begin here. none means it holds no day yet, or none before
// tomorrow, so began is today: ask again later.
func Begins(first time.Time, err error, now time.Time) (began time.Time, none bool, failed error) {
	switch {
	case errors.Is(err, fs.ErrNotExist), err == nil && first.After(now):
		return dayfile.DayStart(now.Local(), 0), true, nil
	case err != nil:
		return time.Time{}, false, err
	}
	return first, false, nil
}

func (d days) first() (time.Time, error) {
	listing, err := d.listed()
	if err != nil {
		return time.Time{}, err
	}
	start, _, _ := dayfile.Day(listing.first)
	return start, nil
}

// lines and built are sorted, each once. first is the earliest day of lines or summaries. built are
// the days with files built from lines.
type dayListing struct {
	lines []string
	first string
	built []string
}

// With fs.ErrNotExist, for no day, it still gives built, for those files to be deleted.
func (d days) listed() (dayListing, error) {
	entries, err := d.files.List()
	if err != nil {
		return dayListing{}, err
	}
	var listing dayListing
	var summaries []string
	for _, e := range entries {
		if date, ok := d.files.DateOf(e.Name()); ok {
			listing.lines = append(listing.lines, date)
		} else if date, ok := datedName(e.Name(), summaryPrefix, summarySuffix); ok {
			summaries = append(summaries, date)
		} else if date, ok := builtName(e.Name()); ok {
			listing.built = append(listing.built, date)
		}
	}
	slices.Sort(listing.built)
	listing.built = slices.Compact(listing.built)
	held := append(slices.Clone(listing.lines), summaries...)
	if len(held) == 0 {
		return dayListing{built: listing.built}, fmt.Errorf("the request ledger holds no day: %w", fs.ErrNotExist)
	}
	slices.Sort(listing.lines)
	listing.lines, listing.first = slices.Compact(listing.lines), slices.Min(held)
	return listing, nil
}

// A ledger with no day is false too, but isn't warned of.
func (d days) listedNoting(unlisted *failing) (dayListing, bool) {
	listing, err := d.listed()
	failed := err
	if errors.Is(err, fs.ErrNotExist) {
		failed = nil
	}
	unlisted.note(d.logger, "can't read the request ledger", failed, "dir", d.files.Dir)
	return listing, err == nil
}

func heldIn(data []byte) (Held, bool) {
	line, ok := lineIn(data)
	if !ok {
		return Held{}, false
	}
	return Held{Line: line, JSON: slices.Clone(data)}, true
}

func arrived(h filedHeld) time.Time {
	return h.At
}

// Oldest first, the last today's.
func (r *Reader) Days(from time.Time) []Summary {
	now := r.now()
	return r.summaries(dayfile.Span(r.days.start(from, now), now), now)
}

// Dates before the ledger's first day, or after today, are left out.
func (r *Reader) DaysOn(dates []string) []Summary {
	now := r.now()
	on := datesFrom(dates, func(from time.Time) time.Time { return r.days.start(from, now) }, now)
	if len(on) == 0 {
		return nil
	}
	return r.summaries(on, now)
}

// fs.ErrNotExist if the ledger holds none.
func (r *Reader) FirstDay(time.Time) (time.Time, error) {
	return r.days.first()
}

func (r *Reader) summaries(dates []string, now time.Time) []Summary {
	days := make([]Summary, len(dates))
	var due []dueDay
	var at []int
	reachOf := r.days.reaching(r.days.history.Dates, &r.unlisted)
	for i, date := range dates {
		summary, stands := r.standing(date)
		if stands {
			days[i] = *summary
			continue
		}
		due, at = append(due, dueDay{date: date, held: summary, asOf: now, reach: reachOf(date)}), append(at, i)
	}
	for k, summary := range readingAhead(r.days.history, due, r.summarised, nil) {
		days[at[k]] = summary
	}
	return days
}

// If it doesn't stand, the summary is still given, for a new one to know no less. A day with no
// lines stands whatever its version, as only the router remakes it, and one that can't be told is
// taken as it stands. It marks nothing: summaries are the router's to write.
func (r *Reader) standing(date string) (*Summary, bool) {
	held, ok := r.days.readable(date)
	if !ok {
		return nil, false
	}
	stat, none, marked, err := r.days.glance(date, held.stamp)
	stands := none || marked
	if err == nil && !stands {
		stands, err = r.days.stands(held.Summary, stat)
	}
	if err != nil {
		r.days.logger.Warn("can't read the request ledger", "day", date, "error", err)
		return &held.Summary, true
	}
	return &held.Summary, stands
}

func (d days) readable(date string) (stamped, bool) {
	held, err := d.held(date)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return stamped{}, false
	case err != nil:
		d.logger.Warn("can't read the request ledger's summary of a day; summarising it from its lines", "day", date, "error", err)
		return stamped{}, false
	}
	return held, true
}

// A file that can't be read is warned of, and the rest are summarised.
func (r *Reader) summarised(day dueDay, read *ahead) Summary {
	summary, err := r.days.summarise(day, read)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.days.logger.Warn("can't read the request ledger", "day", day.date, "error", err)
	}
	return summary
}
