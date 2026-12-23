package views

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// goldenRows are written out in full so no change to a generator moves them,
// and hold a value of every key of a stored row and a chunk's meta.
func goldenRows() []ledger.Line {
	at := func(hour, minute int) time.Time {
		return time.Date(2026, 10, 8, hour, minute, 0, 0, time.UTC)
	}
	subagent := ledger.Line{
		At: at(9, 0).Add(123_456_789 * time.Nanosecond), Request: "r1", Kind: ledger.KindMessage, Session: "s", Dir: "/code/app", Project: "/code/app", Name: "deploy", Model: foldOpus,
		Account: "side", Reason: "moved: work hit its limit", From: "work", Tried: []ledger.Tried{{Account: "work", Why: "hit its limit"}}, Status: 200,
		Attempts: 2, FirstMS: new(int64(800)), TotalMS: 11_800, Agent: "claude-cli/2.1.300 (external, cli)",
		Betas: []string{"claude-code-20250219", "context-1m-2025-08-07"}, Prompt: "p1", Class: "subagent", AgentID: "a1",
		Shape: ledger.Shape{
			Bytes: 482_000, Messages: 12, System: 3, Tools: 9, MaxTokens: new(int64(32_000)), Thinking: ledger.Thinking{BudgetTokens: new(int64(16_000))},
			Stream: new(true), OutputConfig: ledger.OutputConfig{Effort: "high"}, InferenceGeo: "us",
		},
		Answer: ledger.Answer{
			ID: "msg_01", Model: foldOpus, Stop: "tool_use", Tools: []string{"Read", "Edit"}, Blocks: map[string]int{"thinking": 1, "text": 1, "tool_use": 2},
		},
		Usage: json.RawMessage(`{"input_tokens":10,"cache_creation_input_tokens":3120,"cache_read_input_tokens":90000,` +
			`"cache_creation":{"ephemeral_5m_input_tokens":120,"ephemeral_1h_input_tokens":3000},"output_tokens":300,"server_tool_use":{"web_search_requests":2}}`),
		Limits: map[string]string{
			"status": "allowed_warning", "5h-utilization": "0.92", "5h-reset": "1791378000", "5h-status": "allowed_warning", "7d-utilization": "0.4",
		},
		Pool: "q7mt",
	}
	check := ledger.Line{
		At: at(9, 1), Request: "r2", Kind: ledger.KindCheck, Session: "s", Model: foldHaiku, Account: "side", Reason: "sticky", Status: 200, Attempts: 1,
		TotalMS: 300, Usage: json.RawMessage(`{"input_tokens":8,"output_tokens":1}`),
	}
	count := ledger.Line{At: at(9, 2), Request: "r3", Kind: ledger.KindCount, Session: "s", Model: foldOpus, Account: "side", Reason: "sticky", Status: 200,
		Attempts: 1, TotalMS: 90}
	cut := ledger.Line{At: at(11, 0), Kind: ledger.KindMessage, Session: "o", Model: foldSonnet, Account: "work", Reason: "new", CutOff: true, Attempts: 1,
		TotalMS: 4000, Class: ledger.ClassMain}
	overloaded := ledger.Line{
		At: at(11, 5), Request: "o2", Kind: ledger.KindMessage, Session: "o", Model: unpricedModel, Account: "work", Reason: "sticky", Status: 529,
		Canceled: true, Attempts: 3, TotalMS: 9000, Class: ledger.ClassMain,
		Usage: json.RawMessage(`{"Input_Tokens":12,"output_tokens":10,"cache_read_input_tokens":40,"cache_creation_input_tokens":100,` +
			`"cache_creation.ephemeral_5m_input_tokens":40,"cache_creation":{"ephemeral_1h_input_tokens":60},"cache_creation.unknown":3,` +
			`"server_tool_use":{"code_execution_requests":1}}`),
	}
	broken := ledger.Line{At: at(11, 10), Request: "o3", Kind: ledger.KindMessage, Session: "o", Model: foldSonnet, Account: "work", Reason: "sticky",
		Status: 200, Broken: true, Attempts: 1, FirstMS: new(int64(600)), TotalMS: 5000, Class: ledger.ClassMain}
	return []ledger.Line{subagent, check, count, cut, overloaded, broken}
}

type chunkGolden struct {
	Rows []json.RawMessage `json:"rows"`
	Meta json.RawMessage   `json:"meta"`
}

// A change to what a stored row means needs a new RowsVersion, or rows already
// written are read wrongly. Remove the old golden by hand.
func TestAChunkIsEncodedAsTheGoldenOfItsVersionHoldsIt(t *testing.T) {
	keptGolden{
		file: "rows-chunk", what: "a chunk of a day's rows", version: RowsVersion, test: "TestAChunkIsEncodedAsTheGoldenOfItsVersionHoldsIt",
		envelope: func(*testing.T, []byte) int { return 0 },
		bump:     "RowsVersion where how a row or a chunk's meta is stored, or the working behind them, changed",
	}.check(t, goldenChunk(t))
}

func goldenChunk(t *testing.T) []byte {
	t.Helper()
	built, _ := encodedChunk(t, recordsOfLines(goldenRows()))
	g := chunkGolden{Meta: built.meta}
	for line := range bytes.Lines(built.rows) {
		g.Rows = append(g.Rows, bytes.TrimSuffix(line, []byte{'\n'}))
	}
	plain, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return indented(t, plain)
}
