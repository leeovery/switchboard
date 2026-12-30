package router

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/routercopy"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	restartForConfig  = status.RestartForConfig
	restartForUpgrade = status.RestartForUpgrade
	restartForZone    = status.RestartForZone
	restartAsked      = "asked to"
)

// A binary that hasn't answered by then is restarted into all the same.
const checkTimeout = 10 * time.Second

// restarts restarts a supervised router once its config file, its binary or the
// time zone has changed. It waits until no request is in flight and no export
// runs, and asks the binary whether it could start: a newer version can refuse
// a config this one took. Any other router only logs it.
type restarts struct {
	config *configFile
	// The binary upgrades come from: the one the router was started as, or the
	// one its own copy was made from.
	binary     *ledFile
	zone       *ledFile
	supervised bool
	inFlight   *inFlight
	// A restart in place never goes over an export: a write into a folder macOS
	// guards waits on its prompt, and exec isn't known to get past that.
	exports exportsUnderWay
	now     func() time.Time
	emit    func(Event)
	// It asks the binary at path whether it could start. nil asks nothing.
	ask func(ctx context.Context, path string) (refusal string, err error)
	// The router's own copy of switchboard, which an upgrade is copied over as
	// it restarts. nil if it restarts into binary itself.
	own   *routercopy.Copy
	stage func(path string) (routercopy.Staged, error)
	// Held from copying an upgrade in until it's put in place, kept or removed.
	// A restart that falls due and one that's asked for both copy it in at the
	// same name, so neither may copy over the other's. It guards staged and
	// committed.
	staging sync.Mutex
	// An upgrade copied in for a restart that a request then put off, kept for
	// the next quiet moment. nil for none.
	staged *routercopy.Staged
	// Set once a restart that was asked for has put its upgrade in place. It
	// begins only once its answer has gone.
	committed bool
	// uncopied is set until the next look, so a copy that failed isn't tried
	// again at once.
	uncopied, copyWarned bool
	load                 func(path string) (*config.Config, error)
	told                 bool
	held                 *binaryRefusal
	// The binary's last answer, if it didn't refuse to start. It holds only
	// while the config file and the binary stand as they did.
	clearance *binaryClearance
	gone      bool
	// What waiting last gave, for coming to read on any goroutine: what waiting
	// itself reads is only upkeep's.
	waits atomic.Bool
	// Read reason only once restarted has closed.
	restarted chan struct{}
	beginning sync.Once
	reason    string

	mu      sync.Mutex
	pending status.Restart
}

func newRestarts(file, binary, zone Watched, supervised bool, inFlight *inFlight, now func() time.Time, emit func(Event)) *restarts {
	load := loading(noHome)
	return &restarts{
		config:     &configFile{path: file.path, seen: file.found, valid: true, load: load},
		binary:     &ledFile{Watched: binary, news: "the binary leads to another file, as after an upgrade"},
		zone:       &ledFile{Watched: zone, news: "the time zone's file leads to another, as in another time zone"},
		supervised: supervised,
		inFlight:   inFlight,
		exports:    noExports{},
		now:        now,
		emit:       emit,
		load:       load,
		restarted:  make(chan struct{}),
	}
}

func loading(homeDir func() (string, error)) func(path string) (*config.Config, error) {
	return func(path string) (*config.Config, error) { return config.Load(path, homeDir) }
}

type exportsUnderWay interface {
	quiet() <-chan struct{}
	runningInto() string
	holdOff() (running string, ok bool)
	release()
}

type noExports struct{}

func (noExports) quiet() <-chan struct{} { return newInFlight().quiet() }

func (noExports) runningInto() string { return "" }

func (noExports) holdOff() (string, bool) { return "", true }

func (noExports) release() {}

func restartsFor(cfg Config, inFlight *inFlight, emit func(Event)) *restarts {
	binary, own := cfg.upgradesFrom()
	r := newRestarts(cfg.ConfigFile, binary, cfg.Zone, cfg.Supervised, inFlight, cfg.Now, emit)
	r.load = loading(cfg.HomeDir)
	r.config.load = r.load
	r.ask, r.own = asking(cfg), own
	if own != nil {
		r.stage = own.StageNext
	}
	return r
}

func asking(cfg Config) func(ctx context.Context, path string) (string, error) {
	if cfg.Check == nil || cfg.Binary.path == "" {
		return nil
	}
	return func(ctx context.Context, path string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		return handover.Ask(ctx, cfg.Check, path, cfg.Args, cfg.Environ)
	}
}

func (cfg Config) upgradesFrom() (Watched, *routercopy.Copy) {
	if cfg.From.path == "" || cfg.Binary.path == "" {
		return cfg.Binary, nil
	}
	own := routercopy.At(cfg.Binary.path)
	return cfg.From, &own
}

// Watched is a file as Watch found it. The zero Watched is none.
type Watched struct {
	path  string
	found filestate.State
	// Set if the file that's running is already known not to be the one path
	// led to.
	differs bool
}

// Watch must be called before anything is read from the file, so a change made
// as the router starts is seen. "" is no file.
func Watch(path string) Watched {
	return Watched{path: path, found: filestate.Of(path)}
}

// WatchFrom is Watch for a router running its own copy, at runs, of the binary
// at from. If the two don't match, as after an upgrade made while launchd was
// starting the router again, an upgrade is due from the first look.
func WatchFrom(from, runs string) Watched {
	if from == "" || runs == "" {
		return Watched{}
	}
	watched := Watch(from)
	matches, err := routercopy.At(runs).Matches(from)
	if err != nil {
		logger.Debug("can't compare the router's copy with the binary it upgrades from; counting it upgraded", "error", err)
	}
	watched.differs = !matches
	return watched
}

func (w Watched) Is(info fs.FileInfo) bool {
	return w.There() && w.found.Same(filestate.Info(info))
}

func (w Watched) There() bool {
	return w.found.There()
}

// MovedTo is false if the path leads nowhere, as an upgrade takes its link away
// for a moment.
func (w Watched) MovedTo(now filestate.State) bool {
	if w.differs {
		return now.There()
	}
	return w.There() && w.found.MovedTo(now)
}

func (r *restarts) look() {
	defer r.noteWaiting()
	r.uncopied = false
	r.config.look()
	r.binary.look()
	r.zone.look()
	binary := filestate.Of(r.binary.path)
	r.gone = r.missing(binary)
	r.discardMovedFrom(binary)
	r.reconsider()
	why := r.due()
	if r.note(why) {
		r.emit(r.fallen(why))
	}
	if why == "" || r.told {
		return
	}
	r.told = true
	if dir := r.report().Exporting; dir != "" {
		logger.Info("restart due; restarting once the export under way ends and no request is in flight", "reason", why, "dir", dir)
		return
	}
	if r.supervised {
		logger.Info("restart due; restarting once no request is in flight", "reason", why)
		return
	}
	logger.Info("restart due; run switchboard serve again to take it up", "reason", why)
}

// A hold can already stand, as when the config file goes for a while and comes
// back as it was.
func (r *restarts) fallen(why string) Event {
	if r.held != nil {
		return RestartHeld{Reason: why, Refusal: r.held.why}
	}
	return RestartDue{Reason: why}
}

func (r *restarts) note(why string) (fell bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case why == "":
		r.pending = status.Restart{}
	case !r.pending.Due():
		r.pending = status.Restart{Reason: why, Since: r.now().UTC(), ByHand: !r.supervised, Held: r.held.reason()}
		return true
	default:
		r.pending.Reason = why
	}
	return false
}

func (r *restarts) coming() bool {
	return r.restarting() || r.waits.Load()
}

func (r *restarts) report() status.Restart {
	r.mu.Lock()
	pending := r.pending
	r.mu.Unlock()
	if !pending.Due() {
		return pending
	}
	pending.InFlight = r.inFlight.requests()
	if !pending.ByHand && pending.Held == "" {
		pending.Exporting = r.exports.runningInto()
	}
	return pending
}

// An upgrade is due even while this version refuses the config, if the new
// binary can be asked: its own rules may take it.
func (r *restarts) due() string {
	switch {
	case r.config.valid && r.config.changed:
		return restartForConfig
	case r.binary.moved && (r.config.valid || r.ask != nil):
		return restartForUpgrade
	case r.config.valid && r.zone.moved:
		return restartForZone
	}
	return ""
}

func (r *restarts) newBinaryDecides(binary filestate.State) bool {
	return r.ask != nil && r.binary.MovedTo(binary)
}

// It reports false until the config file has made another valid config since
// the router started.
func (r *restarts) configuredPools() (config.Accounts, config.Pools, bool) {
	return r.config.accounts, r.config.pools, r.config.changed
}

func (r *restarts) configuredExport() (config.Export, bool) {
	return r.config.export, r.config.changed
}

func (r *restarts) configuredPace() (config.Pace, bool) {
	return r.config.pace, r.config.changed
}

func (r *restarts) waiting() bool {
	return r.supervised && r.due() != "" && !r.config.missed && !r.gone && r.held == nil && !r.uncopied
}

func (r *restarts) noteWaiting() {
	r.waits.Store(r.waiting())
}

func (r *restarts) ready() <-chan struct{} {
	if !r.waiting() {
		return nil
	}
	return r.quiet()
}

// While an export runs, it gives what closes once none does, for the restart to
// look again. No export begins while a restart is coming, so one after another
// can't keep it waiting.
func (r *restarts) quiet() <-chan struct{} {
	exports := r.exports.quiet()
	select {
	case <-exports:
		return r.inFlight.quiet()
	default:
		return exports
	}
}

func (r *restarts) quietNow() bool {
	select {
	case <-r.quiet():
		return true
	default:
		return false
	}
}

// It looks again first, as the config may by now be one the router couldn't
// start from. An upgrade is put in place of the router's copy only as the
// restart begins.
func (r *restarts) restart(ctx context.Context) bool {
	defer r.noteWaiting()
	if r.restarting() {
		return true
	}
	r.look()
	why := r.due()
	stood := r.files()
	if why == "" || r.config.missed || r.missing(stood.binary) {
		return false
	}
	r.staging.Lock()
	defer r.staging.Unlock()
	// A restart that was asked for may have got there while this waited for
	// staging.
	if r.underway() {
		return true
	}
	path, staged, ok := r.into(stood.binary)
	if !ok || !r.clear(ctx, why, stood, path) {
		return false
	}
	// A request can begin while the binary is asked. The clearance and the
	// upgrade copied in are then kept for the next quiet moment.
	if !r.quietNow() {
		return false
	}
	err := commitStaged(staged)
	r.staged = nil
	if err != nil {
		r.copyFailed(err)
		return false
	}
	r.begin(why, r.clearance)
	return true
}

// It copies nothing in while a request is in flight, as that puts the restart
// off anyway. r.staging must be held.
func (r *restarts) into(binary filestate.State) (string, *routercopy.Staged, bool) {
	if !r.upgrading(binary) {
		r.dropKept()
		return r.runs(), nil, true
	}
	if r.staged != nil && copiedFrom(*r.staged).Same(binary) {
		return r.staged.Path(), r.staged, true
	}
	r.dropKept()
	if r.inFlight.requests() > 0 {
		return "", nil, false
	}
	staged, err := r.stageOf(binary)
	if err != nil {
		r.copyFailed(err)
		return "", nil, false
	}
	r.staged = &staged
	return staged.Path(), r.staged, true
}

func (r *restarts) upgrading(binary filestate.State) bool {
	return r.own != nil && (r.binary.MovedTo(binary) || r.own.Missing())
}

func (r *restarts) runs() string {
	if r.own != nil {
		return r.own.Path()
	}
	return r.binary.path
}

var errMovedOn = errors.New("the binary moved on as it was copied")

// The binary's link can move on as it's copied. A file that isn't the one
// binary stands as is removed, or an earlier clearance would put a version in
// place that was never asked.
func (r *restarts) stageOf(binary filestate.State) (routercopy.Staged, error) {
	staged, err := r.stage(r.binary.path)
	if err != nil {
		return routercopy.Staged{}, err
	}
	if !copiedFrom(staged).Same(binary) {
		discardStaged(&staged)
		return routercopy.Staged{}, errMovedOn
	}
	return staged, nil
}

func copiedFrom(staged routercopy.Staged) filestate.State {
	return filestate.Info(staged.From())
}

func (r *restarts) discardUpgrade() {
	r.staging.Lock()
	defer r.staging.Unlock()
	r.dropKept()
}

func (r *restarts) discardMovedFrom(binary filestate.State) {
	r.staging.Lock()
	defer r.staging.Unlock()
	if r.staged != nil && copiedFrom(*r.staged).MovedTo(binary) {
		r.dropKept()
	}
}

// r.staging must be held.
func (r *restarts) dropKept() {
	discardStaged(r.staged)
	r.staged = nil
}

// Call it only as the router starts, before any upgrade is copied in. A binary
// answering whether it could start must never call it, as it may be the upgrade
// copied in.
func (r *restarts) removeLeftovers() {
	if r.own == nil {
		return
	}
	if err := r.own.RemoveLeftovers(); err != nil {
		logger.Warn("can't tidy beside the router's copy", "error", err)
	}
}

// A binary that's gone or has moved on is only an upgrade under way, so it
// doesn't use up the one warning.
func (r *restarts) copyFailed(err error) {
	r.uncopied = true
	if r.copyWarned || r.vanished(err) || errors.Is(err, errMovedOn) {
		logger.Debug("the upgrade wasn't copied in; copying it again at the next look", "error", err)
		return
	}
	r.copyWarned = true
	logger.Warn("can't copy the upgrade in; carrying on as it is, and copying it again at the next moment with no request in flight", "path", r.binary.path, "error", err)
}

// The copy's own failures name other paths.
func (r *restarts) vanished(err error) bool {
	failed, ok := errors.AsType[*fs.PathError](err)
	return ok && failed.Path == r.binary.path && errors.Is(err, fs.ErrNotExist)
}

// An answer is dropped if either file changed while the binary was asked. If
// the binary can't answer, this version's own rules decide. r.staging must be
// held.
func (r *restarts) clear(ctx context.Context, why string, stood checked, path string) bool {
	if r.clearance != nil && r.clearance.stood.same(stood) {
		return true
	}
	refusal, silent, err := r.asked(ctx, path)
	switch {
	case err != nil, !r.files().same(stood):
		return false
	case refusal != "":
		logger.Warn("restart held, as its binary refuses to start; carrying on as it is", "reason", why, "path", r.binary.path, "refusal", refusal)
		r.hold(stood, why, refusal)
		return false
	case silent != nil && !r.config.valid:
		logger.Warn("restart held, as its binary can't answer whether it could start, and this version refuses the config; carrying on as it is",
			"reason", why, "path", r.binary.path, "refusal", r.config.refusal, "error", silent)
		r.hold(stood, why, r.config.refusal)
		return false
	}
	r.clearance = &binaryClearance{stood: stood, silent: silent}
	return true
}

func (r *restarts) missing(binary filestate.State) bool {
	return r.binary.path != "" && !binary.There()
}

// r.staging must be held.
func (r *restarts) hold(stood checked, why, refusal string) {
	r.dropKept()
	r.held = &binaryRefusal{stood: stood, why: refusal}
	r.mu.Lock()
	r.pending.Held = refusal
	r.mu.Unlock()
	r.emit(RestartHeld{Reason: why, Refusal: refusal})
}

func (r *restarts) reconsider() {
	if r.held == nil || !r.held.stood.movedTo(r.files()) {
		return
	}
	r.held = nil
	r.mu.Lock()
	r.pending.Held = ""
	r.mu.Unlock()
	logger.Info("the config file or the binary has changed since the restart was held; asking the binary again")
}

func (r *restarts) files() checked {
	return checked{config: filestate.Of(r.config.path), binary: filestate.Of(r.binary.path)}
}

// Once it clears a restart, an upgrade is already in place of the router's
// copy, and no export can begin. A nil clearance with no error is a router
// that's already restarting. It's safe for concurrent use.
func (r *restarts) restartable(ctx context.Context) (*binaryClearance, error) {
	if !r.supervised {
		return nil, errors.New("the router was run by hand, with switchboard serve, so nothing would start it again: stop it, and run it again")
	}
	if r.restarting() {
		return nil, nil
	}
	dir, held := r.exports.holdOff()
	if !held {
		return nil, ExportUnderWay{Dir: dir}
	}
	cleared, err := r.clearedAtOnce(ctx)
	if err != nil {
		r.exports.release()
	}
	return cleared, err
}

func (r *restarts) clearedAtOnce(ctx context.Context) (*binaryClearance, error) {
	// Taken before the config file is read, so a save that lands as it's read
	// is caught.
	stood := r.files()
	if r.missing(stood.binary) {
		return nil, r.notThere()
	}
	refused := r.refusesConfig()
	if refused != nil && !r.newBinaryDecides(stood.binary) {
		return nil, refused
	}
	if r.upgrading(stood.binary) {
		return r.upgradable(ctx, stood, refused)
	}
	return r.answered(ctx, stood, refused, r.runs())
}

func (r *restarts) upgradable(ctx context.Context, stood checked, refused error) (*binaryClearance, error) {
	r.staging.Lock()
	defer r.staging.Unlock()
	if r.underway() {
		return nil, nil
	}
	staged, err := r.stagedFor(stood)
	if err != nil {
		return nil, err
	}
	cleared, err := r.answered(ctx, stood, refused, staged.Path())
	if err != nil {
		discardStaged(&staged)
		return nil, err
	}
	if err := staged.Commit(); err != nil {
		return nil, uncopiable(err)
	}
	r.committed = true
	return cleared, nil
}

// r.staging must be held.
func (r *restarts) underway() bool {
	return r.restarting() || r.committed
}

// r.staging must be held.
func (r *restarts) stagedFor(stood checked) (routercopy.Staged, error) {
	r.dropKept()
	staged, err := r.stageOf(stood.binary)
	switch {
	case r.vanished(err):
		return routercopy.Staged{}, r.notThere()
	case errors.Is(err, errMovedOn):
		return routercopy.Staged{}, fmt.Errorf("the router's binary, %s, changed as it checked whether it could restart: try again", r.binary.path)
	case err != nil:
		return routercopy.Staged{}, uncopiable(err)
	}
	return staged, nil
}

func (r *restarts) notThere() error {
	return fmt.Errorf("the router's binary, %s, isn't there, as for a moment while an upgrade moves it on: try again once it is", r.binary.path)
}

func uncopiable(err error) error {
	return fmt.Errorf("the router can't copy in the upgrade it would restart into: %w", err)
}

func (r *restarts) answered(ctx context.Context, stood checked, refused error, path string) (*binaryClearance, error) {
	refusal, silent, err := r.asked(ctx, path)
	now := r.files()
	switch {
	case err != nil:
		return nil, err
	case !now.same(stood):
		return nil, fmt.Errorf("the router's %s changed as it checked whether it could restart: try again", r.changed(stood, now))
	case refusal != "":
		return nil, fmt.Errorf("the router's binary refuses to start, so the router started again would stop: %s", refusal)
	case silent != nil && refused != nil:
		return nil, refused
	}
	return &binaryClearance{stood: stood, silent: silent}, nil
}

func (r *restarts) refusesConfig() error {
	if r.config.path == "" {
		return nil
	}
	if _, err := r.load(r.config.path); err != nil {
		return fmt.Errorf("the router's config file doesn't make a valid config, which it couldn't start again from: %w", err)
	}
	return nil
}

// Such as "config file, /test/config.toml, and its binary, /test/switchboard,".
func (r *restarts) changed(stood, now checked) string {
	var named []string
	if !now.config.Same(stood.config) {
		named = append(named, "config file, "+r.config.path+",")
	}
	if !now.binary.Same(stood.binary) {
		named = append(named, "binary, "+r.binary.path+",")
	}
	return strings.Join(named, " and its ")
}

// silent is why the binary couldn't answer, as one from before the check can't.
// That refuses nothing.
func (r *restarts) asked(ctx context.Context, path string) (refusal string, silent, err error) {
	if r.ask == nil {
		return "", nil, nil
	}
	refusal, silent = r.ask(ctx, path)
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	return refusal, silent, nil
}

func (r *restarts) restarting() bool {
	select {
	case <-r.restarted:
		return true
	default:
		return false
	}
}

func (r *restarts) atOnce(cleared *binaryClearance) {
	r.begin(restartAsked, cleared)
}

func (r *restarts) begin(why string, cleared *binaryClearance) {
	r.beginning.Do(func() {
		r.reason = why
		if silent := cleared.silence(); silent != nil {
			logger.Info("its binary couldn't answer whether it could start; restarting all the same", "path", r.binary.path, "error", silent)
		}
		logger.Info("restarting", "reason", why)
		close(r.restarted)
	})
}

type configFile struct {
	path string
	seen filestate.State
	// A file being saved can be invalid for a moment. One look that finds it so
	// sets only missed, and the next one decides.
	valid, missed bool
	refusal       string
	// changed is set once the file has made another valid config, which
	// accounts, pools, export and pace are then from.
	changed  bool
	accounts config.Accounts
	pools    config.Pools
	export   config.Export
	pace     config.Pace
	load     func(path string) (*config.Config, error)
}

func (c *configFile) look() {
	now := filestate.Of(c.path)
	if now.Same(c.seen) {
		c.missed = false
		return
	}
	cfg, err := c.load(c.path)
	switch {
	case err != nil && !c.missed:
		c.missed = true
		logger.Debug("config file makes no valid config; looking again before refusing it", "path", c.path, "error", err)
		return
	case err != nil:
		c.seen, c.valid, c.missed, c.refusal = now, false, false, err.Error()
		logger.Warn("config change refused; carrying on with the config as it was", "path", c.path, "error", err)
		return
	}
	c.seen, c.missed = now, false
	c.valid, c.changed, c.accounts, c.pools, c.export, c.pace = true, true, cfg.Accounts, cfg.Pools, cfg.Export, cfg.Pace
	logger.Info("config changed", "path", c.path)
}

// ledFile is a path that can come to lead to another file, such as Homebrew's
// link to the binary, or /etc/localtime, which a program reads only as it
// starts.
type ledFile struct {
	Watched
	news  string
	moved bool
}

func (f *ledFile) look() {
	if f.moved || !f.MovedTo(filestate.Of(f.path)) {
		return
	}
	f.moved = true
	logger.Info(f.news, "path", f.path)
}

type binaryRefusal struct {
	stood checked
	why   string
}

func (h *binaryRefusal) reason() string {
	if h == nil {
		return ""
	}
	return h.why
}

// silent is why the binary couldn't answer, nil if it did.
type binaryClearance struct {
	stood  checked
	silent error
}

func (c *binaryClearance) silence() error {
	if c == nil {
		return nil
	}
	return c.silent
}

func commitStaged(staged *routercopy.Staged) error {
	if staged == nil {
		return nil
	}
	return staged.Commit()
}

func discardStaged(staged *routercopy.Staged) {
	if staged == nil {
		return
	}
	if err := staged.Discard(); err != nil {
		logger.Warn("can't remove the upgrade copied in beside the router's copy; it goes as the router next starts", "error", err)
	}
}

type checked struct {
	config, binary filestate.State
}

func (s checked) movedTo(t checked) bool {
	return s.config.MovedTo(t.config) || s.binary.MovedTo(t.binary)
}

func (s checked) same(t checked) bool {
	return s.config.Same(t.config) && s.binary.Same(t.binary)
}
