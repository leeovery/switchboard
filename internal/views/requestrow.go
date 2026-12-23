package views

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// RequestRow is a request's row as every list of requests gives one. It's built from the request's
// line and its session's story, or, before the line comes, from what the request stream told.
type RequestRow struct {
	Request string
	// Until the line comes, At is when it was sent, as the stream told.
	At   time.Time
	Kind RowKind
	// "" where none is named.
	Session, Dir string
	// Empty for a quota check.
	CountedSession string
	Model          string
	// Until the line comes, the account it went out on last. "" where the router answered it
	// itself.
	Account string
	Stage   RowStage
	// Status is 0 where the request ended before an answer came.
	Status                   int
	Canceled, CutOff, Broken bool
	Failed                   bool
	// First is from arrival to the answer's first byte, Took the whole; while in flight, Took
	// counts to when the row was built. Nil where not known.
	First, Took *time.Duration
	// Zero till the stream counts any.
	Chars int
	// These are zero unless Metered, set where the answer gave usage.
	Read, Written, Out, Input int
	Metered                   bool
	// Attempts is 0 where the router answered it itself. Size is in bytes, Thinking in tokens. All
	// are 0 or "" before the line comes.
	Attempts, Size, Messages, Tools, Thinking int
	Agent                                     string
	// Unset where the cache would have run out anyway, as writing it then cost nothing that staying
	// wouldn't have.
	Rewrote bool
	// At today's API prices.
	Worth      Worth
	Stop, Tool string
	More       int
	NewSession bool
	// Zero before the line comes, as the stream tells no reason.
	Routing RoutingSaid
	Mark    RowMark
}

type RowKind int

const (
	// These are the requests ledger.Line.Counted counts.
	RowRequest RowKind = iota
	RowCheck
	RowCount
)

type RowStage int

const (
	RowLined RowStage = iota
	// A request refused or throttled on an account, to go out again, is still asking.
	RowAsking
	RowAnswering
	RowEnded
	// Told of in flight, then gone with no line, as when its router is cut off.
	RowLost
)

func (s RowStage) InFlight() bool {
	return s == RowAsking || s == RowAnswering
}

// Live brings an in-flight row up to now. A table is rebuilt only as a row's stage changes
// (Told.SameRow), so Took and Chars must be counted on at each draw.
func (r RequestRow) Live(s Stream, now time.Time) RequestRow {
	if !r.Stage.InFlight() {
		return r
	}
	r.Took = since(r.At, now)
	if t, ok := s.Requests[r.Request]; ok && r.Stage == RowAnswering {
		r.Chars = t.doing().Chars
	}
	return r
}

type RowMark int

const (
	NoMark RowMark = iota
	MarkAsking
	MarkAnswering
	MarkFailed
	MarkMoved
	MarkNew
	MarkHidden
)

var rowMarks = [...]string{NoMark: "", MarkAsking: "↑", MarkAnswering: "↓", MarkFailed: "■", MarkMoved: "▸", MarkNew: "▲", MarkHidden: "·"}

func (m RowMark) String() string {
	return rowMarks[m]
}

type marking struct {
	kind                 RowKind
	stage                RowStage
	failed, moved, first bool
}

// The first that applies wins, in the order of the cases.
func (m marking) mark() RowMark {
	switch {
	case m.kind != RowRequest:
		return MarkHidden
	case m.stage == RowAsking:
		return MarkAsking
	case m.stage == RowAnswering:
		return MarkAnswering
	case m.failed:
		return MarkFailed
	case m.moved:
		return MarkMoved
	case m.first:
		return MarkNew
	}
	return NoMark
}

func (a Activity) stage() RowStage {
	switch {
	case a.Doing == Answering:
		return RowAnswering
	case a.InFlight():
		return RowAsking
	}
	return RowLined
}

type RoutingSaid struct {
	// Empty where the request stayed where its session was.
	Words status.Words
	Brief status.Words
	// "" where it moved none.
	From string
	// Nil where it moved none, the cost isn't known, or the cache would have run out anyway. It's
	// paid, so it's said exactly, with no ≈. Rewrote is set even where unpriced.
	Cost    *ledger.Picodollars
	Rewrote bool
}

func (s RoutingSaid) Said() RowWords {
	return s.costed(s.Words)
}

func (s RoutingSaid) BriefSaid() RowWords {
	return s.costed(s.Brief)
}

func (s RoutingSaid) costed(words status.Words) RowWords {
	w := rowWordsOf(words)
	if cost := s.CostSaid(); cost != "" {
		w = append(w, RowPart{Text: "  "}, RowPart{Text: cost, Kind: RowCost})
	}
	return w
}

func (s RoutingSaid) CostSaid() string {
	return rewriteSaid(s.Rewrote, s.Cost)
}

func (r routed) said(to string, first bool, made *move) RoutingSaid {
	said := routingSaid(r.tried, r.reason, status.Facts{From: r.from, To: to}, first)
	if made != nil {
		said.Cost, said.Rewrote = made.cost, made.rewrote != nil
	}
	return said
}

func (m *move) routing() RoutingSaid {
	return movedRouting(m.tried, m.reason, status.Facts{From: m.from, To: m.to}, m.cost, m.rewrote != nil)
}

func movedRouting(tried []ledger.Tried, reason string, moved status.Facts, cost *ledger.Picodollars, rewrote bool) RoutingSaid {
	said := routingSaid(tried, reason, moved, false)
	said.Cost, said.Rewrote = cost, rewrote
	return said
}

func routingSaid(tried []ledger.Tried, reason string, moved status.Facts, first bool) RoutingSaid {
	said := RoutingSaid{From: moved.From}
	switch {
	case len(tried) > 0:
		accounts := make([]status.Tried, len(tried))
		for i, t := range tried {
			accounts[i] = status.Tried(t)
		}
		said.Words, said.Brief = status.TriedWords(accounts...), status.BriefTriedWords(reason, moved, accounts...)
	case moved.From != "":
		said.Words, said.Brief = status.RoutingWords(reason, moved), status.BriefWords(reason, moved)
	case first:
		said.Words, said.Brief = newSession(), newSession()
	}
	return said
}

func newSession() status.Words {
	return status.RoutingWords(status.ReasonNew, status.Facts{})
}

func (l *ListedSession) cameBy(m *move) {
	if m == nil {
		l.broughtBy(nil, RoutingSaid{})
		return
	}
	l.broughtBy(&Move{At: m.at.UTC(), From: m.from, Reason: m.reason, Cost: m.cost}, m.routing())
}

func (l *ListedSession) broughtBy(moved *Move, routing RoutingSaid) {
	l.Mark = marking{stage: l.Activity.stage(), moved: moved != nil}.mark()
	switch {
	case moved != nil:
		l.Moved, l.Routing = moved, routing
	case slices.ContainsFunc(l.Models, func(s SessionModel) bool { return s.Account == l.Account && s.Reason == status.ReasonPinned }):
		l.Routing = RoutingSaid{Words: status.SessionWords(status.ReasonPinned, status.Facts{}), Brief: status.BriefWords(status.ReasonPinned, status.Facts{})}
	}
}

func movedOnto[M any](moves []M, model, account string, of func(*M) (model, to string)) *M {
	for i := range slices.Backward(moves) {
		if m, to := of(&moves[i]); m == model {
			if to != account {
				return nil
			}
			return &moves[i]
		}
	}
	return nil
}

// Worth is left zero, for the Log's read to price.
func lineRow(r *rowRecord, s *story) RequestRow {
	row := lineFacts(r, nil)
	row.toldBy(routedOf(r, nil), s)
	return row
}

func lineFacts(r *rowRecord, n interning) RequestRow {
	c := r.choice()
	row := RequestRow{
		Request: r.request, At: r.arrived(), Kind: r.kind, Session: n.of(r.session), Dir: n.of(r.dir), CountedSession: n.of(c.session),
		Model: n.of(c.model), Account: n.of(c.account), Status: r.status, Canceled: r.canceled, CutOff: r.cutOff, Broken: r.broken,
		Failed: c.failed, Took: millis(r.totalMS), Stop: n.of(r.stop), Attempts: r.attempts, Size: r.size, Messages: r.messages,
		Tools: r.toolDefs, Thinking: r.thinking, Agent: n.of(r.agent),
	}
	if r.firstMS != nil {
		row.First = millis(*r.firstMS)
	}
	if tokens, ok := r.spend.Tokens(); ok {
		row.Read, row.Written, row.Out, row.Input, row.Metered = tokens.CacheRead, tokens.CacheWrite, tokens.Output, tokens.Input, true
	}
	if tools := r.tools; len(tools) > 0 {
		row.Tool, row.More = n.of(tools[0]), len(tools)-1
	}
	return row
}

func (r *RequestRow) toldBy(how routed, s *story) {
	var made *move
	r.NewSession, r.Rewrote = false, false
	if s != nil {
		r.NewSession, made, r.Rewrote = s.toldOf(r.Request, r.At)
	}
	r.Routing = how.said(r.Account, r.NewSession, made)
	r.Mark = r.marking().mark()
}

func agentOf(agent string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(agent), " ")
	return name
}

func kindOf(l *ledger.Line) RowKind {
	switch {
	case l.Counted():
		return RowRequest
	case l.Kind == ledger.KindCheck:
		return RowCheck
	}
	return RowCount
}

func millis(n int64) *time.Duration {
	return new(time.Duration(n) * time.Millisecond)
}

func since(from, to time.Time) *time.Duration {
	return new(max(to.Sub(from), 0))
}

func toldRow(t Told, now time.Time) RequestRow {
	r := RequestRow{
		Request: t.Request, At: t.Sent, Kind: toldKind(t), Session: t.Session, Dir: t.Dir, CountedSession: t.countedSession(), Model: t.Model, Account: t.Account,
	}
	switch {
	case t.Lost:
		r.Stage, r.Failed = RowLost, true
	case !t.Ended.IsZero():
		end := t.ending()
		r.Stage, r.Status, r.Canceled, r.Broken, r.Took = RowEnded, end.Status, end.Canceled, end.Broken, since(t.Sent, t.Ended)
		r.Failed = end.Failed()
	default:
		a := t.doing()
		r.Stage, r.Chars, r.Took = a.stage(), a.Chars, since(t.Sent, now)
	}
	if !t.First.IsZero() && !t.Lost {
		r.First = since(t.Sent, t.First)
	}
	r.Mark = r.marking().mark()
	return r
}

func toldKind(t Told) RowKind {
	switch {
	case t.Check:
		return RowCheck
	case t.Count:
		return RowCount
	}
	return RowRequest
}

func (r RequestRow) marking() marking {
	return marking{kind: r.Kind, stage: r.Stage, failed: r.Failed, moved: r.Routing.From != "", first: r.NewSession}
}

type RowWords []RowPart

type RowPart struct {
	Text string
	Kind RowPartKind
}

type RowPartKind int

const (
	RowSaid RowPartKind = iota
	RowBetween
	RowNamed
	RowDoing
	RowCost
	RowAccount
)

func (w RowWords) String() string {
	var b strings.Builder
	for _, p := range w {
		b.WriteString(p.Text)
	}
	return b.String()
}

// lostWords say a request was lost: no line came of it, its router gone.
const lostWords = "no answer: the router went away"

func (r RequestRow) Outcome() string {
	answer := strconv.Itoa(r.Status)
	if early := r.endedEarly(); early != "" {
		return answer + " " + early
	}
	return answer
}

func (r RequestRow) endedEarly() string {
	switch {
	case r.Canceled:
		return "canceled"
	case r.CutOff:
		return "cut off"
	case r.Broken:
		return "broken off"
	}
	return ""
}

// Where the answer gave no stop reason, a request's Stopped says how it ended early (the owner's
// call).
func (r RequestRow) Stopped() RowWords {
	w, early := r.StopReason(), r.endedEarly()
	if len(w) > 0 || r.Kind != RowRequest || early == "" {
		return w
	}
	return RowWords{{Text: early}}
}

func (r RequestRow) StopReason() RowWords {
	switch {
	case r.Kind != RowRequest:
		return nil
	case r.Stage == RowAnswering && charsCounted(r.Chars):
		return RowWords{{Text: status.Answering, Kind: RowDoing}, {Text: " · " + prose.Characters(r.Chars) + " characters"}}
	case r.Stage.InFlight():
		return RowWords{r.doing()}
	case r.Stage == RowLost:
		return RowWords{{Text: lostWords}}
	}
	var w RowWords
	if r.Stop != "" {
		w = append(w, RowPart{Text: prose.Clean(r.Stop)})
	}
	if r.Tool == "" {
		return w
	}
	if w != nil {
		w = append(w, RowPart{Text: " · ", Kind: RowBetween})
	}
	return append(w, r.tools()...)
}

func charsCounted(chars int) bool {
	return prose.Characters(chars) != prose.Characters(0)
}

// Only a narrow or brief table, with no routing column, folds routing into Stopped.
func (r RequestRow) folds() bool {
	return r.Kind == RowRequest && len(r.Routing.Words) > 0
}

func (r RequestRow) Folded() RowWords {
	if r.folds() {
		return r.Routing.Said()
	}
	return r.Stopped()
}

func (r RequestRow) BriefStopped() RowWords {
	switch {
	case r.Kind != RowRequest:
		return nil
	case r.Stage.InFlight():
		return RowWords{r.doing()}
	case r.Stage == RowLost:
		return r.Stopped()
	case r.folds() && r.Routing.From != "":
		return rowWordsOf(status.FromWords(r.Routing.From))
	case r.folds():
		return rowWordsOf(r.Routing.Words)
	case r.Tool != "":
		return r.tools()
	case r.Stop != "":
		return RowWords{{Text: prose.Clean(r.Stop)}}
	}
	return r.Stopped()
}

func (r RequestRow) doing() RowPart {
	if r.Stage == RowAnswering {
		return RowPart{Text: status.Answering, Kind: RowDoing}
	}
	return RowPart{Text: status.Asking, Kind: RowDoing}
}

func (r RequestRow) tools() RowWords {
	w := RowWords{{Text: prose.Clean(r.Tool), Kind: RowNamed}}
	if r.More > 0 {
		w = append(w, RowPart{Text: " +" + strconv.Itoa(r.More)})
	}
	return w
}

func rowWordsOf(w status.Words) RowWords {
	said := make(RowWords, len(w))
	for i, p := range w {
		said[i] = RowPart{Text: p.Text}
		if p.Kind == status.PartAccount {
			said[i].Kind = RowAccount
		}
	}
	return said
}
