package router

import (
	"cmp"
	"context"
	"iter"
	"slices"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/readings"
)

// Noting a reading never holds the router up: it's queued for run, and lost if
// the queue is full or its write fails.
type history struct {
	now  func() time.Time
	keep time.Duration
	// Called before each daily prune, nil for none: the request ledger
	// summarises the days that have ended while their readings are still there.
	pruning func(now time.Time, keep time.Duration)
	// Holds the prunes back while the move onto made ids holds the request
	// ledger's rounds. nil for never.
	held func() bool
	// Set by open, before run starts.
	files  *dayfile.Files
	writer *readings.Writer
	opened atomic.Bool
}

func newHistory(settings config.History, now func() time.Time) *history {
	return &history{now: now, keep: cmp.Or(settings.Keep, config.DefaultHistoryKeep)}
}

func (h *history) open(dir string) {
	h.files = readings.Files(dir, logger)
	h.writer = readings.Open(h.files, h.keep, h.now, h.pruning, h.held)
	h.opened.Store(true)
}

func (h *history) note(taken []readings.Reading) bool {
	if len(taken) == 0 || !h.opened.Load() {
		return false
	}
	return h.writer.Note(taken)
}

func (h *history) run(ctx context.Context) {
	h.writer.Run(ctx)
}

// The history must be open.
func (h *history) tendNow(ctx context.Context) error {
	return h.writer.TendNow(ctx)
}

func (h *history) roundAgain() {
	if h.opened.Load() {
		h.writer.RoundAgain()
	}
}

// The history must be open.
func (h *history) importDay(ctx context.Context, date, staged string) (dayfile.Imported, error) {
	return h.writer.Import(ctx, date, staged)
}

// The two newest days go by the files' names, as a change of time zone can put
// today's file under another date than the clock's. A window that has been
// quiet since before the older day has no recent rate.
func (h *history) readBack(now time.Time) iter.Seq[readings.Reading] {
	return func(yield func(readings.Reading) bool) {
		unread := readings.Read(h.files, h.files.Newest(now, 2), func(r readings.Reading) bool { return !r.At.After(now) }, yield, nil)
		if unread > 0 {
			logger.Warn("readings history lines unread", "lines", unread)
		}
	}
}

func (h *history) windowReadings(key string, ids []string, from, to time.Time) map[string][]readings.Reading {
	if len(ids) == 0 || !h.opened.Load() {
		return nil
	}
	read := make(map[string][]readings.Reading)
	readings.Read(h.files, dayfile.Dates(from, to), func(r readings.Reading) bool { return r.Key == key && slices.Contains(ids, r.Account) },
		func(r readings.Reading) bool {
			read[r.Account] = append(read[r.Account], r)
			return true
		}, nil)
	return read
}
