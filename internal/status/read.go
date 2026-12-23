package status

import (
	"errors"
	"slices"
	"time"
)

// FreshFor is the least the router waits between probes of one account.
const FreshFor = time.Minute

var ErrNoRouter = errors.New("the router isn't answering")

var (
	ErrBeforePools        = errors.New(BeforePoolsSaid)
	ErrStartedBeforePools = errors.New(StartedBeforePools)
)

type Read struct {
	// The router first probes the accounts it hasn't read for this long. Zero
	// takes its document as it stands.
	Refresh time.Duration
	// Leaves an account whose read was refused to its backoff, rather than
	// probe it at once.
	Spaced bool
	// If the router doesn't answer, probe every account instead. Unset, the
	// read fails with ErrNoRouter.
	Probe bool
}

// Fresh is what the dashboard's R and usage --refresh ask for.
func Fresh() Read {
	return Read{Refresh: FreshFor, Probe: true}
}

// AfterReset is what the dashboard asks for by itself, once a window on screen
// resets.
func AfterReset() Read {
	return Read{Refresh: FreshFor, Spaced: true}
}

// Time for the provider to roll the window over.
const resetGrace = time.Minute

func (d Document) NextFetchAsRead(read time.Time, wait time.Duration) time.Time {
	due := []time.Time{read.Add(wait)}
	for _, a := range d.Accounts {
		for _, w := range a.Windows {
			// One already past would bring on a read at every tick.
			if w.ResetsAt.After(read) {
				due = append(due, w.ResetsAt.Add(resetGrace))
			}
		}
	}
	return slices.MinFunc(due, time.Time.Compare)
}

// An account with a lapsed window is passed over, as probing it would start the
// window.
func (d Document) RereadAfterResetAsRead(since time.Time) time.Time {
	var first time.Time
	for _, a := range d.Accounts {
		if len(a.Lapsed) > 0 {
			continue
		}
		for _, w := range a.Windows {
			due := w.ResetsAt.Add(resetGrace)
			if !w.ResetsAt.IsZero() && due.After(since) && (first.IsZero() || due.Before(first)) {
				first = due
			}
		}
	}
	return first
}

// A missing token isn't incomplete: another try wouldn't mend it, and would
// probe every other account again.
func (d Document) IncompleteAsRead() bool {
	return slices.ContainsFunc(d.Accounts, func(a Account) bool {
		return (a.TokenSet && a.Error != "") || len(a.Failures) > 0
	})
}
