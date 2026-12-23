// Package identity makes account and pool ids and keeps the accounts record,
// <state dir>/accounts.json: every account and pool this Mac has had.
package identity

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
)

type Record struct {
	Accounts []Entry
	// None in a record from before pools.
	Pools []PoolEntry
}

type PoolEntry struct {
	ID string `json:"id"`
	// "" while it's configured: the config's label is the one.
	Label string `json:"label,omitempty"`
	// Removed is zero while it's configured.
	Added   time.Time `json:"added"`
	Removed time.Time `json:"removed,omitzero"`
	// Made by the move to pools or setup on a new install; history from before
	// pools counts here.
	First bool `json:"first,omitzero"`
	// Set only in the copy of a record an export writes.
	Configured bool `json:"configured,omitzero"`
	// Set while this Mac's config has it, and on the first pool once the move notes
	// it: never on one only another Mac configures, nor in an export. A heal writes
	// back only these.
	Here bool `json:"here,omitzero"`
	// For a heal to write it back if a config from before pools is restored. Zero
	// if this Mac never configured it or wrote nothing; never in an export.
	Written PoolWritten `json:"written,omitzero"`
}

// PrimaryKnown false means Primary "" isn't known, not that there's none.
type PoolWritten struct {
	Label        string   `json:"label,omitempty"`
	Dirs         []string `json:"dirs,omitempty"`
	Primary      string   `json:"primary,omitempty"`
	PrimaryKnown bool     `json:"primary_known,omitzero"`
}

// Written stays once it's removed, and an import never carries it.
func (p PoolEntry) Ours() bool {
	return p.Here || !p.Written.Equal(PoolWritten{})
}

func (p PoolEntry) Equal(other PoolEntry) bool {
	return p.ID == other.ID && p.Label == other.Label && p.Added.Equal(other.Added) && p.Removed.Equal(other.Removed) &&
		p.First == other.First && p.Configured == other.Configured && p.Here == other.Here && p.Written.Equal(other.Written)
}

func (w PoolWritten) Equal(other PoolWritten) bool {
	return w.Label == other.Label && slices.Equal(w.Dirs, other.Dirs) && w.Primary == other.Primary && w.PrimaryKnown == other.PrimaryKnown
}

func (r Record) PoolByID(id string) (PoolEntry, bool) {
	return r.findPool(func(p PoolEntry) bool { return config.SamePool(p.ID, id) })
}

func (r Record) FirstPool() (PoolEntry, bool) {
	return r.findPool(func(p PoolEntry) bool { return p.First })
}

func (r Record) findPool(match func(PoolEntry) bool) (PoolEntry, bool) {
	i := slices.IndexFunc(r.Pools, match)
	if i < 0 {
		return PoolEntry{}, false
	}
	return r.Pools[i], true
}

type Entry struct {
	ID string `json:"id"`
	// As every answer from the API names it; "" if not known.
	Organization string `json:"organization,omitempty"`
	// "" while it's configured: the config's label is the one.
	Label string `json:"label,omitempty"`
	// Removed is zero while it's configured.
	Added   time.Time `json:"added"`
	Removed time.Time `json:"removed,omitzero"`
	// The id before switchboard made ids, "" if none.
	Was string `json:"was,omitempty"`
	// Kept once it's removed; "" if it never was in one.
	Pool string `json:"pool,omitempty"`
	// Set only in the copy of a record an export writes, for the importing Mac to
	// take its Label.
	Configured bool `json:"configured,omitzero"`
}

func (r Record) ByID(id string) (Entry, bool) {
	return r.find(func(e Entry) bool { return strings.EqualFold(e.ID, id) })
}

// "" finds nothing.
func (r Record) ByOrganization(organization string) (Entry, bool) {
	return r.find(func(e Entry) bool { return organization != "" && e.Organization == organization })
}

// "" finds nothing.
func (r Record) ByWas(was string) (Entry, bool) {
	return r.find(func(e Entry) bool { return was != "" && strings.EqualFold(e.Was, was) })
}

// "" finds nothing.
func (r Record) MovedFrom(was string) (Entry, bool) {
	return r.find(func(e Entry) bool { return was != "" && strings.EqualFold(e.Was, was) && e.Removed.IsZero() })
}

type Holding int

const (
	// Nothing to compare: no organization named, or no record of the account.
	Unheld Holding = iota
	HeldOwn
	// Not known to be anyone's: the account's, once recorded.
	HeldNew
	HeldForeign
)

func (r Record) Hold(id, organization string) (Holding, Entry) {
	own, ok := r.ByID(id)
	switch {
	case organization == "" || !ok:
		return Unheld, Entry{}
	case own.Organization == organization:
		return HeldOwn, Entry{}
	}
	other, held := r.ByOrganization(organization)
	if held || own.Organization != "" {
		return HeldForeign, other
	}
	return HeldNew, Entry{}
}

// A restore seeds only ids, organizations and times added; a record a router or
// import has touched holds more.
func (r Record) Seeded() bool {
	bare := func(e Entry) bool {
		return e.Label == "" && e.Removed.IsZero() && e.Was == "" && e.Pool == "" && !e.Configured
	}
	barePool := func(p PoolEntry) bool { return p.Equal(PoolEntry{ID: p.ID, Added: p.Added}) }
	return !slices.ContainsFunc(r.Accounts, func(e Entry) bool { return !bare(e) }) &&
		!slices.ContainsFunc(r.Pools, func(p PoolEntry) bool { return !barePool(p) })
}

func (r Record) Removed() []Entry {
	var removed []Entry
	for _, e := range r.Accounts {
		if !e.Removed.IsZero() {
			removed = append(removed, e)
		}
	}
	return removed
}

func (r Record) find(match func(Entry) bool) (Entry, bool) {
	i := slices.IndexFunc(r.Accounts, match)
	if i < 0 {
		return Entry{}, false
	}
	return r.Accounts[i], true
}
