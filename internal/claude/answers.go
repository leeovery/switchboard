package claude

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/linescan"
	"github.com/leeovery/switchboard/internal/quota"
)

const (
	// A line that reaches it without its ending, as a server tool's result given
	// whole as its block starts can, is passed over unheld.
	maxEventLine    = 1 << 20
	maxMessage      = 16 << 20
	requestIDHeader = "Request-Id"
)

// The client's tools, the API's own and its MCP connector's.
var toolCalls = []string{"tool_use", "server_tool_use", "mcp_tool_use"}

// nil tokens when no closing usage came: a cut-short answer, an error, or
// another kind, such as a count of tokens.
func (Provider) Count(h http.Header, body io.Reader, chars func(int)) (*quota.Tokens, ledger.Reply) {
	var t tally
	media, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	switch media {
	case "text/event-stream":
		t.events(body, chars)
	case "application/json":
		t.message(body)
	}
	reply := t.reply()
	reply.Answer.ID, reply.Limits = h.Get(requestIDHeader), limitsOf(h)
	return t.closing(), reply
}

type event struct {
	Type    string `json:"type"`
	Message struct {
		Model string `json:"model"`
		Usage usage  `json:"usage"`
	} `json:"message"`
	ContentBlock block        `json:"content_block"`
	Delta        delta        `json:"delta"`
	Usage        usage        `json:"usage"`
	Error        ledger.Error `json:"error"`
}

type block struct {
	Type string  `json:"type"`
	Name string  `json:"name"`
	To   handoff `json:"to"`
}

type handoff struct {
	Model string `json:"model"`
}

type delta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	PartialJSON string `json:"partial_json"`
	StopReason  string `json:"stop_reason"`
}

// A signature or a citation adds none.
func (d delta) chars() int {
	switch d.Type {
	case "text_delta":
		return utf8.RuneCountInString(d.Text)
	case "thinking_delta":
		return utf8.RuneCountInString(d.Thinking)
	case "input_json_delta":
		return utf8.RuneCountInString(d.PartialJSON)
	}
	return 0
}

type usage map[string]json.RawMessage

// Counts are the message's so far: each replaces u's, but a null keeps the
// count u has.
func (u *usage) update(later usage) {
	for field, value := range later {
		if _, has := (*u)[field]; has && string(value) == "null" {
			continue
		}
		if *u == nil {
			*u = make(usage, len(later))
		}
		(*u)[field] = value
	}
}

func (u usage) tokens() quota.Tokens {
	return quota.Tokens{Input: u.count("input_tokens"), Output: u.count("output_tokens"),
		CacheRead: u.count("cache_read_input_tokens"), CacheWrite: u.count("cache_creation_input_tokens")}
}

func (u usage) count(field string) int {
	n, _ := strconv.Atoi(string(u[field]))
	return n
}

type tally struct {
	chars  int
	usage  usage
	closed bool
	answer ledger.Answer
}

func (t *tally) events(body io.Reader, chars func(int)) {
	lines := linescan.New(body, maxEventLine)
	for lines.Scan() {
		data, ok := bytes.CutPrefix(lines.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		if t.take(bytes.TrimPrefix(data, []byte(" "))) {
			chars(t.chars)
		}
	}
}

// A field of the wrong type is left unread and the rest of the event is read.
func (t *tally) take(data []byte) bool {
	var e event
	if !objectRead(json.Unmarshal(data, &e)) {
		return false
	}
	switch e.Type {
	case "message_start":
		t.answer.Model = e.Message.Model
		t.usage.update(e.Message.Usage)
	case "content_block_start":
		t.held(e.ContentBlock)
	case "content_block_delta":
		n := e.Delta.chars()
		t.chars += n
		return n > 0
	case "message_delta":
		t.answer.Stop = cmp.Or(e.Delta.StopReason, t.answer.Stop)
		t.usage.update(e.Usage)
		t.closed = t.closed || e.Usage != nil
	case "error":
		t.answer.Error = e.Error
	}
	return false
}

func (t *tally) message(body io.Reader) {
	var message struct {
		Type       string       `json:"type"`
		Model      string       `json:"model"`
		StopReason string       `json:"stop_reason"`
		Content    []block      `json:"content"`
		Usage      usage        `json:"usage"`
		Error      ledger.Error `json:"error"`
	}
	if !objectRead(json.NewDecoder(io.LimitReader(body, maxMessage)).Decode(&message)) {
		return
	}
	switch message.Type {
	case "message":
		t.answer.Model, t.answer.Stop = message.Model, message.StopReason
		for _, b := range message.Content {
			t.held(b)
		}
		t.usage.update(message.Usage)
		t.closed = message.Usage != nil
	case "error":
		t.answer.Error = message.Error
	}
}

// A fallback's model is the answer's from then on: the one the stream's start
// named is the one that handed it off.
func (t *tally) held(b block) {
	if b.Type == "" {
		return
	}
	if t.answer.Blocks == nil {
		t.answer.Blocks = make(map[string]int)
	}
	t.answer.Blocks[b.Type]++
	switch {
	case slices.Contains(toolCalls, b.Type):
		t.answer.Tools = append(t.answer.Tools, b.Name)
	case b.Type == "fallback":
		t.answer.Model = cmp.Or(b.To.Model, t.answer.Model)
	}
}

func (t *tally) closing() *quota.Tokens {
	if !t.closed {
		return nil
	}
	return new(t.usage.tokens())
}

func (t *tally) reply() ledger.Reply {
	reply := ledger.Reply{Answer: t.answer}
	if t.closed && len(t.usage) > 0 {
		reply.Usage, _ = json.Marshal(t.usage)
	}
	return reply
}
