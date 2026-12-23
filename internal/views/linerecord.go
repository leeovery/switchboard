package views

import (
	"hash/maphash"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

// lineRecord is a ledger line decoded once. Every row, details card and sum is
// of the record alone, so a restored record tells its line as the decoded one
// did: a fact read off the line must be kept here.
type lineRecord struct {
	rowRecord
	system, maxTokens int
	effort            string
	stream            *bool
	betas             []string
	answer, served    string
	blocks            []DetailBlock
	windows           []claude.KeptWindow
	limit             quota.Status
	pool              string
}

type rowRecord struct {
	decodedRequest
	kind                     RowKind
	session, countedSession  string
	status                   int
	canceled, cutOff, broken bool
	attempts                 int
	firstMS                  *int64
	totalMS                  int64
	size, messages           int
	toolDefs, thinking       int
	agent                    string
}

func lineRecordOf(l *ledger.Line) lineRecord {
	r := lineRecord{
		rowRecord: rowRecordOf(l), system: l.Shape.System, effort: l.Shape.OutputConfig.Effort, stream: l.Shape.Stream,
		answer: l.Answer.ID, served: l.Answer.Model, blocks: blocksOf(l.Answer.Blocks), windows: claude.KeptWindows(l.Limits),
		limit: claude.LimitStatus(l.Limits), pool: l.Pool,
	}
	if most := l.Shape.MaxTokens; most != nil {
		r.maxTokens = int(*most)
	}
	for _, beta := range l.Betas {
		r.betas = append(r.betas, undated(beta))
	}
	return r
}

func rowRecordOf(l *ledger.Line) rowRecord {
	r := rowRecord{
		decodedRequest: decodedOf(l), kind: kindOf(l), session: l.Session, countedSession: l.CountedSession(), status: l.Status,
		canceled: l.Canceled, cutOff: l.CutOff, broken: l.Broken, attempts: l.Attempts, firstMS: l.FirstMS, totalMS: l.TotalMS,
		size: l.Shape.Bytes, messages: l.Shape.Messages, toolDefs: l.Shape.Tools, agent: agentOf(l.Agent),
	}
	if budget := l.Shape.Thinking.BudgetTokens; budget != nil {
		r.thinking = int(*budget)
	}
	return r
}

// The one decoding behind both the store's request and the line's record. Empty
// lists become nil, as a stored form keeps no empty list.
func decodedOf(l *ledger.Line) decodedRequest {
	return decodedRequest{
		flight: flightOf(l), dir: l.Dir, project: l.Project, name: l.Name, model: l.Model, account: l.Account, reason: l.Reason, from: l.From, class: l.Class, agentID: l.AgentID,
		geo: l.Shape.InferenceGeo, prompt: l.Prompt, stop: l.Answer.Stop, tools: noneIfEmpty(l.Answer.Tools), upstream: l.Upstream(),
		tried: noneIfEmpty(l.Tried), spend: ledger.SpendOf(l),
	}
}

func noneIfEmpty[T any](items []T) []T {
	if len(items) == 0 {
		return nil
	}
	return items
}

// LogDay carries the filter it was read through, the zero LogFilter for every
// line, and ReadDay's date, so a day that yielded no line is still held.
type LogDay struct {
	records []lineRecord
	through LogFilter
	date    string
}

func RecordsOf(lines []ledger.Held) LogDay {
	day := LogDay{records: make([]lineRecord, len(lines))}
	for i := range lines {
		day.records[i] = lineRecordOf(&lines[i].Line)
	}
	return day
}

func (r *lineRecord) isRequest() bool {
	return sessionsRequest(r.kind, r.session)
}

func (r *lineRecord) worth(prices ledger.Table, date string) Worth {
	var w Worth
	w.addSummed(prices.SummedSpend(r.model, r.geo, r.spend, date))
	return w
}

// summed hashes all a record holds, so a line without an id is known again: a
// field added to lineRecord goes in here. It's never compared with
// heldRequest's sum.
func (r *lineRecord) summed() uint64 {
	var h maphash.Hash
	h.SetSeed(sumsSeed)
	firstMS, answered := valueOf(r.firstMS)
	stream, streamed := valueOf(r.stream)
	maphash.WriteComparable(&h, struct {
		flight
		dir, project, name, model, account, reason, from, class, agentID, geo, prompt, stop string
		session, countedSession, effort, agent, answer, served, pool                        string
		kind                                                                                RowKind
		limit                                                                               quota.Status
		status, attempts, size, messages, system, toolDefs                                  int
		maxTokens, thinking                                                                 int
		firstMS, totalMS                                                                    int64
		upstream, canceled, cutOff, broken, answered, stream, streamed                      bool
		tools, tried, betas, blocks, windows                                                int
		spend                                                                               uint64
	}{
		r.flight, r.dir, r.project, r.name, r.model, r.account, r.reason, r.from, r.class, r.agentID, r.geo, r.prompt, r.stop,
		r.session, r.countedSession, r.effort, r.agent, r.answer, r.served, r.pool, r.kind, r.limit, r.status, r.attempts, r.size, r.messages, r.system, r.toolDefs,
		r.maxTokens, r.thinking, firstMS, r.totalMS, r.upstream, r.canceled, r.cutOff, r.broken, answered, stream, streamed,
		len(r.tools), len(r.tried), len(r.betas), len(r.blocks), len(r.windows), r.spend.Sum(sumsSeed),
	})
	writeEach(&h, r.tools)
	writeEach(&h, r.tried)
	writeEach(&h, r.betas)
	writeEach(&h, r.blocks)
	writeEach(&h, r.windows)
	return h.Sum64()
}

func writeEach[T comparable](h *maphash.Hash, items []T) {
	for _, item := range items {
		maphash.WriteComparable(h, item)
	}
}

func valueOf[T any](p *T) (T, bool) {
	if p == nil {
		var zero T
		return zero, false
	}
	return *p, true
}
