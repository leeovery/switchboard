package router_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
)

func BenchmarkProxyStreamed(b *testing.B) {
	pieces := claudetest.AnswerPieces("Hello, ", "world")
	benchmarkProxy(b, messages, answerStreamed(pieces...), strings.Join(pieces, ""))
}

func BenchmarkProxyJSON(b *testing.B) {
	benchmarkProxy(b, messages, answerMessage, claudetest.Message)
}

func BenchmarkProxyLongSession(b *testing.B) {
	pieces := claudetest.AnswerPieces("Hello, ", "world")
	benchmarkProxy(b, longSession(b), answerStreamed(pieces...), strings.Join(pieces, ""))
}

// The clock stands still, so the router's health keeps every result and each
// request scans them all, slower than the last. Compare only runs of the same
// -benchtime count, such as 2000x.
func benchmarkProxy(b *testing.B, asked string, answer http.HandlerFunc, body string) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		reportWindows(w.Header(), []quota.Window{session, week})
		answer(w, r)
	}))
	b.Cleanup(up.Close)
	cfg := runConfig(b, up.URL)
	cfg.Prober = readingEvery(session, week)
	runRouter(b, cfg)
	proxy := "http://" + cfg.Listen + "/v1/messages"
	placed := with(with(claudeCode(workToken), router.DirHeader, router.EncodeDir("~/Code/project")), router.ProjectHeader, router.EncodeDir("~/Code/project"))
	header := hinted(placed,
		map[string]string{claude.PromptHeader: promptID, claude.ClassHeader: "main", claude.ToolTimesHeader: "Bash=742;Read=9"})
	// Untimed, as it chooses the session's account.
	postAsking(proxy, asked, header)
	want := "200 " + body
	b.ReportAllocs()
	for b.Loop() {
		if got := postAsking(proxy, asked, header); got != want {
			b.Fatalf("the proxy answered %q, want %q", got, want)
		}
	}
}

// The heap held is measured with every answer begun and none ended.
func BenchmarkHeapHeldMidAnswer(b *testing.B) {
	const requests, size = 20, 2 << 20
	asked := `{"model":"` + opus + `","stream":true,"messages":[{"role":"user","content":"` + strings.Repeat("x", size) + `"}]}`
	pieces := claudetest.AnswerPieces("Hello")
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, pieces[0])
		_ = http.NewResponseController(w).Flush()
		<-release
	}))
	b.Cleanup(up.Close)
	cfg := runConfig(b, up.URL)
	cfg.Prober = readingEvery(session, week)
	runRouter(b, cfg)
	for b.Loop() {
		before := heapInUse()
		answers := make([]*http.Response, requests)
		for i := range answers {
			answers[i] = begun(b, "http://"+cfg.Listen+"/v1/messages", asked)
		}
		b.ReportMetric(float64(heapInUse()-before)/(1<<20), "MiB-held")
		for _, answer := range answers {
			release <- struct{}{}
			_, _ = io.Copy(io.Discard, answer.Body)
			_ = answer.Body.Close()
		}
	}
}

// Twice, as the first collection only sets aside what's in a sync.Pool.
func heapInUse() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func begun(t testing.TB, url, asked string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(asked))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = claudeCode(workToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(resp.Body, make([]byte, 1)); err != nil {
		t.Fatalf("read the answer's first byte: %v", err)
	}
	return resp
}

func answerMessage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, claudetest.Message)
}

// Some 500 KB, the same every time.
func longSession(t testing.TB) string {
	type object = map[string]any
	tools := make([]object, 30)
	for i := range tools {
		tools[i] = object{
			"name":        fmt.Sprintf("Tool%02d", i),
			"description": strings.Repeat(fmt.Sprintf("What tool %d does, and when to reach for it rather than another. ", i), 24),
			"input_schema": object{
				"type": "object",
				"properties": object{
					"path":    object{"type": "string", "description": "The absolute path of the file to work on."},
					"content": object{"type": "string", "description": "What to write, in full."},
					"limit":   object{"type": "integer", "description": "How many lines to read at most."},
				},
				"required": []string{"path"},
			},
		}
	}
	system := []object{
		{"type": "text", "text": "You are Claude Code, Anthropic's official CLI for Claude."},
		{"type": "text", "text": strings.Repeat("How to work in this repository, and what to leave alone. ", 220), "cache_control": object{"type": "ephemeral"}},
		{"type": "text", "text": strings.Repeat("The environment: a working directory, a platform and a date. ", 50)},
	}
	messages := []object{{"role": "user", "content": "Read the notes and tidy them up."}}
	for turn := range 100 {
		id := fmt.Sprintf("toolu_%04d", turn)
		messages = append(messages,
			object{"role": "assistant", "content": []object{
				{"type": "thinking", "thinking": "", "signature": strings.Repeat("c2lnbmVk", 48)},
				{"type": "text", "text": fmt.Sprintf("Step %d: reading the next file, then changing what it needs. ", turn)},
				{"type": "tool_use", "id": id, "name": fmt.Sprintf("Tool%02d", turn%30), "input": object{"path": fmt.Sprintf("/work/notes/%03d.md", turn), "limit": 400}},
			}},
			object{"role": "user", "content": []object{
				{"type": "tool_result", "tool_use_id": id, "content": strings.Repeat(fmt.Sprintf("%4d\tfunc note() string { return \"a line of file %d, \\\"quoted\\\" ☃\" }\n", turn, turn), 46)},
			}},
		)
	}
	body, err := json.Marshal(struct {
		Model     string   `json:"model"`
		Messages  []object `json:"messages"`
		System    []object `json:"system"`
		Tools     []object `json:"tools"`
		Metadata  object   `json:"metadata"`
		MaxTokens int      `json:"max_tokens"`
		Thinking  object   `json:"thinking"`
		Stream    bool     `json:"stream"`
	}{
		Model:     opus,
		Messages:  messages,
		System:    system,
		Tools:     tools,
		Metadata:  object{"user_id": "user_" + strings.Repeat("0123456789abcdef", 4) + "_account_" + sessionID + "_session_" + sessionID},
		MaxTokens: 32000,
		Thinking:  object{"type": "enabled", "budget_tokens": 31999},
		Stream:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
