package capture

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// The Log's traffic, drawn from Python's random numbers: testdata/README.md
// says how.
//
//go:embed testdata/traffic.jsonl
var madeTraffic []byte

// madeLine's day is -1 for yesterday. No kind is a message, no status 200, and
// no input 3 tokens. first and took are in ms, and cache writes last an hour.
type madeLine struct {
	Day     int               `json:"day"`
	At      string            `json:"at"`
	Session string            `json:"session"`
	Model   string            `json:"model"`
	Account string            `json:"on"`
	Kind    string            `json:"kind"`
	Status  int               `json:"status"`
	First   int64             `json:"first"`
	Took    int64             `json:"took"`
	In      int               `json:"in"`
	Read    int               `json:"read"`
	Wrote   int               `json:"wrote"`
	Out     int               `json:"out"`
	Stop    string            `json:"stop"`
	Tool    string            `json:"tool"`
	Broken  bool              `json:"broken"`
	Limits  map[string]string `json:"limits"`
}

type trafficSession struct {
	id, dir string
}

var trafficSessions = map[string]trafficSession{
	"41e0": {id41E0, "~/Code/docs"}, "7f3a": {id7F3A, "~/Code/api"}, "db8a": {idDB8A, "~/Code/infra"}, "c61b": {idC61B, "~/Code/mobile"},
	"5b19": {id5B19, "~/Code/mobile"}, "3d7a": {id3D7A, "~/Code/docs"}, "e0c4": {idE0C4, "~/Code/infra"},
	"a8f1": {idA8F1, "~/Code/website"}, "2b6d": {id2B6D, "~/Code/api"}, "5e7d": {id5E7D, "~/Code/api"},
	"4b0e": {id4B0E, "~/Code/infra"}, "8a2c": {id8A2C, "~/Code/docs"}, "d28c": {idD28C, "~/Code/switchboard"},
}

func traffic(now time.Time) []ledger.Line {
	return newRouting().made(madeTraffic, now, nil)
}

func (r routing) made(data []byte, now time.Time, lines []ledger.Line) []ledger.Line {
	for kept := range bytes.Lines(data) {
		var made madeLine
		if err := json.Unmarshal(kept, &made); err != nil {
			panic(fmt.Sprintf("capture: the traffic's line %q: %v", kept, err))
		}
		l := made.line(now)
		l.Request = requestID(l.Session, len(lines))
		r.request(&l)
		lines = append(lines, l)
	}
	return lines
}

func (m madeLine) line(now time.Time) ledger.Line {
	clock, err := time.Parse(time.TimeOnly, m.At)
	if err != nil {
		panic(fmt.Sprintf("capture: the traffic's time %q: %v", m.At, err))
	}
	l := ledger.Line{
		At: clockAt(now, m.Day, clock.Hour(), clock.Minute(), clock.Second()).UTC(), Kind: cmp.Or(m.Kind, ledger.KindMessage),
		Model: "claude-" + m.Model, Account: m.Account, Status: cmp.Or(m.Status, 200), Broken: m.Broken, Attempts: 1, TotalMS: m.Took, Agent: claudeCodeAgent,
	}
	l.Session, l.Dir = m.session()
	l.Project = l.Dir
	if m.First > 0 {
		l.FirstMS = &m.First
	}
	l.Answer.Stop, l.Limits = m.Stop, m.Limits
	if m.Tool != "" {
		l.Answer.Tools = []string{m.Tool}
	}
	if l.Kind == ledger.KindMessage {
		l.Class = classMain
		if strings.HasPrefix(m.Model, "haiku") {
			l.Class = classAuxiliary
		}
	}
	if l.Kind != ledger.KindCount && l.Status < 400 {
		l.Usage = usageTokens{input: cmp.Or(m.In, sampleInput), read: m.Read, written: m.Wrote, out: m.Out}.usage()
	}
	return l
}

// A quota check's session is its own whole id, and a count has none.
func (m madeLine) session() (string, string) {
	if s, ok := trafficSessions[m.Session]; ok {
		return s.id, s.dir
	}
	return m.Session, ""
}

// routing routes the traffic's requests as the router does, each session's
// models apart.
type routing struct {
	last    map[[2]string]ledger.Line
	prompts map[string]int
}

func newRouting() routing {
	return routing{last: make(map[[2]string]ledger.Line), prompts: make(map[string]int)}
}

func (r routing) request(l *ledger.Line) {
	switch {
	case l.Kind == ledger.KindCheck:
		l.Reason = status.ReasonNew
		return
	case l.Session == "":
		l.Reason = status.ReasonUnsessioned
		return
	}
	key := [2]string{l.Session, l.Model}
	last, ok := r.last[key]
	switch {
	case !ok:
		l.Reason = status.ReasonNew
	case last.Account != l.Account:
		l.From, l.Reason = last.Account, movedWhy(last, *l)
		if l.Reason == reasonLimited {
			l.Tried, l.Attempts = []ledger.Tried{{Account: last.Account, Why: status.WhyLimit}}, 2
		}
	case l.At.Sub(last.At) > cacheLife:
		l.Reason = status.Rescored(l.At.Sub(last.At))
	default:
		l.Reason = status.ReasonSticky
	}
	r.last[key] = *l
	l.Prompt = fmt.Sprintf("%s-prompt-%d", l.Session[:8], r.prompts[l.Session]+1)
	if l.Class == classMain && l.Answer.Stop == "end_turn" {
		r.prompts[l.Session]++
	}
}

func (r routing) saw(l ledger.Line) {
	if l.Kind == ledger.KindMessage && l.Session != "" {
		r.last[[2]string{l.Session, l.Model}] = l
	}
}

func movedWhy(last, l ledger.Line) string {
	switch {
	case last.Account == "work":
		return reasonCapped
	case l.Account == "side":
		return reasonLimited
	}
	return rescoredUnderPressure(l.At.Sub(last.At), last.Account)
}

// Claude Code's cache writes last an hour.
const cacheLife = time.Hour

func sessionsLines(now time.Time) []ledger.Line {
	lines := slices.Concat(traffic(now), d28cPlan(now).lines(), quietPlan(now).lines(), endedPlan(now).lines())
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) })
	delegated(lines)
	return lines
}

// delegated gives three in four of the requests that call a tool to subagents, one a turn, and one in
// twelve to side requests, so today's are worth something. A turn's first stays its
// conversation's, as it says the account the turn began on, and so does a session's newest, as what
// a move would cost is priced from it, and any that moved.
func delegated(lines []ledger.Line) {
	newest, begun := make(map[string]int), make(map[string]bool)
	for i, l := range lines {
		if l.Class == classMain {
			newest[l.Session] = i
		}
	}
	calls := 0
	for i := range lines {
		l := &lines[i]
		if l.Class != classMain {
			continue
		}
		first := !begun[l.Prompt]
		begun[l.Prompt] = true
		if first || i == newest[l.Session] || l.From != "" || l.Answer.Stop != "tool_use" {
			continue
		}
		switch calls++; {
		case calls%12 == 3:
			l.Class = classAuxiliary
		case calls%6 != 0:
			l.Class, l.AgentID = classSubagent, "agent-"+l.Prompt
		}
	}
}
