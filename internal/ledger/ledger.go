// Package ledger records each request the router routes, without its content, a file of lines a
// day, and keeps a summary of each day for good once its lines are pruned.
package ledger

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/redact"
)

const (
	dirName = "ledger"
	// A line past this many waiting is dropped, never counted, rather than hold up a request.
	queue = 8192
	// A line with every field at its most, each character escaped, runs to some 450 KiB.
	lineMax = 1 << 20
	// A request in flight at midnight has its line filed under the day it arrived: this leaves it
	// an hour to end.
	summariseAfter               = time.Hour
	summaryPrefix, summarySuffix = "day-", ".json"
	// For a day of no lines: a readings file that never opens again mustn't hold its summary back
	// for good.
	postponeFor = 24 * time.Hour
	// Some three seconds of the heaviest days: the ledger's writer and the readings history's each
	// wait for a round.
	summariseAtOnce = 8
)

func Dir(stateDir string) string {
	return filepath.Join(stateDir, dirName)
}

// Two lines alike but for their pool are one request: each Mac gives its lines from before pools
// its own first pool, and an import merges the two.
func Files(dir string, logger *slog.Logger) *dayfile.Files {
	return &dayfile.Files{Dir: dir, Prefix: "requests", Name: "request ledger", LineMax: lineMax, Logger: logger, Key: dayfile.Without("pool")}
}

func SummaryFile(dir, date string) string {
	return filepath.Join(dir, summaryPrefix+date+summarySuffix)
}

// A link or a directory by a summary's name is left out, so none is followed out of dir.
func SummaryDates(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var dates []string
	for _, e := range entries {
		if date, ok := SummaryDate(e.Name()); ok && e.Type().IsRegular() {
			dates = append(dates, date)
		}
	}
	return dates, nil
}

func SummaryDate(name string) (string, bool) {
	return datedName(name, summaryPrefix, summarySuffix)
}

func datedName(name, prefix, suffix string) (string, bool) {
	date, prefixed := strings.CutPrefix(name, prefix)
	date, suffixed := strings.CutSuffix(date, suffix)
	_, _, dated := dayfile.Day(date)
	return date, prefixed && suffixed && dated
}

type Ledger struct {
	writer *dayfile.Writer[*Line]
	days   days
	// summarising is held by a round, an import and a rename. It's taken before the day files' own
	// lock. left, postponed and failed are guarded by it.
	summarising sync.Mutex
	// left are the summaries warned of and left as they are, by date, each as its file looked then.
	// postponed is when each day whose readings couldn't all be read was first left. Both warn
	// once, and a round keeps only its own.
	left      map[string]fs.FileInfo
	postponed map[string]time.Time
	// Days that failed are passed over till a round leaves none for later, so each is tried and
	// warned of once a pass, not at every round made back to back.
	failed                map[string]bool
	unlisted, unlistedDir failing
	// looked and importing are for tests: a prune may come between the look at a day's files and
	// their read.
	looked    func(date string)
	importing func()
	// Only Run's goroutine touches it.
	unwritable bool
	// nil if the ledger digests no days.
	digesting *digesting
}

func Open(dir string, keep time.Duration, now func() time.Time, history History, caps Caps, logger *slog.Logger, opts ...Option) *Ledger {
	o := optionsOf(opts)
	l := &Ledger{days: days{files: Files(dir, logger), history: history, caps: caps, logger: logger, firstPool: o.firstPool, idlePools: o.idlePools}}
	l.writer = dayfile.NewWriter(l.days.files, l.lines, dayfile.WriterOptions{Queue: queue, Keep: keep, Now: now, Items: "lines", Round: l.round,
		Spare: func(date string) bool { return !l.days.settled(date) }, Held: o.held})
	if o.digester != nil {
		l.digesting = newDigesting(o.digester, l.days, now)
	}
	return l
}

// The ledger has line from then on.
func (l *Ledger) Note(line *Line) {
	l.writer.Note(line)
}

func (l *Ledger) Run(ctx context.Context) {
	var digesting sync.WaitGroup
	defer digesting.Wait()
	if l.digesting != nil {
		digesting.Go(func() { l.digesting.run(ctx) })
	}
	l.writer.Run(ctx)
}

// For tests: it digests on the caller's goroutine, unpaced.
func (l *Ledger) DigestEnded(ctx context.Context, now time.Time) {
	if l.digesting != nil {
		l.digesting.pass(ctx, now, false)
	}
}

func (l *Ledger) lines(line *Line) dayfile.Lines {
	written := line.written()
	data, err := json.Marshal(written)
	if err != nil {
		if !l.unwritable {
			l.days.logger.Warn("request ledger can't hold a line; it goes unwritten", "request", written.Request, "error", err)
		}
		l.unwritable = true
		return nil
	}
	lines := make(dayfile.Lines)
	// JSON escapes none of a token's characters, so a token anywhere in the line shows whole.
	lines.Add(written.At, []byte(redact.Text(string(data))))
	return lines
}

func (l *Ledger) round(now time.Time) {
	if l.SummariseSome(now) {
		l.writer.RoundAgain()
	}
}

// For tests, never a writer's round: it waits for every day.
func (l *Ledger) SummariseEnded(now time.Time) {
	for l.SummariseSome(now) {
	}
}

// A day's first summary is never left for later: more reports that days to be summarised again, as
// under a new version, were. Any goroutine may call it.
func (l *Ledger) SummariseSome(now time.Time) (more bool) {
	return l.summariseSome(now, "")
}

// Call it just before pruning the readings history to keep: it first summarises, however many, the
// days that read what the prune takes, even those that failed earlier in the pass.
func (l *Ledger) SummariseBeforePrune(now time.Time, keep time.Duration) (more bool) {
	oldest, prunes := dayfile.OldestKept(now, keep)
	if !prunes {
		return l.summariseSome(now, "")
	}
	return l.summariseSome(now, dayfile.DateOf(oldest))
}

// kept is the first date a coming prune keeps, "" for no prune.
func (l *Ledger) summariseSome(now time.Time, kept string) (more bool) {
	defer func() {
		if !more {
			l.kickDigesting()
		}
	}()
	l.summarising.Lock()
	defer l.summarising.Unlock()
	defer func() {
		if !more {
			l.failed = nil
		}
	}()
	held, ok := l.listedReadings()
	if !ok {
		return false
	}
	left := make(map[string]fs.FileInfo)
	var whole, again []dueDay
	for _, date := range l.ended(now, held) {
		pruned := held.readsBefore(date, kept)
		if l.failed[date] && !pruned {
			continue
		}
		stands, summary, err := l.days.standing(date, held.reach)
		day := dueDay{date: date, held: summary, asOf: now, reach: held.reach(date)}
		switch {
		case errors.Is(err, errLeftAsItIs):
			left[date] = l.warnLeft(date, err)
		case err != nil:
			l.fail(date, err)
		case !stands && (summary == nil || pruned):
			whole = append(whole, day)
		case !stands:
			again = append(again, day)
		}
	}
	postponed := make(map[string]time.Time)
	l.summariseDue(whole, l.writeSummary, held, postponed)
	more = l.summariseDue(again, atMost(summariseAtOnce, l.writeSummary), held, postponed)
	l.left, l.postponed = left, postponed
	return more
}

func (l *Ledger) fail(date string, err error) {
	l.days.logger.Warn("can't summarise the request ledger", "day", date, "error", err)
	if l.failed == nil {
		l.failed = make(map[string]bool)
	}
	l.failed[date] = true
}

func (l *Ledger) summariseDue(due []dueDay, write func(dueDay, *ahead) error, held readingsHeld, postponed map[string]time.Time) (more bool) {
	for i, err := range readingAhead(l.days.history, due, write, held.holds) {
		more = more || errors.Is(err, errLeftForLater)
		if first, ok := l.written(due[i], err); ok {
			postponed[due[i].date] = first
		}
	}
	return more
}

var errLeftForLater = errors.New("left for a later call")

// A day that fails counts for none of the n, so failing days never keep the rest from their turn.
func atMost(n int, write func(dueDay, *ahead) error) func(dueDay, *ahead) error {
	return func(day dueDay, read *ahead) error {
		if n == 0 {
			return errLeftForLater
		}
		err := write(day, read)
		if err == nil {
			n--
		}
		return err
	}
}

func (l *Ledger) kickDigesting() {
	if l.digesting != nil {
		l.digesting.kick()
	}
}

// Without a listing no day is summarised: a failed one would read as days with no readings.
func (l *Ledger) listedReadings() (readingsHeld, bool) {
	dates, err := l.days.history.Dates()
	l.unlisted.note(l.days.logger, "can't read the readings history; the request ledger's days are summarised once it can be", err)
	return dates, err == nil
}

func (l *Ledger) written(day dueDay, err error) (first time.Time, postponed bool) {
	if errors.Is(err, errLeftForLater) {
		first, postponed = l.postponed[day.date]
		return first, postponed
	}
	if !errors.Is(err, errReadingsUnread) {
		if err != nil {
			l.fail(day.date, err)
		}
		return time.Time{}, false
	}
	first, warned := l.postponed[day.date]
	if !warned {
		l.days.logger.Warn("can't summarise the request ledger", "day", day.date, "error", err)
		first = day.asOf
	}
	return first, true
}

var errLeftAsItIs = errors.New("its lines are gone, so it's left as it is")

func (l *Ledger) warnLeft(date string, err error) fs.FileInfo {
	info, statErr := os.Stat(SummaryFile(l.days.files.Dir, date))
	if statErr != nil {
		info = nil
	}
	if was, warned := l.left[date]; !warned || !dayfile.SameAs(was, info) {
		l.days.logger.Warn("can't read the request ledger's summary of a day; its lines are gone, so it's left as it is", "day", date, "error", err)
	}
	return info
}

// A day with no lines is due only if the readings history covers it, and never before the ledger's
// first day.
func (l *Ledger) ended(now time.Time, held readingsHeld) []string {
	listing, ok := l.days.listedNoting(&l.unlistedDir)
	if !ok {
		return nil
	}
	lastDay := dayfile.DayStart(now.Add(-summariseAfter).Local(), -1)
	last := dayfile.DateOf(lastDay)
	dates := slices.DeleteFunc(listing.lines, func(date string) bool { return date > last })
	if len(held) > 0 {
		from, _, _ := dayfile.Day(max(listing.first, held[0]))
		for _, date := range dayfile.Span(from, lastDay) {
			if held.reach(date).covered {
				dates = append(dates, date)
			}
		}
	}
	slices.Sort(dates)
	return slices.Compact(dates)
}

// held is nil if the day has no summary to replace.
type dueDay struct {
	date  string
	held  *Summary
	asOf  time.Time
	reach reach
}

var errReadingsUnread = errors.New("its readings can't all be read for now; it's left for a later round")

// The files are looked at before they're read, so a line filed in between shows as a change. A day
// of no lines whose summary can't be read gets none: what that held can't be had again. If the
// lines go between the look and the read, it's left to the next round.
func (l *Ledger) writeSummary(day dueDay, read *ahead) error {
	stat, err := l.days.files.Stat(day.date)
	none := errors.Is(err, fs.ErrNotExist)
	if err != nil && !none {
		return err
	}
	if l.looked != nil {
		l.looked(day.date)
	}
	summary, err := l.days.summarise(day, read)
	gone := errors.Is(err, fs.ErrNotExist)
	unread := none && !read.whole(day.date)
	switch {
	case err != nil && !gone:
		return err
	case gone && !none, none && day.held == nil && l.days.holdsSummary(day.date):
		return nil
	case unread && !l.overdue(day):
		return errReadingsUnread
	}
	if err := l.days.mark(summary, stat); err != nil {
		return err
	}
	if unread {
		l.days.logger.Warn("summarised a day of the request ledger from what of its readings could be read; the rest couldn't be for a day", "day", day.date)
		return nil
	}
	l.days.logger.Info("summarised a day of the request ledger", "day", day.date, "lines", summary.linesCounted())
	return nil
}

func (l *Ledger) overdue(day dueDay) bool {
	first, postponed := l.postponed[day.date]
	return postponed && !day.asOf.Before(first.Add(postponeFor))
}

// firstPool and idlePools may be nil. most is storedMax unless a test sets it.
type days struct {
	files     *dayfile.Files
	history   History
	caps      Caps
	logger    *slog.Logger
	firstPool func() string
	idlePools func(account string) (string, bool)
	most      int64
}

func (d days) storedMost() int64 {
	return cmp.Or(d.most, storedMax)
}

var errNotTheDaysSummary = errors.New("not the day's summary")

// stamp is the file's modification time, which stampOf explains.
type stamped struct {
	Summary
	written []byte
	stamp   time.Time
}

func (d days) held(date string) (stamped, error) {
	data, stamp, err := readStamped(SummaryFile(d.files.Dir, date))
	if err != nil {
		return stamped{}, err
	}
	summary, err := summaryIn(data, date)
	if err != nil {
		return stamped{}, err
	}
	return stamped{Summary: summary, written: data, stamp: stamp}, nil
}

func summaryIn(data []byte, date string) (Summary, error) {
	var summary Summary
	if err := json.Unmarshal(data, &summary); err != nil {
		return Summary{}, fmt.Errorf("%w: %w", errNotTheDaysSummary, err)
	}
	if summary.Day != date {
		return Summary{}, fmt.Errorf("%w: it's of %q", errNotTheDaysSummary, summary.Day)
	}
	return summary, nil
}

// One opening gives both, so they're of the same file.
func readStamped(path string) ([]byte, time.Time, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := io.ReadAll(file)
	return data, info.ModTime(), err
}

// Most days are told by a look at their files alone, so a summary damaged in place stands until
// something reads it. held is given if it doesn't stand, for the new one to know no less.
func (d days) standing(date string, reachOf func(date string) reach) (stands bool, held *Summary, err error) {
	info, err := os.Stat(SummaryFile(d.files.Dir, date))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil, nil
	case err != nil:
		return false, nil, err
	}
	stat, none, marked, err := d.glance(date, info.ModTime())
	switch {
	case err != nil:
		return false, nil, err
	case marked || none && !reachOf(date).reads(none):
		return true, nil, nil
	}
	h, err := d.held(date)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil, nil
	case errors.Is(err, errNotTheDaysSummary) && none:
		return false, nil, fmt.Errorf("%w: %w", errLeftAsItIs, err)
	case errors.Is(err, errNotTheDaysSummary):
		d.logger.Warn("can't read the request ledger's summary of a day; summarising it from its lines", "day", date, "error", err)
		return false, nil, nil
	case err != nil:
		return false, nil, err
	}
	if stands, err = d.stands(h.Summary, stat); !stands || err != nil {
		return stands, &h.Summary, err
	}
	if !none && h.leavesUnknown() && linesChanged(h.Bytes, bytesOf(stat)) {
		return false, &h.Summary, nil
	}
	d.remark(h, stat)
	return true, &h.Summary, nil
}

// A line that comes back can name who asked for use the summary holds as unknown, though the files
// hold no more lines than it counted. A day compressed, or never marked, shows no such change.
func linesChanged(was, now Bytes) bool {
	compressed := was.Compressed == 0 && now.Plain == 0
	return was != Bytes{} && was != now && !compressed
}

// none reports a day with neither file.
func (d days) glance(date string, stamp time.Time) (stat dayfile.DayStat, none, marked bool, err error) {
	stat, err = d.files.Stat(date)
	none = errors.Is(err, fs.ErrNotExist)
	if err != nil && !none {
		return stat, false, false, err
	}
	return stat, none, unchanged(date, stat, stamp), nil
}

func (d days) holdsSummary(date string) bool {
	_, err := os.Stat(SummaryFile(d.files.Dir, date))
	return err == nil
}

// A line can be filed under a day already summarised: a request over an hour in flight, a change of
// time zone, a clock set ahead and put right. Lines are never taken away while the day is kept, so
// fewer than the summary counts means some were lost, and it stands. An older version never stands,
// so its day is summarised again even without lines.
func (d days) stands(held Summary, stat dayfile.DayStat) (bool, error) {
	stands, _, err := d.counting(held, stat)
	return stands, err
}

// exact is false if the files hold fewer lines than held counts.
func (d days) counting(held Summary, stat dayfile.DayStat) (stands, exact bool, err error) {
	if stands, told := standsUncounted(held, stat); told {
		return stands, stands, nil
	}
	lines, err := d.files.Count(held.Day)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, held.Lines == 0, nil
	case err != nil:
		return false, false, err
	}
	return lines <= held.Lines, lines == held.Lines, nil
}

// A day's lines are pruned only once it's settled, so none goes uncounted.
func (d days) settled(date string) bool {
	held, err := d.held(date)
	if err != nil {
		return false
	}
	stat, err := d.files.Stat(date)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	stands, err := d.stands(held.Summary, stat)
	return err == nil && stands
}

func standsUncounted(held Summary, stat dayfile.DayStat) (stands, told bool) {
	switch {
	case held.Version < summaryVersion:
		return false, true
	case marked(held, stat):
		return true, true
	}
	return false, false
}

// Bytes are the sizes, so an edit that keeps them shows as no change.
func marked(summary Summary, stat dayfile.DayStat) bool {
	return summary.Bytes == bytesOf(stat)
}

// A day with a plain file never counts as unchanged, as lines are appended to it. Its compressed
// file is written at most once a day, so its time changes with it even at the coarsest clock.
func unchanged(date string, stat dayfile.DayStat, stamp time.Time) bool {
	return stat.PlainSize == 0 && stampOf(date, stat, summaryVersion).Equal(stamp)
}

// The stamp is when the compressed file was last modified, or the day's start if it has neither
// file, plus a second for each version past the first: whole seconds, for file systems that keep no
// finer. A plain file alone gives the zero time.
func stampOf(date string, stat dayfile.DayStat, version int) time.Time {
	var at time.Time
	switch {
	case !stat.CompressedModified.IsZero():
		at = stat.CompressedModified
	case stat.PlainSize == 0:
		at, _, _ = dayfile.Day(date)
	default:
		return time.Time{}
	}
	return at.Add(time.Duration(version-1) * time.Second)
}

// stat must be from before the lines were read.
func (d days) mark(summary Summary, stat dayfile.DayStat) error {
	summary.Bytes = bytesOf(stat)
	data, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	return d.write(summary.Day, data, stat)
}

// Only the bytes are rewritten, so fields a later release added aren't lost.
func (d days) remark(held stamped, stat dayfile.DayStat) {
	if marked(held.Summary, stat) {
		d.stamp(held.Day, stat, summaryVersion)
		return
	}
	data, err := rebytes(held.written, bytesOf(stat))
	if err == nil {
		err = d.write(held.Day, data, stat)
	}
	if err != nil {
		d.logger.Warn("can't mark the request ledger's summary of a day; its lines are counted again at the next round", "day", held.Day, "error", err)
	}
}

func (d days) write(date string, data []byte, stat dayfile.DayStat) error {
	if err := atomicfile.Write(SummaryFile(d.files.Dir, date), append(data, '\n'), 0o600); err != nil {
		return err
	}
	d.stamp(date, stat, summaryVersion)
	return nil
}

// It keeps every other field as written, in its order.
func rebytes(summary []byte, b Bytes) ([]byte, error) {
	fields, err := fieldsOf(summary)
	if err != nil {
		return nil, err
	}
	value, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(fields, func(f field) bool { return f.name == "bytes" })
	if i < 0 {
		i = slices.IndexFunc(fields, func(f field) bool { return f.name == "lines" }) + 1
		fields = slices.Insert(fields, i, field{name: "bytes"})
	}
	fields[i].value = value
	return objectOf(fields), nil
}

type field struct {
	name  string
	value json.RawMessage
}

func fieldsOf(object []byte) ([]field, error) {
	dec := json.NewDecoder(bytes.NewReader(object))
	open, err := dec.Token()
	switch {
	case err != nil:
		return nil, err
	case open != json.Delim('{'):
		return nil, errNotAnObject
	}
	var fields []field
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, err
		}
		f := field{name: name.(string)}
		if err := dec.Decode(&f.value); err != nil {
			return nil, err
		}
		fields = append(fields, f)
	}
	return fields, nil
}

var errNotAnObject = errors.New("not an object")

func objectOf(fields []field) []byte {
	object := []byte{'{'}
	for i, f := range fields {
		if i > 0 {
			object = append(object, ',')
		}
		// A string always marshals.
		name, _ := json.Marshal(f.name)
		object = append(append(append(object, name...), ':'), f.value...)
	}
	return append(object, '}')
}

// Chtimes leaves the time as it is for the zero time, which a day with only a plain file gives.
func (d days) stamp(date string, stat dayfile.DayStat, version int) {
	if err := os.Chtimes(SummaryFile(d.files.Dir, date), time.Time{}, stampOf(date, stat, version)); err != nil {
		d.logger.Warn("can't stamp the request ledger's summary of a day; it's read again at the next round", "day", date, "error", err)
	}
}

// An unopened file fails it, but the summary of what could be read is given all the same; with no
// files, fs.ErrNotExist and the summary of the readings alone.
func (d days) summarise(day dueDay, history *ahead) (Summary, error) {
	var lines, unread int
	var read error
	summary, err := Summarise(day.date, func(yield func(Line) bool) {
		lines, unread, read = dayfile.ReadDay(d.files, day.date, lineIn, yield)
	}, func(from, to time.Time) iter.Seq[readings.Reading] {
		if !day.reach.reads(errors.Is(read, fs.ErrNotExist)) {
			return readNone
		}
		return history.readings(from, to)
	}, day.held, d.caps, day.asOf)
	if err != nil {
		return Summary{}, err
	}
	if unread > 0 {
		d.logger.Warn("request ledger lines unread", "day", day.date, "lines", unread)
	}
	made, held := d.fitted(summary, day.held)
	return made.made(lines, held), read
}

func lineIn(data []byte) (Line, bool) {
	var line Line
	if json.Unmarshal(data, &line) != nil {
		return Line{}, false
	}
	return line, true
}
