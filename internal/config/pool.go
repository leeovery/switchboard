package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
)

// Sessions started inside a fenced pool's directories are routed across its
// accounts and no others.
type Pool struct {
	ID    string
	Label string
	// Dirs are absolute and clean; WrittenDirs the same as the config writes them,
	// ~/ and all, for showing.
	Dirs, WrittenDirs []string
	// Set only by FencesOf.
	Unplaced []string
}

func (p Pool) Fenced() bool {
	return len(p.Dirs) > 0
}

// dir must be absolute and clean, with any links already resolved.
func (p Pool) Covers(dir string) bool {
	return slices.ContainsFunc(p.Dirs, func(fence string) bool { return within(dir, fence) })
}

// None where root is nil. Every verb and setup ask this, so they never
// disagree.
func (p Pool) Missing(root fs.FS) []string {
	if root == nil || len(p.Dirs) != len(p.WrittenDirs) {
		return nil
	}
	var missing []string
	for i, dir := range p.Dirs {
		info, err := fs.Stat(root, cmp.Or(strings.TrimPrefix(dir, "/"), "."))
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			missing = append(missing, p.WrittenDirs[i])
		}
	}
	return missing
}

// None in a config from before pools.
type Pools []Pool

func (ps Pools) IDs() []string {
	ids := make([]string, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ids
}

func (ps Pools) ByID(id string) (Pool, bool) {
	return ps.find(func(p Pool) bool { return SamePool(p.ID, id) })
}

// The one comparison of pool ids, wherever they come from.
func SamePool(a, b string) bool {
	return strings.EqualFold(a, b)
}

func (ps Pools) LabelTaken(id, label string) bool {
	_, taken := ps.Labelled(id, label)
	return taken
}

func (ps Pools) Labelled(id, label string) (Pool, bool) {
	shown := prose.Clean(label)
	return ps.find(func(p Pool) bool { return p.ID != id && strings.EqualFold(prose.Clean(p.Label), shown) })
}

func (ps Pools) Unfenced() (Pool, bool) {
	return ps.find(func(p Pool) bool { return !p.Fenced() })
}

func (ps Pools) Implicit() (Pool, bool) {
	if len(ps) == 1 {
		return ps[0], true
	}
	return ps.Unfenced()
}

func (ps Pools) Asked(named string) (Pool, bool) {
	if named == "" {
		return ps.Implicit()
	}
	return ps.ByID(named)
}

// Where work recorded in no pool counts. noted is the id the accounts record
// notes, used if it's still configured. The router and every reader of the
// recorded files must go by this.
func (ps Pools) First(noted string) string {
	switch p, ok := ps.ByID(noted); {
	case ok:
		return p.ID
	case len(ps) > 0:
		return ps[0].ID
	}
	return ""
}

func (ps Pools) find(match func(Pool) bool) (Pool, bool) {
	i := slices.IndexFunc(ps, match)
	if i < 0 {
		return Pool{}, false
	}
	return ps[i], true
}

func (as Accounts) InPool(id string) Accounts {
	var in Accounts
	for _, a := range as {
		if SamePool(a.Pool, id) {
			in = append(in, a)
		}
	}
	return in
}

func (as Accounts) PrimaryOf(pool string) (Account, bool) {
	in := as.InPool(pool)
	if len(in) == 0 {
		return Account{}, false
	}
	return in.Primary(), true
}

// Only the first pool's primary is signed in to the browser and the apps;
// noted is as for Pools' First.
func (c *Config) SignedIn(noted string) (Account, bool) {
	if len(c.Pools) == 0 {
		if len(c.Accounts) == 0 {
			return Account{}, false
		}
		return c.Accounts.Primary(), true
	}
	return c.Accounts.PrimaryOf(c.Pools.First(noted))
}

func (c *Config) PoolOf(id string) (Pool, bool) {
	a, ok := c.Accounts.ByID(id)
	if !ok {
		return Pool{}, false
	}
	return c.Pools.ByID(a.Pool)
}

func PoolsOf(path string, homeDir func() (string, error)) (Pools, error) {
	var only struct {
		Pools []filePool `toml:"pool"`
	}
	if err := decodeOnly(path, &only); err != nil {
		return nil, err
	}
	pools, err := readPools(only.Pools, homeDir)
	if err != nil {
		return nil, invalid(path, err)
	}
	return pools, nil
}

// For configs that break Load's rules: only for telling whether a directory is
// inside a fence, as nothing else is checked.
func FencesOf(path string, homeDir func() (string, error)) (Pools, error) {
	var only struct {
		Pools []filePool `toml:"pool"`
	}
	if err := decodeOnly(path, &only); err != nil {
		return nil, err
	}
	home, err := findHome(homeDir)
	if err != nil {
		home = ""
	}
	var pools Pools
	for _, w := range only.Pools {
		pools = append(pools, Pool{ID: w.ID, Label: w.shownAs(), WrittenDirs: w.Dirs, Unplaced: w.Dirs}.PlacedIn(home))
	}
	return pools, nil
}

// home is "" if none is found.
func (p Pool) PlacedIn(home string) Pool {
	unplaced := p.Unplaced
	p.Dirs, p.Unplaced = slices.Clone(p.Dirs), nil
	for _, dir := range unplaced {
		switch {
		case filepath.IsAbs(dir):
			p.Dirs = append(p.Dirs, filepath.Clean(dir))
		case strings.HasPrefix(dir, homePrefix) && filepath.IsAbs(home):
			p.Dirs = append(p.Dirs, expandIn(home, dir))
		default:
			p.Unplaced = append(p.Unplaced, dir)
		}
	}
	return p
}

type filePool struct {
	ID    string   `toml:"id"`
	Label string   `toml:"label"`
	Dirs  []string `toml:"dirs"`
	// nil if the table doesn't say.
	TellPace *bool `toml:"tell_pace"`
}

func (p filePool) shownAs() string {
	return cmp.Or(p.Label, p.ID)
}

func (p filePool) name(i int) string {
	if !p.named() {
		return fmt.Sprintf("pool #%d", i+1)
	}
	return poolNamed(p.ID)
}

func (p filePool) named() bool {
	return p.ID != "" && !redact.HoldsToken(p.ID)
}

func poolNamed(id string) string {
	return fmt.Sprintf("pool %q", redact.Text(id))
}

type fence struct {
	pool, at                  int
	name, shown, written, dir string
}

// Of two directories that overlap, it's the later's, as a form adding a pool
// gives its own last.
type DirError struct {
	Pool, Dir int
	Why       string
	err       error
}

func (e *DirError) Error() string {
	return e.err.Error()
}

func (e *DirError) Unwrap() error {
	return e.err
}

func readPools(written []filePool, homeDir func() (string, error)) (Pools, error) {
	if len(written) == 0 {
		return nil, nil
	}
	var errs []error
	pools := make(Pools, len(written))
	var fences []fence
	for i, w := range written {
		pools[i] = Pool{ID: w.ID, Label: w.shownAs(), WrittenDirs: w.Dirs}
		own, err := w.check(i)
		fences, errs = append(fences, own...), append(errs, err)
	}
	errs = append(errs, uniquePoolIDs(written), oneUnfenced(written))
	if err := find(fences, homeDir); err != nil {
		return nil, errors.Join(append(errs, err)...)
	}
	errs = append(errs, noOverlap(fences))
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for _, f := range fences {
		pools[f.pool].Dirs = append(pools[f.pool].Dirs, f.dir)
	}
	return pools, nil
}

func ReadPools(pools []NewPool, homeDir func() (string, error)) (Pools, error) {
	written := make([]filePool, len(pools))
	for i, p := range pools {
		written[i] = p.written()
	}
	return readPools(written, homeDir)
}

func (p filePool) check(i int) ([]fence, error) {
	name := p.name(i)
	errs := []error{checkID(poolKind, name, p.ID), checkLabel(poolKind, name, p.Label)}
	var fences []fence
	for at, dir := range p.Dirs {
		if err := checkFence(dir); err != nil {
			errs = append(errs, &DirError{Pool: i, Dir: at, Why: err.Why, err: fmt.Errorf("%s: %w", name, err)})
			continue
		}
		fences = append(fences, fence{pool: i, at: at, name: name, shown: p.shownAs(), written: dir})
	}
	return fences, errors.Join(errs...)
}

func checkFence(dir string) *WrongValue {
	switch {
	case redact.HoldsToken(dir):
		return wrongValue("dirs", dir, "holds something shaped like a token, which switchboard never writes: give another directory")
	case !filepath.IsAbs(dir) && !strings.HasPrefix(dir, homePrefix):
		return wrongValue("dirs", dir, "must be an absolute path, or one starting ~/, the home directory's, such as ~/Code/acme")
	}
	return nil
}

func find(fences []fence, homeDir func() (string, error)) error {
	var home string
	if slices.ContainsFunc(fences, func(f fence) bool { return strings.HasPrefix(f.written, homePrefix) }) {
		var err error
		if home, err = findHome(homeDir); err != nil {
			return fmt.Errorf("find the home directory the pools' dirs are in: %w", err)
		}
	}
	for i := range fences {
		fences[i].dir = expandIn(home, fences[i].written)
	}
	return nil
}

func uniquePoolIDs(pools []filePool) error {
	var errs []error
	uses := make(map[string]int, len(pools))
	firsts := make(map[string]string, len(pools))
	for _, p := range pools {
		uses[p.ID]++
		if !p.named() || uses[p.ID] > 2 {
			continue
		}
		folded := strings.ToLower(p.ID)
		first, seen := firsts[folded]
		switch {
		case uses[p.ID] == 2:
			errs = append(errs, fmt.Errorf("duplicate pool id %q", p.ID))
		case seen:
			errs = append(errs, fmt.Errorf("pool ids %q and %q differ only in case, which commands take for the same pool", first, p.ID))
		default:
			firsts[folded] = p.ID
		}
	}
	return errors.Join(errs...)
}

func oneUnfenced(pools []filePool) error {
	var unfenced []string
	for i, p := range pools {
		if len(p.Dirs) == 0 {
			unfenced = append(unfenced, p.name(i))
		}
	}
	if len(unfenced) < 2 {
		return nil
	}
	return fmt.Errorf("%s have no dirs: only one pool can be unfenced, as a session started outside every fence would have two pools to be in", prose.List(unfenced))
}

func noOverlap(fences []fence) error {
	var errs []error
	for i, a := range fences {
		for _, b := range fences[i+1:] {
			if err := overlap(a, b); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func overlap(a, b fence) error {
	var how, back string
	switch inA, inB := within(b.dir, a.dir), within(a.dir, b.dir); {
	case inA && inB:
		how, back = "is the same as", "is the same as"
	case inA:
		how, back = "holds", "is inside"
	case inB:
		how, back = "is inside", "holds"
	default:
		return nil
	}
	refused := &DirError{Pool: b.pool, Dir: b.at}
	if a.pool == b.pool {
		refused.Why = fmt.Sprintf("%s %s, given it already: a pool's directories mustn't overlap", back, a.written)
		refused.err = fmt.Errorf("%s: dirs %q %s %q: a pool's directories mustn't overlap", a.name, a.written, how, b.written)
		return refused
	}
	refused.Why = fmt.Sprintf("%s %s's %s: no directory may be the same as, inside or around another pool's", back, a.shown, a.written)
	refused.err = fmt.Errorf("%s's dirs %q %s %s's %q: no directory may be the same as, inside or around another pool's", a.name, a.written, how, b.name, b.written)
	return refused
}

// Compares whole folder names, so /Code/acme doesn't hold /Code/acme-api, and
// as macOS does. Reads no files.
func within(path, dir string) bool {
	in, fence := folders(path), folders(dir)
	return len(fence) <= len(in) && slices.EqualFunc(fence, in[:len(fence)], sameFolder)
}

// As macOS does: ß matches SS, composed accents match decomposed, fullwidth
// and compatibility forms stay apart.
func sameFolder(a, b string) bool {
	return a == b || folded(a) == folded(b)
}

// NFD, full case fold, NFD again, as folding can leave marks out of order. Not
// NFC, which composes only one case of some pairs, nor simple folding, which
// misses ß/SS and matches U+0345 where macOS doesn't. leastOfCase is needed as
// x/text's folding swaps Cherokee's cases rather than folding them to one.
func folded(name string) string {
	// A Caser keeps state as it folds, so each name has its own.
	return norm.NFD.String(strings.Map(leastOfCase, norm.NFD.String(cases.Fold().String(norm.NFD.String(name)))))
}

// Never takes a mark: U+0345, which folds with iota, would be ordered among the
// marks before it.
func leastOfCase(r rune) rune {
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < least && !unicode.Is(unicode.Mn, f) {
			least = f
		}
	}
	return least
}

func folders(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool { return r == filepath.Separator })
}

func idsApart(accounts []fileAccount, pools []filePool) error {
	var errs []error
	for i, p := range pools {
		if !p.named() {
			continue
		}
		if j := slices.IndexFunc(accounts, func(a fileAccount) bool { return a.named() && strings.EqualFold(a.ID, p.ID) }); j >= 0 {
			errs = append(errs, fmt.Errorf("%s: id is %s's, ignoring case: a pool's id is never an account's", p.name(i), accounts[j].name(j)))
		}
	}
	return errors.Join(errs...)
}

func checkMembership(accounts []fileAccount, pools []filePool) error {
	var errs []error
	for i, a := range accounts {
		if err := a.checkPool(a.name(i), pools); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a fileAccount) checkPool(name string, pools []filePool) error {
	switch {
	case len(pools) == 0 && a.Pool != "":
		return fmt.Errorf("%s: %w", name, wrongValue("pool", a.Pool, "isn't configured, as the config has no [[pool]] table"))
	case len(pools) == 0:
		return nil
	case a.Pool == "":
		return fmt.Errorf("%s: pool is required, as the config has pools: give the id of the one it's in", name)
	case configuredPool(pools, a.Pool) < 0:
		return fmt.Errorf("%s: %w", name, wrongValue("pool", a.Pool, "isn't configured: give the id of a [[pool]]"))
	}
	return nil
}

func configuredPool(pools []filePool, id string) int {
	return slices.IndexFunc(pools, func(p filePool) bool { return SamePool(p.ID, id) })
}
