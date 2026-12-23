package claude

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/leeovery/switchboard/internal/ledger"
)

// Claude Code's request headers, from its gateway guide, each left out when it
// has nothing to say. A base URL gets all but the agent ids only with
// HintHeadersEnv set.
const (
	// A random id, the same on every request serving a prompt, subagents' included.
	PromptHeader = "X-Claude-Code-Prompt-Id"
	// main, subagent, workflow, compaction or auxiliary.
	ClassHeader       = "X-Claude-Code-Request-Class"
	AgentHeader       = "X-Claude-Code-Agent-Id"
	ParentAgentHeader = "X-Claude-Code-Parent-Agent-Id"
	// A built-in agent's name, or custom, teammate or fork: never a name the user
	// chose.
	AgentTypeHeader = "X-Claude-Code-Agent-Type"
	// CompactionHeader is auto, manual or reactive. CompactedHeader is the same on
	// the first request after one, a subagent's too.
	CompactionHeader = "X-Claude-Code-Compaction"
	CompactedHeader  = "X-Claude-Code-Context-Compacted"
	// <name>=<ms>;..., each name percent-encoded.
	ToolTimesHeader = "X-Claude-Code-Prev-Tool-Durations"
)

func (Provider) Hints(h http.Header) ledger.Hints {
	return ledger.Hints{
		Prompt:        h.Get(PromptHeader),
		Class:         h.Get(ClassHeader),
		AgentID:       h.Get(AgentHeader),
		ParentAgentID: h.Get(ParentAgentHeader),
		AgentType:     h.Get(AgentTypeHeader),
		Compaction:    h.Get(CompactionHeader),
		Compacted:     h.Get(CompactedHeader),
		ToolMS:        toolTimes(h.Get(ToolTimesHeader)),
	}
}

func toolTimes(value string) []ledger.ToolTime {
	var times []ledger.ToolTime
	for entry := range strings.SplitSeq(value, ";") {
		t, ok := toolTime(entry)
		if !ok {
			continue
		}
		if times == nil {
			times = make([]ledger.ToolTime, 0, min(strings.Count(value, ";")+1, ledger.ListMost))
		}
		if times = append(times, t); len(times) == ledger.ListMost {
			break
		}
	}
	return times
}

func toolTime(entry string) (ledger.ToolTime, bool) {
	name, given, ok := strings.Cut(entry, "=")
	if !ok || name == "" {
		return ledger.ToolTime{}, false
	}
	tool, err := url.PathUnescape(name)
	if err != nil {
		return ledger.ToolTime{}, false
	}
	ms, err := strconv.ParseInt(given, 10, 64)
	if err != nil || ms < 0 {
		return ledger.ToolTime{}, false
	}
	return ledger.ToolTime{Tool: tool, MS: ms}, true
}
