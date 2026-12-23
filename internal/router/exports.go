package router

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/status"
)

const exportEvery = time.Hour

// The operations macOS refuses with EPERM in a folder it guards, if the user
// hasn't let the program into it.
var refusingOps = []string{"open", "mkdir", "stat", "lstat", "fdopendir", "readdir", "readdirent"}

// Each export runs on a goroutine the router's stop never waits for, as a write
// into a folder macOS guards blocks until the user answers its prompt. A
// restart in place does wait for it.
type exports struct {
	every      time.Duration
	now        func() time.Time
	homeDir    func() (string, error)
	exportInto func(dir string) (export.Result, error)
	// tend compresses what's due before each export, so a day that's compressed
	// goes out as its final file.
	tend func(ctx context.Context) error
	// moving is set while the history's move onto made ids is owed, as an
	// export would copy it half moved.
	restarting, moving func() bool
	// False for a router run by hand, which macOS counts as part of the
	// terminal app.
	supervised bool

	mu sync.Mutex
	// folder is the config's dir as given if unfound is set.
	configured config.Export
	folder     string
	unfound    error
	// at is in UTC. why is the last failure, "" once an export succeeds.
	at  time.Time
	why string
	// What the last successful export couldn't deal with, kept so each is
	// warned of once.
	unread, unremoved, uncopied map[string]bool
	// running is when each export under way began, by folder. underWay counts
	// them for a restart in place to wait on.
	running  map[string]time.Time
	underWay *inFlight
	heldOff  int
}

func newExports(cfg Config, tend func(ctx context.Context) error, restarting, moving func() bool) *exports {
	exporter := export.Exporter{
		StateDir: cfg.StateDir, Now: cfg.Now, Logger: logger, Accounts: cfg.Accounts, Pools: cfg.Pools,
		Config: cfg.ConfigFile.path, HomeDir: cfg.HomeDir, NoParents: true,
	}
	x := &exports{
		every:      exportEvery,
		now:        cfg.Now,
		homeDir:    cfg.HomeDir,
		exportInto: exporter.Export,
		tend:       tend,
		restarting: restarting,
		moving:     moving,
		supervised: cfg.Supervised,
		running:    make(map[string]time.Time),
		underWay:   newInFlight(),
	}
	x.configure(cfg.Export)
	return x
}

func (x *exports) configure(e config.Export) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if e == x.configured {
		return
	}
	dir, err := e.Folder(x.homeDir)
	x.configured, x.folder, x.unfound = e, cmp.Or(dir, e.Dir), err
	x.at, x.why, x.unread, x.unremoved, x.uncopied = time.Time{}, "", nil, nil, nil
}

func (x *exports) report() status.Export {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.configured.On() {
		return status.Export{}
	}
	return status.Export{Dir: x.folder, At: x.at, Running: x.running[x.folder], Error: x.why}
}

// looked closes once the router has compared itself with what it was started
// from, so one that starts with a restart due exports nothing first.
func (x *exports) run(ctx context.Context, looked <-chan struct{}) {
	select {
	case <-ctx.Done():
		return
	case <-looked:
	}
	tick := time.NewTicker(x.every)
	defer tick.Stop()
	for {
		x.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (x *exports) round(ctx context.Context) {
	target, began := x.begin()
	if !began {
		return
	}
	go func() {
		defer x.end(target.dir)
		x.export(ctx, target)
	}()
}

type exportTarget struct {
	dir     string
	unfound error
}

// An export into another folder holds none up: one into the folder configured
// before may be stuck on macOS's prompt.
func (x *exports) begin() (exportTarget, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	target := exportTarget{dir: x.folder, unfound: x.unfound}
	switch _, running := x.running[x.folder]; {
	case !x.configured.On():
		return target, false
	case running:
		logger.Debug("the last export is still running; this round exports nothing", "dir", x.folder)
		return target, false
	case x.heldOff > 0 || x.restarting():
		logger.Debug("a restart is coming; this round exports nothing", "dir", x.folder)
		return target, false
	case x.moving():
		logger.Debug("the history waits on its move onto the accounts' ids; this round exports nothing", "dir", x.folder)
		return target, false
	}
	x.running[x.folder] = x.now().UTC()
	x.underWay.begin()
	return target, true
}

func (x *exports) end(dir string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.running, dir)
	x.underWay.end()
}

func (x *exports) quiet() <-chan struct{} {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.underWay.quiet()
}

func (x *exports) runningInto() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.into()
}

// It may be a folder configured before. mu must be held.
func (x *exports) into() string {
	if _, into := x.running[x.folder]; into {
		return x.folder
	}
	if len(x.running) == 0 {
		return ""
	}
	return slices.Min(slices.Collect(maps.Keys(x.running)))
}

// holdOff keeps exports from beginning until release, so a restart that's asked
// for starts with none running. If one runs already, it holds nothing off and
// returns that folder.
func (x *exports) holdOff() (running string, ok bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if dir := x.into(); dir != "" {
		return dir, false
	}
	x.heldOff++
	return "", true
}

func (x *exports) release() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.heldOff--
}

func (x *exports) export(ctx context.Context, target exportTarget) {
	if target.unfound != nil {
		x.note(target.dir, export.Result{}, target.unfound)
		return
	}
	if err := x.tend(ctx); err != nil {
		return
	}
	// A restart can come due while the history is compressed. An export begun
	// now would hold it off, and the router it becomes exports as it starts.
	if x.restarting() {
		logger.Debug("a restart is coming; the router it becomes exports as it starts", "dir", target.dir)
		return
	}
	r, err := x.exportInto(target.dir)
	x.note(target.dir, r, err)
}

func (x *exports) note(dir string, r export.Result, err error) {
	// Finding out why can look at the folder, and a disk that has stopped
	// answering holds that up. report waits on mu, so it's done first.
	var why string
	if err != nil {
		why = x.plainly(dir, err)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if dir != x.folder {
		return
	}
	failing := x.why != ""
	if err != nil {
		x.why = why
		if !failing {
			logger.Warn("can't export the history; trying again at each round", "dir", dir, "error", x.why)
		}
		return
	}
	if failing {
		logger.Info("exporting the history again", "dir", dir)
	}
	x.at, x.why = x.now().UTC(), ""
	x.unread = warnedOnce(x.unread, r.Unread, func(u export.DayError) string { return u.What }, func(u export.DayError) {
		logger.Warn("couldn't export "+u.What+"; passed over", "error", u.Err)
	})
	x.unremoved = warnedOnce(x.unremoved, r.Unremoved, func(l export.Leftover) string { return l.Path }, func(l export.Leftover) {
		logger.Warn("can't remove a file an export cut short left; trying again at each round", "path", l.Path, "error", l.Err)
	})
	var uncopied []error
	if r.Uncopied != nil {
		uncopied = []error{r.Uncopied}
	}
	x.uncopied = warnedOnce(x.uncopied, uncopied, error.Error, func(err error) {
		logger.Warn("can't copy the config into the export, so "+r.ConfigKept()+"; trying again at each round", "error", err)
	})
	logger.Debug("exported the history", "folder", r.Folder, "written", r.Written, "as_they_were", r.AsTheyWere)
}

func warnedOnce[T any](was map[string]bool, met []T, key func(T) string, warn func(T)) map[string]bool {
	now := make(map[string]bool, len(met))
	for _, m := range met {
		now[key(m)] = true
		if !was[key(m)] {
			warn(m)
		}
	}
	return now
}

// A locked file and a folder macOS guards both fail with EPERM, so a lock is
// looked for first.
func (x *exports) plainly(dir string, err error) string {
	path, byMacOS := refusedChange(dir, err)
	if path == "" {
		return err.Error()
	}
	if locked, ok := lockedBy(path); ok {
		return locked + " is locked: unlock it in the Finder, in Get Info"
	}
	if byMacOS {
		return x.refusedByMacOS(dir)
	}
	return err.Error()
}

func (x *exports) refusedByMacOS(dir string) string {
	if !x.supervised {
		return "macOS refused access to " + dir + ": allow the terminal app the router runs in, in System Settings → Privacy & Security"
	}
	return "macOS refused access to " + dir + ": allow switchboard in System Settings → Privacy & Security"
}

// byMacOS is false for a rename onto the path, or setting the time of a file
// that's already made: macOS guarding the folder refuses neither, but a lock
// does.
func refusedChange(dir string, err error) (path string, byMacOS bool) {
	if !errors.Is(err, syscall.EPERM) {
		return "", false
	}
	if failed, ok := errors.AsType[*os.LinkError](err); ok && inFolder(dir, failed.New) {
		return failed.New, false
	}
	if failed, ok := errors.AsType[*fs.PathError](err); ok && inFolder(dir, failed.Path) {
		return failed.Path, slices.Contains(refusingOps, failed.Op)
	}
	return "", false
}

// A locked folder refuses a file made in it, so path's own folder counts too.
func lockedBy(path string) (string, bool) {
	for _, p := range []string{path, filepath.Dir(path)} {
		if locked(p) {
			return p, true
		}
	}
	return "", false
}

func inFolder(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
