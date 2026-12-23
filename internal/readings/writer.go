package readings

import (
	"context"
	"encoding/json"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// Past this many takings in waiting, readings are dropped rather than hold the
// router up.
const queue = 1024

type Writer struct {
	writer *dayfile.Writer[[]Reading]
	files  *dayfile.Files
	// Only Run's goroutine touches unwritable.
	unwritable bool
}

// Open returns a writer that keeps a day's file for keep after it ends. pruning
// and held may be nil: nothing is pruned while held reports true.
func Open(files *dayfile.Files, keep time.Duration, now func() time.Time, pruning func(now time.Time, keep time.Duration), held func() bool) *Writer {
	w := &Writer{files: files}
	w.writer = dayfile.NewWriter(files, w.lines, dayfile.WriterOptions{Queue: queue, Keep: keep, Now: now, Items: "readings", Pruning: pruning,
		Held: held})
	return w
}

func (w *Writer) Note(taken []Reading) bool {
	return w.writer.Note(taken)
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

func (w *Writer) RoundAgain() {
	w.writer.RoundAgain()
}

func (w *Writer) lines(taken []Reading) dayfile.Lines {
	lines := make(dayfile.Lines)
	for _, r := range taken {
		line, err := json.Marshal(r)
		if err != nil {
			if !w.unwritable {
				w.files.Logger.Warn("readings history can't hold a reading; it goes unwritten", "account", r.Account, "window", r.Key, "error", err)
			}
			w.unwritable = true
			continue
		}
		lines.Add(r.At, line)
	}
	return lines
}
