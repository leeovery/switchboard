package status

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/prose"
)

// Removed here, or configured only on another Mac, as an import brings its
// record in. Removed is zero if it never was.
type RemovedAccount struct {
	ID      string    `json:"id"`
	Label   string    `json:"label"`
	Removed time.Time `json:"removed,omitzero"`
}

// The date tells it apart from an account configured since with the same label.
func (a RemovedAccount) Said() string {
	if a.Removed.IsZero() {
		return ""
	}
	return "removed " + prose.DayMonth(a.Removed.Local())
}

type RemovedAccounts []RemovedAccount

func RemovedOf(record identity.Record, configured config.Accounts) RemovedAccounts {
	var removed RemovedAccounts
	for _, e := range record.Accounts {
		if configured.Index(e.ID) < 0 {
			removed = append(removed, RemovedAccount{ID: e.ID, Label: e.Label, Removed: e.Removed})
		}
	}
	return removed
}

func PoolLabels(pools config.Pools, record func() identity.Record) func(id string) string {
	return func(id string) string {
		if p, ok := pools.ByID(id); ok {
			return prose.LabelOr(p.Label, p.ID)
		}
		if p, ok := record().PoolByID(id); ok {
			return keptLabel(p)
		}
		return id
	}
}

// ManyPoolsFiled reports whether the recorded files may hold more than one
// pool's work.
func ManyPoolsFiled(pools config.Pools, record func() identity.Record) bool {
	if NamesThePool(len(pools)) {
		return true
	}
	return slices.ContainsFunc(record().Pools, func(p identity.PoolEntry) bool {
		_, configured := pools.ByID(p.ID)
		return !configured
	})
}

func keptLabel(p identity.PoolEntry) string {
	return prose.LabelOr(cmp.Or(p.Label, p.Written.Label), p.ID)
}

// The work recorded in a kept pool stays under its id, never another pool's, as
// it may be a client's. Removed is zero for another Mac's, even if it was
// removed there.
type KeptPool struct {
	ID, Label string
	Ours      bool
	Removed   time.Time
}

func KeptPoolOf(record identity.Record, pools config.Pools, id string) (KeptPool, bool) {
	if _, configured := pools.ByID(id); configured {
		return KeptPool{}, false
	}
	p, ok := record.PoolByID(id)
	if !ok {
		return KeptPool{}, false
	}
	kept := KeptPool{ID: p.ID, Label: keptLabel(p), Ours: p.Ours()}
	if kept.Ours {
		kept.Removed = p.Removed
	}
	return kept, true
}

func (p KeptPool) Said() string {
	return prose.Pool(prose.LabelOr(p.Label, p.ID)) + " (" + p.mark() + ")"
}

func (p KeptPool) mark() string {
	switch {
	case !p.Ours:
		return "not configured here"
	case p.Removed.IsZero():
		return "removed"
	default:
		return "removed " + prose.DayMonth(p.Removed.Local())
	}
}

func (r RemovedAccounts) Of(id string) (RemovedAccount, bool) {
	i := slices.IndexFunc(r, func(a RemovedAccount) bool { return strings.EqualFold(a.ID, id) })
	if i < 0 {
		return RemovedAccount{}, false
	}
	return r[i], true
}

// Embedded beside an account's id, it gives the verbs' JSON its label.
type AccountName struct {
	Label string `json:"label,omitempty"`
	// Set on an account that's removed, configured only on another Mac, or in
	// another pool than the one read.
	Other bool `json:"-"`
	// Such as "removed 4 Sep". "" if it never was.
	Removed string `json:"-"`
	// Such as "now in Acme". "" if it's in the pool read.
	Moved string `json:"-"`
}

func ConfiguredName(a config.Account) AccountName {
	return namedAs(a.Label, a.ID)
}

func namedAs(label, id string) AccountName {
	return AccountName{Label: prose.LabelOr(label, id)}
}

func (n AccountName) Said() string {
	label := prose.Clean(n.Label)
	if mark := cmp.Or(n.Moved, n.Removed); mark != "" {
		return label + " (" + mark + ")"
	}
	return label
}

type Namer interface {
	Named(id string) AccountName
}

// The zero value names every account by its id.
type Names struct {
	configured config.Accounts
	removed    RemovedAccounts
	moved      MovedAccounts
}

func NamesOf(configured config.Accounts, removed RemovedAccounts) Names {
	return Names{configured: configured, removed: removed}
}

func (n Names) WithMoved(moved MovedAccounts) Names {
	n.moved = moved
	return n
}

func (n Names) Named(id string) AccountName {
	if name, ok := n.moved.named(id); ok {
		return name
	}
	return n.removed.Named(n.configured, id)
}

func (n Names) Knows(id string) bool {
	_, removed := n.removed.Of(id)
	return removed || n.configured.Index(id) >= 0
}

// A label can name several accounts, as one removed may have had it before.
func (n Names) Labelled(label string) []string {
	shown := prose.Clean(label)
	if shown == "" {
		return nil
	}
	shows := func(l string) bool { return strings.EqualFold(prose.Clean(l), shown) }
	var ids []string
	for _, a := range n.configured {
		if shows(a.Label) {
			ids = append(ids, a.ID)
		}
	}
	for _, a := range n.removed {
		if shows(a.Label) {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func (r RemovedAccounts) Named(configured config.Accounts, id string) AccountName {
	if a, ok := configured.ByID(id); ok {
		return namedAs(a.Label, id)
	}
	return r.named(id)
}

func (r RemovedAccounts) named(id string) AccountName {
	a, ok := r.Of(id)
	if !ok {
		return AccountName{Label: id}
	}
	return AccountName{Label: prose.LabelOr(a.Label, id), Other: true, Removed: a.Said()}
}

func (m Moment) Named(id string) AccountName {
	if i := slices.IndexFunc(m.Accounts, func(a AccountNow) bool { return strings.EqualFold(a.ID, id) }); i >= 0 {
		return namedAs(m.Accounts[i].Label, id)
	}
	if name, ok := m.doc.moved.named(id); ok {
		return name
	}
	return m.doc.removed.named(id)
}
