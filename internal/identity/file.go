package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/filelock"
)

const (
	fileName = "accounts.json"
	lockName = "accounts.lock"
	// 2 since pools, so a release from before pools, which reads 1 alone, never
	// writes over one and drops its pools.
	version            = 2
	versionBeforePools = 1
)

var ErrDamaged = errors.New("the accounts record is damaged")

// So a File with no state directory never touches a record in the working
// directory.
var errNoDirectory = errors.New("the accounts record has no state directory")

type File struct {
	dir string
}

func NewFile(stateDir string) File {
	return File{dir: stateDir}
}

func (f File) Path() string {
	return filepath.Join(f.dir, fileName)
}

// Empty if there's no file. A damaged file is left as it is.
func (f File) Read() (Record, error) {
	if f.dir == "" {
		return Record{}, fmt.Errorf("read the accounts record: %w", errNoDirectory)
	}
	data, err := os.ReadFile(f.Path())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Record{}, nil
	case err != nil:
		return Record{}, fmt.Errorf("read the accounts record: %w", err)
	}
	r, err := decode(data)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %s: %w", ErrDamaged, f.Path(), err)
	}
	return r, nil
}

// Read and written under the record's lock. Decide inside change, so what's
// decided still holds when written.
//
// change must never call Update on the record: a second lock in one process
// waits on the first for good. The config has no lock of its own, so changes
// to it that go with the record's use Change.
func (f File) Update(change func(*Record) error) error {
	unlock, err := f.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := f.Read()
	if err != nil {
		return err
	}
	if err := change(&r); err != nil {
		return err
	}
	return f.write(r)
}

// change calls commit to write the record at the point its steps need it. If it
// fails after that, the record is put back under the same lock; if that fails
// too, the record is left ahead, which the next change puts right.
func (f File) Change(change func(r *Record, commit func() error) error) error {
	unlock, err := f.lock()
	if err != nil {
		return err
	}
	defer unlock()
	_, statErr := os.Lstat(f.Path())
	r, err := f.Read()
	if err != nil {
		return err
	}
	was, existed := r.clone(), !errors.Is(statErr, fs.ErrNotExist)
	written := false
	commit := func() error {
		if written || r.equal(was) {
			return nil
		}
		if err := f.write(r); err != nil {
			return err
		}
		written = true
		return nil
	}
	if err := change(&r, commit); err != nil {
		if written {
			err = errors.Join(err, f.restore(was, existed))
		}
		return err
	}
	return commit()
}

func (f File) restore(was Record, existed bool) error {
	var err error
	if existed {
		err = f.write(was)
	} else {
		err = os.Remove(f.Path())
	}
	if err != nil {
		return fmt.Errorf("put the accounts record back: %w", err)
	}
	return nil
}

func (f File) write(r Record) error {
	data, err := encode(r)
	if err != nil {
		return fmt.Errorf("write the accounts record: %w", err)
	}
	if err := atomicfile.Write(f.Path(), data, 0o600); err != nil {
		return fmt.Errorf("write the accounts record: %w", err)
	}
	return nil
}

// The lock file is never removed: the lock goes with the process that held it.
func (f File) lock() (unlock func(), err error) {
	if f.dir == "" {
		return nil, fmt.Errorf("take the accounts record's lock: %w", errNoDirectory)
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return nil, fmt.Errorf("take the accounts record's lock: %w", err)
	}
	unlock, err = filelock.Take(filepath.Join(f.dir, lockName))
	if err != nil {
		return nil, fmt.Errorf("take the accounts record's lock: %w", err)
	}
	return unlock, nil
}

func (r Record) clone() Record {
	return Record{Accounts: slices.Clone(r.Accounts), Pools: slices.Clone(r.Pools)}
}

func (r Record) equal(other Record) bool {
	return slices.Equal(r.Accounts, other.Accounts) && slices.EqualFunc(r.Pools, other.Pools, PoolEntry.Equal)
}

type recordFile struct {
	Version  int         `json:"version"`
	Accounts []Entry     `json:"accounts"`
	Pools    []PoolEntry `json:"pools,omitempty"`
}

// Version 1 pools that are live and unlabelled are this Mac's.
func decode(data []byte) (Record, error) {
	var file recordFile
	if err := json.Unmarshal(data, &file); err != nil {
		return Record{}, err
	}
	switch file.Version {
	case version:
	case versionBeforePools:
		for i, p := range file.Pools {
			file.Pools[i].Here = p.Removed.IsZero() && p.Label == ""
		}
	default:
		return Record{}, fmt.Errorf("version %d, where %d at most is known", file.Version, version)
	}
	r := Record{Accounts: file.Accounts, Pools: file.Pools}
	if err := r.check(); err != nil {
		return Record{}, err
	}
	return r, nil
}

func Decode(data []byte) (Record, error) {
	r, err := decode(data)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	return r, nil
}

func (r Record) Encode() ([]byte, error) {
	return encode(r)
}

func encode(r Record) ([]byte, error) {
	stamped := Record{Accounts: make([]Entry, len(r.Accounts)), Pools: slices.Clone(r.Pools)}
	for i, e := range r.Accounts {
		e.Added, e.Removed = stamp(e.Added), stamp(e.Removed)
		stamped.Accounts[i] = e
	}
	for i := range stamped.Pools {
		p := &stamped.Pools[i]
		p.Added, p.Removed = stamp(p.Added), stamp(p.Removed)
	}
	if err := stamped.check(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(recordFile{Version: version, Accounts: stamped.Accounts, Pools: stamped.Pools}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func stamp(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

func (r Record) check() error {
	for i, e := range r.Accounts {
		if err := e.check(); err != nil {
			return fmt.Errorf("account #%d %w", i+1, err)
		}
	}
	for i, p := range r.Pools {
		if err := p.check(); err != nil {
			return fmt.Errorf("pool #%d %w", i+1, err)
		}
	}
	return errors.Join(
		r.unique("id", func(e Entry) string { return strings.ToLower(e.ID) }),
		r.unique("organization", func(e Entry) string { return e.Organization }),
		r.unique("former id", func(e Entry) string { return strings.ToLower(e.Was) }),
		r.noIDFormer(),
		r.uniquePools(),
	)
}

func (r Record) uniquePools() error {
	ids := make(map[string]int, len(r.Pools))
	first := -1
	for i, p := range r.Pools {
		id := strings.ToLower(p.ID)
		if j, ok := ids[id]; ok {
			return fmt.Errorf("pools #%d and #%d have the same id", j+1, i+1)
		}
		ids[id] = i
		if p.First && first >= 0 {
			return fmt.Errorf("pools #%d and #%d are each the first", first+1, i+1)
		}
		if p.First {
			first = i
		}
	}
	return nil
}

func (e Entry) check() error {
	return checkKept(e.ID, e.Label, e.Added, e.Removed)
}

func (p PoolEntry) check() error {
	return checkKept(p.ID, p.Label, p.Added, p.Removed)
}

// Removed before added is allowed: a clock set ahead and later put right.
func checkKept(id, label string, added, removed time.Time) error {
	switch {
	case !wellFormed(id):
		return errors.New("has no id switchboard makes")
	case added.IsZero():
		return errors.New("has no time it was added")
	case !removed.IsZero() && label == "":
		return errors.New("was removed without a label")
	}
	return nil
}

func (r Record) unique(what string, key func(Entry) string) error {
	seen := make(map[string]int, len(r.Accounts))
	for i, e := range r.Accounts {
		k := key(e)
		if k == "" {
			continue
		}
		if first, ok := seen[k]; ok {
			return fmt.Errorf("accounts #%d and #%d have the same %s", first+1, i+1, what)
		}
		seen[k] = i
	}
	return nil
}

func (r Record) noIDFormer() error {
	had := make(map[string]int, len(r.Accounts))
	for i, e := range r.Accounts {
		if e.Was != "" {
			had[strings.ToLower(e.Was)] = i
		}
	}
	for i, e := range r.Accounts {
		if j, ok := had[strings.ToLower(e.ID)]; ok && j != i {
			return fmt.Errorf("account #%d's id is the one account #%d had before switchboard made ids", i+1, j+1)
		}
	}
	return nil
}
