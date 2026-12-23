package ledger

import (
	"encoding/json"
	"maps"
	"slices"
)

// What of Claude Code sent a request. Its values are stored in summaries: never rename one.
type Asker string

const (
	// Workflows' among them.
	AskerSubagents     Asker = "subagents"
	AskerConversations Asker = "conversations"
	// Those Claude Code sends of its own, such as for a title.
	AskerSideRequests Asker = "side_requests"
	AskerCompactions  Asker = "compactions"
	// Never stored: it's whatever of a model's use its other askers leave, as a later line or
	// release may name who that was.
	AskerUnknown Asker = "unknown"
)

// In the order every list of them takes.
func Askers() []Asker {
	return []Asker{AskerSubagents, AskerConversations, AskerSideRequests, AskerCompactions, AskerUnknown}
}

// The classes Claude Code gives its requests.
const (
	// A turn of a session's own conversation, not a subagent's or a side request such as a title.
	ClassMain       = "main"
	ClassCompaction = "compaction"
	ClassAuxiliary  = "auxiliary"
	classSubagent   = "subagent"
	classWorkflow   = "workflow"
)

// Never move a class from one asker to another: a day written again would count its use to both. An
// unknown one may be given its own.
func askerOf(class string) Asker {
	switch class {
	case classSubagent, classWorkflow:
		return AskerSubagents
	case ClassMain:
		return AskerConversations
	case ClassAuxiliary:
		return AskerSideRequests
	case ClassCompaction:
		return AskerCompactions
	}
	return AskerUnknown
}

// Its counts and Usage are as ModelDay's, of the asker's requests alone.
type AskerDay struct {
	Asker    Asker           `json:"asker"`
	Upstream int             `json:"upstream"`
	NoUsage  int             `json:"no_usage"`
	Usage    json.RawMessage `json:"usage,omitempty"`
}

func (a AskerDay) use() *use {
	return &use{upstream: a.Upstream, noUsage: a.NoUsage, usage: countsOf(a.Usage)}
}

func (m ModelDay) use() *use {
	return &use{upstream: m.Upstream, noUsage: m.NoUsage, usage: countsOf(m.Usage)}
}

type askedUse struct {
	asker Asker
	*use
}

// whole is m's use, which they always add up to. One a later release added is among the unknown.
func (m ModelDay) byAsker(whole *use) []askedUse {
	by := make([]askedUse, 0, len(m.Askers)+1)
	for _, asker := range Askers() {
		if a := m.asker(asker); asker != AskerUnknown && a.Asker != "" {
			by = append(by, askedUse{asker, a.use()})
		}
	}
	if rest := whole.less(by); !rest.none() {
		by = append(by, askedUse{AskerUnknown, rest})
	}
	return by
}

// An empty one if it used none of m.
func (m ModelDay) asker(asker Asker) AskerDay {
	i := slices.IndexFunc(m.Askers, func(a AskerDay) bool { return a.Asker == asker })
	if i < 0 {
		return AskerDay{}
	}
	return m.Askers[i]
}

type use struct {
	upstream, noUsage int
	usage             counts
}

func (u *use) line(l *Line) {
	if l.Upstream() {
		u.upstream++
	}
	if l.unmetered() {
		u.noUsage++
	}
	u.usage.add(l.worthUsage())
}

func (u *use) plus(o *use) {
	u.upstream, u.noUsage = u.upstream+o.upstream, u.noUsage+o.noUsage
	u.usage.plus(o.usage)
}

func (u *use) atLeast(o *use) {
	u.upstream, u.noUsage = max(u.upstream, o.upstream), max(u.noUsage, o.noUsage)
	u.usage.atLeast(o.usage)
}

func (u *use) less(by []askedUse) *use {
	rest, theirs := *u, make([]counts, len(by))
	for i, o := range by {
		rest.upstream, rest.noUsage, theirs[i] = rest.upstream-o.upstream, rest.noUsage-o.noUsage, o.usage
	}
	rest.usage = u.usage.less(theirs)
	return &rest
}

func (u *use) none() bool {
	spent := false
	u.usage.each("", func(_ string, n int64) { spent = spent || n != 0 })
	return u.upstream == 0 && u.noUsage == 0 && !spent
}

type askerUses map[Asker]*use

func usesOf(days []AskerDay) askerUses {
	uses := make(askerUses, len(days))
	for _, d := range days {
		uses.of(d.Asker).plus(d.use())
	}
	return uses
}

func (a askerUses) of(asker Asker) *use {
	u, ok := a[asker]
	if !ok {
		u = &use{usage: make(counts)}
		a[asker] = u
	}
	return u
}

func (a askerUses) plus(o askerUses) {
	for asker, u := range o {
		a.of(asker).plus(u)
	}
}

func (a askerUses) atLeast(o askerUses) {
	for asker, u := range o {
		a.of(asker).atLeast(u)
	}
}

func (a askerUses) clone() askerUses {
	copied := make(askerUses, len(a))
	copied.plus(a)
	return copied
}

func (a askerUses) whole() *use {
	whole := &use{usage: make(counts)}
	for _, u := range a {
		whole.plus(u)
	}
	return whole
}

// One a later release added keeps its name.
func (a askerUses) days() []AskerDay {
	var days []AskerDay
	for _, asker := range slices.Sorted(maps.Keys(a)) {
		if u := a[asker]; asker != AskerUnknown && !u.none() {
			days = append(days, AskerDay{Asker: asker, Upstream: u.upstream, NoUsage: u.noUsage, Usage: u.usage.json()})
		}
	}
	return days
}

func mergedAskers(a, b ModelDay) []AskerDay {
	return usesOf(slices.Concat(a.Askers, b.Askers)).days()
}
