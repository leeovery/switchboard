package identity

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
)

var ErrConflict = errors.New("the accounts records disagree")

// From is the other Mac's install, by which a held id is given another. Own: it's
// this Mac's own export, so its ids are this Mac's. Labels are taken, which
// they aren't from this Mac's own export: it may be older. Theirs is the other
// config's accounts, known only if TheirsKnown.
type JoinAs struct {
	Configured  config.Accounts
	Pools       config.Pools
	From        string
	Own         bool
	Labels      bool
	Theirs      config.Accounts
	TheirsKnown bool
	// Accounts every joined Mac's config puts in each pool, by lower-case pool id: a
	// pool's id is random, so it's one pool on every Mac. nil if joined alone.
	Members map[string][]string
	Before  []PoolEntry
}

// The words never change: an import's answer gives them.
const (
	ApartSplit       = "split"
	ApartNoneHere    = "none_here"
	ApartNoConfig    = "no_config"
	ApartEmpty       = "empty"
	ApartNoPoolsHere = "no_pools_here"
	// Days an earlier import took in, if any, stay under its id: a held line stands
	// against one alike but for its pool. Whether any were isn't known.
	ApartBefore = "imported_before"
)

// All ids are keyed in lower case.
type Joined struct {
	Accounts map[string]string
	Pools    map[string]string
	Apart    []Apart
	Members  map[string][]string
}

type Apart struct {
	Install, Pool, Label, Why string
}

// Join takes another Mac's record into r. It fails with ErrConflict, changing
// nothing, if the result would break the record's rules. The Was ids are each
// Mac's own names, so none is taken or matched on.
//
// Order matters: accounts first, then pools, as pools are placed by their
// accounts.
func (r *Record) Join(other Record, as JoinAs) (Joined, error) {
	j := joining{record: r.clone(), as: as, configured: as.Configured.IDs(), staged: other.ids()}
	joined := Joined{Accounts: make(map[string]string), Pools: make(map[string]string)}
	for _, e := range other.Accounts {
		if id := j.join(e); !strings.EqualFold(id, e.ID) {
			joined.Accounts[strings.ToLower(e.ID)] = id
		}
	}
	joined.Members = j.members(other.Pools, joined.Accounts)
	members := as.Members
	if members == nil {
		members = joined.Members
	}
	for _, p := range other.Pools {
		here, why := j.poolOf(p, members)
		if why != "" {
			joined.Apart = append(joined.Apart, Apart{Install: as.From, Pool: p.ID, Label: cmp.Or(p.Label, p.ID), Why: why})
		}
		if here != "" {
			joined.Pools[strings.ToLower(p.ID)] = here
			continue
		}
		j.joinPool(p)
	}
	if err := j.record.check(); err != nil {
		return Joined{}, fmt.Errorf("%w: joined, %w", ErrConflict, err)
	}
	*r = j.record
	return joined, nil
}

type joining struct {
	record             Record
	as                 JoinAs
	configured, staged []string
}

func (j *joining) join(e Entry) string {
	labelled := j.as.Labels && e.Configured
	e.Was, e.Configured, e.Pool = "", false, ""
	if i := j.matching(e); i >= 0 {
		return j.take(i, e, labelled)
	}
	if j.configuredUnheld(e) {
		j.record.Accounts = append(j.record.Accounts, Entry{ID: e.ID, Organization: e.Organization, Added: e.Added})
		return e.ID
	}
	if !j.record.clashes(e.ID, j.configured) {
		j.record.Accounts = append(j.record.Accounts, e)
		return e.ID
	}
	matched := -1
	id := spelledFrom(j.as.From+"/"+strings.ToLower(e.ID), func(id string) bool {
		if i := slices.IndexFunc(j.record.Accounts, func(own Entry) bool { return strings.EqualFold(own.ID, id) }); i >= 0 {
			if sameByID(j.record.Accounts[i], e) {
				matched = i
				return true
			}
			return false
		}
		return !j.record.clashes(id, j.configured) && !containsFold(j.staged, id)
	})
	if matched >= 0 {
		return j.take(matched, e, labelled)
	}
	e.ID = id
	j.record.Accounts = append(j.record.Accounts, e)
	return id
}

func (j *joining) configuredUnheld(e Entry) bool {
	return containsFold(j.configured, e.ID) && !j.record.clashes(e.ID, nil)
}

// The organization is taken only where no other account has it and it isn't
// configured here: a token or the router's probe tells a configured one.
func (j *joining) take(i int, e Entry, labelled bool) string {
	own := &j.record.Accounts[i]
	if containsFold(j.configured, own.ID) {
		return own.ID
	}
	if _, held := j.record.ByOrganization(e.Organization); !held {
		own.organize(e.Organization)
	}
	if takesLabel(own.ID, own.Label, own.Removed.IsZero(), e.ID, e.Label, labelled) {
		own.Label = e.Label
	}
	return own.ID
}

func (j *joining) members(pools []PoolEntry, accounts map[string]string) map[string][]string {
	if !j.as.TheirsKnown {
		return nil
	}
	members := make(map[string][]string)
	for _, p := range pools {
		if !p.Configured {
			continue
		}
		in := []string{}
		for _, a := range j.as.Theirs {
			if config.SamePool(a.Pool, p.ID) {
				in = append(in, cmp.Or(accounts[strings.ToLower(a.ID)], a.ID))
			}
		}
		members[strings.ToLower(p.ID)] = in
	}
	return members
}

// A removed or relayed pool has no accounts to go by, so no why.
func (j *joining) poolOf(p PoolEntry, members map[string][]string) (here, why string) {
	if own := j.record.pool(p.ID); containsFold(j.as.Pools.IDs(), p.ID) || own != nil && own.Ours() {
		return "", ""
	}
	if in, known := members[strings.ToLower(p.ID)]; known {
		here, why = j.poolHere(in)
	} else {
		why = ApartNoConfig
	}
	switch {
	case !p.Configured:
		why = ""
	case here != "" && slices.ContainsFunc(j.as.Before, func(b PoolEntry) bool { return strings.EqualFold(b.ID, p.ID) }):
		why = ApartBefore
	}
	return here, why
}

func (j *joining) poolHere(in []string) (string, string) {
	if len(j.as.Pools) == 0 {
		return "", ApartNoPoolsHere
	}
	var here []string
	for _, id := range in {
		own, ok := j.as.Configured.ByID(id)
		if ok && !slices.ContainsFunc(here, func(p string) bool { return config.SamePool(p, own.Pool) }) {
			here = append(here, own.Pool)
		}
	}
	switch {
	case len(in) == 0:
		return "", ApartEmpty
	case len(here) == 0:
		return "", ApartNoneHere
	case len(here) == 1:
		return here[0], ""
	}
	return "", ApartSplit
}

// The other Mac's First, Configured, Here and Written are its own, never this
// one's. A pool configured here isn't marked Here until KeepUp keeps it.
func (j *joining) joinPool(p PoolEntry) {
	labelled := j.as.Labels && p.Configured
	p.First, p.Configured, p.Here, p.Written = false, false, false, PoolWritten{}
	configured := containsFold(j.as.Pools.IDs(), p.ID)
	switch own := j.record.pool(p.ID); {
	case own != nil && !own.Here && !configured:
		if takesLabel(own.ID, own.Label, own.Removed.IsZero(), p.ID, p.Label, labelled) {
			own.Label = p.Label
		}
	case own != nil:
	case configured:
		j.record.Pools = append(j.record.Pools, PoolEntry{ID: p.ID, Added: p.Added})
	default:
		p.Label = cmp.Or(p.Label, p.ID)
		j.record.Pools = append(j.record.Pools, p)
	}
}

// A label removed here by id alone is one the router gave an account that left
// the config while no router ran.
func takesLabel(id, label string, live bool, otherID, otherLabel string, labelled bool) bool {
	namedByID := strings.EqualFold(label, id)
	return otherLabel != "" && (live && labelled || !live && namedByID && !strings.EqualFold(otherLabel, otherID))
}

func (j *joining) matching(e Entry) int {
	sameID := func(own Entry) bool { return strings.EqualFold(own.ID, e.ID) }
	if j.as.Own {
		if i := slices.IndexFunc(j.record.Accounts, sameID); i >= 0 {
			return i
		}
	}
	if e.Organization != "" {
		if i := slices.IndexFunc(j.record.Accounts, func(own Entry) bool { return own.Organization == e.Organization }); i >= 0 {
			return i
		}
	}
	return slices.IndexFunc(j.record.Accounts, func(own Entry) bool { return sameID(own) && sameByID(own, e) })
}

// Two subscriptions share a made id only by chance, about one in a million a
// pair, so with an organization unknown they're taken for one.
func sameByID(own, e Entry) bool {
	return own.Organization == "" || e.Organization == "" || own.Organization == e.Organization
}

func (r Record) ids() []string {
	ids := make([]string, len(r.Accounts))
	for i, e := range r.Accounts {
		ids[i] = e.ID
	}
	return ids
}
