package idmove

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/linescan"
)

var lineEnding = []byte{'\n'}

var (
	ErrStagedRecord   = errors.New("its accounts record doesn't read")
	ErrBeforeIDs      = errors.New("another Mac exported it before switchboard made account ids, so its accounts can't be told: export it again from that Mac once it runs this version of switchboard, or leave it out")
	ErrUnsynced       = errors.New("its accounts record hasn't synced yet: import it again once it has")
	ErrConfigUnsynced = errors.New("its config hasn't synced yet: import it again once it has")
	ErrStagedConfig   = errors.New("its config doesn't read")
)

var ErrNoFirstPool = errors.New("this Mac's accounts record notes no first pool to give the history of a folder exported before pools")

// Renames are how a folder staged to import is renamed onto this Mac's ids.
type Renames struct {
	steps    []renames
	pools    renames
	unpooled string
	apart    []identity.Apart
	members  map[string][]string
}

func (r Renames) Apart() []identity.Apart {
	return r.apart
}

func Apart(renames []Renames) []identity.Apart {
	var apart []identity.Apart
	for _, r := range renames {
		for _, p := range r.apart {
			if !slices.ContainsFunc(apart, func(said identity.Apart) bool { return config.SamePool(said.Pool, p.Pool) }) {
				apart = append(apart, p)
			}
		}
	}
	return apart
}

func (r Renames) Of(id string) string {
	for _, step := range r.steps {
		id = step.of(id)
	}
	return id
}

func (r Renames) renaming() ledger.Renaming {
	rename := ledger.Renaming{Unpooled: r.unpooled}
	if !r.namesNone() {
		rename.Account = r.Of
	}
	if !r.pools.none() {
		rename.Pool = r.pools.of
	}
	return rename
}

func (r Renames) none() bool {
	return r.namesNone() && r.pools.none() && r.unpooled == ""
}

func (r Renames) namesNone() bool {
	for _, step := range r.steps {
		if !step.none() {
			return false
		}
	}
	return true
}

type Here struct {
	Install  func() (string, error)
	Accounts config.Accounts
	Pools    config.Pools

	// JoinFolders sets these: the pools the record held as the import began, and the accounts
	// the folders' Macs' configs put in each.
	before  []identity.PoolEntry
	members map[string][]string
}

type folderKind int

const (
	carriesRecord folderKind = iota
	recordless
	ownBeforeIDs
)

// theirs are the accounts its Mac's config copy configures, if theirsKnown.
type told struct {
	kind        folderKind
	manifest    export.Manifest
	record      identity.Record
	theirs      config.Accounts
	theirsKnown bool
}

func classify(dir string, here Here) (told, error) {
	m, err := export.ReadManifest(dir)
	if err != nil {
		return told{}, fmt.Errorf("read the export.json of a folder to import: %w", err)
	}
	f := told{manifest: m}
	if f.theirs, f.theirsKnown, err = theirConfig(dir, m); err != nil {
		return f, err
	}
	data, err := os.ReadFile(identity.NewFile(dir).Path())
	switch {
	case err == nil:
		f.kind = carriesRecord
		if f.record, err = identity.Decode(data); err != nil {
			return f, fmt.Errorf("%w: %w", ErrStagedRecord, err)
		}
		return f, nil
	case !errors.Is(err, fs.ErrNotExist):
		return f, fmt.Errorf("%w: %w", ErrStagedRecord, err)
	case m.Accounts:
		return f, ErrUnsynced
	case m.IDs:
		f.kind = recordless
		return f, nil
	}
	install, err := here.Install()
	switch {
	case err != nil:
		return f, fmt.Errorf("read this Mac's install id: %w", err)
	case m.Install != install:
		return f, ErrBeforeIDs
	}
	f.kind = ownBeforeIDs
	return f, nil
}

func theirConfig(dir string, m export.Manifest) (config.Accounts, bool, error) {
	data, err := configCopy(dir, m)
	if err != nil || data == nil {
		return nil, false, err
	}
	theirs, err := config.Members(data)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrStagedConfig, err)
	}
	return theirs, true, nil
}

// ConfigCopy returns nil if the folder's export.json says it holds no copy of the config.
func ConfigCopy(dir string) ([]byte, error) {
	m, err := export.ReadManifest(dir)
	if err != nil {
		return nil, fmt.Errorf("read the export.json of a folder to import: %w", err)
	}
	return configCopy(dir, m)
}

func configCopy(dir string, m export.Manifest) ([]byte, error) {
	// A copy whose removal a sync hasn't carried yet, or one an older switchboard left, isn't
	// the folder's.
	if !m.Config {
		return nil, nil
	}
	data, err := os.ReadFile(export.ConfigFile(dir))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ErrConfigUnsynced
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrStagedConfig, err)
	}
	return data, nil
}

// Refusal returns the error JoinFolder would refuse the folder with, or nil.
func Refusal(dir string, here Here) error {
	_, err := classify(dir, here)
	return err
}

// Refused tells a folder that's refused from one that couldn't be read.
func Refused(err error) bool {
	return slices.ContainsFunc([]error{ErrStagedRecord, ErrUnsynced, ErrStagedConfig, ErrConfigUnsynced, ErrBeforeIDs}, func(refused error) bool {
		return errors.Is(err, refused)
	})
}

// JoinFolder joins what the folder at dir names into record, and returns the renaming
// RenameFolder applies. On failure record is unchanged.
func JoinFolder(dir string, record *identity.Record, here Here) (Renames, error) {
	all, err := JoinFolders([]string{dir}, record, here)
	if err != nil {
		return Renames{}, err
	}
	return all[0], nil
}

// SeedFolder takes in only the accounts and pools the config configures. Removed and
// kept-apart ones arrive with a later import, like any others.
func SeedFolder(dir string, record *identity.Record, here Here) error {
	seeded := identity.Record{Accounts: slices.Clone(record.Accounts), Pools: slices.Clone(record.Pools)}
	if _, err := JoinFolder(dir, &seeded, here); err != nil {
		return err
	}
	seeded.Accounts = slices.DeleteFunc(seeded.Accounts, func(e identity.Entry) bool { return here.Accounts.Index(e.ID) < 0 })
	seeded.Pools = slices.DeleteFunc(seeded.Pools, func(p identity.PoolEntry) bool {
		_, configured := here.Pools.ByID(p.ID)
		return !configured
	})
	*record = seeded
	return nil
}

// JoinFolders takes each pool in alike from every folder, so every copy of a line goes to
// one pool whatever the folders' order. A pool's id is random: it's one pool on every Mac.
func JoinFolders(dirs []string, record *identity.Record, here Here) ([]Renames, error) {
	here.before = slices.Clone(record.Pools)
	// A first round, on a copy, finds the accounts each Mac puts in its pools. Join replaces
	// the record whole rather than changing it, so a value copy shares nothing it writes.
	scratch := *record
	members := make(map[string][]string)
	for _, dir := range dirs {
		rename, err := joinFolder(dir, &scratch, here)
		if err != nil {
			return nil, err
		}
		for pool, in := range rename.members {
			members[pool] = withIDs(members[pool], in)
		}
	}
	here.members = members
	joined := *record
	all := make([]Renames, len(dirs))
	for i, dir := range dirs {
		rename, err := joinFolder(dir, &joined, here)
		if err != nil {
			return nil, err
		}
		all[i] = rename
	}
	*record = joined
	return all, nil
}

func withIDs(ids, more []string) []string {
	if ids == nil {
		ids = []string{}
	}
	for _, id := range more {
		if !slices.ContainsFunc(ids, func(held string) bool { return strings.EqualFold(held, id) }) {
			ids = append(ids, id)
		}
	}
	return ids
}

func joinFolder(dir string, record *identity.Record, here Here) (Renames, error) {
	f, err := classify(dir, here)
	switch {
	case Refused(err):
		return Renames{}, fmt.Errorf("the folder %s can't be taken in: %w", export.FolderName(f.manifest.Install), err)
	case err != nil:
		return Renames{}, err
	}
	var unpooled string
	// A folder exported before pools has no first pool of its own, so it gets this Mac's.
	if f.manifest.BeforePools() {
		first, ok := record.FirstPool()
		if !ok {
			return Renames{}, ErrNoFirstPool
		}
		unpooled = FirstOf(here.Pools, first.ID)
	}
	rename, err := joined(f, record, here)
	if err != nil {
		return Renames{}, err
	}
	if first, ok := f.record.FirstPool(); ok && unpooled == "" {
		unpooled = rename.pools.of(first.ID)
	}
	rename.unpooled = unpooled
	return rename, nil
}

func joined(f told, record *identity.Record, here Here) (Renames, error) {
	switch f.kind {
	case recordless:
		return Renames{}, nil
	case ownBeforeIDs:
		return Renames{steps: []renames{formerIDs(*record)}}, nil
	}
	// If this Mac's install id can't be read, the folder is joined as another Mac's but no
	// label is taken, rather than refusing the import.
	install, installErr := here.Install()
	own := installErr == nil && f.manifest.Install == install
	as := identity.JoinAs{
		Configured: here.Accounts, Pools: here.Pools, From: f.manifest.Install, Own: own, Labels: installErr == nil && !own,
		Theirs: f.theirs, TheirsKnown: f.theirsKnown, Members: here.members, Before: here.before,
	}
	j, err := record.Join(f.record, as)
	if err != nil {
		return Renames{}, err
	}
	return Renames{steps: []renames{formerIDs(f.record), renames(j.Accounts)}, pools: renames(j.Pools), apart: j.Apart, members: j.Members}, nil
}

func formerIDs(record identity.Record) renames {
	r := make(renames)
	for _, e := range record.Accounts {
		if e.Was != "" {
			r[strings.ToLower(e.Was)] = e.ID
		}
	}
	return r
}

func RenameFolder(ctx context.Context, dir string, rename Renames) error {
	if rename.none() {
		return nil
	}
	h, renaming := historyIn(dir, time.Now), rename.renaming()
	for _, kind := range []struct {
		files *dayfile.Files
		names names
	}{{h.Readings, readingNames}, {h.Events, eventNames}} {
		if !kind.names.rewrittenBy(renaming) {
			continue
		}
		dates, err := kind.files.All()
		if err != nil {
			return fmt.Errorf("rename the %s staged to import: %w", kind.files.Name, err)
		}
		for _, date := range dates {
			if err := renameStagedDay(ctx, stagedDay{files: kind.files, names: kind.names, date: date}, renaming); err != nil {
				return err
			}
		}
	}
	dates, err := ledgerDates(h.Ledger)
	if err != nil {
		return err
	}
	for _, date := range dates {
		day := stagedDay{
			files: h.Ledger.Files(), names: lineNames, date: date,
			lines:   func(line func([]byte) []byte) error { return h.Ledger.RenameDay(date, line, renaming) },
			summary: func() error { return h.Ledger.RenameSummary(date, renaming) },
		}
		if err := renameStagedDay(ctx, day, renaming); err != nil {
			return err
		}
	}
	return nil
}

type stagedDay struct {
	files   *dayfile.Files
	names   names
	date    string
	lines   func(line func([]byte) []byte) error
	summary func() error
}

func renameStagedDay(ctx context.Context, day stagedDay, rename ledger.Renaming) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	files := day.files
	path := files.CompressedPath(day.date)
	lines := rewritingLines(day.names, rename)
	scan, err := scanStaged(path, files.LineMax, lines)
	if err != nil {
		return err
	}
	if day.summary != nil && !scan.renamed {
		scan.renamed, err = summaryRenamed(files.Dir, day.date, rename)
		if err != nil {
			return err
		}
	}
	switch {
	case !scan.renamed:
		return nil
	case scan.short != nil && !scan.read:
		logger.Warn(files.Name+" staged to import doesn't read, so it's left as it is", "file", path, "error", scan.short)
		if day.summary != nil {
			return day.summary()
		}
		return nil
	case scan.short != nil:
		logger.Warn(files.Name+" staged to import read short; its lines up to the damage are taken in", "file", path, "error", scan.short)
		if err := healStaged(path, files.LineMax); err != nil {
			return fmt.Errorf("rename the %s of %s staged to import: %w", files.Name, day.date, err)
		}
	}
	if day.lines != nil {
		return day.lines(lines)
	}
	_, err = files.Rewrite(day.date, lines)
	return err
}

type stagedScan struct {
	renamed, read bool
	short         error
}

func scanStaged(path string, most int, line func([]byte) []byte) (stagedScan, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return stagedScan{}, nil
	}
	if err != nil {
		return stagedScan{}, err
	}
	defer func() { _ = file.Close() }()
	var scan stagedScan
	scan.short = eachStaged(file, most, func(read []byte) {
		scan.read = true
		scan.renamed = scan.renamed || !bytes.Equal(line(read), read)
	})
	return scan, nil
}

func summaryRenamed(dir, date string, rename ledger.Renaming) (bool, error) {
	data, err := os.ReadFile(ledger.SummaryFile(dir, date))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rename.Changes(data), nil
}

func healStaged(path string, most int) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	return atomicfile.WriteModified(path, 0o600, info.ModTime(), func(w io.Writer) error {
		member := gzip.NewWriter(w)
		var written error
		// The read ends short at the damage: what reads before it is kept.
		_ = eachStaged(src, most, func(line []byte) {
			if written == nil {
				_, written = member.Write(line)
			}
			if written == nil {
				_, written = member.Write(lineEnding)
			}
		})
		return errors.Join(written, member.Close())
	})
}

func eachStaged(src io.Reader, most int, take func(line []byte)) error {
	members, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	lines := linescan.New(members, most)
	for lines.Scan() {
		if line := lines.Bytes(); json.Valid(line) {
			take(line)
		}
	}
	return lines.Err()
}
