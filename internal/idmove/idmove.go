// Package idmove moves switchboard's accounts and their history onto generated ids, once.
// It records what it decides before changing anything else, so a run stopped anywhere carries
// on to the same end. A new id is never an old one, so a file moved twice reads the same.
package idmove

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/tokens"
)

var logger = logs.For("idmove")

const (
	markName   = "accounts.moved"
	stateName  = "state.json"
	firstRetry = 30 * time.Second
	leastRetry = time.Millisecond
	// A token file being rewritten reads as unreadable for a moment, and the API may name
	// no organization for a moment. mostLooks bounds the looks taken for two that agree.
	lookAgain   = 3 * time.Second
	mostLooks   = 3
	lastsFor    = 10 * time.Minute
	configTries = 5
)

var ErrAwaitingRestart = errors.New("the config holds the accounts' new ids, so the rest of the move waits for the router to restart onto them")

// ErrUnanswered means nothing changed. Run the move again after AskAgain's wait, so no
// passing outage gives an account a random id.
var ErrUnanswered = errors.New("the API didn't answer for every token whose organization decides an id")

// Organizations returns "" if the API names no organization. An error with an APIStatus
// method reporting a status other than 0, 408, 425, 429 or 5xx also counts as an answer naming
// none. Any other error means the API didn't answer.
type Organizations interface {
	Organization(ctx context.Context, token tokens.Token) (string, error)
}

// A router passes its own History, so each rewrite holds off its writers.
type History struct {
	Ledger   *ledger.Ledger
	Readings *dayfile.Files
	Events   *dayfile.Files
}

type Mover struct {
	ConfigPath string
	StateDir   string
	Tokens     tokens.Store
	// HomeDir expands a pool's ~/ directory: nil knows of no home.
	HomeDir       func() (string, error)
	Organizations Organizations
	// Routing are the ids a router running beside the move routes under. It keeps the state
	// file and appends to the history meanwhile. nil if no router runs.
	Routing []string
	// History is that router's: nil opens the files afresh.
	History *History
	// A nil Now is the system clock, and a nil Random is crypto/rand.
	Now    func() time.Time
	Random io.Reader
	// Zero means 30s for Retry, 3s for Again and 10m for Lasts. Answers naming no organization
	// count once they've gone on for Lasts, each within Lasts of the one before.
	Retry, Again, Lasts time.Duration

	// stop, lookingAgain and clock are for tests. clock times nameless answers in place of
	// time.Now.
	stop         func(step string) error
	lookingAgain func(id string)
	clock        func() time.Time
	// told and nameless carry over from one attempt to the next.
	told     *accountsTold
	nameless map[string]streak
}

func Moved(stateDir string) bool {
	_, err := os.Lstat(filepath.Join(stateDir, markName))
	return err == nil
}

// Pending reports whether there's history still waiting to be moved.
func Pending(stateDir string) bool {
	if Moved(stateDir) {
		return false
	}
	for _, path := range []string{ledger.Dir(stateDir), readings.Dir(stateDir), filepath.Join(stateDir, stateName)} {
		if _, err := os.Lstat(path); err == nil {
			return true
		}
	}
	return false
}

// Run retries while the API doesn't answer, until ctx ends. After any other failure, a later
// Run carries on.
func (m *Mover) Run(ctx context.Context) error {
	var wait time.Duration
	for {
		err := m.attempt(ctx)
		if !errors.Is(err, ErrUnanswered) {
			return err
		}
		wait = m.AskAgain(wait)
		logger.Info("the move onto the accounts' ids waits to ask the API again for the organizations of their tokens", "in", wait)
		if err := pause(ctx, wait); err != nil {
			return err
		}
	}
}

// AskAgain returns the next wait, given the last one (zero at first). It's half of Lasts at
// most, so the next answer is heard before a run naming no organization counts as broken.
func (m *Mover) AskAgain(wait time.Duration) time.Duration {
	most := m.lasts() / 2
	next := min(wait*2, most)
	if wait <= 0 {
		next = min(cmp.Or(m.Retry, firstRetry), most)
	}
	return max(next, leastRetry)
}

// RunBeside is Run beside a live router: it returns ErrUnanswered instead of waiting.
func (m *Mover) RunBeside(ctx context.Context, history History) error {
	m.History = &history
	return m.attempt(ctx)
}

func pause(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (m *Mover) again() time.Duration {
	return cmp.Or(m.Again, lookAgain)
}

func (m *Mover) lasts() time.Duration {
	return cmp.Or(m.Lasts, lastsFor)
}

func (m *Mover) tick() time.Time {
	if m.clock == nil {
		return time.Now()
	}
	return m.clock()
}

type step struct {
	name string
	run  func() error
}

func (m *Mover) attempt(ctx context.Context) error {
	if Moved(m.StateDir) {
		return nil
	}
	steps := []step{
		{"decide", func() error { return m.decide(ctx) }},
		// Before the config changes, so a router on either id finds its token.
		{"give", m.give},
		{"config", func() error { _, err := m.configure(); return err }},
		// What follows takes the old ids' files from under a router still on them.
		{"restart", m.awaitRestart},
		{"state", m.moveState},
		{"drop", m.drop},
		{"history", func() error { return m.moveHistory(ctx) }},
		{"rebuild", m.rebuild},
		{"mark", m.mark},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			return err
		}
		if err := m.stopped(s.name); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mover) stopped(name string) error {
	if m.stop == nil {
		return nil
	}
	return m.stop(name)
}

// Settle renames what a router takes up as it starts: call it before the router does, as it
// holds off none of the router's writers.
func (m *Mover) Settle() error {
	if Moved(m.StateDir) {
		return nil
	}
	rename, err := m.renames()
	if err != nil || rename.none() {
		return err
	}
	if err := m.renameState(rename); err != nil {
		return err
	}
	// The router takes its recent rates up from the newest two days.
	files := readings.Files(readings.Dir(m.StateDir), logger)
	for _, date := range files.Newest(m.now(), 2) {
		if _, err := files.Rewrite(date, rewritingLines(readingNames, ledger.Renaming{Account: rename.of})); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mover) standing() (*config.Draft, identity.Record, error) {
	draft, err := config.Edit(m.ConfigPath, m.HomeDir)
	if err != nil {
		return nil, identity.Record{}, err
	}
	record, err := m.record().Read()
	return draft, record, err
}

func (m *Mover) record() identity.File {
	return identity.NewFile(m.StateDir)
}

func (m *Mover) now() time.Time {
	return readClock(m.Now)
}

func (m *Mover) random() io.Reader {
	return drawnFrom(m.Random)
}

func (m *Mover) give() error {
	draft, record, err := m.standing()
	if err != nil {
		return err
	}
	for _, e := range moved(record) {
		// Another Mac sharing the config may have moved the account already,
		// leaving this one's token file under the old id.
		if !configures(draft, e.Was) && named(m.Tokens.Path(e.ID)) {
			continue
		}
		if err := m.Tokens.Give(e.Was, e.ID); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mover) drop() error {
	draft, record, err := m.standing()
	if err != nil {
		return err
	}
	for _, e := range moved(record) {
		if !configures(draft, e.ID) {
			continue
		}
		if err := m.Tokens.Drop(e.Was, e.ID); err != nil {
			return err
		}
	}
	return nil
}

// configure edits under the accounts record's lock, as adding and removing an account do.
func (m *Mover) configure() (bool, error) {
	for range configTries {
		changed := false
		err := m.record().Change(func(record *identity.Record, _ func() error) error {
			draft, err := config.Edit(m.ConfigPath, m.HomeDir)
			if err != nil {
				return err
			}
			if changed, err = renameConfig(draft, *record); err != nil || !changed {
				return err
			}
			return draft.Save()
		})
		if err == nil && changed {
			logger.Info("wrote the accounts' new ids in the config", "path", m.ConfigPath)
		}
		if !errors.Is(err, config.ErrChanged) {
			return changed, err
		}
	}
	return false, fmt.Errorf("write the accounts' new ids in the config: %w", config.ErrChanged)
}

func renameConfig(draft *config.Draft, record identity.Record) (bool, error) {
	if draft.Config() == nil {
		return false, nil
	}
	changed := false
	for _, a := range draft.Config().Accounts {
		e, ok := record.MovedFrom(a.ID)
		if !ok {
			continue
		}
		if err := moveAccount(draft, a, e.ID); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func moveAccount(draft *config.Draft, a config.Account, id string) error {
	// A merge of two versions of the config can leave both ids in it.
	if configured, ok := findFold(draft.Config().Accounts.IDs(), id); ok {
		return dropAccount(draft, a, configured)
	}
	labelled := draft.Labelled(a.ID)
	if err := draft.SetID(a.ID, id); err != nil {
		return err
	}
	if labelled {
		return nil
	}
	return draft.SetLabel(id, labelFor(draft.Config().Accounts, id, a.ID))
}

func dropAccount(draft *config.Draft, a config.Account, id string) error {
	accounts := draft.Config().Accounts
	kept := accounts[slices.IndexFunc(accounts, func(c config.Account) bool { return c.ID == id })]
	labelled, was := draft.Labelled(id), primacyOf(draft, a.ID, a.Pool)
	if err := draft.RemoveAccount(a.ID); err != nil {
		return err
	}
	logger.Info("the config named an account by the id it had before and by its new id too, so the one by its old id is dropped", "was", a.ID, "id", id)
	if !labelled {
		if err := draft.SetLabel(id, labelFor(draft.Config().Accounts, id, a.Label)); err != nil {
			return err
		}
	}
	return carry(draft, a, kept, was)
}

// primary is true of a marked account, and of the first in a pool with none marked.
type primacy struct {
	primary, marked bool
}

func primacyOf(draft *config.Draft, id, pool string) primacy {
	primary, _ := draft.Config().Accounts.PrimaryOf(pool)
	return primacy{primary: primary.ID == id, marked: draft.MarksPrimaryOf(id)}
}

// a's primacy was in its own pool, so it passes only to an account in that pool.
func carry(draft *config.Draft, a, kept config.Account, was primacy) error {
	if was.primary && config.SamePool(a.Pool, kept.Pool) {
		if now, _ := draft.Config().Accounts.PrimaryOf(kept.Pool); was.marked || now.ID != kept.ID {
			if err := draft.SetPrimary(kept.ID); err != nil {
				return err
			}
		}
	}
	if kept.Plan == "" && a.Plan != "" {
		if err := draft.SetPlan(kept.ID, a.Plan); err != nil {
			return err
		}
	}
	if kept.Reserve == 0 && a.Reserve != 0 {
		return draft.SetReserve(kept.ID, a.Reserve)
	}
	return nil
}

func labelFor(accounts config.Accounts, id, shown string) string {
	label := shown
	for n := 2; accounts.LabelTaken(id, label); n++ {
		label = fmt.Sprintf("%s %d", shown, n)
	}
	return label
}

// Heal writes the new ids back into a config that a hand edit, or the repository it's kept
// in, returned to old ones, which name no token file once moved. A router must heal its
// config before reading it.
func Heal(configPath, stateDir string, homeDir func() (string, error)) (bool, error) {
	if !Moved(stateDir) {
		return false, nil
	}
	m := &Mover{ConfigPath: configPath, StateDir: stateDir, HomeDir: homeDir}
	return m.configure()
}

func (m *Mover) awaitRestart() error {
	if m.Routing == nil {
		return nil
	}
	record, err := m.record().Read()
	if err != nil {
		return err
	}
	for _, id := range m.Routing {
		if _, ok := record.MovedFrom(id); ok {
			return ErrAwaitingRestart
		}
	}
	return nil
}

// A router that keeps the state file renames it in Settle and writes it whole after.
func (m *Mover) moveState() error {
	if m.Routing != nil {
		return nil
	}
	rename, err := m.renames()
	if err != nil {
		return err
	}
	return m.renameState(rename)
}

func (m *Mover) renameState(rename renames) error {
	path := filepath.Join(m.StateDir, stateName)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("move the router's state file: %w", err)
	}
	renamed, changed := stateNames.renamed(data, rename.of)
	if !changed {
		return nil
	}
	if err := atomicfile.Write(path, renamed, 0o600); err != nil {
		return fmt.Errorf("move the router's state file: %w", err)
	}
	return nil
}

func (m *Mover) moveHistory(ctx context.Context) error {
	rename, err := m.renames()
	if err != nil {
		return err
	}
	return rewriteHistory(ctx, m.history(), ledger.Renaming{Account: rename.of}, "", m.stopped)
}

func (m *Mover) rebuild() error {
	return m.history().Ledger.Rebuild()
}

func (m *Mover) mark() error {
	if err := markDone(m.StateDir, markName, m.now()); err != nil {
		return fmt.Errorf("mark the move onto the accounts' ids done: %w", err)
	}
	logger.Info("moved the accounts and their history onto their ids")
	return nil
}

func (m *Mover) history() History {
	if m.History != nil {
		return *m.History
	}
	return historyIn(m.StateDir, m.now)
}

// renames maps each old id, in lower case, to its new one.
type renames map[string]string

func (r renames) of(id string) string {
	if to, ok := r[strings.ToLower(id)]; ok {
		return to
	}
	return id
}

func (r renames) none() bool {
	return len(r) == 0
}

// renames leaves out old ids the config still configures, as their files are in use.
func (m *Mover) renames() (renames, error) {
	draft, record, err := m.standing()
	if err != nil {
		return nil, err
	}
	r := make(renames)
	for _, e := range record.Accounts {
		if e.Was != "" && !configures(draft, e.Was) {
			r[strings.ToLower(e.Was)] = e.ID
		}
	}
	return r, nil
}

func moved(record identity.Record) []identity.Entry {
	var found []identity.Entry
	for _, e := range record.Accounts {
		if e.Was != "" && e.Removed.IsZero() {
			found = append(found, e)
		}
	}
	return found
}

// configures ignores case, as token file names do.
func configures(draft *config.Draft, id string) bool {
	if draft.Config() == nil {
		return false
	}
	_, found := findFold(draft.Config().Accounts.IDs(), id)
	return found
}

func named(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
