package idmove

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	poolsMarkName = "pools.moved"
	firstLabel    = "Default"
)

var (
	ErrAwaitingPools = errors.New("the config holds the first pool, so the rest of the move to pools waits for the router to take it up")
	errIDsFirst      = errors.New("the move onto the accounts' ids isn't done yet, and the move to pools follows it")
)

type PoolMover struct {
	ConfigPath string
	StateDir   string
	// HomeDir expands a pool's ~/ directory: nil knows of no home.
	HomeDir func() (string, error)
	// History is the running router's: nil opens the files afresh.
	History *History
	// TakeUp has the running router take up the pools now in its config, and reports whether
	// it routes in them. nil if no router runs.
	TakeUp func() bool
	// A nil Now is the system clock, and a nil Random is crypto/rand.
	Now    func() time.Time
	Random io.Reader

	// stop and editing are for tests. editing runs between configure's edit and its save.
	stop    func(step string) error
	editing func()
}

func PoolsMoved(stateDir string) bool {
	_, err := os.Lstat(filepath.Join(stateDir, poolsMarkName))
	return err == nil
}

// PoolsPending reports whether there's history still waiting for the move to pools.
func PoolsPending(stateDir string) bool {
	if PoolsMoved(stateDir) {
		return false
	}
	_, err := os.Lstat(ledger.Dir(stateDir))
	return err == nil
}

// Owed returns the move the history waits on, as a status.Moving's Move, or "" if none.
func Owed(stateDir string) string {
	switch {
	case Pending(stateDir):
		return status.MovingIDs
	case PoolsPending(stateDir):
		return status.MovingPools
	}
	return ""
}

func (m *PoolMover) Run(ctx context.Context) error {
	if PoolsMoved(m.StateDir) {
		return nil
	}
	if !Moved(m.StateDir) {
		return errIDsFirst
	}
	steps := []step{
		// Noted before anything changes, so a stopped run carries on to the same pool.
		{"pools first", m.noteFirst},
		{"pools config", m.writeFirst},
		// Before the history moves, so no line the router files after a day is moved
		// names no pool.
		{"pools taken up", m.takeUp},
		{"pools history", func() error { return m.moveHistory(ctx) }},
		{"pools rebuild", func() error { return m.history().Ledger.Rebuild() }},
		{"pools mark", m.mark},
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

func (m *PoolMover) RunBeside(ctx context.Context, history History, takeUp func() bool) error {
	m.History, m.TakeUp = &history, takeUp
	return m.Run(ctx)
}

func (m *PoolMover) stopped(name string) error {
	if m.stop == nil {
		return nil
	}
	return m.stop(name)
}

// The config is read under the record's lock, as accounts add and remove save both under it.
func (m *PoolMover) noteFirst() error {
	return m.record().Change(func(r *identity.Record, _ func() error) error {
		if _, ok := r.FirstPool(); ok {
			return nil
		}
		draft, err := config.Edit(m.ConfigPath, m.HomeDir)
		if err != nil {
			return err
		}
		// Another Mac sharing the config may have moved first.
		if cfg := draft.Config(); cfg != nil && len(cfg.Pools) > 0 {
			now := m.now().UTC()
			r.KeepPoolsUp(identity.Followed{Accounts: cfg.Accounts, Pools: cfg.Pools}, now)
			r.NoteFirst(cfg.Pools[0].ID, identity.WrittenOf(cfg.Pools[0], cfg.Accounts), now)
			return nil
		}
		id, err := r.NewPoolID(m.random(), configuredIDs(draft))
		if err != nil {
			return fmt.Errorf("make the first pool: %w", err)
		}
		r.NoteFirst(id, identity.PoolWritten{Label: firstLabel}, m.now().UTC())
		logger.Info("made the first pool", "pool", id)
		return nil
	})
}

func configuredIDs(draft *config.Draft) []string {
	cfg := draft.Config()
	if cfg == nil {
		return nil
	}
	return slices.Concat(cfg.Accounts.IDs(), cfg.Pools.IDs())
}

// configure is the only writer of pools into a config. It writes the accounts' new ids even
// if the pools can't be written, as the token files are named by them.
func (m *PoolMover) configure() (ids, pools bool, err error) {
	var e configEdit
	for range configTries {
		err = m.record().Change(func(r *identity.Record, _ func() error) error {
			var err error
			e, err = m.editConfig(*r)
			return err
		})
		if !errors.Is(err, config.ErrChanged) {
			break
		}
	}
	switch {
	case errors.Is(err, config.ErrChanged):
		return false, false, fmt.Errorf("write %s in the config: %w", e.writing(), err)
	case err != nil:
		return false, false, err
	}
	return e.ids, e.pools, e.unwritten
}

// unwritten is why no pools are written though the config names none.
type configEdit struct {
	ids, pools bool
	unwritten  error
}

func (e configEdit) writing() string {
	switch {
	case e.ids && e.pools:
		return "the accounts' new ids and the pools"
	case e.ids:
		return "the accounts' new ids"
	}
	return "the pools"
}

func (m *PoolMover) editConfig(record identity.Record) (configEdit, error) {
	draft, ids, err := m.renamed(record)
	if err != nil || draft == nil {
		return configEdit{}, err
	}
	e := configEdit{ids: ids, pools: len(draft.Config().Pools) == 0}
	if e.pools {
		if e.unwritten = restorePools(draft, record); e.unwritten != nil {
			// A fresh draft: restorePools may have edited this one before it failed.
			if draft, e.ids, err = m.renamed(record); err != nil || draft == nil {
				return configEdit{}, err
			}
			e.pools = false
		}
	}
	if m.editing != nil {
		m.editing()
	}
	if !e.ids && !e.pools {
		return e, nil
	}
	return e, draft.Save()
}

// renamed returns a nil draft if the config has no accounts.
func (m *PoolMover) renamed(record identity.Record) (*config.Draft, bool, error) {
	draft, err := config.Edit(m.ConfigPath, m.HomeDir)
	if err != nil || draft.Config() == nil {
		return nil, false, err
	}
	if !Moved(m.StateDir) {
		return draft, false, nil
	}
	ids, err := renameConfig(draft, record)
	if err != nil {
		return nil, false, fmt.Errorf("write the accounts' new ids back: %w", err)
	}
	return draft, ids, nil
}

// KeptPools is what a router routes within until HealConfig has written it back into a
// config that names no pool, so the two never differ.
type KeptPools struct {
	Pools []config.NewPool
	// In maps each account id to its pool's. It's "" if the record has it in none and every pool
	// is fenced: the first pool would send, say, a client's sessions out on the wrong accounts.
	In map[string]string
}

func PoolsKept(record identity.Record, ids []string) (KeptPools, error) {
	if _, ok := record.FirstPool(); !ok {
		return KeptPools{}, errors.New("the accounts record notes no first pool")
	}
	pools := configuredPools(record)
	if len(pools) == 0 {
		return KeptPools{}, errors.New("the accounts record keeps no pool as this Mac's config's")
	}
	written := func(id string) (string, bool) {
		i := slices.IndexFunc(pools, func(p config.NewPool) bool { return config.SamePool(p.ID, id) })
		if i < 0 {
			return "", false
		}
		return pools[i].ID, true
	}
	var unfenced string
	if i := slices.IndexFunc(pools, func(p config.NewPool) bool { return len(p.Dirs) == 0 }); i >= 0 {
		unfenced = pools[i].ID
	}
	in := make(map[string]string, len(ids))
	for _, id := range ids {
		in[id] = unfenced
		if e, ok := recorded(record, id); ok {
			if pool, ok := written(e.Pool); ok {
				in[id] = pool
			}
		}
	}
	return KeptPools{Pools: pools, In: in}, nil
}

func restorePools(draft *config.Draft, record identity.Record) error {
	ids := draft.Config().Accounts.IDs()
	// Never write a pool beside an old id, whether or not the ids could be written.
	for _, id := range ids {
		if e, moved := record.MovedFrom(id); moved {
			return fmt.Errorf("the config names account %s by the id it had before switchboard made ids, so no pool is written beside it till it's written as %s", id, e.ID)
		}
	}
	kept, err := PoolsKept(record, ids)
	if err != nil {
		return err
	}
	for _, p := range kept.Pools {
		if err := draft.AddPool(p); err != nil {
			return err
		}
	}
	for _, id := range ids {
		pool := kept.In[id]
		if pool == "" {
			return fmt.Errorf("account %s is in no pool the accounts record keeps, and every pool it writes back is fenced, so none can hold it", id)
		}
		if err := draft.SetPool(id, pool); err != nil {
			return err
		}
	}
	return restorePrimaries(draft, record)
}

func recorded(record identity.Record, id string) (identity.Entry, bool) {
	// A config put back from before both moves still names accounts by their old ids.
	if e, moved := record.MovedFrom(id); moved {
		return e, true
	}
	return record.ByID(id)
}

func restorePrimaries(draft *config.Draft, record identity.Record) error {
	cfg := draft.Config()
	for _, a := range cfg.Accounts {
		marked := PrimaryKept(record, a.Pool, a.ID, a.Primary)
		var err error
		switch {
		case marked && !a.Primary:
			err = draft.SetPrimary(a.ID)
		case !marked && a.Primary:
			err = draft.UnmarkPrimary(a.ID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// PrimaryKept is the primary a healed config will mark, for a router that routes before the
// heal.
func PrimaryKept(record identity.Record, pool, id string, marked bool) bool {
	p, _ := record.PoolByID(pool)
	if !p.Written.PrimaryKnown || p.Written.Primary == "" {
		return marked
	}
	e, ok := recorded(record, id)
	return ok && strings.EqualFold(p.Written.Primary, e.ID)
}

func configuredPools(record identity.Record) []config.NewPool {
	var pools []config.NewPool
	for _, p := range record.Pools {
		if p.Here && p.Removed.IsZero() {
			pools = append(pools, config.NewPool{ID: p.ID, Label: p.Written.Label, Dirs: p.Written.Dirs})
		}
	}
	return pools
}

// A router heals its config before reading it and as it follows it. HealConfig takes the
// accounts record's lock, so never call it holding that.
func HealConfig(configPath, stateDir string, homeDir func() (string, error)) (ids, pools bool, err error) {
	if !PoolsMoved(stateDir) {
		ids, err = Heal(configPath, stateDir, homeDir)
		return ids, false, err
	}
	m := &PoolMover{ConfigPath: configPath, StateDir: stateDir, HomeDir: homeDir}
	return m.configure()
}

func (m *PoolMover) writeFirst() error {
	ids, pools, err := m.configure()
	if ids {
		logger.Info("wrote the accounts' new ids back in the config, which named them by those they had before", "path", m.ConfigPath)
	}
	if pools {
		logger.Info("wrote the first pool in the config, every account in it", "path", m.ConfigPath)
	}
	return err
}

func (m *PoolMover) takeUp() error {
	if m.TakeUp == nil || m.TakeUp() {
		return nil
	}
	return ErrAwaitingPools
}

// FirstPool gives the ledger the first pool, read afresh each time it asks.
func FirstPool(stateDir string, pools func() config.Pools) ledger.Option {
	var warned atomic.Bool
	return ledger.FirstPool(func() string {
		return FirstOf(pools(), firstPoolID(stateDir, func(err error) {
			if !warned.Swap(true) {
				logger.Warn("can't read the accounts record, so a day's work in no pool is given the config's first pool, or no pool where it names none", "error", err)
			}
		}))
	})
}

// FirstOf returns noted if pools is empty, as while the router takes up the pools the move
// made. The router and every reader of the recorded files must go by it.
func FirstOf(pools config.Pools, noted string) string {
	if len(pools) == 0 {
		return noted
	}
	return pools.First(noted)
}

// FirstPoolID is "" before the move to pools, or if the record can't be read or notes none.
func FirstPoolID(stateDir string) string {
	return firstPoolID(stateDir, func(err error) {
		logger.Warn("can't read the accounts record, so work in no pool is read as the config's first pool's, or no pool's where it names none", "error", err)
	})
}

func firstPoolID(stateDir string, unread func(error)) string {
	if !PoolsMoved(stateDir) {
		return ""
	}
	record, err := identity.NewFile(stateDir).Read()
	if err != nil {
		unread(err)
		return ""
	}
	first, _ := record.FirstPool()
	return first.ID
}

func (m *PoolMover) moveHistory(ctx context.Context) error {
	record, err := m.record().Read()
	if err != nil {
		return err
	}
	first, ok := record.FirstPool()
	if !ok {
		return errors.New("move the history to pools: the accounts record notes no first pool")
	}
	return rewriteHistory(ctx, m.history(), ledger.Renaming{Unpooled: first.ID}, "pools ", m.stopped)
}

func (m *PoolMover) mark() error {
	if err := markDone(m.StateDir, poolsMarkName, m.now()); err != nil {
		return fmt.Errorf("mark the move to pools done: %w", err)
	}
	logger.Info("moved the history to pools")
	return nil
}

func (m *PoolMover) history() History {
	if m.History != nil {
		return *m.History
	}
	return historyIn(m.StateDir, m.now)
}

func (m *PoolMover) record() identity.File {
	return identity.NewFile(m.StateDir)
}

func (m *PoolMover) now() time.Time {
	return readClock(m.Now)
}

func (m *PoolMover) random() io.Reader {
	return drawnFrom(m.Random)
}
