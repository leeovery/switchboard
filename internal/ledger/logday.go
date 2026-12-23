package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
)

const (
	// Raise it when a head's own fields are kept differently: heads of another version are built
	// again. The side and the chunks' meta have their builder's own version.
	logdayVersion              = 3
	logdayPrefix, logdaySuffix = "logday-", ".json.gz"
	logdaySide, logdayChunks   = "side", "chunks"
)

func logdayFile(dir, date string) string {
	return filepath.Join(dir, logdayPrefix+date+logdaySuffix)
}

// nil if there's none, or it can't be looked at.
func (d days) dayHeadInfo(date string) fs.FileInfo {
	info, err := os.Stat(logdayFile(d.files.Dir, date))
	if err != nil {
		return nil
	}
	return info
}

// A head is derived and disposable: the day's lines are the truth, and are read instead if
// dayHeadStands, or rowsStand for its rows, says no. Body is the version of the side and rows,
// their builder's. RestsOn gives each neighbouring day whose files held a line of this one, with
// the lines it kept then. Oversized: the side and rows inflate past storedMax, so neither is kept.
type DayHead struct {
	Body         int
	Day          string
	Start, End   time.Time
	SummaryLines int
	Lines        int
	RestsOn      map[string]int
	Rows         DayRows
	Side         json.RawMessage
	Oversized    bool
}

func (h DayHead) against() builtAgainst {
	return builtAgainst{day: h.Day, start: h.Start, end: h.End, summaryLines: h.SummaryLines}
}

// It means resting on the head reads what the day's lines would. A line filed late under a
// neighbouring day, by a writer in another time zone, is told only once that day's digest is
// rebuilt: until then, within a day, the head stands without it.
func (g digestGrounds) dayHeadStands(head DayHead) bool {
	return g.current(head.against()) && g.restsOn(head.RestsOn) && g.alone(head.Day)
}

// The file's JSON. Side and Chunks must stay last: dayHeadIn reads the rest by stopping at
// whichever comes first. From and To are nanoseconds since the Unix epoch.
type storedDayHead struct {
	Version      int             `json:"version"`
	Body         int             `json:"body"`
	Day          string          `json:"day"`
	From         int64           `json:"from"`
	To           int64           `json:"to"`
	SummaryLines int             `json:"summary_lines,omitzero"`
	Lines        int             `json:"lines,omitzero"`
	RestsOn      map[string]int  `json:"rests_on,omitzero"`
	RowsSize     int64           `json:"rows_size,omitzero"`
	Rows         int             `json:"rows,omitzero"`
	Side         json.RawMessage `json:"side,omitempty"`
	Chunks       []storedChunk   `json:"chunks,omitempty"`
}

func (h DayHead) stored() storedDayHead {
	return storedDayHead{
		Version: envelopeOf(logdayVersion, h.Oversized), Body: h.Body, Day: h.Day, From: h.Start.UnixNano(), To: h.End.UnixNano(),
		SummaryLines: h.SummaryLines, Lines: h.Lines, RestsOn: h.RestsOn, RowsSize: h.Rows.Size, Rows: h.Rows.Count, Side: h.Side,
		Chunks: listAs(h.Rows.Chunks, RowsChunk.stored),
	}
}

func (s storedDayHead) dayHead() DayHead {
	return DayHead{
		Body: s.Body, Day: s.Day, Start: time.Unix(0, s.From), End: time.Unix(0, s.To),
		SummaryLines: s.SummaryLines, Lines: s.Lines, RestsOn: s.RestsOn,
		Rows: DayRows{Size: s.RowsSize, Count: s.Rows, Chunks: listAs(s.Chunks, storedChunk.chunk)}, Side: s.Side, Oversized: s.oversized(),
	}
}

func (s storedDayHead) oversized() bool {
	return s.Version == envelopeOf(logdayVersion, true)
}

// The rows are written before the head. If a build stops between the two, the rows' size or CRCs
// don't match the old head: its day is due again, or, at the same size, readers use the day's
// lines. errStoredTooLarge means nothing was written.
func (d days) writeDay(head DayHead, chunks []BuiltChunk) (DayHead, error) {
	file, rows := rowsFileOf(chunks)
	head.Rows = rows
	data, err := head.file(d.storedMost())
	if err != nil {
		return DayHead{}, err
	}
	if err := d.writeRows(head.Day, file); err != nil {
		return DayHead{}, fmt.Errorf("rows of %s: %w", head.Day, err)
	}
	return head, atomicfile.Write(logdayFile(d.files.Dir, head.Day), data, 0o600)
}

func (h DayHead) file(most int64) ([]byte, error) {
	if _, _, ok := dayfile.Day(h.Day); !ok {
		return nil, fmt.Errorf("head of %q: not a date", h.Day)
	}
	data, err := gzippedJSON(h.stored(), most)
	if err != nil {
		return nil, fmt.Errorf("head of %s: %w", h.Day, err)
	}
	return data, nil
}

var errNotTheDaysHead = errors.New("not the day's head")

var errDayHeadOversized = errors.New("a day head too large to keep")

var errDayHeadOutdated = errors.New("a day head of another version")

// It fails with fs.ErrNotExist, errDayHeadOutdated, errDayHeadOversized or errNotTheDaysHead. The
// other fields are judged first, so another version's side and chunks are never read.
func (d days) dayHead(date string, body int) (DayHead, error) {
	head, err := d.dayHeadRead(date, body, dayHeadIn, storedIn[storedDayHead](d.storedMost()))
	if err == nil && head.Oversized {
		return DayHead{}, errDayHeadOversized
	}
	return head, err
}

// Neither the side nor the chunks are read, so a file damaged after the other fields still gives
// them.
func (d days) sidelessHead(date string, body int) (DayHead, error) {
	return d.dayHeadRead(date, body, dayHeadIn)
}

func (d days) dayHeadRead(date string, body int, reads ...func(io.Reader) (storedDayHead, error)) (DayHead, error) {
	stored, err := storedRead(logdayFile(d.files.Dir, date), func(s storedDayHead, err error) error { return s.judged(date, body, err) }, reads...)
	if err != nil {
		return DayHead{}, err
	}
	return stored.dayHead(), nil
}

func dayHeadIn(r io.Reader) (storedDayHead, error) {
	return storedHeadIn[storedDayHead](r, logdaySide, logdayChunks)
}

// err is the read's own failure.
func (s storedDayHead) judged(date string, body int, err error) error {
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", errNotTheDaysHead, err)
	case s.Version != logdayVersion && !s.oversized(), s.Body != body:
		return fmt.Errorf("%w: version %d, its side's %d", errDayHeadOutdated, s.Version, s.Body)
	case s.Day != date:
		return fmt.Errorf("%w: it's of %q", errNotTheDaysHead, s.Day)
	}
	return nil
}

// false if no head that stands is held: the reader then reads the day's lines.
func (f *Follower) DaySide(date string, body int) (json.RawMessage, bool) {
	head, err := f.days.dayHead(date, body)
	if err != nil || !f.grounds().dayHeadStands(head) {
		return nil, false
	}
	return head.Side, true
}

func (f *Follower) grounds() digestGrounds {
	look := followerLook{f: f}
	return digestGrounds{kept: look.kept, heads: look.head}
}

// The one read both Follower.Day and a day's head take, so a head is built of exactly the lines Day
// gives. The neighbouring days' files are read too, as a change of time zone, or a request over
// midnight, files a line under another date. faults may be nil.
func (d days) day(date string, now time.Time, take func(filedHeld) bool, faults *dayfile.Faults) {
	day, ok := dayfile.DayBounds(date)
	if !ok {
		return
	}
	within := func(h filedHeld) bool { return day.Holds(h.At) && !h.At.After(now) }
	d.lines(day.FileDates(), lineHeldIn, within, take, faults, "day", date)
}

var errDayUnread = errors.New("its files, or those of the days either side of it, can't all be read for now")

// head has no side or chunks. settled is how the neighbours' digests looked when the head was last
// built or found to stand, nil if neither.
type seenHead struct {
	file    fs.FileInfo
	head    DayHead
	settled *digestsBeside
}

type digestsBeside struct {
	before, after fs.FileInfo
}

func (d days) digestsBeside(date string) digestsBeside {
	before, after := beside(date)
	return digestsBeside{before: d.digestInfo(before), after: d.digestInfo(after)}
}

func (b digestsBeside) same(other digestsBeside) bool {
	return dayfile.SameAs(b.before, other.before) && dayfile.SameAs(b.after, other.after)
}

func (s seenHead) settledAmong(around digestsBeside) bool {
	return s.settled != nil && s.settled.same(around)
}

// Newest first, as no head rests on another: yesterday's soon stands.
func (d *digesting) logdayDue(ctx context.Context, dates []string, now time.Time, paced bool) {
	view := d.view()
	for _, date := range slices.Backward(dates) {
		if ctx.Err() != nil {
			return
		}
		if d.headDue(date, view) {
			builtPaced(ctx, paced, func() { d.buildHead(ctx, date, view, now) })
		}
	}
}

// A head that's current but doesn't stand is built again only when a neighbour's digest changes,
// not at every pass: it may not stand even then. An oversized head that releases up to 1.5.1 wrote,
// though none can read it, stays until its day changes: its side goes unread here.
func (d *digesting) headDue(date string, view writerLook) bool {
	day := view.day(date)
	if _, known := day.kept(); day.look.none || !known {
		return false
	}
	seen, held := d.seen(date)
	grounds := digestGrounds{kept: view.kept, heads: view.head}
	around := d.days.digestsBeside(date)
	switch {
	case !held || !grounds.current(seen.head.against()):
		return true
	case seen.settledAmong(around) && d.days.rowsHeld(date, seen.head.Rows.Size):
		return false
	case !d.days.rowsStand(grounds, seen.head):
		return true
	}
	d.settle(date, around)
	return false
}

// false if no head that reads is held. Its side and chunks aren't read.
func (d *digesting) seen(date string) (seenHead, bool) {
	file := d.days.dayHeadInfo(date)
	if s, ok := d.heads[date]; ok && file != nil && dayfile.SameAs(s.file, file) {
		return s, true
	}
	delete(d.heads, date)
	head, err := d.days.sidelessHead(date, d.digester.RowsVersion())
	if err != nil {
		return seenHead{}, false
	}
	d.see(date, file, head, nil)
	return d.heads[date], true
}

// The side and chunks are let go of. settled may be nil.
func (d *digesting) see(date string, file fs.FileInfo, head DayHead, settled *digestsBeside) {
	head.Side, head.Rows.Chunks = nil, nil
	d.heads[date] = seenHead{file: file, head: head, settled: settled}
}

func (d *digesting) settle(date string, around digestsBeside) {
	s := d.heads[date]
	s.settled = &around
	d.heads[date] = s
}

// If the day changed while the head was built, nothing is written and it's due again.
func (d *digesting) buildHead(ctx context.Context, date string, view writerLook, now time.Time) {
	day := view.day(date)
	head, chunks, err := d.headOf(ctx, date, view, now)
	switch {
	case ctx.Err() != nil || !d.days.lookAt(date).same(day.look):
		return
	case err == nil:
		oversized := head
		oversized.Side, oversized.Oversized = nil, true
		if head, err = d.days.writeDay(head, chunks); errors.Is(err, errStoredTooLarge) {
			head, err = d.days.writeDay(oversized, nil)
		}
	}
	if err != nil {
		d.headsWarned.warn(d.days.logger, date, day.look, "can't build the request ledger's head of a day", "error", err)
		return
	}
	delete(d.headsWarned, date)
	if file := d.days.dayHeadInfo(date); file != nil {
		around := d.days.digestsBeside(date)
		d.see(date, file, head, &around)
	}
	d.days.logger.Info("built the head of a day of the request ledger", "day", date, "lines", head.Lines, "chunks", len(head.Rows.Chunks), "oversized", head.Oversized)
}

// view's counts of the neighbours' lines are taken before any line is read, so one filed since
// stops the head standing. The builder must give a row for each line, as no head without them
// stands.
func (d *digesting) headOf(ctx context.Context, date string, view writerLook, now time.Time) (DayHead, []BuiltChunk, error) {
	day, _ := dayfile.DayBounds(date)
	summaryLines, _ := view.kept(date)
	head := DayHead{Body: d.digester.RowsVersion(), Day: date, Start: day.Start, End: day.End, SummaryLines: summaryLines}
	kept := keptBeside(date, view.kept)
	gave := make(map[string]bool)
	build := d.digester.Day()
	faults := dayfile.NewFaults(nil)
	d.days.day(date, now, func(h filedHeld) bool {
		build.Take(h.Line)
		head.Lines++
		gave[h.under] = true
		return ctx.Err() == nil
	}, faults)
	switch {
	case ctx.Err() != nil:
		return DayHead{}, nil, fmt.Errorf("the lines of %s: %w", date, ctx.Err())
	case faults.Any(day.FileDates()):
		return DayHead{}, nil, fmt.Errorf("the lines of %s: %w", date, errDayUnread)
	}
	built, err := build.Built()
	switch {
	case err != nil:
		return DayHead{}, nil, fmt.Errorf("the side and rows of %s: %w", date, err)
	case rowsIn(built.Chunks) != head.Lines:
		return DayHead{}, nil, fmt.Errorf("the rows of %s: %d built of %d lines, want one a line", date, rowsIn(built.Chunks), head.Lines)
	}
	head.Side, head.RestsOn = built.Side, restingOn(kept, gave)
	return head, built.Chunks, nil
}

// Recorded of a neighbour whose files gave a line but whose lines couldn't be told. No day keeps
// this many, so the head doesn't stand until it's built again. Recording nothing would let it stand
// once that day, and the line with it, was pruned.
const untold = -1

// The day after is left out if it can't be told, as while it's today: a head stands meanwhile, as
// alone allows.
func keptBeside(date string, kept func(date string) (int, bool)) map[string]int {
	before, after := beside(date)
	lines := map[string]int{before: untold}
	if n, known := kept(before); known {
		lines[before] = n
	}
	if n, known := kept(after); known {
		lines[after] = n
	}
	return lines
}

// nil if no neighbour gave a line.
func restingOn(kept map[string]int, gave map[string]bool) map[string]int {
	on := make(map[string]int, len(kept))
	for date, lines := range kept {
		switch {
		case !gave[date]:
		case lines > 0:
			on[date] = lines
		default:
			on[date] = untold
		}
	}
	if len(on) == 0 {
		return nil
	}
	return on
}
