package views

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

// storedRow is a line's record as a day's rows store it. It holds facts only, never a price or what
// the session's story tells, which are worked out as it's read, so it restores exactly. A pointer's
// nil is kept apart from its zero.
type storedRow struct {
	storedRequest
	Kind           string              `json:"k,omitempty"`
	Session        string              `json:"s,omitempty"`
	CountedSession string              `json:"cs,omitempty"`
	Status         int                 `json:"sc,omitzero"`
	Canceled       bool                `json:"cn,omitzero"`
	CutOff         bool                `json:"co,omitzero"`
	Broken         bool                `json:"bo,omitzero"`
	Attempts       int                 `json:"at,omitzero"`
	FirstMS        *int64              `json:"fm,omitempty"`
	TotalMS        int64               `json:"tm,omitzero"`
	Size           int                 `json:"sz,omitzero"`
	Messages       int                 `json:"ms,omitzero"`
	System         int                 `json:"sy,omitzero"`
	ToolDefs       int                 `json:"td,omitzero"`
	MaxTokens      int                 `json:"mx,omitzero"`
	Thinking       int                 `json:"th,omitzero"`
	Effort         string              `json:"ef,omitempty"`
	Stream         *bool               `json:"sm,omitempty"`
	Agent          string              `json:"ua,omitempty"`
	Betas          []string            `json:"b,omitempty"`
	Answer         string              `json:"id,omitempty"`
	Served         string              `json:"sv,omitempty"`
	Blocks         []storedBlock       `json:"bk,omitempty"`
	Windows        []claude.KeptWindow `json:"w,omitempty"`
	Limit          quota.Status        `json:"l,omitempty"`
	Pool           string              `json:"pl,omitempty"`
}

// Kinds are stored by code, never by number, so their order can't change what a stored row says.
var storedKinds = [...]string{RowRequest: "", RowCheck: "check", RowCount: "count"}

var _ = [1]int{}[len(storedKinds)-len(rowKinds)]

type storedBlock struct {
	Kind  string `json:"k,omitempty"`
	Count int    `json:"n,omitzero"`
}

func (r *lineRecord) stored() storedRow {
	return storedRow{
		storedRequest: r.decodedRequest.stored(), Kind: storedKinds[r.kind], Session: r.session, CountedSession: r.countedSession, Status: r.status,
		Canceled: r.canceled, CutOff: r.cutOff, Broken: r.broken, Attempts: r.attempts, FirstMS: r.firstMS, TotalMS: r.totalMS, Size: r.size,
		Messages: r.messages, System: r.system, ToolDefs: r.toolDefs, MaxTokens: r.maxTokens, Thinking: r.thinking, Effort: r.effort, Stream: r.stream,
		Agent: r.agent, Betas: r.betas, Answer: r.answer, Served: r.served,
		Blocks: eachAs(r.blocks, func(b DetailBlock) storedBlock { return storedBlock(b) }), Windows: r.windows, Limit: r.limit, Pool: r.pool,
	}
}

func (s *storedRow) restored() (lineRecord, error) {
	kind := slices.Index(storedKinds[:], s.Kind)
	if kind < 0 {
		return lineRecord{}, fmt.Errorf("no kind is stored as %q", s.Kind)
	}
	return lineRecord{
		decodedRequest: s.decoded(), kind: RowKind(kind), session: s.Session, countedSession: s.CountedSession, status: s.Status,
		canceled: s.Canceled, cutOff: s.CutOff, broken: s.Broken, attempts: s.Attempts, firstMS: s.FirstMS, totalMS: s.TotalMS, size: s.Size,
		messages: s.Messages, system: s.System, toolDefs: s.ToolDefs, maxTokens: s.MaxTokens, thinking: s.Thinking, effort: s.Effort, stream: s.Stream,
		agent: s.Agent, betas: s.Betas, answer: s.Answer, served: s.Served,
		blocks: eachAs(s.Blocks, func(b storedBlock) DetailBlock { return DetailBlock(b) }), windows: s.Windows, limit: s.Limit, pool: s.Pool,
	}, nil
}

type rowsChunk struct {
	rows []byte
	meta chunkMeta
}

func (c *rowsChunk) take(r *lineRecord) error {
	row, err := json.Marshal(r.stored())
	if err != nil {
		return fmt.Errorf("encode a row: %w", err)
	}
	c.rows = append(append(c.rows, row...), '\n')
	c.meta.take(r)
	return nil
}

func (c *rowsChunk) taken() int {
	return c.meta.lines.Lines()
}

type builtChunk struct {
	rows  []byte
	count int
	meta  json.RawMessage
}

func (c *rowsChunk) built() (builtChunk, error) {
	meta, err := json.Marshal(c.meta.stored())
	if err != nil {
		return builtChunk{}, fmt.Errorf("encode a chunk's meta: %w", err)
	}
	return builtChunk{rows: c.rows, count: c.taken(), meta: meta}, nil
}

// rowsAChunk is the rows file's own, apart from chunkRows in memory, so changing one leaves the
// other.
const rowsAChunk = 256

type rowsBuild struct {
	chunk  rowsChunk
	chunks []ledger.BuiltChunk
	err    error
}

func (d *rowsBuild) take(r *lineRecord) {
	if d.err != nil {
		return
	}
	if d.err = d.chunk.take(r); d.err == nil && d.chunk.taken() == rowsAChunk {
		d.cut()
	}
}

func (d *rowsBuild) cut() {
	built, err := d.chunk.built()
	if err != nil {
		d.err = err
		return
	}
	d.chunks = append(d.chunks, ledger.BuiltChunk{Rows: built.rows, Count: built.count, Meta: built.meta})
	// The built chunk keeps the rows slice itself, so the next starts with a new one.
	d.chunk = rowsChunk{}
}

func (d *rowsBuild) built() ([]ledger.BuiltChunk, error) {
	if d.err == nil && d.chunk.taken() > 0 {
		d.cut()
	}
	if d.err != nil {
		return nil, d.err
	}
	return d.chunks, nil
}

// One bad row refuses the whole chunk.
func restoredRows(records []lineRecord, rows []byte) ([]lineRecord, error) {
	records = slices.Grow(records, bytes.Count(rows, []byte{'\n'}))
	from := len(records)
	for line := range bytes.Lines(rows) {
		var s storedRow
		if err := json.Unmarshal(line, &s); err != nil {
			return nil, fmt.Errorf("decode row %d of a chunk: %w", len(records)-from, err)
		}
		r, err := s.restored()
		if err != nil {
			return nil, fmt.Errorf("restore row %d of a chunk: %w", len(records)-from, err)
		}
		records = append(records, r)
	}
	return records, nil
}

// chunkMeta lets a reader pick chunks without reading rows. It counts each line as often as the day
// gives it, while the Log counts a request given twice once, so it sums to the Log's count only for
// a day with no id twice.
type chunkMeta struct {
	first, last instant
	lines       LogCount
	pools       []string
}

func (m *chunkMeta) take(r *lineRecord) {
	none := m.lines.Lines() == 0
	if none || r.at.compare(m.first) < 0 {
		m.first = r.at
	}
	if none || r.at.compare(m.last) > 0 {
		m.last = r.at
	}
	row := lineFacts(&r.rowRecord, nil)
	m.lines.count(&row)
	m.pools = ledger.RecordingPool(m.pools, r.pool)
}

func (m *chunkMeta) holdsPool(p PoolRead) bool {
	some, _ := p.keepsOf(m.pools)
	return some
}

func (m *chunkMeta) meets(id string, span ledger.Span) bool {
	return m.lines.Sessions[id] > 0 && m.first.compare(instantOf(span.To)) <= 0 && m.last.compare(instantOf(span.From)) >= 0
}

// It judges each choice apart, so it may keep a chunk where no one row matches them all. It may
// keep too much, never too little.
func (m *chunkMeta) mayKeep(f LogFilter) bool {
	c := &m.lines
	return countsAny(c.Accounts, f.Accounts) && countsAny(c.Models, f.Models) && countsAny(c.Sessions, f.Sessions) && (!f.Failed || c.Failed > 0)
}

func countsAny(counted map[string]int, choice []string) bool {
	return len(choice) == 0 || slices.ContainsFunc(choice, func(id string) bool { return counted[id] > 0 })
}

type storedChunkMeta struct {
	First    storedInstant  `json:"f,omitzero"`
	Last     storedInstant  `json:"l,omitzero"`
	Requests int            `json:"rq,omitzero"`
	Checks   int            `json:"ck,omitzero"`
	Counts   int            `json:"cn,omitzero"`
	Failed   int            `json:"x,omitzero"`
	Models   map[string]int `json:"m,omitempty"`
	Accounts map[string]int `json:"a,omitempty"`
	Sessions map[string]int `json:"s,omitempty"`
	Pools    []string       `json:"pl,omitempty"`
}

func (m *chunkMeta) stored() storedChunkMeta {
	c := m.lines
	return storedChunkMeta{
		First: m.first.stored(), Last: m.last.stored(), Requests: c.Requests, Checks: c.Checks, Counts: c.Counts, Failed: c.Failed,
		Models: c.Models, Accounts: c.Accounts, Sessions: c.Sessions, Pools: ledger.StoredPools(m.pools),
	}
}

func chunkMetaOf(meta []byte) (chunkMeta, error) {
	var s storedChunkMeta
	if err := json.Unmarshal(meta, &s); err != nil {
		return chunkMeta{}, fmt.Errorf("decode a chunk's meta: %w", err)
	}
	return chunkMeta{
		first: s.First.instant(), last: s.Last.instant(),
		lines: LogCount{
			Requests: s.Requests, Checks: s.Checks, Counts: s.Counts, Failed: s.Failed, Models: s.Models, Accounts: s.Accounts, Sessions: s.Sessions,
		},
		pools: ledger.RecordedPools(s.Pools),
	}, nil
}
