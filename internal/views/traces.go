package views

import (
	"cmp"
	"slices"
	"sort"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

const TraceSpan = 30 * time.Minute

// A minute beyond TraceSpan, for the rate at its oldest sample.
const tracesKept = TraceSpan + time.Minute

// A cell is the mean of this many samples.
const cellSamples = 4

// Traces count requests that spend quota and went upstream, each once. Changes make them afresh, so
// a frame holding them never sees them change.
type Traces struct {
	Accounts map[string]Trace
	Sessions map[string]Trace
	// Each run's under an id apart.
	requests map[string][]counted
}

// line is nil while only the stream has told of it.
type counted struct {
	at               time.Time
	account, session string
	line             *ledger.Line
}

type upstream struct {
	request string
	counted
}

func (t Traces) Read(lines []ledger.Held, now time.Time) Traces {
	var sent []upstream
	for i := range lines {
		if u, ok := lineUpstream(&lines[i].Line); ok {
			sent = append(sent, u)
		}
	}
	return t.count(sent, now)
}

func (t Traces) Told(told []Told, now time.Time) Traces {
	var sent []upstream
	for _, r := range told {
		if u, ok := toldUpstream(r); ok {
			sent = append(sent, u)
		}
	}
	return t.count(sent, now)
}

func lineUpstream(l *ledger.Line) (upstream, bool) {
	return upstream{request: l.Request, at: l.At, account: l.Account, session: l.Session, line: l}, l.Upstream()
}

func toldUpstream(r Told) (upstream, bool) {
	return upstream{request: r.Request, at: r.Sent, account: r.Account, session: r.Session}, r.Spends() && !r.Sent.IsZero()
}

func (t Traces) count(sent []upstream, now time.Time) Traces {
	if len(sent) == 0 {
		return t
	}
	return tracesOf(counting(t.requests, sent, now.Add(-tracesKept)))
}

// A request told again, as after a refusal, keeps its first sending and moves to the latest
// account.
func counting(held map[string][]counted, sent []upstream, from time.Time) map[string][]counted {
	requests := make(map[string][]counted, len(held)+len(sent))
	for id, cs := range held {
		for _, c := range cs {
			if !c.at.Before(from) {
				requests[id] = append(requests[id], c)
			}
		}
	}
	for _, s := range sent {
		kept := requests[s.request]
		i := slices.IndexFunc(kept, func(c counted) bool { return same(s.request, c, s.counted) })
		if i < 0 {
			if s.at.Before(from) {
				continue
			}
			kept, i = append(kept, counted{at: s.at}), len(kept)
		}
		c := &kept[i]
		c.account, c.session = cmp.Or(s.account, c.account), cmp.Or(c.session, s.session)
		if c.line == nil && s.line != nil {
			c.line = detached(s.line)
		}
		requests[s.request] = kept
	}
	return requests
}

// A copy, so the traces don't keep the whole read's lines alive.
func detached(l *ledger.Line) *ledger.Line {
	line := *l
	return &line
}

// Matched by sameRequest where either has a line, else by id alone.
func same(id string, a, b counted) bool {
	switch {
	case a.line != nil:
		return sameRequest(a.line, id, b.at)
	case b.line != nil:
		return sameRequest(b.line, id, a.at)
	}
	return true
}

func tracesOf(requests map[string][]counted) Traces {
	t := Traces{Accounts: make(map[string]Trace), Sessions: make(map[string]Trace), requests: requests}
	for _, held := range requests {
		for _, c := range held {
			sentOn(t.Accounts, c.account, c.at)
			sentOn(t.Sessions, c.session, c.at)
		}
	}
	for _, traces := range []map[string]Trace{t.Accounts, t.Sessions} {
		for _, trace := range traces {
			slices.SortFunc(trace.Sent, time.Time.Compare)
		}
	}
	return t
}

func sentOn(traces map[string]Trace, id string, at time.Time) {
	if id == "" {
		return
	}
	trace := traces[id]
	trace.Sent = append(trace.Sent, at)
	traces[id] = trace
}

type Trace struct {
	Sent []time.Time
}

// The slices are the clock's, on whole multiples of their length, so the trace steps left a cell at
// a time. Samples still to come in the newest are taken at now.
func (t Trace) Cells(n int, now time.Time) []float64 {
	cells := make([]float64, max(n, 0))
	if n <= 0 {
		return cells
	}
	slice := TraceSpan / time.Duration(n)
	end := now.Truncate(slice).Add(slice)
	for i := range cells {
		start := end.Add(-time.Duration(n-i) * slice)
		sum := 0
		for k := 1; k <= cellSamples; k++ {
			sum += t.perMinute(score.Earlier(start.Add(time.Duration(k)*slice/cellSamples), now))
		}
		cells[i] = float64(sum) / cellSamples
	}
	return cells
}

func (t Trace) Rate(now time.Time) int {
	return t.perMinute(now)
}

func (t Traces) Pool(m status.Moment) Trace {
	var sent []time.Time
	for _, a := range m.Accounts {
		if a.InPool {
			sent = append(sent, t.Accounts[a.ID].Sent...)
		}
	}
	slices.SortFunc(sent, time.Time.Compare)
	return Trace{Sent: sent}
}

func (t Trace) perMinute(at time.Time) int {
	return t.sentBy(at) - t.sentBy(at.Add(-time.Minute))
}

func (t Trace) sentBy(at time.Time) int {
	return sort.Search(len(t.Sent), func(i int) bool { return t.Sent[i].After(at) })
}
