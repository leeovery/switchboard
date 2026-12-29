package hooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

type record struct {
	Placed []string `json:"placed"`
}

// placed is nil without a record.
func (f Files) placed() ([]string, error) {
	data, err := os.ReadFile(f.Record)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read which hooks switchboard has placed: %w", err)
	}
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("read which hooks switchboard has placed: %s: %w", f.Record, err)
	}
	return r.Placed, nil
}

// notePlaced adds this version's events to before, but for those left out.
// The hooks stand whether or not it can, so a failure is only logged.
func (f Files) notePlaced(before, leftOut []string) {
	now := slices.Clone(before)
	for _, event := range events {
		if !slices.Contains(now, event) && !slices.Contains(leftOut, event) {
			now = append(now, event)
		}
	}
	if len(now) == len(before) {
		return
	}
	if err := f.writeRecord(record{Placed: now}); err != nil {
		logger.Warn("can't note which hooks switchboard has placed, so one taken out may come back", "path", f.Record, "error", err)
	}
}

func (f Files) writeRecord(r record) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Record), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(f.Record, append(data, '\n'), 0o600)
}

func (f Files) removeRecord() error {
	if err := os.Remove(f.Record); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the record of the hooks switchboard placed: %w", err)
	}
	return nil
}
