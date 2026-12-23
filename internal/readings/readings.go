// Package readings is the readings history: a line for each change in how a
// window of an account reads, or in its reserve, in files a day. The router
// writes it, and the request ledger summarises its days with it.
package readings

import (
	"encoding/json"
	"iter"
	"log/slog"
	"math"
	"path/filepath"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/quota"
)

const (
	dirName = "history"
	// A longer line, which no reading makes, is skipped without being held.
	lineMax = 4096
)

type Source string

const (
	FromAnswer Source = "answer"
	FromProbe  Source = "probe"
	FromPrime  Source = "prime"
	// FromReserve records a window again as its account's reserve changed, so the
	// history tells when.
	FromReserve Source = "reserve"
)

// Reading is a line of the history. It holds the account's id, never its token
// or label. Fields may be added, never renamed.
type Reading struct {
	At          time.Time    `json:"at"`
	Account     string       `json:"account"`
	Key         string       `json:"window"`
	Utilization float64      `json:"utilization"`
	ResetsAt    time.Time    `json:"resets_at,omitzero"`
	Status      quota.Status `json:"status,omitempty"`
	Source      Source       `json:"source"`
	// The share of every window the router left unused: 0 for none, or where a pin
	// spent it. nil where none was recorded.
	Reserve *float64 `json:"reserve,omitempty"`
}

func Of(id string, windows []quota.Window, at time.Time, from Source) []Reading {
	read := make([]Reading, len(windows))
	for i, w := range windows {
		read[i] = Reading{At: at, Account: id, Key: w.Key, Utilization: w.Utilization, ResetsAt: w.ResetsAt, Status: w.Status, Source: from}
	}
	return read
}

func Under(read []Reading, reserve float64) []Reading {
	for i := range read {
		read[i].Reserve = new(reserve)
	}
	return read
}

// ReserveThen is the one rule every reader judges a past cap by: the reserve a
// line recorded, else today's, holding until the window's next line.
func ReserveThen(recorded *float64, now float64) float64 {
	if recorded == nil {
		return now
	}
	return *recorded
}

func (r Reading) Window() quota.Window {
	return quota.Window{Key: r.Key, Utilization: r.Utilization, ResetsAt: r.ResetsAt, Status: r.Status}
}

func (r Reading) valid() bool {
	return r.Account != "" && r.Key != "" && !r.At.IsZero() &&
		!math.IsNaN(r.Utilization) && !math.IsInf(r.Utilization, 0) && r.Utilization >= 0
}

// In reads a line of the history, reporting false if it can't be taken up.
func In(line []byte) (Reading, bool) {
	var r Reading
	if json.Unmarshal(line, &r) != nil || !r.valid() {
		return Reading{}, false
	}
	if r.Reserve != nil && (*r.Reserve < 0 || *r.Reserve >= 1) {
		r.Reserve = nil
	}
	return r, true
}

func Dir(stateDir string) string {
	return filepath.Join(stateDir, dirName)
}

func Files(dir string, logger *slog.Logger) *dayfile.Files {
	return &dayfile.Files{Dir: dir, Prefix: "readings", Name: "readings history", LineMax: lineMax, Logger: logger}
}

// Between reads the readings from from up to to. It holds the files from
// pruning while it does. faults may be nil.
func Between(files *dayfile.Files, from, to time.Time, faults *dayfile.Faults) iter.Seq[Reading] {
	return func(yield func(Reading) bool) {
		within := func(r Reading) bool { return !r.At.Before(from) && r.At.Before(to) }
		if unread := Read(files, dayfile.Dates(from, to), within, yield, faults); unread > 0 {
			files.Logger.Warn("readings history lines unread", "lines", unread)
		}
	}
}

// Read hands take what keep passes of those days' readings, until it returns
// false, and returns how many lines it couldn't read. faults may be nil.
func Read(files *dayfile.Files, dates []string, keep, take func(Reading) bool, faults *dayfile.Faults) (unread int) {
	return dayfile.Read(files, dates, In, readAt, keep, take, faults)
}

func readAt(r Reading) time.Time {
	return r.At
}
