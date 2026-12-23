package setup

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
)

const (
	NewPoolOption  = "new pool"
	NewPoolHint    = "a pool of its own: enter gives its label and directories"
	MovingHint     = "moving it takes its sessions off at once"
	EverywhereElse = "everywhere else"
)

// PoolChoice is a pool a card's Pool offers. The unfenced pool has no Dirs.
type PoolChoice struct {
	ID, Label string
	Dirs      []string
	// Held is set on a new pool not yet made, and Missing is those of its Dirs not on this Mac.
	Held     bool
	Missing  []string
	Accounts bool
	First    bool
}

func (r Review) PoolChoices() []PoolChoice {
	choices := make([]PoolChoice, len(r.Pools))
	for i, p := range r.Pools {
		in := func(a Reviewed) bool { return config.SamePool(a.Pool, p.ID) }
		choices[i] = PoolChoice{ID: p.ID, Label: prose.LabelOr(p.Label, p.ID), Dirs: p.WrittenDirs, Accounts: slices.ContainsFunc(r.Accounts, in), First: config.SamePool(p.ID, r.First)}
	}
	return choices
}

func (c PoolChoice) UsedBy(pools int) string {
	switch {
	case len(c.Dirs) > 0:
		return "only sessions started in " + prose.ListOr(cleaned(c.Dirs)) + " use it"
	case pools == 1:
		return "every session uses it"
	}
	return "sessions started " + EverywhereElse + " use it"
}

func (c PoolChoice) Warning() string {
	switch len(c.Missing) {
	case 0:
		return ""
	case 1:
		return prose.Clean(c.Missing[0]) + " isn't a directory on this Mac, so no session starts in it yet"
	}
	return prose.List(cleaned(c.Missing)) + " aren't directories on this Mac, so no session starts in them yet"
}

func Places(p config.Pool) string {
	if len(p.WrittenDirs) == 0 {
		return EverywhereElse
	}
	return strings.Join(cleaned(p.WrittenDirs), ", ")
}

func (c PoolChoice) PrimaryHint() string {
	hint := prose.Clean(c.Label) + "'s sessions start on it"
	if c.First {
		hint += "; the Claude apps sign in to it"
	}
	return hint
}

const (
	AppsReserveHint = "usage kept back for the Claude apps"
	PoolReserveHint = "usage the router leaves unused"
)

func (c PoolChoice) ReserveHint() string {
	if c.First {
		return AppsReserveHint
	}
	return PoolReserveHint
}

var NewPoolChoice = PoolChoice{Label: "the new pool"}

func cleaned(texts []string) []string {
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = prose.Clean(t)
	}
	return out
}
