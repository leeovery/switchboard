// Package export copies the history that can't be built again from the state
// directory into a folder of this Mac's own, and stages such folders for an
// import.
package export

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

type Exporter struct {
	StateDir string
	Now      func() time.Time
	Logger   *slog.Logger
	Accounts config.Accounts
	Pools    config.Pools
	// "" copies no config.
	Config  string
	HomeDir func() (string, error)
	// NoParents makes nothing above the folder exported into, so a disk not mounted,
	// as at /Volumes/<disk>, fails with ErrNoFolder instead of being made on the Mac's
	// own disk. Nothing is made once that folder has gone, as with a disk ejected.
	NoParents bool

	looked func(date string)
	wrap   func(io.Writer) io.Writer
}

// Config is whether the folder holds a copy of the config, perhaps only an earlier
// export's.
type Result struct {
	Folder              string
	Written, AsTheyWere int
	Unread              []DayError
	Unremoved           []Leftover
	Uncopied            error
	Config              bool
}

func (r Result) ConfigKept() string {
	if r.Config {
		return "the folder keeps the copy an export made before"
	}
	return "the folder holds none"
}

func (r Result) Days() int {
	return r.Written + r.AsTheyWere
}

type DayError struct {
	What, Date string
	Err        error
}

func (e DayError) Error() string {
	return "couldn't export " + e.What + ": " + e.Err.Error()
}

func (e DayError) Unwrap() error {
	return e.Err
}

type Leftover struct {
	Path string
	Err  error
}

// Export writes the accounts record first, so a sync never carries days ahead of
// the record that names their accounts, and export.json last.
func (e Exporter) Export(dir string) (Result, error) {
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		return Result{}, fmt.Errorf("can't export into %s: it's a file, not a folder", dir)
	}
	if e.NoParents {
		if err := makeDir(dir); err != nil {
			return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
		}
	}
	id, err := InstallID(e.StateDir)
	if err != nil {
		return Result{}, err
	}
	folder := Folder(dir, id)
	switch err := e.making(dir)(folder); {
	case errors.Is(err, ErrNoFolder):
		// The Mac's folder is a level in dir, so the folder not there is dir.
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, ErrNoFolder)
	case err != nil:
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
	}
	if err := removeOlder(folder); err != nil {
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
	}
	x := exporting{written: make(map[string]bool), mkdir: e.making(folder), unremoved: e.removeLeftovers(folder)}
	recorded, err := x.record(e.StateDir, folder, e.Accounts, e.Pools)
	if err != nil {
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
	}
	if err := x.config(e.Config, e.HomeDir, folder); err != nil {
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
	}
	for _, lines := range e.lines(folder, x.mkdir) {
		if err := x.lines(lines); err != nil {
			return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
		}
	}
	if err := x.summaries(ledger.Dir(e.StateDir), ledger.Dir(folder)); err != nil {
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
	}
	if err := writeManifest(folder, id, e.Now(), recorded, x.configured); err != nil {
		return Result{}, fmt.Errorf("can't export into %s: %w", dir, err)
	}
	return x.result(folder), nil
}

func (e Exporter) lines(folder string, mkdir func(dir string) error) []dayLines {
	src, dst := linesIn(e.StateDir, e.Logger), linesIn(folder, e.Logger)
	lines := make([]dayLines, len(src))
	for i := range src {
		lines[i] = dayLines{src: src[i], dst: dst[i], mkdir: mkdir, looked: e.looked, wrap: e.wrap}
	}
	return lines
}

func linesIn(root string, logger *slog.Logger) []*dayfile.Files {
	return []*dayfile.Files{
		ledger.Files(ledger.Dir(root), logger),
		events.Files(ledger.Dir(root), logger),
		readings.Files(readings.Dir(root), logger),
	}
}

type exporting struct {
	written    map[string]bool
	unread     []DayError
	unremoved  []Leftover
	uncopied   error
	configured bool
	mkdir      func(dir string) error
}

func (x *exporting) lines(lines dayLines) error {
	dates, err := lines.src.All()
	if err != nil {
		return fmt.Errorf("read the %s: %w", lines.src.Name, err)
	}
	for _, date := range dates {
		did, err := lines.export(date)
		if err := x.note("the "+lines.src.Name+" of "+date, date, did, err); err != nil {
			return err
		}
	}
	return nil
}

func (x *exporting) summaries(src, dst string) error {
	dates, err := ledger.SummaryDates(src)
	if err != nil {
		return fmt.Errorf("read the request ledger's summaries: %w", err)
	}
	for _, date := range dates {
		did, err := copyFile(ledger.SummaryFile(src, date), ledger.SummaryFile(dst, date), x.mkdir)
		if err := x.note("the request ledger's summary of "+date, date, did, err); err != nil {
			return err
		}
	}
	return nil
}

// record removes the folder's copy if the state directory has no record, so the
// folder reads as from a Mac with no account to join.
func (x *exporting) record(state, folder string, configured config.Accounts, pools config.Pools) (bool, error) {
	src, dst := identity.NewFile(state), identity.NewFile(folder).Path()
	info, err := os.Stat(src.Path())
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("remove the accounts record exported before: %w", err)
		}
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("export the accounts record: %w", err)
	}
	record, err := src.Read()
	if err != nil {
		return false, fmt.Errorf("export the accounts record: %w", err)
	}
	data, err := labelled(record, configured, pools).Encode()
	if err != nil {
		return false, fmt.Errorf("export the accounts record: %w", err)
	}
	if was, err := os.ReadFile(dst); err == nil && bytes.Equal(was, data) {
		return true, nil
	}
	err = writeFile(dst, info.ModTime(), x.mkdir, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("export the accounts record: %w", err)
	}
	return true, nil
}

// labelled labels what's configured here, so a Mac that doesn't configure it still
// names it. It drops what only this Mac's config decides, which another Mac takes
// none of.
func labelled(record identity.Record, configured config.Accounts, pools config.Pools) identity.Record {
	out := identity.Record{Accounts: slices.Clone(record.Accounts), Pools: slices.Clone(record.Pools)}
	for i, e := range out.Accounts {
		out.Accounts[i].Pool = ""
		a, ok := configured.ByID(e.ID)
		if !ok {
			continue
		}
		out.Accounts[i].Configured = true
		if a.Label != "" {
			out.Accounts[i].Label = a.Label
		}
	}
	for i, p := range out.Pools {
		out.Pools[i].Here, out.Pools[i].Written = false, identity.PoolWritten{}
		switch c, ok := pools.ByID(p.ID); {
		case ok:
			out.Pools[i].Configured, out.Pools[i].Label = true, c.Label
		case p.Here && p.Removed.IsZero():
			out.Pools[i].Configured, out.Pools[i].Label = true, cmp.Or(p.Written.Label, p.ID)
		}
	}
	return out
}

func (x *exporting) note(what, date string, did outcome, err error) error {
	if u, ok := errors.AsType[unreadable](err); ok {
		x.unread = append(x.unread, DayError{What: what, Date: date, Err: u.error})
		return nil
	}
	if err != nil {
		return fmt.Errorf("export %s: %w", what, err)
	}
	if did != gone {
		x.written[date] = x.written[date] || did == wrote
	}
	return nil
}

func (x *exporting) result(folder string) Result {
	r := Result{Folder: folder, Unread: x.unread, Unremoved: x.unremoved, Uncopied: x.uncopied, Config: x.configured}
	for _, wroteAny := range x.written {
		if wroteAny {
			r.Written++
		} else {
			r.AsTheyWere++
		}
	}
	return r
}
