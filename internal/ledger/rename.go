package ledger

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
)

// They're the ones its writer appends to: rewrite them only through these, which hold the same
// lock.
func (l *Ledger) Files() *dayfile.Files {
	return l.days.files
}

// A nil Account or Pool leaves every id as it is. Unpooled is the pool given to work in none, "" to
// leave it.
type Renaming struct {
	Account  func(id string) string
	Pool     func(id string) string
	Unpooled string
}

// false too for one that doesn't read as a summary, as the renames leave that alone.
func (r Renaming) Changes(summary []byte) bool {
	_, changed, err := renamedSummary(summary, r, dayfile.Rewritten{})
	return err == nil && changed
}

// nil if it changes no pool.
func (r Renaming) pooling() func(id string) string {
	if r.Unpooled == "" && r.Pool == nil {
		return nil
	}
	return func(id string) string {
		switch {
		case id == "":
			return r.Unpooled
		case r.Pool == nil:
			return id
		}
		return r.Pool(id)
	}
}

// summarising is held throughout: a round between the lines and the summary would count the day's
// work twice, under both ids.
func (l *Ledger) RenameDay(date string, line func([]byte) []byte, rename Renaming) error {
	l.summarising.Lock()
	defer l.summarising.Unlock()
	rewritten, err := l.days.files.Rewrite(date, line)
	if err != nil {
		return err
	}
	return l.days.renameSummary(date, rename, rewritten)
}

// For a day whose files can't be read.
func (l *Ledger) RenameSummary(date string, rename Renaming) error {
	l.summarising.Lock()
	defer l.summarising.Unlock()
	return l.days.renameSummary(date, rename, dayfile.Rewritten{})
}

// Call it once lines are rewritten: what's built of them would still stand, as their count hasn't
// changed. Digesting is held off meanwhile, then started again.
func (l *Ledger) Rebuild() error {
	if l.digesting == nil {
		return removeBuilt(l.days.files.Dir)
	}
	return l.digesting.rebuild()
}

func (d *digesting) rebuild() error {
	d.passing.Lock()
	err := removeBuilt(d.days.files.Dir)
	d.held, d.judged, d.heads = make(map[string]writtenDay), make(map[string]judgement), make(map[string]seenHead)
	d.warned, d.headsWarned = make(warnings), make(warnings)
	d.passing.Unlock()
	d.kick()
	return err
}

func removeBuilt(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("remove what the request ledger built of its days: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if _, built := builtName(e.Name()); built {
			errs = append(errs, removed(filepath.Join(dir, e.Name())))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("remove what the request ledger built of its days: %w", err)
	}
	return nil
}

// If the summary was marked with the files as they were, it's marked with them as rewritten, so its
// lines aren't counted again. Two days that become one account's are merged.
func (d days) renameSummary(date string, rename Renaming, rewritten dayfile.Rewritten) error {
	path := SummaryFile(d.files.Dir, date)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("rename the request ledger's summary of %s: %w", date, err)
	}
	renamed, changed, err := renamedSummary(data, rename, rewritten)
	if err != nil {
		d.logger.Warn("can't rename the request ledger's summary of a day; it's left for a round to summarise again", "day", date, "error", err)
		return nil
	}
	if !changed {
		return nil
	}
	if err := atomicfile.Write(path, append(renamed, '\n'), 0o600); err != nil {
		return fmt.Errorf("rename the request ledger's summary of %s: %w", date, err)
	}
	d.stampMarked(date, renamed)
	return nil
}

// It uses the summary's own version, so an older one still shows as older and is summarised again.
func (d days) stampMarked(date string, written []byte) {
	var summary Summary
	if json.Unmarshal(written, &summary) != nil {
		return
	}
	stat, err := d.files.Stat(date)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if marked(summary, stat) {
		d.stamp(date, stat, summary.Version)
	}
}

func renamedSummary(summary []byte, rename Renaming, rewritten dayfile.Rewritten) ([]byte, bool, error) {
	fields, err := fieldsOf(summary)
	if err != nil {
		return nil, false, err
	}
	changed := false
	if i := slices.IndexFunc(fields, func(f field) bool { return f.name == "accounts" }); i >= 0 {
		if fields[i].value, changed, err = renamedAccounts(fields[i].value, rename); err != nil {
			return nil, false, err
		}
	}
	renamed := objectOf(fields)
	var marks struct {
		Bytes Bytes `json:"bytes"`
	}
	if err := json.Unmarshal(summary, &marks); err != nil {
		return nil, false, err
	}
	if !rewritten.Changed || marks.Bytes != bytesOf(rewritten.Before) {
		return renamed, changed, nil
	}
	remarked, err := rebytes(renamed, bytesOf(rewritten.After))
	return remarked, true, err
}

// account is the renamed id.
type accountDay struct {
	account string
	written json.RawMessage
}

func renamedAccounts(accounts json.RawMessage, rename Renaming) (json.RawMessage, bool, error) {
	var written []json.RawMessage
	if err := json.Unmarshal(accounts, &written); err != nil {
		return nil, false, err
	}
	days := make([]accountDay, len(written))
	changed := false
	for i, w := range written {
		day, renamed, err := renamedDay(w, rename)
		if err != nil {
			return nil, false, err
		}
		days[i], changed = day, changed || renamed
	}
	if !changed {
		return accounts, false, nil
	}
	slices.SortStableFunc(days, func(a, b accountDay) int { return cmp.Compare(a.account, b.account) })
	var renamed []json.RawMessage
	for i, day := range days {
		if i == 0 || days[i-1].account != day.account {
			renamed = append(renamed, day.written)
			continue
		}
		last := len(renamed) - 1
		merged, err := mergedWritten(renamed[last], day.written)
		if err != nil {
			return nil, false, err
		}
		renamed[last] = merged
	}
	out, err := json.Marshal(renamed)
	return out, true, err
}

func renamedDay(written json.RawMessage, rename Renaming) (accountDay, bool, error) {
	id := rename.Account
	if id == nil {
		id = func(id string) string { return id }
	}
	day, renamed, err := renamedAccount(written, id)
	pool := rename.pooling()
	if err != nil || pool == nil {
		return day, renamed, err
	}
	day, pooled, err := pooledDay(day, pool)
	return day, renamed || pooled, err
}

// The day is written anew, so a field a later version added isn't kept.
func pooledDay(day accountDay, pool func(id string) string) (accountDay, bool, error) {
	var a AccountDay
	if err := json.Unmarshal(day.written, &a); err != nil {
		return accountDay{}, false, err
	}
	pooled, changed := a.repooled(pool)
	if !changed {
		return day, false, nil
	}
	written, err := json.Marshal(pooled)
	return accountDay{account: day.account, written: written}, true, err
}

// A day with no account, the router's own answers, has none to rename.
func renamedAccount(written json.RawMessage, id func(string) string) (accountDay, bool, error) {
	fields, err := fieldsOf(written)
	if err != nil {
		return accountDay{}, false, err
	}
	i := slices.IndexFunc(fields, func(f field) bool { return f.name == "account" })
	if i < 0 {
		return accountDay{written: written}, false, nil
	}
	var was string
	if err := json.Unmarshal(fields[i].value, &was); err != nil {
		return accountDay{}, false, err
	}
	now := id(was)
	if now == was {
		return accountDay{account: was, written: written}, false, nil
	}
	// A string always marshals.
	fields[i].value, _ = json.Marshal(now)
	return accountDay{account: now, written: objectOf(fields)}, true, nil
}
