package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

const (
	stateFileName = "state.json"
	// Change it only if a router couldn't read what another wrote. A new field
	// doesn't count: an older router ignores it, and a newer one must manage
	// without it.
	stateVersion = 1
	// So a burst of changes makes one write.
	saveAfter = time.Second
	// A routine change is one every request makes. Written as they come, they'd
	// have the file written every second or so.
	saveRoutineEvery = time.Minute
	pruneEvery       = time.Hour
)

// It keeps what a restart would otherwise lose at a cost: sessions would
// scatter and lose their caches, accounts would be probed again, which can
// start a window, and some news would be told twice.
type stateFile struct {
	// "" until it's loaded, and nothing is saved.
	path      string
	write     func(path string, data []byte) error
	now       func() time.Time
	changes   *changes
	sessions  *sessions
	accounts  accounts
	state     *state
	told      *yearsTold
	heirs     heirs
	emit      func(Event)
	refusalIn func(text string) quota.ReadRefusal
}

func newStateFile(now func() time.Time, changes *changes, sessions *sessions, accounts accounts, state *state, told *yearsTold, heirs heirs, refusalIn func(string) quota.ReadRefusal) *stateFile {
	return &stateFile{
		write: writeState, now: now, changes: changes, sessions: sessions, accounts: accounts, state: state, told: told, heirs: heirs,
		emit: func(Event) {}, refusalIn: refusalIn,
	}
}

type changes struct {
	unsaved atomic.Bool
	noted   chan struct{}
}

func newChanges() *changes {
	return &changes{noted: make(chan struct{}, 1)}
}

func (c *changes) note() {
	c.unsaved.Store(true)
	select {
	case c.noted <- struct{}{}:
	default:
	}
}

func (c *changes) routine() {
	c.unsaved.Store(true)
}

type savedState struct {
	Version int `json:"version"`
	savedSessions
	Tokens map[string]savedTokens `json:"tokens,omitempty"`
	savedUsage
	TokenYears map[string]toldYear `json:"token_years,omitempty"`
}

type savedSessions struct {
	// Pin is the one pin of a config from before pools. Pins are by pool id.
	Pin      status.Pin        `json:"pin,omitzero"`
	Pins     pins              `json:"pins,omitempty"`
	Sessions []savedAssignment `json:"sessions"`
	// An older router reads one pin a session. So SessionPins holds each
	// session's pin in the pool it was last routed in, and SessionPinsApart
	// those in its other pools.
	SessionPins      map[string]savedPin `json:"session_pins,omitempty"`
	SessionPinsApart []savedPinApart     `json:"session_pins_apart,omitempty"`
}

func (s savedSessions) everyPin() pins {
	every := maps.Clone(s.Pins)
	if every == nil {
		every = make(pins)
	}
	if !s.Pin.IsZero() {
		every[""] = s.Pin
	}
	return every
}

type savedAssignment struct {
	Session string `json:"session"`
	Model   string `json:"model"`
	assignment
}

// Pool is also "" if a router that kept one pin a session wrote it. The pin is
// then in the pool the session was last routed in.
type savedPin struct {
	ownPin
	Pool string `json:"pool,omitempty"`
}

type savedPinApart struct {
	Session string `json:"session"`
	savedPin
}

type savedUsage struct {
	Readings map[string]savedReading `json:"readings,omitempty"`
	// The model families each window has been reported on, by the window's key.
	// They're the requests it counts.
	WindowFamilies map[string][]string `json:"window_families,omitempty"`
	// A file without it, or with one of a shape this router doesn't know, gives
	// the curve of no answers.
	Hold forecast.Hold `json:"hold,omitzero"`
	// The latest joinedKept of each account's. A file from before has none, and
	// each account then joins its pool as the router starts.
	PoolsJoined map[string]poolsJoined `json:"pools_joined,omitempty"`
}

func (s savedUsage) read() int {
	read := 0
	for _, r := range s.Readings {
		if len(r.Windows) > 0 || r.Extra.Given() {
			read++
		}
	}
	return read
}

// WindowsAbsent are windows that whole readings stopped reporting.
// RecordedUnder is each window's reserve when the history last recorded it. An
// older file lacks the later fields: a hold in it counts as not told, and every
// window is recorded again.
type savedReading struct {
	ReadAt        time.Time            `json:"read_at,omitzero"`
	Windows       []quota.Window       `json:"windows,omitempty"`
	WindowsReadAt map[string]time.Time `json:"windows_read_at,omitempty"`
	WindowsAbsent []string             `json:"windows_absent,omitempty"`
	Extra         quota.ExtraUsage     `json:"extra_usage,omitzero"`
	Probed        time.Time            `json:"probed,omitzero"`
	ProbeError    string               `json:"probe_error,omitempty"`
	RefusedRead   quota.ReadRefusal    `json:"refused_read,omitempty"`
	Misses        int                  `json:"misses,omitempty"`
	RefusedSince  time.Time            `json:"refused_since,omitzero"`
	HeldTold      bool                 `json:"held_told,omitzero"`
	RecordedUnder map[string]float64   `json:"recorded_under,omitempty"`
}

func (s savedUsage) readRefusals(readIn func(text string) quota.ReadRefusal) (changed bool) {
	for id, r := range s.Readings {
		if refused := r.refusal(readIn); refused != r.RefusedRead {
			r.RefusedRead = refused
			s.Readings[id] = r
			changed = true
		}
	}
	return changed
}

// A file from before RefusedRead was kept has only the refusal's start and its
// text, which readIn reads. One with no start is from before a refused read
// held an account. A refusal this router doesn't know counts as none.
func (r savedReading) refusal(readIn func(text string) quota.ReadRefusal) quota.ReadRefusal {
	switch {
	case status.RefusedRead(r.RefusedRead) != 0:
		return r.RefusedRead
	case r.RefusedRead == "" && !r.RefusedSince.IsZero():
		return readIn(r.ProbeError)
	}
	return ""
}

// KeptHolds is what the state file keeps of the accounts held back from every
// request, for a launch made while the router is down.
type KeptHolds struct {
	readings map[string]savedReading
	tokens   map[string]savedTokens
}

type KeptHold struct {
	RefusedRead quota.ReadRefusal
	Foreign     bool
}

// KeptHoldsIn leaves the file as it is, even a corrupt one, which the router
// sets aside as it starts. With no file it keeps none.
func KeptHoldsIn(stateDir string, readIn func(text string) quota.ReadRefusal) (KeptHolds, error) {
	path := filepath.Join(stateDir, stateFileName)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return KeptHolds{}, nil
	case err != nil:
		return KeptHolds{}, err
	}
	saved, err := parseState(data)
	if err != nil {
		return KeptHolds{}, fmt.Errorf("read the state file %s: %w", path, err)
	}
	saved.readRefusals(readIn)
	return KeptHolds{readings: saved.Readings, tokens: saved.Tokens}, nil
}

// Of counts a hold only if it was found of token, as the router starts afresh
// on one replaced since.
func (k KeptHolds) Of(id string, token tokens.Token) KeptHold {
	held, kept := hash(token.Reveal()), k.tokens[id]
	var hold KeptHold
	if sameToken(kept.SHA256, held) {
		hold.RefusedRead = k.readings[id].RefusedRead
	}
	hold.Foreign = sameToken(kept.Foreign, held)
	return hold
}

func (f *stateFile) load(path string) {
	f.path = path
	now := f.now()
	saved := f.read(now)
	refusals := saved.readRefusals(f.refusalIn)
	tokens := f.accounts.recall(saved.Tokens, f.heirs, now)
	sessions, unpinned := f.sessions.recall(saved.savedSessions, f.accounts, now, f.state.pools.current())
	f.state.recallPins(f.sessions.pinsNow())
	for _, gone := range unpinned {
		f.emit(gone.unpinned())
	}
	usage := f.state.recall(saved.savedUsage, f.accounts.holding(saved.Tokens))
	untold := f.state.untold()
	for _, held := range untold {
		f.emit(held)
	}
	told := f.told.recall(saved.TokenYears, f.accounts.includes)
	if refusals || tokens || sessions || usage || told || len(untold) > 0 {
		f.changes.note()
	}
	held := f.snapshot()
	logger.Info("loaded state", "path", path, "assignments", len(held.Sessions), "pin", held.everyPin().said(), "readings", held.read())
}

func (f *stateFile) read(now time.Time) savedState {
	data, err := os.ReadFile(f.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return savedState{}
	case err != nil:
		logger.Warn("can't read the state file; starting empty", "path", f.path, "error", err)
		return savedState{}
	}
	h, err := parseState(data)
	if err != nil {
		f.setAside(now, err)
		return savedState{}
	}
	return h
}

func parseState(data []byte) (savedState, error) {
	var h savedState
	if err := json.Unmarshal(data, &h); err != nil {
		return savedState{}, err
	}
	if h.Version != stateVersion {
		return savedState{}, fmt.Errorf("version %d, where %d is known", h.Version, stateVersion)
	}
	return h, nil
}

func (f *stateFile) setAside(now time.Time, corruption error) {
	aside, err := atomicfile.SetAside(f.path, now)
	if aside == "" {
		logger.Warn("state file corrupt, and can't be set aside; starting empty", "path", f.path, "error", corruption, "rename_error", err)
		return
	}
	logger.Warn("state file corrupt; set aside, starting empty", "path", f.path, "aside", aside, "error", corruption)
	if err != nil {
		logger.Warn("can't remove the older state files set aside", "path", f.path, "error", err)
	}
}

func (f *stateFile) keep(ctx context.Context) {
	prune := time.NewTicker(pruneEvery)
	defer prune.Stop()
	routine := time.NewTicker(saveRoutineEvery)
	defer routine.Stop()
	for {
		select {
		case <-f.changes.noted:
			select {
			case <-time.After(saveAfter):
			case <-ctx.Done():
			}
			f.save()
		case <-routine.C:
			f.save()
		case <-prune.C:
			f.prune(f.now())
		case <-ctx.Done():
			f.save()
			return
		}
	}
}

func (f *stateFile) prune(now time.Time) {
	f.sessions.prune(now)
	if f.accounts.forget(now) {
		logger.Debug("forgot tokens replaced a week ago")
		f.changes.note()
	}
}

func (f *stateFile) save() {
	if f.path == "" || !f.changes.unsaved.Swap(false) {
		return
	}
	if err := f.store(f.snapshot()); err != nil {
		logger.Warn("can't save the state file", "path", f.path, "error", err)
		f.changes.unsaved.Store(true)
	}
}

func (f *stateFile) snapshot() savedState {
	return savedState{
		Version:       stateVersion,
		savedSessions: f.sessions.saved(),
		Tokens:        f.accounts.kept(),
		savedUsage:    f.state.saved(),
		TokenYears:    f.told.saved(),
	}
}

func (f *stateFile) store(h savedState) error {
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	return f.write(f.path, append(data, '\n'))
}

func writeState(path string, data []byte) error {
	return atomicfile.Write(path, data, 0o600)
}
