package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
)

// The staged files' paths, "" for none.
type StagedDay struct {
	Date           string
	Lines, Summary string
}

type ImportedDay struct {
	Lines   dayfile.Imported
	Summary bool
}

// It runs on Run's goroutine, with summarising held across the lines and the summary, so neither a
// round nor the readings history's prune summarises the day between them. summarising is taken
// before the day's files, as RenameDay takes it. Work under way finishes even if ctx ends first, so
// the day has both or neither.
func (l *Ledger) Import(ctx context.Context, day StagedDay) (ImportedDay, error) {
	var copied bool
	copySummary := func(took dayfile.Imported) (err error) {
		copied, err = l.copySummary(day, took)
		return err
	}
	held := importHold{l}
	var lines dayfile.Imported
	var err error
	if day.Lines == "" {
		if done := l.writer.Do(ctx, func() {
			held.Lock()
			defer held.Unlock()
			err = copySummary(dayfile.Imported{})
		}); done != nil {
			return ImportedDay{}, done
		}
	} else {
		lines, err = l.writer.ImportHolding(ctx, day.Date, day.Lines, held, copySummary)
	}
	if err != nil {
		return ImportedDay{}, err
	}
	return ImportedDay{Lines: lines, Summary: copied}, nil
}

type importHold struct {
	l *Ledger
}

func (h importHold) Lock() {
	if h.l.importing != nil {
		h.l.importing()
	}
	h.l.summarising.Lock()
}

func (h importHold) Unlock() {
	h.l.summarising.Unlock()
}

func (l *Ledger) RoundNow(ctx context.Context) error {
	return l.writer.RoundNow(ctx)
}

func (l *Ledger) RoundAgain() {
	l.writer.RoundAgain()
}

func (l *Ledger) TendNow(ctx context.Context) error {
	return l.writer.TendNow(ctx)
}

func (l *Ledger) copySummary(day StagedDay, took dayfile.Imported) (bool, error) {
	if day.Summary == "" {
		return false, nil
	}
	copied, err := l.days.copyOver(day, took)
	if err != nil {
		return false, fmt.Errorf("import the request ledger's summary of %s: %w", day.Date, err)
	}
	return copied, nil
}

// If the staged summary isn't copied in, its days of no work that name a pool are still carried
// into the ledger's. A summary that can't be read, of a day the ledger holds lines of, stops both:
// the next round remakes it.
func (d days) copyOver(day StagedDay, took dayfile.Imported) (bool, error) {
	none, err := d.holdsNoLine(day.Date, took)
	if err != nil {
		return false, err
	}
	held, readable, err := d.readableHeld(day.Date)
	if err != nil || !none && !readable {
		return false, err
	}
	staged, ok, err := d.stagedSummary(day)
	if err != nil || !ok {
		return false, err
	}
	copies, err := d.copies(day.Date, none, staged.Lines)
	switch {
	case err != nil || !copies && !readable:
		return false, err
	case !copies:
		return false, d.carryIdle(day.Date, held, staged)
	}
	if readable {
		if staged.written, err = withIdleOf(staged.written, held.written); err != nil {
			return false, err
		}
	}
	return true, d.writeStaged(day.Date, staged)
}

// Copied only if the ledger knows nothing of the day's requests.
func (d days) copies(date string, none bool, staged int) (bool, error) {
	if !none {
		return false, nil
	}
	return d.givesWay(date, staged)
}

// A remade day keeps the pools its summary before named, so the other Mac's must be in it now.
func (d days) carryIdle(date string, held, staged stamped) error {
	written, took, err := carriedIdle(held.written, staged.written)
	if err != nil || !took {
		return err
	}
	if err := atomicfile.Write(SummaryFile(d.files.Dir, date), append(written, '\n'), 0o600); err != nil {
		return err
	}
	d.stampMarked(date, written)
	return nil
}

func withIdleOf(staged, held []byte) ([]byte, error) {
	written, took, err := carriedIdle(staged, held)
	if err != nil || !took {
		return staged, err
	}
	return append(written, '\n'), nil
}

// false if there's none, or it doesn't read as the day's.
func (d days) readableHeld(date string) (stamped, bool, error) {
	held, err := d.held(date)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotTheDaysSummary):
		return stamped{}, false, nil
	case err != nil:
		return stamped{}, false, err
	}
	return held, true, nil
}

// Every field of into it doesn't change stays as written, so none a later release added is lost.
func carriedIdle(into, from []byte) ([]byte, bool, error) {
	fields, err := fieldsOf(into)
	if err != nil {
		return nil, false, err
	}
	i := lastField(fields, "accounts")
	if i < 0 {
		fields = append(fields, field{name: "accounts", value: json.RawMessage("[]")})
		i = len(fields) - 1
	}
	held, err := accountDaysIn(fields[i].value)
	if err != nil {
		return nil, false, err
	}
	var other struct {
		Accounts json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(from, &other); err != nil {
		return nil, false, err
	}
	carried, err := accountDaysIn(other.Accounts)
	if err != nil {
		return nil, false, err
	}
	took := false
	for _, c := range carried {
		var taken bool
		if held, taken, err = takeIdle(held, c); err != nil {
			return nil, false, err
		}
		took = took || taken
	}
	if !took {
		return into, false, nil
	}
	slices.SortStableFunc(held, func(a, b accountWritten) int { return strings.Compare(a.day.Account, b.day.Account) })
	written := make([][]byte, len(held))
	for j, h := range held {
		written[j] = h.written
	}
	fields[i].value = slices.Concat([]byte{'['}, bytes.Join(written, []byte{','}), []byte{']'})
	return objectOf(fields), true, nil
}

// It takes c only if c did no work and names a pool, and held has no day of its account, or one of
// no work that names no pool.
func takeIdle(held []accountWritten, c accountWritten) ([]accountWritten, bool, error) {
	pool := c.day.IdlePool()
	if pool == "" {
		return held, false, nil
	}
	j := slices.IndexFunc(held, func(h accountWritten) bool { return h.day.Account == c.day.Account })
	switch {
	case j < 0:
		return append(held, c), true, nil
	case !held[j].day.Idle() || held[j].day.IdlePool() != "":
		return held, false, nil
	}
	pooled, err := held[j].pooled(pool)
	if err != nil {
		return nil, false, err
	}
	held[j] = pooled
	return held, true, nil
}

// The other fields stay as written.
func (a accountWritten) pooled(pool string) (accountWritten, error) {
	fields, err := fieldsOf(a.written)
	if err != nil {
		return accountWritten{}, err
	}
	// A string always marshals.
	value, _ := json.Marshal(pool)
	if i := lastField(fields, "pool"); i >= 0 {
		fields[i].value = value
	} else {
		at := lastField(fields, "account") + 1
		fields = slices.Insert(fields, at, field{name: "pool", value: value})
	}
	a.day.Pool, a.written = pool, objectOf(fields)
	return a, nil
}

// The last of a repeated field is the one Go reads. -1 for none.
func lastField(fields []field, name string) int {
	for i, f := range slices.Backward(fields) {
		if f.name == name {
			return i
		}
	}
	return -1
}

type accountWritten struct {
	day     AccountDay
	written json.RawMessage
}

func accountDaysIn(accounts json.RawMessage) ([]accountWritten, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	var written []json.RawMessage
	if err := json.Unmarshal(accounts, &written); err != nil {
		return nil, err
	}
	days := make([]accountWritten, len(written))
	for i, w := range written {
		days[i].written = w
		if err := json.Unmarshal(w, &days[i].day); err != nil {
			return nil, err
		}
	}
	return days, nil
}

// Added means the ledger held no lines of the day before the import; Merged that it held some.
func (d days) holdsNoLine(date string, took dayfile.Imported) (bool, error) {
	switch took.Taken {
	case dayfile.Added:
		return true, nil
	case dayfile.Merged:
		return false, nil
	}
	_, err := d.files.Stat(date)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

// A summary of no line never replaces another, so a repeated import copies nothing. One that can't
// be read stands: it may have counted lines that can't be had again.
func (d days) givesWay(date string, staged int) (bool, error) {
	held, err := d.held(date)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, nil
	case errors.Is(err, errNotTheDaysSummary):
		return false, nil
	case err != nil:
		return false, err
	}
	return held.Lines == 0 && staged > 0, nil
}

// One cut short as it synced is left out: copied in, it would block the whole one a later import
// brings.
func (d days) stagedSummary(day StagedDay) (stamped, bool, error) {
	data, stamp, err := readStamped(day.Summary)
	if err != nil {
		return stamped{}, false, err
	}
	summary, err := summaryIn(data, day.Date)
	if err != nil {
		d.logger.Warn("can't read the request ledger's summary of a day staged to import; it's left out", "day", day.Date, "file", day.Summary, "error", err)
		return stamped{}, false, nil
	}
	return stamped{Summary: summary, written: data, stamp: stamp}, true, nil
}

func (d days) writeStaged(date string, staged stamped) error {
	if err := os.MkdirAll(d.files.Dir, 0o700); err != nil {
		return err
	}
	return atomicfile.WriteModified(SummaryFile(d.files.Dir, date), 0o600, staged.stamp, func(w io.Writer) error {
		_, err := w.Write(staged.written)
		return err
	})
}
