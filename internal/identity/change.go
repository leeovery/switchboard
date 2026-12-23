package identity

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
)

func (r *Record) Add(id, organization string, at time.Time) {
	r.Accounts = append(r.Accounts, Entry{ID: id, Organization: organization, Added: at})
}

func (r *Record) Move(id, organization, was string, at time.Time) {
	r.Accounts = append(r.Accounts, Entry{ID: id, Organization: organization, Added: at, Was: was})
}

func (r *Record) RemovedBefore(id, was string, added, removed time.Time) {
	r.Accounts = append(r.Accounts, Entry{ID: id, Label: was, Added: added, Removed: removed, Was: was})
}

func (r *Record) Former(id, was string) bool {
	e := r.entry(id)
	if e == nil {
		return false
	}
	if e.Was == "" {
		e.Was = was
	}
	return strings.EqualFold(e.Was, was)
}

func (r *Record) Return(id, organization string) bool {
	e := r.entry(id)
	if e == nil {
		return false
	}
	e.Label, e.Removed = "", time.Time{}
	e.organize(organization)
	return true
}

func (r *Record) Organize(id, organization string) bool {
	e := r.entry(id)
	if e == nil {
		return false
	}
	e.organize(organization)
	return true
}

func (r *Record) Remove(id, label string, at time.Time) bool {
	e := r.entry(id)
	if e == nil {
		return false
	}
	e.Label, e.Removed = label, at
	return true
}

type Kept struct {
	Added, Removed, Returned, Clashed []string
	Pools                             PoolsKept
	Unhealed                          []string
}

type PoolsKept struct {
	Added, Removed, Returned, Clashed []string
}

type Followed struct {
	Accounts     config.Accounts
	AccountLabel func(id string) string
	Pools        config.Pools
	PoolLabel    func(id string) string
}

// KeepUp adds, returns and marks removed so the record matches the config.
//
// A config from before pools leaves the record's pools alone: the move's heal
// writes them back.
//
// Changes nothing while the config names an account by its id from before
// switchboard made ids: they'd clash, and the new ids be marked removed. The
// router's restart heals it first.
func (r *Record) KeepUp(followed Followed, at time.Time) Kept {
	ids := followed.Accounts.IDs()
	if unhealed := r.unhealed(ids); len(unhealed) > 0 {
		return Kept{Unhealed: unhealed}
	}
	var kept Kept
	for _, id := range ids {
		switch e := r.entry(id); {
		case e == nil && r.clashes(id, nil):
			kept.Clashed = append(kept.Clashed, id)
		case e == nil:
			r.Add(id, "", at)
			kept.Added = append(kept.Added, id)
		case !e.Removed.IsZero() || e.Label != "":
			kept.Returned = append(kept.Returned, e.ID)
			r.Return(id, "")
		}
	}
	for _, e := range r.Accounts {
		if e.Removed.IsZero() && e.Label == "" && !containsFold(ids, e.ID) {
			r.Remove(e.ID, labelIn(followed.AccountLabel, e.ID, ""), at)
			kept.Removed = append(kept.Removed, e.ID)
		}
	}
	kept.Pools = r.KeepPoolsUp(followed, at)
	return kept
}

// The move to pools also calls this before KeepUp first runs, so a heal
// meanwhile writes back every pool the config has.
func (r *Record) KeepPoolsUp(followed Followed, at time.Time) PoolsKept {
	if len(followed.Pools) == 0 {
		return PoolsKept{}
	}
	kept := r.keepPoolsUp(followed, at)
	r.keepMembersUp(followed.Accounts)
	return kept
}

func (r *Record) keepPoolsUp(followed Followed, at time.Time) PoolsKept {
	var kept PoolsKept
	for _, c := range followed.Pools {
		switch p := r.pool(c.ID); {
		case p == nil && r.clashes(c.ID, nil):
			kept.Clashed = append(kept.Clashed, c.ID)
			continue
		case p == nil:
			r.Pools = append(r.Pools, PoolEntry{ID: c.ID, Added: at})
			kept.Added = append(kept.Added, c.ID)
		case !p.Removed.IsZero() || p.Label != "":
			p.Label, p.Removed = "", time.Time{}
			kept.Returned = append(kept.Returned, p.ID)
		}
		p := r.pool(c.ID)
		p.Here, p.Written = true, WrittenOf(c, followed.Accounts)
	}
	ids := followed.Pools.IDs()
	for i := range r.Pools {
		if p := &r.Pools[i]; p.Here && !containsFold(ids, p.ID) {
			p.Label, p.Removed, p.Here = labelIn(followed.PoolLabel, p.ID, p.Written.Label), at, false
			kept.Removed = append(kept.Removed, p.ID)
		}
	}
	return kept
}

// A label that's the id is one the config wrote none for.
func WrittenOf(p config.Pool, accounts config.Accounts) PoolWritten {
	w := PoolWritten{Dirs: slices.Clone(p.WrittenDirs), PrimaryKnown: true}
	if !strings.EqualFold(p.Label, p.ID) {
		w.Label = p.Label
	}
	if i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.Primary && config.SamePool(a.Pool, p.ID) }); i >= 0 {
		w.Primary = accounts[i].ID
	}
	return w
}

func (r *Record) keepMembersUp(configured config.Accounts) {
	for _, a := range configured {
		if e := r.entry(a.ID); e != nil && a.Pool != "" {
			e.Pool = a.Pool
		}
	}
}

// For a record noting no first pool: it notes one at most.
func (r *Record) NoteFirst(id string, written PoolWritten, at time.Time) {
	p := r.pool(id)
	if p == nil {
		r.Pools = append(r.Pools, PoolEntry{ID: id, Added: at})
		p = &r.Pools[len(r.Pools)-1]
	}
	p.First, p.Here, p.Label, p.Removed, p.Written = true, true, "", time.Time{}, written
}

func labelIn(labelOf func(id string) string, id, kept string) string {
	var given string
	if labelOf != nil {
		given = labelOf(id)
	}
	return cmp.Or(given, kept, id)
}

func (r *Record) pool(id string) *PoolEntry {
	for i := range r.Pools {
		if config.SamePool(r.Pools[i].ID, id) {
			return &r.Pools[i]
		}
	}
	return nil
}

func (r Record) unhealed(ids []string) []string {
	var unhealed []string
	for _, id := range ids {
		if _, moved := r.MovedFrom(id); moved {
			unhealed = append(unhealed, id)
		}
	}
	return unhealed
}

func (r *Record) entry(id string) *Entry {
	for i := range r.Accounts {
		if strings.EqualFold(r.Accounts[i].ID, id) {
			return &r.Accounts[i]
		}
	}
	return nil
}

func (e *Entry) organize(organization string) {
	if e.Organization == "" {
		e.Organization = organization
	}
}
