package ledger

import (
	"encoding/json"
	"slices"

	"github.com/leeovery/switchboard/internal/quota"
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
	// Of a request that named no class, or one this release doesn't know, and of every request of a
	// day summarised before version 8.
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
	classSubagent   = "subagent"
	classWorkflow   = "workflow"
	classAuxiliary  = "auxiliary"
)

func askerOf(class string) Asker {
	switch class {
	case classSubagent, classWorkflow:
		return AskerSubagents
	case ClassMain:
		return AskerConversations
	case classAuxiliary:
		return AskerSideRequests
	case ClassCompaction:
		return AskerCompactions
	}
	return AskerUnknown
}

// One a later release added reads as unknown, so what it used is still counted.
func (a *Asker) UnmarshalText(text []byte) error {
	if *a = Asker(text); !slices.Contains(Askers(), *a) {
		*a = AskerUnknown
	}
	return nil
}

// Its counts and Usage are as ModelDay's, of the asker's requests alone.
type AskerDay struct {
	Asker    Asker           `json:"asker"`
	Upstream int             `json:"upstream"`
	NoUsage  int             `json:"no_usage"`
	Usage    json.RawMessage `json:"usage,omitempty"`
}

func (a AskerDay) Tokens() quota.Tokens {
	tokens, _ := tokensIn(a.Usage)
	return tokens
}

func (a AskerDay) use() *use {
	return &use{upstream: a.Upstream, noUsage: a.NoUsage, usage: countsOf(a.Usage)}
}

func (m ModelDay) use() *use {
	return &use{upstream: m.Upstream, noUsage: m.NoUsage, usage: countsOf(m.Usage)}
}

// If Askers is nil, all it used is of unknown askers.
func (m ModelDay) byAsker() []AskerDay {
	if m.Askers != nil || m.Upstream == 0 && len(m.Usage) == 0 {
		return m.Askers
	}
	return []AskerDay{{Asker: AskerUnknown, Upstream: m.Upstream, NoUsage: m.NoUsage, Usage: m.Usage}}
}

func (m ModelDay) asker(asker Asker) AskerDay {
	i := slices.IndexFunc(m.Askers, func(a AskerDay) bool { return a.Asker == asker })
	if i < 0 {
		return AskerDay{Asker: asker}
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

// o must hold no more than u of any count.
func (u *use) less(o *use) *use {
	return &use{upstream: u.upstream - o.upstream, noUsage: u.noUsage - o.noUsage, usage: u.usage.less(o.usage)}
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

// It makes the two add up. The askers come to more than whole if lines of one were lost and
// another's filed since, and to less if lines were lost whose asker was never kept.
func (a askerUses) fit(whole *use) {
	sum := a.whole()
	whole.atLeast(sum)
	a.of(AskerUnknown).plus(whole.less(sum))
}

func (a askerUses) days() []AskerDay {
	var days []AskerDay
	for _, asker := range Askers() {
		if u, ok := a[asker]; ok && !u.none() {
			days = append(days, AskerDay{Asker: asker, Upstream: u.upstream, NoUsage: u.noUsage, Usage: u.usage.json()})
		}
	}
	return days
}

// nil only if neither day kept its askers.
func mergedAskers(a, b ModelDay) []AskerDay {
	if a.Askers == nil && b.Askers == nil {
		return nil
	}
	uses := usesOf(a.byAsker())
	uses.plus(usesOf(b.byAsker()))
	return uses.days()
}
