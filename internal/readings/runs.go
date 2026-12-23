package readings

import (
	"iter"
	"slices"
	"sort"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// CarriedRuns is Carried with each window's whole run before start, not only
// its last reading, so Runway can tell when a hold began.
func CarriedRuns(read iter.Seq[Reading], from, start, end time.Time) []Reading {
	return carriedBy(read, span{from: from, start: start, end: end}, newRunRead)
}

// TailOf is Reader.Tail for a reader that holds the history itself. Each call
// reads it whole.
func TailOf(between func(from, to time.Time) iter.Seq[Reading], from, start, end time.Time) func() []Reading {
	return func() []Reading { return CarriedRuns(between(from, end), from, start, end) }
}

func newRunsDay(files *dayfile.Files, from, start, end time.Time) *Day {
	return newDay(files, span{from: from, start: start, end: end}, newRunRead)
}

// runRead keeps each window's unbroken run: no reading's reset passed before
// the next. The one before it is held too, so a later file's run can join.
type runRead map[window][]Reading

func newRunRead() carry {
	return make(runRead)
}

// The history can hold a reading made a moment before the one ahead of it.
func (rr runRead) keep(r Reading) {
	w := window{account: r.Account, key: r.Key}
	run := rr[w]
	if n := len(run); n == 0 || !r.At.Before(run[n-1].At) {
		if n > 0 && run[n-1].Window().ResetBy(r.At) {
			run = run[n-1:]
		}
		rr[w] = append(run, r)
		return
	}
	run = slices.Insert(run, sort.Search(len(run), func(i int) bool { return run[i].At.After(r.At) }), r)
	rr[w] = run[brokenAt(run):]
}

func brokenAt(run []Reading) int {
	for i := len(run) - 1; i > 0; i-- {
		if run[i-1].Window().ResetBy(run[i].At) {
			return i - 1
		}
	}
	return 0
}

func (rr runRead) held() []Reading {
	var read []Reading
	for _, run := range rr {
		read = append(read, run...)
	}
	return read
}

func (rr runRead) carried() []Reading {
	var read []Reading
	for _, run := range rr {
		if len(run) > 1 && run[0].Window().ResetBy(run[1].At) {
			run = run[1:]
		}
		read = append(read, run...)
	}
	return read
}
