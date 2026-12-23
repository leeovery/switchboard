package claudetest

import (
	"encoding/json"
	"strings"

	"github.com/leeovery/switchboard/internal/quota"
)

// MessageStart to MessageStop stream an answer whose usage comes to AnswerTokens.
const (
	MessageStart = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_test","type":"message","role":"assistant","content":[],"model":"claude-opus-5-5","stop_reason":null,"usage":{"input_tokens":3,"cache_creation_input_tokens":512,"cache_read_input_tokens":40000,"output_tokens":1}}}` + "\n\n"
	ThinkingStart = "event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}` + "\n\n"
	Signature = "event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"c2lnbmVk"}}` + "\n\n"
	BlockStop    = "event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n"
	Ping         = "event: ping\n" + `data: {"type": "ping"}` + "\n\n"
	MessageDelta = "event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":120}}` + "\n\n"
	MessageStop = "event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"
	MessageEnd  = MessageDelta + MessageStop
	Overloaded  = "event: error\n" + `data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n"
)

const Message = `{"id":"msg_test","type":"message","role":"assistant","content":[{"type":"text","text":"Hello, world"}],"model":"claude-opus-5-5","stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":3,"cache_creation_input_tokens":512,"cache_read_input_tokens":40000,"output_tokens":120}}`

var AnswerTokens = quota.Tokens{Input: 3, Output: 120, CacheRead: 40000, CacheWrite: 512}

var AnswerUsage = json.RawMessage(`{"cache_creation_input_tokens":512,"cache_read_input_tokens":40000,"input_tokens":3,"output_tokens":120}`)

const (
	answerThinking = "Let me think."
	answerInput    = `{"path": "notes.txt", "content": "Hello"}`
)

// kind and tool go in unescaped.
func BlockStart(kind, tool string) string {
	block := `{"type":"` + kind + `"`
	if tool != "" {
		block += `,"id":"toolu_test","name":"` + tool + `","input":{}`
	}
	return BlockStarting(block + "}")
}

func BlockStarting(block string) string {
	return "event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":` + block + "}\n\n"
}

// text goes in unescaped.
func TextDelta(text string) string {
	return "event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"` + text + `"}}` + "\n\n"
}

// thinking goes in unescaped.
func ThinkingDelta(thinking string) string {
	return "event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"` + thinking + `"}}` + "\n\n"
}

func InputDelta(partialJSON string) string {
	quoted, _ := json.Marshal(partialJSON)
	return "event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":` + string(quoted) + `}}` + "\n\n"
}

func AnswerPieces(texts ...string) []string {
	pieces := []string{MessageStart, ThinkingDelta(answerThinking)}
	for _, text := range texts {
		pieces = append(pieces, TextDelta(text))
	}
	half := len(answerInput) / 2
	return append(pieces, InputDelta(answerInput[:half]), InputDelta(answerInput[half:]), MessageEnd)
}

func AnswerChars(texts ...string) int {
	return len([]rune(answerThinking + strings.Join(texts, "") + answerInput))
}
