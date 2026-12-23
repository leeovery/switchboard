// Package events keeps the router's events across restarts, in files a day,
// and reads them back with no router.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	// Past this many lines waiting, they're dropped rather than hold the router up.
	queue = 1024
	// A longer line, which no event makes, is skipped without being held.
	lineMax = 1 << 16
)

// Line is a version of an event. Run is when its router started, which tells
// two runs' ids apart. Fields may be added, never renamed.
type Line struct {
	status.Event
	Run time.Time `json:"run"`
}

// In reads a line of the files, reporting false if it isn't an event.
func In(data []byte) (Line, bool) {
	var line Line
	if json.Unmarshal(data, &line) != nil || !line.valid() {
		return Line{}, false
	}
	return line, true
}

// Held is a line with its JSON as filed, fields a later release added included.
type Held struct {
	Line
	JSON json.RawMessage
}

func HeldIn(data []byte) (Held, bool) {
	line, ok := In(data)
	if !ok {
		return Held{}, false
	}
	return Held{Line: line, JSON: slices.Clone(data)}, true
}

func (h Held) Filed() ([]byte, error) {
	if h.JSON != nil {
		return h.JSON, nil
	}
	return Marshal(h.Line)
}

// Marshal returns line as the router files it, anything shaped like a token
// hidden.
func Marshal(line Line) ([]byte, error) {
	data, err := json.Marshal(line)
	if err != nil {
		return nil, fmt.Errorf("put an event as JSON: %w", err)
	}
	// A token shows whole in JSON, as its characters aren't escaped, and what
	// hides it needs no escaping.
	return []byte(redact.Text(string(data))), nil
}

func (l Line) valid() bool {
	return !l.Run.IsZero() && l.ID > 0 && !l.At.IsZero() && l.Kind != ""
}

// Lines alike but for their pool are one event to an import: each Mac's move to
// pools gave older pins and autos its own first pool.
func Files(dir string, logger *slog.Logger) *dayfile.Files {
	return &dayfile.Files{Dir: dir, Prefix: "events", Name: "router's events", LineMax: lineMax, Logger: logger, Key: dayfile.Without("pool")}
}

// Writer files each line under the local day it's written on, not its event's.
type Writer struct {
	writer *dayfile.Writer[Line]
	now    func() time.Time
	logger *slog.Logger
	// Only Run's goroutine touches unwritable.
	unwritable bool
}

func Open(dir string, keep time.Duration, now func() time.Time, logger *slog.Logger) *Writer {
	w := &Writer{now: now, logger: logger}
	w.writer = dayfile.NewWriter(Files(dir, logger), w.lines, dayfile.WriterOptions{Queue: queue, Keep: keep, Now: now, Items: "events"})
	return w
}

// Note never waits, and drops the line if the queue is full. line, its windows
// included, is the writer's from then on. A changed event is noted again whole.
func (w *Writer) Note(line Line) {
	w.writer.Note(line)
}

func (w *Writer) Files() *dayfile.Files {
	return w.writer.Files()
}

// Run writes what's noted until ctx ends, then what's still queued.
func (w *Writer) Run(ctx context.Context) {
	w.writer.Run(ctx)
}

func (w *Writer) Import(ctx context.Context, date, staged string) (dayfile.Imported, error) {
	return w.writer.Import(ctx, date, staged)
}

func (w *Writer) TendNow(ctx context.Context) error {
	return w.writer.TendNow(ctx)
}

func (w *Writer) lines(line Line) dayfile.Lines {
	data, err := Marshal(line)
	if err != nil {
		if !w.unwritable {
			w.logger.Warn("router's events can't hold a line; it goes unwritten", "event", line.ID, "error", err)
		}
		w.unwritable = true
		return nil
	}
	lines := make(dayfile.Lines)
	lines.Add(w.now(), data)
	return lines
}
