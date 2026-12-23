package capture

import (
	"cmp"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// haikuShort is an id the price and version tables know too.
const haikuShort = "claude-haiku-4-5"

const (
	classMain      = ledger.ClassMain
	classAuxiliary = ledger.ClassAuxiliary
	classSubagent  = ledger.ClassSubagent
)

// The page's generator samples a request as session2.PRICE's sample: 3 input
// tokens, 3,000 written for an hour and 900 out, on a context of 40,000 tokens
// growing by 750 a minute over the first 200 minutes.
const (
	sampleInput   = 3
	sampleWritten = 3_000
	sampleOut     = 900
)

func sampleContext(minute float64) int {
	return 40_000 + int(150_000*min(minute, 200)/200)
}

// A turnPlan's start is in minutes from the session's.
type turnPlan struct {
	start, minutes, requests int
	tools                    []toolCount
}

type toolCount struct {
	tool  string
	times int
}

type stay struct {
	account string
	from    int
}

// A movePlan's minute is of the session's life, and written is in tokens.
type movePlan struct {
	minute, written int
	reason          string
}

// A sessionPlan's first is when its started event has its first request. drawn
// gives a turn's requests as they're drawn, by its number from 1. asked is when
// a request still in flight went out, else zero.
type sessionPlan struct {
	id, dir string
	start   time.Time
	first   time.Time
	turns   []turnPlan
	stays   []stay
	moves   []movePlan
	drawn   map[int][]ledger.Line
	asked   time.Time
}

// turnsFrom are bursts drawn by the seed, as session2.turns_from samples them.
func turnsFrom(spans [][2]int, seed int) []turnPlan {
	names := [][3]string{{"Bash", "Edit", "Read"}, {"Read", "Edit", "Bash"}, {"Edit", "Bash", "Read"}, {"Read", "Grep", "Bash"}}
	next := func(k int) int { return (k*1103515245 + 12345) % (1 << 31) }
	var turns []turnPlan
	k := seed
	for _, span := range spans {
		for m := span[0]; m < span[1]-2; {
			k = next(k)
			minutes := min(2+k%17, span[1]-m)
			requests := max(3, minutes*(3+k%3))
			n := names[k%4]
			turns = append(turns, turnPlan{start: m, minutes: minutes, requests: requests,
				tools: []toolCount{{n[0], requests / 3}, {n[1], requests / 4}, {n[2], requests / 5}}})
			k = next(k)
			m += minutes + 3 + k%14
		}
	}
	return turns
}

const claudeCodeAgent = "claude-cli/2.1.0 (external, cli)"

// lines spreads each turn's requests over its minutes, then gives them what the
// page's generator samples the turn at.
func (p sessionPlan) lines() []ledger.Line {
	var lines []ledger.Line
	routed := make(map[string]string)
	for i, t := range p.turns {
		for _, l := range p.turn(i+1, t) {
			l.Session, l.Dir, l.Project, l.Kind, l.Status, l.Attempts, l.Agent = p.id, p.dir, p.dir, ledger.KindMessage, 200, 1, claudeCodeAgent
			l.Request = cmp.Or(l.Request, requestID(p.id, len(lines)))
			l.Prompt = fmt.Sprintf("%s-prompt-%d", p.id[:8], i+1)
			p.route(&l, routed)
			lines = append(lines, l)
		}
	}
	if !p.first.IsZero() {
		lines[0].At = p.first.UTC()
	}
	return lines
}

func requestID(session string, n int) string {
	h := fnv.New32a()
	h.Write(fmt.Appendf(nil, "%s/%d", session, n))
	return fmt.Sprintf("%08x", h.Sum32())
}

func (p sessionPlan) route(l *ledger.Line, routed map[string]string) {
	was, ok := routed[l.Model]
	switch {
	case !ok:
		l.Reason = status.ReasonNew
	case was != l.Account:
		l.From, l.Reason = was, p.moveAt(p.minuteOf(l.At)).reason
	default:
		l.Reason = status.ReasonSticky
	}
	routed[l.Model] = l.Account
}

func (p sessionPlan) minuteOf(t time.Time) int {
	return int(t.Sub(p.start) / time.Minute)
}

func (p sessionPlan) accountAt(t time.Time) string {
	minute := p.minuteOf(t)
	i := slices.IndexFunc(p.stays, func(s stay) bool { return s.from > minute })
	if i < 0 {
		i = len(p.stays)
	}
	return p.stays[i-1].account
}

func (p sessionPlan) moveAt(minute int) movePlan {
	var latest movePlan
	for _, m := range p.moves {
		if m.minute <= minute {
			latest = m
		}
	}
	return latest
}

// turn gives the drawn requests first. The rest call the turn's tools, the last
// ending a turn that isn't going on, and the others are side requests spread
// among them.
func (p sessionPlan) turn(n int, t turnPlan) []ledger.Line {
	drawn := p.drawn[n]
	turnStart := p.start.Add(time.Duration(t.start) * time.Minute)
	end := turnStart.Add(time.Duration(t.minutes) * time.Minute)
	going := !p.asked.IsZero() && n == len(p.turns)
	if going {
		end = p.asked
	}
	from := 0.0
	if len(drawn) > 0 {
		from = endOf(drawn[len(drawn)-1]).Sub(turnStart).Minutes()
	}
	at := spread(t.requests-len(drawn), from, end.Sub(turnStart).Minutes(), t.minutes)
	tools := toolsLeft(t.tools, drawn)
	before := len(at) - 1
	aside := before - len(tools)
	if going {
		aside++
	}
	lines := slices.Clone(drawn)
	for q, x := range at {
		when := turnStart.Add(time.Duration(x * float64(time.Minute)))
		l := ledger.Line{At: when.UTC().Truncate(time.Millisecond), Model: opus, Account: p.accountAt(when), Class: classMain}
		switch {
		case q == before && !going:
			l.Answer.Stop = "end_turn"
		case len(tools) == 0, q < before && (q+1)*aside/before > q*aside/before:
			l.Class, l.Answer.Stop = classAuxiliary, "end_turn"
		default:
			l.Answer.Stop, l.Answer.Tools = "tool_use", []string{tools[0]}
			tools = tools[1:]
		}
		lines = append(lines, l)
	}
	timed(lines[len(drawn):], end)
	p.sample(lines, t, len(drawn))
	return lines
}

func toolsLeft(tools []toolCount, drawn []ledger.Line) []string {
	left := slices.Clone(tools)
	for _, l := range drawn {
		for _, tool := range l.Answer.Tools {
			if i := slices.IndexFunc(left, func(c toolCount) bool { return c.tool == tool }); i >= 0 {
				left[i].times--
			}
		}
	}
	var calls []string
	for more := true; more; {
		more = false
		for i := range left {
			if left[i].times > 0 {
				calls, left[i].times, more = append(calls, left[i].tool), left[i].times-1, true
			}
		}
	}
	return calls
}

// spread weighs the turn's minutes by a sine over them all, as the generator
// does.
func spread(n int, from, to float64, minutes int) []float64 {
	weight := func(i int) float64 { return math.Sin(math.Pi*(float64(i)+.5)/float64(minutes)) + .3 }
	cumulative := func(x float64) float64 {
		var c float64
		for i := range minutes {
			c += weight(i) * min(max(x-float64(i), 0), 1)
		}
		return c
	}
	low, high := cumulative(from), cumulative(to)
	at := make([]float64, n)
	for j := range n {
		target := low + (high-low)*(float64(j)+.5)/float64(n)
		i := int(from)
		for i+1 < minutes && cumulative(float64(i+1)) < target {
			i++
		}
		at[j] = float64(i) + (target-cumulative(float64(i)))/weight(i)
	}
	return at
}

func timed(lines []ledger.Line, by time.Time) {
	for i := range lines {
		next := by
		if i+1 < len(lines) {
			next = lines[i+1].At
		}
		took := min(next.Sub(lines[i].At)*6/10, 18*time.Second).Milliseconds()
		first := min(took/4, 1200)
		lines[i].TotalMS, lines[i].FirstMS = took, &first
	}
}

func endOf(l ledger.Line) time.Time {
	return l.At.Add(time.Duration(l.TotalMS) * time.Millisecond)
}

// sample follows the generator: each stretch of the turn on an account takes
// the share its requests are, with what a move wrote again. Drawn requests keep
// their own usage, and a share that only they ran on goes to the next stretch.
func (p sessionPlan) sample(lines []ledger.Line, t turnPlan, drawn int) {
	turn := usageTokens{read: t.requests * sampleContext(float64(t.start)+float64(t.minutes)/2), written: t.requests * sampleWritten,
		out: t.requests * sampleOut}
	mover, again := p.mover(lines, t)
	var carried, given usageTokens
	runs := stretches(lines)
	for k, stretch := range runs {
		part := turn.part(len(stretch), t.requests)
		if k == len(runs)-1 {
			part = turn.less(given)
		}
		given = given.plus(part)
		left := part.plus(carried)
		var own, reading []int
		for _, i := range stretch {
			var u usageTokens
			switch {
			case i < drawn:
				u = tokensOf(lines[i])
				left.written += again * boolInt(i == mover)
			case lines[i].Class == classAuxiliary:
				u = usageTokens{input: sampleInput, out: 30 + 10*(i%7)}
			case i == mover:
				u = usageTokens{input: sampleInput, written: again}
				left.written, own = left.written+again, append(own, i)
			default:
				u = usageTokens{input: sampleInput}
				own, reading = append(own, i), append(reading, i)
			}
			left = left.less(u)
			lines[i].Usage = u.usage()
		}
		carried = usageTokens{}
		if len(reading) == 0 {
			carried = left
			continue
		}
		share(lines, reading, left.read, func(u *usageTokens, n int) { u.read += n })
		share(lines, reading, left.written, func(u *usageTokens, n int) { u.written += n })
		share(lines, own, left.out, func(u *usageTokens, n int) { u.out += n })
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func stretches(lines []ledger.Line) [][]int {
	var runs [][]int
	for i, l := range lines {
		if i == 0 || l.Account != lines[i-1].Account {
			runs = append(runs, nil)
		}
		runs[len(runs)-1] = append(runs[len(runs)-1], i)
	}
	return runs
}

// mover is -1 where the turn holds no move.
func (p sessionPlan) mover(lines []ledger.Line, t turnPlan) (int, int) {
	for _, m := range p.moves {
		if m.minute < t.start || m.minute >= t.start+t.minutes {
			continue
		}
		at := slices.IndexFunc(lines, func(l ledger.Line) bool { return l.Class == classMain && p.minuteOf(l.At) >= m.minute })
		return at, m.written
	}
	return -1, 0
}

func share(lines []ledger.Line, at []int, n int, add func(u *usageTokens, n int)) {
	if len(at) == 0 {
		return
	}
	each, over := n/len(at), n%len(at)
	for k, i := range at {
		u := tokensOf(lines[i])
		given := each
		if k < over {
			given++
		}
		add(&u, given)
		lines[i].Usage = u.usage()
	}
}

// usageTokens' written is to the cache for an hour, as Claude Code's is on a
// subscription.
type usageTokens struct {
	input, read, written, out int
}

func (u usageTokens) part(n, total int) usageTokens {
	return usageTokens{input: u.input * n / total, read: u.read * n / total, written: u.written * n / total, out: u.out * n / total}
}

func (u usageTokens) plus(v usageTokens) usageTokens {
	return usageTokens{input: u.input + v.input, read: u.read + v.read, written: u.written + v.written, out: u.out + v.out}
}

func (u usageTokens) less(v usageTokens) usageTokens {
	return usageTokens{input: u.input - v.input, read: u.read - v.read, written: u.written - v.written, out: u.out - v.out}
}

func tokensOf(l ledger.Line) usageTokens {
	t, _ := l.Tokens()
	return usageTokens{input: t.Input, read: t.CacheRead, written: t.CacheWrite, out: t.Output}
}

func (u usageTokens) usage() json.RawMessage {
	data, _ := json.Marshal(map[string]any{
		"input_tokens": u.input, "cache_read_input_tokens": u.read, "cache_creation_input_tokens": u.written, "output_tokens": u.out,
		"cache_creation": map[string]int{"ephemeral_1h_input_tokens": u.written, "ephemeral_5m_input_tokens": 0},
	})
	return data
}
