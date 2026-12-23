package identity

import (
	"maps"
	"slices"
)

type Outcome int

const (
	OrganizationUnknown Outcome = iota
	NewAccount
	Returning
	Configured
)

// ID is "" for OrganizationUnknown.
type Adding struct {
	Outcome Outcome
	ID      string
	Entry   Entry
	// For a NewAccount, unconfigured accounts of no known organization; for
	// OrganizationUnknown, every unconfigured account.
	Candidates []Entry
}

// organization is "" for none. The record counts even for a removed account,
// as the config may have been edited by hand.
func (r Record) Adding(configured map[string]string, organization string) Adding {
	ids := slices.Sorted(maps.Keys(configured))
	if organization == "" {
		return Adding{Outcome: OrganizationUnknown, Candidates: r.unconfigured(ids, func(Entry) bool { return true })}
	}
	if id, ok := r.knownAs(configured, ids, organization); ok {
		return r.configured(id)
	}
	if e, ok := r.ByOrganization(organization); ok {
		return Adding{Outcome: Returning, ID: e.ID, Entry: e}
	}
	if id, ok := r.mayBe(configured, ids, organization); ok {
		return r.configured(id)
	}
	return Adding{Outcome: NewAccount, ID: r.Derive(organization, ids), Candidates: r.unknown(ids)}
}

func (r Record) configured(id string) Adding {
	e, _ := r.ByID(id)
	return Adding{Outcome: Configured, ID: id, Entry: e}
}

func (r Record) knownAs(configured map[string]string, ids []string, organization string) (string, bool) {
	for _, id := range ids {
		if e, _ := r.ByID(id); configured[id] == organization || e.Organization == organization {
			return id, true
		}
	}
	return "", false
}

// It may well be of the organization, as ids are derived, so it's taken to be,
// failing safe.
func (r Record) mayBe(configured map[string]string, ids []string, organization string) (string, bool) {
	for _, id := range ids {
		e, _ := r.ByID(id)
		if configured[id] == "" && e.Organization == "" && Spells(organization, id) {
			return id, true
		}
	}
	return "", false
}

func (r Record) unknown(configured []string) []Entry {
	return r.unconfigured(configured, func(e Entry) bool { return e.Organization == "" })
}

func (r Record) unconfigured(configured []string, match func(Entry) bool) []Entry {
	var found []Entry
	for _, e := range r.Accounts {
		if match(e) && !containsFold(configured, e.ID) {
			found = append(found, e)
		}
	}
	return found
}
