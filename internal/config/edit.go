package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

// It holds no secret.
const newFilePerm fs.FileMode = 0o644

var (
	ErrConfigured    = errors.New("already configured")
	ErrNotConfigured = errors.New("not configured")
	// Matches ErrNotConfigured and says the same.
	ErrPoolNotConfigured = fmt.Errorf("%w", ErrNotConfigured)
	ErrOnlyAccount       = errors.New("a config needs one at least")
	// The change can be made again to the file as it now stands.
	ErrChanged = errors.New("changed while it was being edited")
)

// Redacted, as a token may be pasted where an id goes.
func NotConfigured(id string) error {
	return fmt.Errorf("%s is %w", accountNamed(id), ErrNotConfigured)
}

type NewAccount struct {
	ID      string
	Label   string
	Plan    string
	Primary bool
	Pool    string
}

func (a NewAccount) taken() (NewAccount, error) {
	name := accountNamed(a.ID)
	label, labelErr := labelOf(a.ID, a.Label)
	if err := errors.Join(checkID(accountKind, name, a.ID), labelErr, checkPlan(name, a.Plan)); err != nil {
		return NewAccount{}, err
	}
	a.Label, a.Plan = label, planNamed(a.Plan)
	return a, nil
}

func labelOf(id, given string) (string, error) {
	label, err := takeLabel(accountKind, accountNamed(id), given)
	if err != nil || label == id {
		return "", err
	}
	return label, nil
}

// Draft edits the config file as text, so comments and layout stay. Each edit
// is read back and must make exactly the change meant before it's taken.
type Draft struct {
	path    string
	homeDir func() (string, error)
	// nil if the file wasn't there.
	read []byte
	doc  document
	// cfg is nil while the draft holds no account.
	file file
	cfg  *Config
}

// A file that isn't there reads as empty, and Save makes it.
func Edit(path string, homeDir func() (string, error)) (*Draft, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read config: %w", err)
	}
	f, meta, err := decodeFile(path, data)
	if err != nil {
		return nil, err
	}
	d := &Draft{path: path, homeDir: homeDir, read: data, doc: newDocument(string(data)), file: f}
	if len(f.Accounts) > 0 {
		if d.cfg, err = f.check(path, meta, homeDir); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *Draft) Config() *Config {
	return d.cfg
}

func (d *Draft) AddAccount(given NewAccount) error {
	a, err := given.taken()
	if err != nil {
		return err
	}
	if d.index(a.ID) >= 0 {
		return configured(a.ID)
	}
	if i := slices.IndexFunc(d.file.Accounts, func(b fileAccount) bool { return strings.EqualFold(b.ID, a.ID) }); i >= 0 {
		return caseClash(d.file.Accounts[i].ID, a.ID)
	}
	if a.Pool != "" {
		p := d.poolIndex(a.Pool)
		if p < 0 {
			return PoolNotConfigured(a.Pool)
		}
		a.Pool = d.file.Pools[p].ID
	}
	change := fmt.Sprintf("add account %q", a.ID)
	tables, err := d.accountTables(change)
	if err != nil {
		return err
	}
	doc, want := d.doc, d.file
	want.Accounts = slices.Clone(d.file.Accounts)
	if a.Primary {
		marks, accounts := d.othersUnmarked(tables, a.Pool, -1)
		doc, want.Accounts = doc.without(marks), accounts
	}
	doc = doc.insert(doc.newAccountAt(), a.lines())
	want.Accounts = append(want.Accounts, fileAccount{ID: a.ID, Label: a.Label, Plan: a.Plan, Primary: a.Primary, Pool: a.Pool})
	return d.take(doc, want, change)
}

func (d *Draft) othersUnmarked(tables []span, pool string, except int) ([]int, []fileAccount) {
	accounts := slices.Clone(d.file.Accounts)
	var marks []int
	for i := range accounts {
		if i != except && accounts[i].Primary && SamePool(accounts[i].Pool, pool) {
			marks = append(marks, d.doc.linesOf(primaryKey, tables[i])...)
			accounts[i].Primary = false
		}
	}
	return marks, accounts
}

func (d *Draft) RemoveAccount(id string) error {
	i := d.index(id)
	switch {
	case i < 0:
		return NotConfigured(id)
	case len(d.file.Accounts) == 1:
		return fmt.Errorf("account %q is the only one, and %w", id, ErrOnlyAccount)
	}
	change := fmt.Sprintf("remove account %q", id)
	tables, err := d.accountTables(change)
	if err != nil {
		return err
	}
	want := d.file
	want.Accounts = slices.Delete(slices.Clone(d.file.Accounts), i, i+1)
	return d.take(d.doc.cut(tables[i]), want, change)
}

func (d *Draft) Upstream() (string, error) {
	if d.cfg != nil {
		return d.cfg.Upstream, nil
	}
	if err := checkUpstream(d.file.Upstream); err != nil {
		return "", invalid(d.path, err)
	}
	return d.file.Upstream, nil
}

// False for an account that's primary only as the first, none marked.
func (d *Draft) MarksPrimaryOf(id string) bool {
	i := d.index(id)
	return i >= 0 && d.file.Accounts[i].Primary
}

// Whether a label is written, rather than the id standing in.
func (d *Draft) Labelled(id string) bool {
	i := d.index(id)
	return i >= 0 && d.file.Accounts[i].Label != ""
}

func (d *Draft) PlanAlias(id string) string {
	i := d.index(id)
	if i < 0 {
		return ""
	}
	if plan := d.file.Accounts[i].Plan; planNamed(plan) != plan {
		return plan
	}
	return ""
}

func (d *Draft) SetPrimary(id string) error {
	i := d.index(id)
	switch {
	case i < 0:
		return NotConfigured(id)
	case d.file.Accounts[i].Primary:
		return nil
	}
	change := fmt.Sprintf("make account %q the primary", id)
	tables, err := d.accountTables(change)
	if err != nil {
		return err
	}
	want := d.file
	marks, accounts := d.othersUnmarked(tables, d.file.Accounts[i].Pool, i)
	want.Accounts = accounts
	want.Accounts[i].Primary = true
	if own := d.doc.linesOf(primaryKey, tables[i]); len(own) > 0 {
		doc := d.doc.replaced(own[0], withValue(d.doc.lines[own[0]], "true"))
		return d.take(doc.without(marks), want, change)
	}
	doc := d.doc.without(marks)
	doc = doc.putKey(doc.accounts()[i], "primary", "true")
	return d.take(doc, want, change)
}

func (d *Draft) UnmarkPrimary(id string) error {
	i := d.index(id)
	switch {
	case i < 0:
		return NotConfigured(id)
	case !d.file.Accounts[i].Primary:
		return nil
	}
	change := fmt.Sprintf("take primary off account %q", id)
	tables, err := d.accountTables(change)
	if err != nil {
		return err
	}
	want := d.file
	want.Accounts = slices.Clone(d.file.Accounts)
	want.Accounts[i].Primary = false
	return d.take(d.doc.without(d.doc.linesOf(primaryKey, tables[i])), want, change)
}

func (d *Draft) SetPrimeDay(day string) error {
	if _, err := ParseDay(day); err != nil {
		return err
	}
	want := d.file
	want.Prime.Day = day
	change := fmt.Sprintf("set prime.day to %q", day)
	if day == "" {
		change = "take prime.day out"
	}
	return d.take(d.doc.withPrimeDay(day), want, change)
}

func (d *Draft) SetLabel(id, given string) error {
	i := d.index(id)
	if i < 0 {
		return NotConfigured(id)
	}
	label, err := labelOf(id, given)
	if err != nil {
		return err
	}
	if d.file.Accounts[i].shownAs() == (fileAccount{ID: id, Label: label}).shownAs() {
		return nil
	}
	return d.setAccountKey(id, "label", written(label), func(a *fileAccount) { a.Label = label })
}

func (d *Draft) SetID(id, newID string) error {
	if d.index(id) < 0 {
		return NotConfigured(id)
	}
	if err := checkID(accountKind, accountNamed(newID), newID); err != nil {
		return err
	}
	if newID == id {
		return nil
	}
	if d.index(newID) >= 0 {
		return configured(newID)
	}
	if i := slices.IndexFunc(d.file.Accounts, func(a fileAccount) bool { return a.ID != id && strings.EqualFold(a.ID, newID) }); i >= 0 {
		return caseClash(d.file.Accounts[i].ID, newID)
	}
	return d.setAccountKey(id, "id", written(newID), func(a *fileAccount) { a.ID = newID })
}

func (d *Draft) SetPlan(id, plan string) error {
	if err := checkPlan(accountNamed(id), plan); err != nil {
		return err
	}
	plan = planNamed(plan)
	return d.setAccountKey(id, "plan", written(plan), func(a *fileAccount) { a.Plan = plan })
}

func (d *Draft) SetReserve(id string, reserve float64) error {
	if err := checkReserve(accountNamed(id), reserve); err != nil {
		return err
	}
	return d.setAccountKey(id, "reserve", writtenFloat(reserve), func(a *fileAccount) { a.Reserve = reserve })
}

func (d *Draft) setAccountKey(id, key, value string, set func(*fileAccount)) error {
	i := d.index(id)
	if i < 0 {
		return NotConfigured(id)
	}
	want := d.file
	want.Accounts = slices.Clone(d.file.Accounts)
	set(&want.Accounts[i])
	if want.Accounts[i] == d.file.Accounts[i] {
		return nil
	}
	change := fmt.Sprintf("set %s to %s in account %q", key, value, id)
	if value == "" {
		change = fmt.Sprintf("take %s out of account %q", key, id)
	}
	tables, err := d.accountTables(change)
	if err != nil {
		return err
	}
	return d.take(d.doc.withKey(tables[i], key, value), want, change)
}

func (d *Draft) index(id string) int {
	return slices.IndexFunc(d.file.Accounts, func(a fileAccount) bool { return a.ID == id })
}

func (d *Draft) accountTables(change string) ([]span, error) {
	tables := d.doc.accounts()
	if len(tables) != len(d.file.Accounts) {
		return nil, d.cantMake(change)
	}
	return tables, nil
}

func (d *Draft) take(doc document, want file, change string) error {
	got, meta, err := decode(doc.text())
	if err != nil || !reflect.DeepEqual(got, want) {
		return d.cantMake(change)
	}
	cfg, err := got.check(d.path, meta, d.homeDir)
	if err != nil {
		return err
	}
	d.doc, d.file, d.cfg = doc, got, cfg
	return nil
}

func (d *Draft) cantMake(change string) error {
	return fmt.Errorf("editing %s as text wouldn't make exactly the change meant, so it's left as it was: %s by hand", d.path, change)
}

// Writes through a link to where it leads, rather than replacing it.
func (d *Draft) Save() error {
	target, err := atomicfile.Target(d.path)
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	perm, err := d.unchanged(target)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := atomicfile.Write(target, []byte(d.marked().text()), perm); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func (d *Draft) marked() document {
	if d.doc.text() == string(d.read) {
		return d.doc
	}
	return d.doc.idsMarked(d.file)
}

func (d document) idsMarked(want file) document {
	doc := d.withIDsMarked()
	if got, _, err := decode(doc.text()); err != nil || !reflect.DeepEqual(got, want) {
		return d
	}
	return doc
}

func (d *Draft) unchanged(target string) (fs.FileMode, error) {
	info, err := os.Stat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return newFilePerm, d.expect(nil)
	}
	if err != nil {
		return 0, fmt.Errorf("read config: %w", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return 0, fmt.Errorf("read config: %w", err)
	}
	return info.Mode().Perm(), d.expect(data)
}

func (d *Draft) expect(data []byte) error {
	if !bytes.Equal(data, d.read) {
		return fmt.Errorf("%s %w, so it's left as it is: try again", d.path, ErrChanged)
	}
	return nil
}
