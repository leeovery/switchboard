package readings

import (
	"fmt"
	"io/fs"
	"iter"
	"log/slog"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// Reader reads the history in the state directory, with no router.
type Reader struct {
	files *dayfile.Files
}

func NewReader(stateDir string, logger *slog.Logger) *Reader {
	return &Reader{files: Files(Dir(stateDir), logger)}
}

func (r *Reader) Between(from, to time.Time) iter.Seq[Reading] {
	return Between(r.files, from, to, nil)
}

// Tail returns a read of the readings from start up to end, after each window's
// run from from, as CarriedRuns has them.
func (r *Reader) Tail(from, start, end time.Time) func() []Reading {
	return newRunsDay(r.files, from, start, end).Read
}

// FirstDay fails with fs.ErrNotExist if the history holds no day.
func (r *Reader) FirstDay() (time.Time, error) {
	dates, err := r.files.All()
	switch {
	case err != nil:
		return time.Time{}, fmt.Errorf("list the readings history: %w", err)
	case len(dates) == 0:
		return time.Time{}, fs.ErrNotExist
	}
	start, _, _ := dayfile.Day(dates[0])
	return start, nil
}

// Empty is a history with no reading, for where there's none to find.
type Empty struct{}

func (Empty) Between(time.Time, time.Time) iter.Seq[Reading] {
	return func(func(Reading) bool) {}
}

func (Empty) Tail(time.Time, time.Time, time.Time) func() []Reading {
	return func() []Reading { return nil }
}

func (Empty) FirstDay() (time.Time, error) {
	return time.Time{}, fs.ErrNotExist
}
