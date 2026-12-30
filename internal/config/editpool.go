package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/prose"
)

var (
	ErrOnlyPool        = errors.New("a config with pools needs one at least, for an account added to go into")
	ErrPoolHasAccounts = errors.New("has accounts: move each to another pool, or remove it, first")
)

// Matches ErrPoolNotConfigured, and so ErrNotConfigured.
func PoolNotConfigured(id string) error {
	return fmt.Errorf("%s is %w", poolNamed(id), ErrPoolNotConfigured)
}

func poolConfigured(id string) error {
	return fmt.Errorf("%s is %w", poolNamed(id), ErrConfigured)
}

type NewPool struct {
	ID    string
	Label string
	// Absolute or starting ~/, written as given; none leaves it unfenced.
	Dirs []string
}

func (p NewPool) written() filePool {
	return filePool{ID: p.ID, Label: p.Label, Dirs: p.Dirs}
}

func (p NewPool) taken() (NewPool, error) {
	label, labelErr := poolLabelOf(p.ID, p.Label)
	if err := errors.Join(checkID(poolKind, poolNamed(p.ID), p.ID), labelErr); err != nil {
		return NewPool{}, err
	}
	p.Label, p.Dirs = label, dirsGiven(p.Dirs)
	return p, nil
}

func poolLabelOf(id, given string) (string, error) {
	label, err := TakePoolLabel(id, given)
	if err != nil || label == id {
		return "", err
	}
	return label, nil
}

func dirsGiven(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	return slices.Clone(dirs)
}

// Added to a config from before pools, it puts every account in it: a config
// with pools needs each account in one.
func (d *Draft) AddPool(given NewPool) error {
	p, err := given.taken()
	if err != nil {
		return err
	}
	if d.poolIndex(p.ID) >= 0 {
		return poolConfigured(p.ID)
	}
	change := fmt.Sprintf("add pool %q", p.ID)
	if _, err := d.poolTables(change); err != nil {
		return err
	}
	doc, want := d.doc, d.file
	if len(d.file.Pools) == 0 {
		if doc, want.Accounts, err = d.allInPool(p.ID, change); err != nil {
			return err
		}
	}
	want.Pools = append(slices.Clone(d.file.Pools), p.written())
	return d.take(doc.insert(doc.newPoolAt(), p.lines()), want, change)
}

func (d *Draft) allInPool(id, change string) (document, []fileAccount, error) {
	tables, err := d.accountTables(change)
	if err != nil {
		return document{}, nil, err
	}
	doc, accounts := d.doc, slices.Clone(d.file.Accounts)
	for i := len(tables) - 1; i >= 0; i-- {
		doc = doc.withKey(tables[i], "pool", quote(id))
		accounts[i].Pool = id
	}
	return doc, accounts, nil
}

func (d *Draft) RemovePool(id string) error {
	i := d.poolIndex(id)
	if i < 0 {
		return PoolNotConfigured(id)
	}
	id = d.file.Pools[i].ID
	if in := d.accountsIn(id); len(in) > 0 {
		return fmt.Errorf("%s, holding %s, %w", poolNamed(id), prose.List(in), ErrPoolHasAccounts)
	}
	if len(d.file.Pools) == 1 {
		return fmt.Errorf("%s is the only one, and %w", poolNamed(id), ErrOnlyPool)
	}
	change := fmt.Sprintf("remove pool %q", id)
	tables, err := d.poolTables(change)
	if err != nil {
		return err
	}
	want := d.file
	want.Pools = slices.Delete(slices.Clone(d.file.Pools), i, i+1)
	return d.take(d.doc.cut(tables[i]), want, change)
}

func (d *Draft) accountsIn(id string) []string {
	var in []string
	for i, a := range d.file.Accounts {
		if SamePool(a.Pool, id) {
			in = append(in, a.name(i))
		}
	}
	return in
}

func (d *Draft) SetPoolLabel(id, given string) error {
	i := d.poolIndex(id)
	if i < 0 {
		return PoolNotConfigured(id)
	}
	id = d.file.Pools[i].ID
	label, err := poolLabelOf(id, given)
	if err != nil {
		return err
	}
	if d.file.Pools[i].shownAs() == (filePool{ID: id, Label: label}).shownAs() {
		return nil
	}
	return d.setPoolKey(i, "label", written(label), func(p *filePool) { p.Label = label })
}

// The same directories in another form, ~/ for whole, are still written, so a
// fence can travel. A multi-line array can't be edited in place.
func (d *Draft) SetPoolDirs(id string, dirs []string) error {
	i := d.poolIndex(id)
	if i < 0 {
		return PoolNotConfigured(id)
	}
	dirs, was := dirsGiven(dirs), d.file.Pools[i].Dirs
	if slices.Equal(cleaned(dirs), cleaned(was)) {
		return nil
	}
	if d.dirsSpanLines(i) {
		if slices.Equal(d.placed(dirs), d.placed(was)) {
			return nil
		}
		return fmt.Errorf("%s writes its dirs across lines, which editing %s as text can't change: set them by hand", poolNamed(d.file.Pools[i].ID), d.path)
	}
	return d.setPoolKey(i, "dirs", writtenDirs(dirs), func(p *filePool) { p.Dirs = dirs })
}

// FromHome returns dirs with those inside home written ~/, so fences hold on a
// Mac with another home.
func (d *Draft) FromHome(dirs []string) []string {
	home, err := findHome(d.homeDir)
	if err != nil || len(dirs) == 0 {
		return dirs
	}
	written := make([]string, len(dirs))
	for i, dir := range dirs {
		written[i] = writtenFrom(home, dir)
	}
	return written
}

func cleaned(dirs []string) []string {
	clean := make([]string, len(dirs))
	for i, dir := range dirs {
		clean[i] = filepath.Clean(dir)
	}
	return clean
}

func (d *Draft) placed(dirs []string) []string {
	home, err := findHome(d.homeDir)
	found := make([]string, len(dirs))
	for i, dir := range dirs {
		found[i] = dir
		if err == nil || !strings.HasPrefix(dir, homePrefix) {
			found[i] = expandIn(home, dir)
		}
	}
	return found
}

func (d *Draft) dirsSpanLines(i int) bool {
	tables := d.doc.pools()
	if len(tables) != len(d.file.Pools) {
		return false
	}
	k := d.doc.keyAt(tables[i], "dirs")
	if k < 0 {
		return false
	}
	_, given, _ := strings.Cut(d.doc.lines[k], "=")
	given = strings.TrimLeft(given, " \t")
	return strings.HasPrefix(given, "[") && arrayEnd(given) < 0
}

func (d *Draft) SetPool(id, pool string) error {
	i := d.index(id)
	if i < 0 {
		return NotConfigured(id)
	}
	p := d.poolIndex(pool)
	if p < 0 {
		return PoolNotConfigured(pool)
	}
	pool = d.file.Pools[p].ID
	if SamePool(d.file.Accounts[i].Pool, pool) {
		return nil
	}
	change := fmt.Sprintf("set pool to %q in account %q", pool, id)
	tables, err := d.accountTables(change)
	if err != nil {
		return err
	}
	want := d.file
	want.Accounts = slices.Clone(d.file.Accounts)
	want.Accounts[i].Pool, want.Accounts[i].Primary = pool, false
	// The pool key goes in below the table's last key, so the primary lines stay
	// where they were.
	marks := d.doc.linesOf(primaryKey, tables[i])
	return d.take(d.doc.withKey(tables[i], "pool", quote(pool)).without(marks), want, change)
}

func (d *Draft) setPoolKey(i int, key, value string, set func(*filePool)) error {
	want := d.file
	want.Pools = slices.Clone(d.file.Pools)
	set(&want.Pools[i])
	if reflect.DeepEqual(want.Pools[i], d.file.Pools[i]) {
		return nil
	}
	id := d.file.Pools[i].ID
	change := fmt.Sprintf("set %s to %s in pool %q", key, value, id)
	if value == "" {
		change = fmt.Sprintf("take %s out of pool %q", key, id)
	}
	tables, err := d.poolTables(change)
	if err != nil {
		return err
	}
	return d.take(d.doc.withKey(tables[i], key, value), want, change)
}

func (d *Draft) poolIndex(id string) int {
	return configuredPool(d.file.Pools, id)
}

func (d *Draft) poolTables(change string) ([]span, error) {
	tables := d.doc.pools()
	if len(tables) != len(d.file.Pools) {
		return nil, d.cantMake(change)
	}
	return tables, nil
}
