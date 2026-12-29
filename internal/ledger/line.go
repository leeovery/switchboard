package ledger

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/redact"
)

const (
	KindMessage = "message"
	// Claude Code's own check that the account has quota.
	KindCheck = "check"
	// Counts a request's tokens, which spends nothing.
	KindCount = "count"
)

const (
	// In bytes, as are pathMost and nameMost.
	textMost = 200
	// macOS's PATH_MAX, so every real working directory is kept whole.
	pathMost = 1024
	nameMost = 100
	// The most entries of a list a line keeps.
	ListMost = 32
	// The API gives some twenty.
	limitsMost = 64
	// In bytes. Longer usage is left out whole: the API gives a few hundred bytes.
	usageMost = 8 << 10
)

// Fields may be added, never renamed: lines are read back by later releases. It never holds a
// request's content, a token or an account's label.
type Line struct {
	// Written in UTC, to the millisecond.
	At      time.Time `json:"at"`
	Request string    `json:"request"`
	Kind    string    `json:"kind"`
	// A line from before run told a project or a name has none.
	Session string `json:"session,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Project string `json:"project,omitempty"`
	Name    string `json:"name,omitempty"`
	Model   string `json:"model,omitempty"`
	// The pool the request was routed in at the time, as an account's pool can change. "" if it
	// named none, as before pools.
	Pool string `json:"pool,omitempty"`
	// "" if the router answered it itself.
	Account string `json:"account,omitempty"`
	Reason  string `json:"reason"`
	// Set only if the request moved its session, and the move stands.
	From  string  `json:"from,omitempty"`
	Tried []Tried `json:"tried,omitempty"`
	// 0 if the request ended before an answer. At most one of the three is set, whichever came
	// first: the client went away, the router stopped, or the upstream broke off.
	Status   int  `json:"status"`
	Canceled bool `json:"canceled,omitzero"`
	CutOff   bool `json:"cut_off,omitzero"`
	Broken   bool `json:"broken,omitzero"`
	// 0 if the router answered it itself.
	Attempts int `json:"attempts"`
	// Since the request arrived. FirstMS, of the answer's first byte, is nil if none passed on.
	FirstMS *int64   `json:"first_ms,omitempty"`
	TotalMS int64    `json:"total_ms"`
	Agent   string   `json:"agent,omitempty"`
	Betas   []string `json:"betas,omitempty"`
	Hints
	// Zero if the body isn't a request, or couldn't be read.
	Shape Shape `json:"shape,omitzero"`
	Reply
}

// Why reads as "hit its limit".
type Tried struct {
	Account string `json:"account"`
	Why     string `json:"why"`
}

// What Claude Code's gateway guide documents. AgentType is never a name the user chose. Compaction
// is what started the compaction this request is, Compacted the one it's the first request after.
type Hints struct {
	Prompt        string     `json:"prompt,omitempty"`
	Class         string     `json:"class,omitempty"`
	AgentID       string     `json:"agent_id,omitempty"`
	ParentAgentID string     `json:"parent_agent_id,omitempty"`
	AgentType     string     `json:"agent_type,omitempty"`
	Compaction    string     `json:"compaction,omitempty"`
	Compacted     string     `json:"compacted,omitempty"`
	ToolMS        []ToolTime `json:"tool_ms,omitempty"`
}

type ToolTime struct {
	Tool string `json:"tool"`
	MS   int64  `json:"ms"`
}

// A setting switchboard doesn't know isn't kept, as it may carry a secret. Bytes is a size, the
// next three are counts.
type Shape struct {
	Bytes             int               `json:"bytes"`
	Messages          int               `json:"messages"`
	System            int               `json:"system"`
	Tools             int               `json:"tools"`
	MaxTokens         *int64            `json:"max_tokens,omitempty"`
	Thinking          Thinking          `json:"thinking,omitzero"`
	Stream            *bool             `json:"stream,omitempty"`
	ToolChoice        ToolChoice        `json:"tool_choice,omitzero"`
	Temperature       *float64          `json:"temperature,omitempty"`
	TopK              *int64            `json:"top_k,omitempty"`
	TopP              *float64          `json:"top_p,omitempty"`
	ServiceTier       string            `json:"service_tier,omitempty"`
	OutputConfig      OutputConfig      `json:"output_config,omitzero"`
	Speed             string            `json:"speed,omitempty"`
	InferenceGeo      string            `json:"inference_geo,omitempty"`
	ContextManagement ContextManagement `json:"context_management,omitzero"`
}

type Thinking struct {
	Type         string `json:"type,omitempty"`
	BudgetTokens *int64 `json:"budget_tokens,omitempty"`
	Display      string `json:"display,omitempty"`
}

type ToolChoice struct {
	Type string `json:"type,omitempty"`
}

type OutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

// Edits are their types alone.
type ContextManagement struct {
	Edits []string `json:"edits,omitempty"`
}

type Reply struct {
	Answer Answer `json:"answer,omitzero"`
	// The API's own closing usage, field for field: nil after an error, a count of tokens or an
	// answer cut short.
	Usage json.RawMessage `json:"usage,omitempty"`
	// The anthropic-ratelimit-unified-* headers, by name without that prefix.
	Limits map[string]string `json:"limits,omitempty"`
}

func (l *Line) Upstream() bool {
	return l.Counted() && l.Attempts > 0
}

// It's by exclusion, so a line with no kind, or one a later router adds, counts.
func (l *Line) Counted() bool {
	return l.Kind != KindCheck && l.Kind != KindCount
}

// A quota check has none: Claude Code sends it, on resuming, under an id it never uses again. A
// count of tokens has its session, though Counted leaves it out.
func (l *Line) CountedSession() string {
	if l.Kind == KindCheck {
		return ""
	}
	return l.Session
}

// A negative time taken counts as 0, so a request never ends before it arrived.
func (l *Line) EndedAt() time.Time {
	return l.At.Add(time.Duration(max(l.TotalMS, 0)) * time.Millisecond)
}

func (l *Line) Failed() bool {
	return l.Ending().Failed()
}

func (l *Line) Ending() Ending {
	return Ending{Status: l.Status, Canceled: l.Canceled, CutOff: l.CutOff, Broken: l.Broken}
}

type Ending struct {
	Status                   int
	Canceled, CutOff, Broken bool
}

// A canceled request never failed, as its user ended it.
func (e Ending) Failed() bool {
	return !e.Canceled && (!Answered(e.Status) || e.CutOff || e.Broken)
}

func Answered(status int) bool {
	return status != 0 && status < 400
}

// What it spent is unknown, never none.
func (l *Line) unmetered() bool {
	return l.Upstream() && len(l.Usage) == 0
}

// A quota check isn't work done for the session, so nothing prices it.
func (l *Line) worthUsage() json.RawMessage {
	if l.Kind == KindCheck {
		return nil
	}
	return l.Usage
}

func (r Reply) Tokens() (quota.Tokens, bool) {
	return tokensIn(r.Usage)
}

type usageTokens struct {
	Input      int `json:"input_tokens"`
	CacheWrite int `json:"cache_creation_input_tokens"`
	CacheRead  int `json:"cache_read_input_tokens"`
	Output     int `json:"output_tokens"`
}

func tokensIn(usage json.RawMessage) (quota.Tokens, bool) {
	var t usageTokens
	if json.Unmarshal(usage, &t) != nil {
		return quota.Tokens{}, false
	}
	return quota.Tokens{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite}, true
}

// As tokensIn gives them.
func (c counts) tokens() quota.Tokens {
	count := func(name string) int {
		n, _ := c[name].(int64)
		return int(n)
	}
	return quota.Tokens{Input: count("input_tokens"), Output: count("output_tokens"), CacheRead: count("cache_read_input_tokens"), CacheWrite: count(cacheWrites)}
}

// Tools are their names alone.
type Answer struct {
	ID     string         `json:"id,omitempty"`
	Model  string         `json:"model,omitempty"`
	Stop   string         `json:"stop,omitempty"`
	Blocks map[string]int `json:"blocks,omitempty"`
	Tools  []string       `json:"tools,omitempty"`
	Error  Error          `json:"error,omitzero"`
}

type Error struct {
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

func (l *Line) written() *Line {
	w := *l
	w.At = l.At.UTC().Truncate(time.Millisecond)
	w.Request, w.Kind, w.Session, w.Model = cut(l.Request), cut(l.Kind), cut(l.Session), cut(l.Model)
	w.Dir, w.Project, w.Name, w.Pool = LineDir(l.Dir), LineProject(l.Project), LineName(l.Name), cut(l.Pool)
	w.Account, w.Reason, w.From, w.Agent = cut(l.Account), cut(l.Reason), cut(l.From), cut(l.Agent)
	w.Tried = cutAll(l.Tried, func(t Tried) Tried { return Tried{Account: cut(t.Account), Why: cut(t.Why)} })
	w.Betas = cutAll(l.Betas, cut)
	w.Hints = l.Hints.written()
	w.Shape = l.Shape.written()
	w.Reply = l.Reply.written()
	return &w
}

// ToolMS isn't cut, so it allocates nothing.
func (h Hints) Cut() Hints {
	h.Prompt, h.Class, h.AgentID, h.ParentAgentID = cut(h.Prompt), cut(h.Class), cut(h.AgentID), cut(h.ParentAgentID)
	h.AgentType, h.Compaction, h.Compacted = cut(h.AgentType), cut(h.Compaction), cut(h.Compacted)
	return h
}

func (h Hints) written() Hints {
	h = h.Cut()
	h.ToolMS = cutAll(h.ToolMS, func(t ToolTime) ToolTime { return ToolTime{Tool: cut(t.Tool), MS: t.MS} })
	return h
}

func (s Shape) written() Shape {
	s.Thinking.Type, s.Thinking.Display = cut(s.Thinking.Type), cut(s.Thinking.Display)
	s.ToolChoice.Type, s.ServiceTier = cut(s.ToolChoice.Type), cut(s.ServiceTier)
	s.OutputConfig.Effort, s.Speed, s.InferenceGeo = cut(s.OutputConfig.Effort), cut(s.Speed), cut(s.InferenceGeo)
	s.ContextManagement.Edits = cutAll(s.ContextManagement.Edits, cut)
	return s
}

func (r Reply) written() Reply {
	r.Answer = r.Answer.written()
	if len(r.Usage) > usageMost {
		r.Usage = nil
	}
	r.Limits = cutMap(r.Limits, limitsMost, cut)
	return r
}

func (a Answer) written() Answer {
	a.ID, a.Model, a.Stop = cut(a.ID), cut(a.Model), cut(a.Stop)
	a.Error = Error{Type: cut(a.Error.Type), Message: cut(a.Error.Message)}
	a.Blocks = cutMap(a.Blocks, ListMost, func(n int) int { return n })
	a.Tools = cutAll(a.Tools, cut)
	return a
}

// Tokens are hidden before the cut: one cut through may no longer show as a token.
func cut(s string) string {
	return prose.TruncateBytes(redact.Text(s), textMost)
}

// Cut from the front, so it keeps its own name.
func LineDir(dir string) string {
	return prose.TruncateBytesFront(redact.Text(dir), pathMost)
}

// "" if too long: a cut path would no longer name the project.
func LineProject(project string) string {
	if project = redact.Text(project); len(project) > pathMost {
		return ""
	}
	return project
}

// It's cleaned before tokens are hidden: cleaning drops invisible characters, which could join up a
// token they split.
func LineName(name string) string {
	return strings.TrimSpace(prose.TruncateBytes(redact.Text(prose.Clean(name)), nameMost))
}

func cutAll[T any](list []T, each func(T) T) []T {
	if len(list) == 0 {
		return nil
	}
	kept := make([]T, min(len(list), ListMost))
	for i := range kept {
		kept[i] = each(list[i])
	}
	return kept
}

func cutMap[V any](m map[string]V, most int, value func(V) V) map[string]V {
	var kept map[string]V
	for _, name := range slices.Sorted(maps.Keys(m))[:min(len(m), most)] {
		if kept == nil {
			kept = make(map[string]V)
		}
		kept[cut(name)] = value(m[name])
	}
	return kept
}
