package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

// ImportDir holds what's staged to import: a folder for each Mac's, named 1, 2,
// … in the order staged, laid out as a state directory lays out its history.
func ImportDir(stateDir string) string {
	return filepath.Join(stateDir, "import")
}

type Imported struct {
	Folders   int          `json:"folders"`
	Days      ImportedDays `json:"days"`
	Lines     int          `json:"lines"`
	Summaries int          `json:"summaries"`
	Apart     []ApartPool  `json:"apart,omitempty"`
}

// ApartPool is another Mac's pool that an import kept apart, as no pool here
// holds its accounts.
type ApartPool struct {
	Install string `json:"install"`
	Pool    string `json:"pool"`
	Label   string `json:"label"`
	Why     string `json:"why"`
}

// ImportedDays counts each day once, as the first of merged, added and past
// keeping that any of its lines were. A day that gained nothing isn't counted.
type ImportedDays struct {
	Added    int `json:"added"`
	Merged   int `json:"merged"`
	PastKeep int `json:"past_keep"`
}

type importRunning struct {
	Running bool `json:"running"`
}

var (
	errNothingStaged = errors.New("there's nothing staged to import")
	errImportStopped = errors.New("the router stopped before the import was done: what it took in stays, and importing again takes in the rest")
	errHistoryUnkept = errors.New("the router isn't keeping its history yet")
)

// Imports run on the router's lifetime, not the request's, so a client that
// goes leaves none partway.
type imports struct {
	ctx     context.Context
	cancel  context.CancelFunc
	running atomic.Bool
	// Set only by tests, to have the ledger's round come between a folder's
	// readings and its ledger's days.
	between func()
}

func newImports() *imports {
	ctx, cancel := context.WithCancel(context.Background())
	return &imports{ctx: ctx, cancel: cancel}
}

func (i *imports) run(take func(ctx context.Context) (Imported, error)) (Imported, error) {
	if !i.running.CompareAndSwap(false, true) {
		return Imported{}, export.ErrImportRunning
	}
	defer i.running.Store(false)
	imported, err := take(i.ctx)
	if err != nil && i.stopped(err) {
		return Imported{}, errImportStopped
	}
	return imported, err
}

// If it reports true, work handed to a writer may still be under way.
func (i *imports) stopped(err error) bool {
	return i.ctx.Err() != nil || errors.Is(err, dayfile.ErrStopped)
}

func (i *imports) stop() {
	i.cancel()
}

func (r *Router) serveImport(w http.ResponseWriter, _ *http.Request) {
	imported, err := r.imports.run(r.importStaged)
	if err == nil {
		writeJSON(w, imported)
		return
	}
	status := importStatus(err)
	if status == http.StatusInternalServerError {
		logger.Warn("can't import", "error", err)
	}
	writeProblem(w, status, err.Error())
}

// A command asks this before it stages an import, or it could stage over files
// one still reads.
func (r *Router) serveImportRunning(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, importRunning{Running: r.imports.running.Load()})
}

func importStatus(err error) int {
	switch {
	case errors.Is(err, export.ErrImportRunning), errors.Is(err, identity.ErrConflict), errors.Is(err, idmove.ErrUnsynced), errors.Is(err, idmove.ErrConfigUnsynced):
		return http.StatusConflict
	case errors.Is(err, idmove.ErrStagedRecord), errors.Is(err, idmove.ErrStagedConfig), errors.Is(err, idmove.ErrBeforeIDs):
		return http.StatusUnprocessableEntity
	case errors.Is(err, errNothingStaged):
		return http.StatusBadRequest
	case errors.Is(err, errImportStopped), errors.Is(err, errHistoryUnkept), errors.Is(err, errHistoryMoving):
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

func (r *Router) importStaged(ctx context.Context) (Imported, error) {
	// The events are opened last of the history's files.
	if r.eventFiles == nil {
		return Imported{}, errHistoryUnkept
	}
	dir := ImportDir(r.cfg.StateDir)
	var imported Imported
	var err error
	// What's taken in during a move would stay under the old ids, or in no
	// pool.
	if r.moving.owed() {
		err = r.moving.historyMoving()
	} else {
		imported, err = r.takeStaged(ctx, dir)
	}
	// If the router stopped, a writer may still be reading what's staged.
	// Otherwise it goes even after a failure, as it's as big as the export.
	if err == nil || !r.imports.stopped(err) {
		if err := os.RemoveAll(dir); err != nil {
			logger.Warn("can't remove what was staged to import; the next import removes it", "dir", dir, "error", err)
		}
	}
	return imported, err
}

// Each folder is moved onto the record's ids before it's taken in, so a line
// staged under an account's old id matches the one held under its new.
func (r *Router) takeStaged(ctx context.Context, dir string) (Imported, error) {
	folders, err := stagedFolders(dir)
	switch {
	case err != nil:
		return Imported{}, fmt.Errorf("read what's staged to import: %w", err)
	case len(folders) == 0:
		return Imported{}, fmt.Errorf("%w: %s holds no folder to take in", errNothingStaged, dir)
	}
	renames, err := r.joinStaged(folders)
	if err != nil {
		return Imported{}, err
	}
	took := importing{days: make(map[string]dayfile.Taken)}
	for i, folder := range folders {
		if err := idmove.RenameFolder(ctx, folder, renames[i]); err != nil {
			return Imported{}, fmt.Errorf("move what's staged to import onto the accounts' ids: %w", err)
		}
		if err := r.importFolder(ctx, folder, &took); err != nil {
			return Imported{}, err
		}
	}
	// Only some of the merged days are summarised here. The ledger's own rounds
	// do the rest straight after.
	if err := r.ledger.roundNow(ctx); err != nil {
		return Imported{}, fmt.Errorf("summarise the days imported: %w", err)
	}
	imported := took.imported(len(folders))
	imported.Apart = apartIn(renames)
	logger.Info("imported", "folders", imported.Folders, "added", imported.Days.Added, "merged", imported.Days.Merged,
		"past_keep", imported.Days.PastKeep, "lines", imported.Lines, "summaries", imported.Summaries, "apart", len(imported.Apart))
	return imported, nil
}

func apartIn(renames []idmove.Renames) []ApartPool {
	var apart []ApartPool
	for _, p := range idmove.Apart(renames) {
		apart = append(apart, ApartPool{Install: p.Install, Pool: p.Pool, Label: p.Label, Why: p.Why})
	}
	return apart
}

func (r *Router) joinStaged(folders []string) ([]idmove.Renames, error) {
	here := idmove.Here{Install: sync.OnceValues(func() (string, error) { return export.InstallID(r.cfg.StateDir) })}
	var renames []idmove.Renames
	err := identity.NewFile(r.cfg.StateDir).Change(func(record *identity.Record, _ func() error) error {
		here.Accounts, here.Pools = r.upkeep.record.followed()
		joined, err := idmove.JoinFolders(folders, record, here)
		if err != nil {
			return fmt.Errorf("nothing was imported, as %w", err)
		}
		renames = joined
		return nil
	})
	return renames, err
}

// The readings go first, so a round made as the ledger's days come in has the
// readings to summarise them with.
func (r *Router) importFolder(ctx context.Context, folder string, took *importing) error {
	for _, staged := range []stagedLines{
		{files: readings.Files(readings.Dir(folder), logger), take: r.history.importDay},
		{files: events.Files(ledger.Dir(folder), logger), take: r.eventFiles.Import},
	} {
		if err := importLines(ctx, staged, took); err != nil {
			return err
		}
	}
	if r.imports.between != nil {
		r.imports.between()
	}
	return r.importLedger(ctx, folder, took)
}

type stagedLines struct {
	files *dayfile.Files
	take  func(ctx context.Context, date, staged string) (dayfile.Imported, error)
}

func importLines(ctx context.Context, staged stagedLines, took *importing) error {
	dates, err := staged.files.Compressed()
	if err != nil {
		return fmt.Errorf("read the %s staged to import: %w", staged.files.Name, err)
	}
	for _, date := range dates {
		imported, err := staged.take(ctx, date, staged.files.CompressedPath(date))
		if err != nil {
			return err
		}
		took.day(date, imported)
	}
	return nil
}

func (r *Router) importLedger(ctx context.Context, folder string, took *importing) error {
	days, err := stagedLedger(ledger.Dir(folder))
	if err != nil {
		return fmt.Errorf("read the request ledger staged to import: %w", err)
	}
	for _, day := range days {
		imported, err := r.ledger.importDay(ctx, day)
		if err != nil {
			return err
		}
		took.day(day.Date, imported.Lines)
		if imported.Summary {
			took.summaries++
		}
	}
	return nil
}

func stagedFolders(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var staged []int
	for _, e := range entries {
		if n, ok := stagedNumber(e.Name()); ok && e.IsDir() {
			staged = append(staged, n)
		}
	}
	slices.Sort(staged)
	folders := make([]string, len(staged))
	for i, n := range staged {
		folders[i] = filepath.Join(dir, strconv.Itoa(n))
	}
	return folders, nil
}

func stagedNumber(name string) (int, bool) {
	n, err := strconv.Atoi(name)
	return n, err == nil && n > 0 && strconv.Itoa(n) == name
}

// A day past keeping on the Mac that exported it has only its summary.
func stagedLedger(dir string) ([]ledger.StagedDay, error) {
	files := ledger.Files(dir, logger)
	lines, err := files.Compressed()
	if err != nil {
		return nil, err
	}
	summaries, err := ledger.SummaryDates(dir)
	if err != nil {
		return nil, err
	}
	days := make(map[string]ledger.StagedDay)
	for _, date := range lines {
		day := days[date]
		day.Date, day.Lines = date, files.CompressedPath(date)
		days[date] = day
	}
	for _, date := range summaries {
		day := days[date]
		day.Date, day.Summary = date, ledger.SummaryFile(dir, date)
		days[date] = day
	}
	return slices.SortedFunc(maps.Values(days), func(a, b ledger.StagedDay) int { return cmp.Compare(a.Date, b.Date) }), nil
}

type importing struct {
	days      map[string]dayfile.Taken
	lines     int
	summaries int
}

func (i *importing) day(date string, imported dayfile.Imported) {
	taken := imported.Taken
	if taken == dayfile.Merged && imported.Lines == 0 {
		taken = 0
	}
	if taking(taken) > taking(i.days[date]) {
		i.days[date] = taken
	}
	i.lines += imported.Lines
}

func taking(t dayfile.Taken) int {
	switch t {
	case dayfile.Merged:
		return 3
	case dayfile.Added:
		return 2
	case dayfile.PastKeep:
		return 1
	}
	return 0
}

func (i *importing) imported(folders int) Imported {
	counted := make(map[dayfile.Taken]int)
	for _, taken := range i.days {
		counted[taken]++
	}
	return Imported{
		Folders:   folders,
		Days:      ImportedDays{Added: counted[dayfile.Added], Merged: counted[dayfile.Merged], PastKeep: counted[dayfile.PastKeep]},
		Lines:     i.lines,
		Summaries: i.summaries,
	}
}
