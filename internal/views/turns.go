package views

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// An answer stopping for either goes on: pause_turn is a server tool's long run pausing.
const (
	stopToolUse   = "tool_use"
	stopPauseTurn = "pause_turn"
)

// Newest first. The newest turn of a running session goes on too while its main conversation
// stopped to call a tool, or a request is in flight that nothing places in a turn.
func turnsOf(tallies []*turnTally, inNone, running, unplaced bool, priced pricing) []Turn {
	turns := make([]Turn, len(tallies))
	for i, t := range tallies {
		newest := i == len(tallies)-1
		turns[len(tallies)-1-i] = t.turn(i+1, t.open() || running && newest && (t.calling() || unplaced || inNone), priced)
	}
	return turns
}

// A turn is the requests of one prompt. A subagent's count in the turn of the prompt its first
// request names, whatever prompts come meanwhile. A request naming no prompt is in none.
type sent struct {
	prompt, class, agentID string
	at                     time.Time
	model, account         string
	line                   *heldRequest
	told                   *Told
	// Zero while in flight. A lost request ends when the stream last told of it.
	end time.Time
	// Never set once lost.
	pending bool
}

// Lines and told requests merge by time, a line first on a tie.
func sentOf(requests []heldRequest, told []Told, lined func(Told) bool) []sent {
	all := make([]sent, 0, len(requests)+len(told))
	next := 0
	for _, t := range told {
		if lined(t) {
			continue
		}
		for ; next < len(requests) && !requests[next].arrived().After(t.Sent); next++ {
			all = append(all, lineSent(&requests[next]))
		}
		all = append(all, toldSent(t))
	}
	for ; next < len(requests); next++ {
		all = append(all, lineSent(&requests[next]))
	}
	return all
}

func lineSent(r *heldRequest) sent {
	return sent{
		prompt: r.prompt.Value(), class: r.class.Value(), agentID: r.agentID.Value(), at: r.arrived(), model: r.model.Value(), account: r.account.Value(),
		line: r, end: r.ended(),
	}
}

func toldSent(t Told) sent {
	s := sent{prompt: t.Prompt, class: t.Class, agentID: t.AgentID, at: t.Sent, model: t.Model, account: t.Account, told: &t, pending: !t.Lost}
	switch {
	case !t.Ended.IsZero():
		s.end = t.Ended
	case t.Lost:
		s.end = t.Heard
	}
	return s
}

type turnTally struct {
	prompt                 string
	started                time.Time
	last, lastMain         turnEnd
	requests               int
	tools                  map[string]int
	read, written, out     int
	spent                  ledger.Spent
	accounts, mainAccounts []string
	pending, mainPending   bool
}

type turnEnd struct {
	end   time.Time
	lined bool
	stop  string
	set   bool
}

func endOf(r *sent) turnEnd {
	e := turnEnd{end: r.end, lined: r.line != nil, set: true}
	if r.line != nil {
		e.stop = r.line.stop.Value()
	}
	return e
}

func (t *turnTally) cloned() *turnTally {
	c := *t
	c.tools = maps.Clone(t.tools)
	// Clipped, so an append on the clone never writes into t's array.
	c.accounts, c.mainAccounts = slices.Clip(t.accounts), slices.Clip(t.mainAccounts)
	return &c
}

func (t *turnTally) add(r *sent) {
	end := endOf(r)
	t.last, t.accounts, t.pending = end, withAccount(t.accounts, r.account), t.pending || r.pending
	if r.class == ledger.ClassMain {
		t.lastMain, t.mainAccounts, t.mainPending = end, withAccount(t.mainAccounts, r.account), t.mainPending || r.pending
	}
	t.requests++
	if r.line == nil {
		return
	}
	for tool := range r.line.calls() {
		t.tools[tool]++
	}
	tokens, _ := r.line.spend.Tokens()
	t.read, t.written, t.out = t.read+tokens.CacheRead, t.written+tokens.CacheWrite, t.out+tokens.Output
	r.line.spentInto(&t.spent)
}

func withAccount(accounts []string, account string) []string {
	if account == "" || len(accounts) > 0 && accounts[len(accounts)-1] == account {
		return accounts
	}
	return append(accounts, account)
}

// A subagent still running doesn't keep a turn open.
func (t *turnTally) open() bool {
	if !t.lastMain.set {
		return t.pending
	}
	return t.mainPending
}

func (t *turnTally) calling() bool {
	stop := t.lastMain.stop
	return t.lastMain.lined && (stop == stopToolUse || stop == stopPauseTurn)
}

func (t *turnTally) turn(n int, going bool, priced pricing) Turn {
	turn := Turn{
		Turn: n, Started: t.started.UTC(), Requests: t.requests, Tools: toolsCalled(t.tools), Read: t.read, Written: t.written, Out: t.out,
		Worth: priced.worth(t.spent), Accounts: t.accounts,
	}
	ended := t.last
	if t.lastMain.set {
		turn.Accounts, ended = t.mainAccounts, t.lastMain
	}
	if !going {
		turn.Ended = ended.end.UTC()
	}
	return turn
}

func toolsCalled(calls map[string]int) []ToolCalls {
	tools := make([]ToolCalls, 0, len(calls))
	for name, times := range calls {
		tools = append(tools, ToolCalls{Tool: name, Times: times})
	}
	slices.SortFunc(tools, func(a, b ToolCalls) int {
		return cmp.Or(cmp.Compare(b.Times, a.Times), strings.Compare(a.Tool, b.Tool))
	})
	return tools
}
