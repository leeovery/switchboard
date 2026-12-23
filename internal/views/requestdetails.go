package views

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

// RequestDetails start from the request's row, so the card and the row can't disagree. The rest
// come from its line, blank until the line comes. Text is as the line gives it, for the drawer to
// clean, but for Left and the windows' names.
type RequestDetails struct {
	Row            RequestRow
	Answer, Served string
	Betas          []string
	Left           status.Words
	// LimitStatus is the answer's status across all its windows. Both are empty where its usage
	// headers gave none.
	Windows     []WindowThen
	LimitStatus quota.Status
	// Each is zero where the request gives none. Stream is nil where it didn't say.
	System, MaxTokens int
	Effort            string
	Stream            *bool
	Blocks            []DetailBlock
	// CacheLife is zero where the answer wrote nothing to the cache.
	CacheLife time.Duration
}

type DetailBlock struct {
	Kind  string
	Count int
}

// It reports false for a row that isn't a request: a day's rule or the oldest day's line.
func (l LogLine) Details() (RequestDetails, bool) {
	if !l.IsRow() {
		return RequestDetails{}, false
	}
	d := RequestDetails{Row: l.Row}
	switch {
	case l.logged != nil:
		d.lined(l.logged)
	case l.record != nil:
		d.lined(&loggedLine{routed: routedOf(&l.record.rowRecord, nil), shown: detailsOf(l.record, nil)})
	}
	return d, true
}

func (d *RequestDetails) lined(l *loggedLine) {
	shown := l.shown
	d.Answer, d.Served, d.Betas = shown.answer, shown.served, shown.betas
	d.Left = status.LeftWords(l.routed.reason, status.Facts{From: l.routed.from, To: d.Row.Account})
	d.Windows, d.LimitStatus = windowsThen(shown.windowsRead(0), nil), shown.status
	d.System, d.Effort, d.Stream, d.MaxTokens = shown.system, shown.effort, shown.stream, shown.maxTokens
	d.Blocks, d.CacheLife = shown.blocks, shown.life
}

func undated(beta string) string {
	at := len(beta) - len(time.DateOnly) - 1
	if at < 1 || beta[at] != '-' {
		return beta
	}
	if _, err := time.Parse(time.DateOnly, beta[at+1:]); err != nil {
		return beta
	}
	return beta[:at]
}

var answerOrder = []string{"thinking", "redacted_thinking", "text", "tool_use", "server_tool_use", "mcp_tool_use"}

func blocksOf(counted map[string]int) []DetailBlock {
	kinds := slices.SortedFunc(maps.Keys(counted), func(a, b string) int {
		return cmp.Or(cmp.Compare(answerPlace(a), answerPlace(b)), strings.Compare(a, b))
	})
	var blocks []DetailBlock
	for _, kind := range kinds {
		blocks = append(blocks, DetailBlock{Kind: kind, Count: counted[kind]})
	}
	return blocks
}

func answerPlace(kind string) int {
	if i := slices.Index(answerOrder, kind); i >= 0 {
		return i
	}
	return len(answerOrder)
}
