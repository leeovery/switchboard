package dayfile

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

const pruneLook = time.Hour

type WriterOptions struct {
	// Queue is how many notes can wait to be written. Past that they're dropped.
	Queue int
	// Keep is counted from the end of a file's day.
	Keep time.Duration
	Now  func() time.Time
	// Items names what the lines hold, as "readings", in logs.
	Items string
	// Round, if set, is called on Run's goroutine on every round, before the files are pruned, so
	// their lines are still there.
	Round func(now time.Time)
	// Pruning, if set, is called on Run's goroutine just before each day's prune.
	Pruning func(now time.Time, keep time.Duration)
	// Spare, if set, reports whether a day past keeping stays until a later prune. It's called
	// with no lock of the files held.
	Spare func(date string) bool
	// While Held reports true, rounds call neither Round nor Pruning, and prune nothing.
	Held func() bool
}

// Writer writes to its files on Run's goroutine, so Note never blocks. A write that fails is
// dropped, not retried.
type Writer[T any] struct {
	files     *Files
	linesOf   func(T) Lines
	keep      time.Duration
	now       func() time.Time
	items     string
	onRound   func(now time.Time)
	onPruning func(now time.Time, keep time.Duration)
	spare     func(date string) bool
	held      func() bool
	queue     chan T
	work      chan func()
	again     chan struct{}
	// stopped is closed as Run returns and remade by the next Run. runs guards it.
	stopped  chan struct{}
	runs     sync.Mutex
	dropping atomic.Bool

	// Only Run's goroutine touches what follows.
	failing bool
	pruned  string
}

func NewWriter[T any](files *Files, linesOf func(T) Lines, opts WriterOptions) *Writer[T] {
	return &Writer[T]{files: files, linesOf: linesOf, keep: opts.Keep, now: opts.Now, items: opts.Items, onRound: opts.Round, onPruning: opts.Pruning,
		spare: opts.Spare, held: opts.Held, queue: make(chan T, opts.Queue), work: make(chan func()), again: make(chan struct{}, 1), stopped: make(chan struct{})}
}

func (w *Writer[T]) Files() *Files {
	return w.files
}

func (w *Writer[T]) Note(v T) bool {
	select {
	case w.queue <- v:
		return true
	default:
		if !w.dropping.Swap(true) {
			w.files.Logger.Warn(w.files.Name + " fell behind; " + w.items + " dropped from it")
		}
		return false
	}
}

// Run writes until ctx ends, then writes what's still queued. Only one Run at a time.
func (w *Writer[T]) Run(ctx context.Context) {
	defer close(w.starting())
	w.files.makePrivate()
	w.round()
	look := time.NewTicker(pruneLook)
	defer look.Stop()
	for {
		select {
		case v := <-w.queue:
			w.write(v)
		case work := <-w.work:
			work()
		case <-look.C:
			w.round()
		case <-w.again:
			w.drain()
			w.round()
		case <-ctx.Done():
			w.drain()
			return
		}
	}
}

var ErrStopped = errors.New("the writer has stopped")

func (w *Writer[T]) starting() chan struct{} {
	w.runs.Lock()
	defer w.runs.Unlock()
	select {
	case <-w.stopped:
		w.stopped = make(chan struct{})
	default:
	}
	return w.stopped
}

func (w *Writer[T]) stoppedRun() <-chan struct{} {
	w.runs.Lock()
	defer w.runs.Unlock()
	return w.stopped
}

// Do runs work on Run's goroutine, between writes and rounds, waiting for Run to start if need
// be. If ctx ends after Run has taken the work up, Do returns ctx's error and the work still
// runs to its end.
func (w *Writer[T]) Do(ctx context.Context, work func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan struct{})
	select {
	case w.work <- func() {
		work()
		close(done)
	}:
	case <-w.stoppedRun():
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
	return doneBy(ctx, done)
}

// Done wins if both are ready, so finished work is never reported undone.
func doneBy(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
	case <-ctx.Done():
	}
	select {
	case <-done:
		return nil
	default:
		return ctx.Err()
	}
}

// RoundAgain never blocks. The round comes after what's queued is written, and asking more
// than once before then gets one round.
func (w *Writer[T]) RoundAgain() {
	select {
	case w.again <- struct{}{}:
	default:
	}
}

func (w *Writer[T]) RoundNow(ctx context.Context) error {
	return w.Do(ctx, w.round)
}

// TendNow does nothing if today's prune is done, so Round runs, and warns, no more often.
func (w *Writer[T]) TendNow(ctx context.Context) error {
	return w.Do(ctx, func() {
		if !w.prunedOn(w.now()) {
			w.round()
		}
	})
}

func (w *Writer[T]) round() {
	if w.held != nil && w.held() {
		return
	}
	now := w.now()
	if w.onRound != nil {
		w.onRound(now)
	}
	if w.prunedOn(now) {
		return
	}
	if w.onPruning != nil {
		w.onPruning(now, w.keep)
	}
	w.pruned = DateOf(now)
	w.files.prune(now, w.keep, w.spared(now))
}

// Spare is asked before the prune, which holds the files' lock. If the files can't be listed,
// all are spared.
func (w *Writer[T]) spared(now time.Time) func(date string) bool {
	if w.spare == nil || w.keep == Forever {
		return nil
	}
	past, err := w.files.dates(func(l listed) bool { return pastKeepingAt(l.day, now, w.keep) })
	if err != nil {
		return func(string) bool { return true }
	}
	spared := make(map[string]bool)
	for _, date := range past {
		spared[date] = w.spare(date)
	}
	return func(date string) bool { return spared[date] }
}

func (w *Writer[T]) prunedOn(now time.Time) bool {
	return DateOf(now) == w.pruned
}

func (w *Writer[T]) drain() {
	for {
		select {
		case v := <-w.queue:
			w.write(v)
		default:
			return
		}
	}
}

// A sleeping Mac holds the ticker back, so a day's first write can come before its round.
func (w *Writer[T]) write(v T) {
	if !w.prunedOn(w.now()) {
		w.round()
	}
	err := w.files.Append(w.linesOf(v))
	switch {
	case err != nil && !w.failing:
		w.files.Logger.Warn("can't write the "+w.files.Name+"; "+w.items+" go unwritten until it can", "dir", w.files.Dir, "error", err)
	case err == nil && w.failing:
		w.files.Logger.Info("writing the "+w.files.Name+" again", "dir", w.files.Dir)
	}
	w.failing = err != nil
	if err == nil {
		w.dropping.Store(false)
	}
}
