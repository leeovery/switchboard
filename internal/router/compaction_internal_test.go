package router

import (
	"cmp"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

var sideSooner = start.Add(24 * time.Hour)

// At 0.6% an hour from 50.2%, side's week is 64.6% used at its reset, a day
// away.
var compactedToSide = status.Compacted("side", 0.354)

func TestTheFirstRequestAfterACompactionMovesItsSessionWhereAChoiceAfreshWouldSendIt(t *testing.T) {
	later := start.Add(6 * 24 * time.Hour)
	tests := []struct {
		name    string
		headers map[string]string
		// Opus if "".
		model string
		pin   string
		// sideFresh has side's week first read as the request comes, too lately
		// for its rate to be known.
		sideResets time.Time
		sideFresh  bool
		// 0.9 if 0.
		workUsed float64
		// wantStays is nil if no line is logged.
		wantOn, wantReason string
		wantStays          []string
	}{
		{
			name:       "after its compaction, another account's week resetting sooner with room at risk: moves",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			sideResets: sideSooner,
			wantOn:     "side", wantReason: compactedToSide,
		},
		{
			name:       "after a compaction by hand, the same",
			headers:    afterCompaction(ledger.ClassMain, "manual"),
			sideResets: sideSooner,
			wantOn:     "side", wantReason: compactedToSide,
		},
		{
			name:       "after its compaction, the account chosen's week resetting later: stays, saying why",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			sideResets: later,
			wantOn:     "work", wantReason: reasonSticky,
			wantStays: []string{"level=DEBUG", `msg="stays after compaction"`, "session=one", "model=" + opus, "account=work", `why="resets later"`, "chosen=side"},
		},
		{
			name:       "after its compaction, the account chosen's week read too lately for its rate to be known: stays, saying why",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			sideResets: sideSooner,
			sideFresh:  true,
			wantOn:     "work", wantReason: reasonSticky,
			wantStays: []string{"level=DEBUG", `msg="stays after compaction"`, "account=work", "why=unknown", "chosen=side"},
		},
		{
			name:       "after its compaction, its own account chosen: stays, saying why",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			sideResets: later,
			workUsed:   0.3,
			wantOn:     "work", wantReason: reasonSticky,
			wantStays: []string{"level=DEBUG", `msg="stays after compaction"`, "account=work", `why="same account"`, "chosen=work"},
		},
		{
			name:       "after a subagent's compaction, of the same model, the main conversation's cache whole: not judged",
			headers:    afterCompaction("subagent", "auto"),
			sideResets: sideSooner,
			wantOn:     "work", wantReason: reasonSticky,
		},
		{
			name:       "after a compaction of a conversation it doesn't say is the main one: not judged",
			headers:    map[string]string{claude.CompactedHeader: "auto"},
			sideResets: sideSooner,
			wantOn:     "work", wantReason: reasonSticky,
		},
		{
			name:       "no compaction: not judged",
			sideResets: sideSooner,
			wantOn:     "work", wantReason: reasonSticky,
		},
		{
			name:       "the compaction itself: not judged",
			headers:    map[string]string{claude.CompactionHeader: "auto"},
			sideResets: sideSooner,
			wantOn:     "work", wantReason: reasonSticky,
		},
		{
			name:       "after its compaction, on a model whose thinking is bound to its account: moves alike",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			model:      sonnet,
			sideResets: sideSooner,
			wantOn:     "side", wantReason: compactedToSide,
		},
		{
			name:       "after its compaction, held by its own pin: not judged",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			pin:        "work",
			sideResets: sideSooner,
			wantOn:     "work", wantReason: reasonPinned,
		},
		{
			name:       "after its compaction, kept where it went when its own pin yielded: not judged",
			headers:    afterCompaction(ledger.ClassMain, "auto"),
			pin:        "side",
			sideResets: sideSooner,
			wantOn:     "work", wantReason: reasonSticky,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			clock := &testClock{}
			prober := &stubProber{}
			r := newTestRouter(t, clock.read, prober)
			readRising(r, clock, cmp.Or(tt.workUsed, 0.9), tt.sideResets, tt.sideFresh)
			model := cmp.Or(tt.model, opus)
			k := key{session: "one", model: model}
			assign(r.sessions, k, tt.pin, decision{account: "work", reason: reasonNew}, start.Add(-5*time.Minute))
			upstream := scripted(served, served)
			r.proxy.transport = upstream
			headers := map[string]string{}
			maps.Copy(headers, tt.headers)
			if tt.pin != "" {
				headers[PinHeader] = tt.pin
			}

			routeWith(t, r, model, headers)

			if sent := upstream.sent(); !slices.Equal(sent, []string{tt.wantOn}) {
				t.Errorf("the request went out on %q, want %s alone", sent, tt.wantOn)
			}
			if routed := []string{"msg=routed", "account=" + tt.wantOn, "reason=" + logged(tt.wantReason)}; !log.Has(routed...) {
				t.Errorf("log reads\n%s\nwant a line with %q", log, routed)
			}
			if a := r.sessions.lookup(k).current; a.Account != tt.wantOn {
				t.Errorf("the session is on %s, want %s", a.Account, tt.wantOn)
			}
			if probes := prober.counts(); len(probes) > 0 {
				t.Errorf("probes = %v, want none: every account was read as the request came", probes)
			}
			var wantMoves []eventMove
			if tt.wantOn != "work" {
				wantMoves = []eventMove{{from: "work", to: tt.wantOn, reason: tt.wantReason}}
				moved := []string{"level=INFO", "msg=moved", "session=one", "from=work", "to=" + tt.wantOn, "reason=" + logged(tt.wantReason)}
				if !log.Has(moved...) {
					t.Errorf("log reads\n%s\nwant a line with %q", log, moved)
				}
			}
			if moves := movesOf(r); !slices.Equal(moves, wantMoves) {
				t.Errorf("moves = %+v, want %+v", moves, wantMoves)
			}
			judged := slices.DeleteFunc(log.Lines(), func(line string) bool { return !strings.Contains(line, "after compaction") })
			switch {
			case tt.wantStays == nil && len(judged) > 0:
				t.Errorf("log reads\n%s\nwant no line of a judgement: a move is the routed line's and its own to tell", log)
			case tt.wantStays != nil && (len(judged) != 1 || !log.Has(tt.wantStays...)):
				t.Errorf("log reads\n%s\nwant one line of a judgement, with %q", log, tt.wantStays)
			}
		})
	}
}

func TestACompactionsMoveThatHitsALimitIsReplayedAsAnyRequestIsAndNotJudgedAgain(t *testing.T) {
	log := logstest.Capture(t)
	clock := &testClock{}
	r := newTestRouter(t, clock.read, &stubProber{})
	readRising(r, clock, 0.9, sideSooner, false)
	k := key{session: "one", model: opus}
	assign(r.sessions, k, "", decision{account: "work", reason: reasonNew}, start.Add(-5*time.Minute))
	upstream := scripted(served, limitHit)
	r.proxy.transport = upstream

	routeWith(t, r, opus, afterCompaction(ledger.ClassMain, "auto"))

	if sent := upstream.sent(); !slices.Equal(sent, []string{"side", "work"}) {
		t.Errorf("the request went out on %q, want side then work", sent)
	}
	offSide := status.ReasonMovedOff + "side " + status.WhyLimit
	if routed := []string{"msg=routed", "account=work", "reason=" + logged(offSide), "attempts=2"}; !log.Has(routed...) {
		t.Errorf("log reads\n%s\nwant a line with %q", log, routed)
	}
	if a := r.sessions.lookup(k).current; a.Account != "work" || a.Reason != offSide {
		t.Errorf("the session is on %s for %q, want work for %q", a.Account, a.Reason, offSide)
	}
	want := []eventMove{{from: "work", to: "side", reason: compactedToSide}, {from: "side", to: "work", reason: offSide}}
	if moves := movesOf(r); !slices.Equal(moves, want) {
		t.Errorf("moves = %+v, want %+v", moves, want)
	}
	if log.Has("after compaction") {
		t.Errorf("log reads\n%s\nwant no line of a judgement: the replay is moved off side, and the move there was the routed line's to tell", log)
	}
}

func TestARequestThatMovedItsSessionAtItsCompactionAndWentUnansweredPutsItBack(t *testing.T) {
	log := logstest.Capture(t)
	clock := &testClock{}
	r := newTestRouter(t, clock.read, &stubProber{})
	readRising(r, clock, 0.9, sideSooner, false)
	k := key{session: "one", model: opus}
	assign(r.sessions, k, "", decision{account: "work", reason: reasonNew}, start.Add(-5*time.Minute))
	req := Request{ID: "b2c3d4e5", Session: "one", Model: opus, Compacted: true, Client: "work"}
	if got := choose(t.Context(), r, req); got.Account != "side" || got.Reason != compactedToSide || got.From != "work" {
		t.Fatalf("Choose() = %+v, want the session moved from work to side, as %q", got, compactedToSide)
	}

	if back, ok := r.proxy.chooser.Forget(req); back != "work" || !ok {
		t.Fatalf("Forget() = %q, %v, want work, true", back, ok)
	}
	if a := r.sessions.lookup(k).current; a.Account != "work" || a.Reason != reasonNew {
		t.Errorf("the session is on %s for %q, want work for %q, as it was before its request", a.Account, a.Reason, reasonNew)
	}
	if back := []string{"level=INFO", `msg="session back where it was before its request"`, "session=one", "account=work"}; !log.Has(back...) {
		t.Errorf("log reads\n%s\nwant a line with %q", log, back)
	}
}

func TestACompactionsMoveIsJudgedAgainOnTheReadingsOfTheProbesItWaitsOn(t *testing.T) {
	// Both weeks are 20 minutes stale. Side's rises 0.3% an hour over 40
	// minutes, so it's 57.3% used at its reset.
	stale := status.Compacted("side", 0.427)
	tests := []struct {
		name      string
		sideRead  float64
		want      Choice
		wantMove  []eventMove
		wantLines [][]string
	}{
		{
			// 67.5% an hour, so side runs out before its reset.
			name:     "side read used faster since, nothing of it at risk: stays",
			sideRead: 0.95,
			want:     Choice{Account: "work", Reason: reasonSticky},
			wantLines: [][]string{
				{"level=DEBUG", `msg="decision overturned"`, "account=work", "account_before=side", "reason=sticky", "reason_before=" + logged(stale)},
				{"level=DEBUG", `msg="stays after compaction"`, "account=work", `why="not at risk"`, "chosen=side", "left=0.0%"},
			},
		},
		{
			// 1.5% an hour, so 86.5% used at its reset.
			name:     "side read a little more used, its room still at risk: moves, saying what the probe read",
			sideRead: 0.51,
			want:     Choice{Account: "side", Reason: status.Compacted("side", 0.135), From: "work"},
			wantMove: []eventMove{{from: "work", to: "side", reason: status.Compacted("side", 0.135)}},
			wantLines: [][]string{
				{"level=DEBUG", `msg="decision overturned"`, "reason=" + logged(status.Compacted("side", 0.135)), "reason_before=" + logged(stale)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			clock := &testClock{}
			prober := &stubProber{readings: map[string]quota.Probe{
				workToken: probed(nil, risingSession, quota.Window{Key: "7d", Label: "Week", Utilization: 0.9, ResetsAt: start.Add(5 * 24 * time.Hour)}),
				sideToken: probed(nil, risingSession, quota.Window{Key: "7d", Label: "Week", Utilization: tt.sideRead, ResetsAt: sideSooner}),
			}}
			r := newTestRouter(t, clock.read, prober)
			readRising(r, clock, 0.9, sideSooner, false)
			clock.now = start.Add(20 * time.Minute)
			k := key{session: "one", model: opus}
			assign(r.sessions, k, "", decision{account: "work", reason: reasonNew}, start)

			got := choose(t.Context(), r, Request{ID: "c3d4e5f6", Session: "one", Model: opus, Compacted: true, Client: "work"})

			if got != tt.want {
				t.Errorf("Choose() = %+v, want %+v", got, tt.want)
			}
			if probes := prober.counts(); probes[workToken] != 1 || probes[sideToken] != 1 {
				t.Errorf("probes = %v, want work and side probed once each", probes)
			}
			wantReason := tt.want.Reason
			if tt.wantMove == nil {
				wantReason = reasonNew
			}
			if a := r.sessions.lookup(k).current; a.Account != tt.want.Account || a.Reason != wantReason {
				t.Errorf("the session is on %s for %q, want %s for %q", a.Account, a.Reason, tt.want.Account, wantReason)
			}
			if moves := movesOf(r); !slices.Equal(moves, tt.wantMove) {
				t.Errorf("moves = %+v, want %+v", moves, tt.wantMove)
			}
			for _, line := range tt.wantLines {
				if !log.Has(line...) {
					t.Errorf("log reads\n%s\nwant a line with %q", log, line)
				}
			}
		})
	}
}

func TestNoteCompactionSaysWhyASessionStays(t *testing.T) {
	unread := situation{
		req: Request{Session: "0b5c6f2e", Model: opus, Client: "work", Compacted: true}, now: start,
		current: *on("work", 5*time.Minute), assigned: true, accounts: known(nil, nil),
	}
	tests := []struct {
		name string
		move score.Move
		// Nil if nothing is logged.
		want []string
	}{
		{
			name: "not at risk: the share the account chosen would leave",
			move: score.Move{Verdict: score.StaysNotAtRisk, To: "side", Left: 0.015},
			want: []string{"level=DEBUG", `msg="stays after compaction"`, "session=0b5c6f2e", "account=work", `why="not at risk"`, "chosen=side", "left=1.5%"},
		},
		{
			name: "resetting later: no share",
			move: score.Move{Verdict: score.StaysResetsLater, To: "side", Left: 0.5},
			want: []string{"level=DEBUG", `msg="stays after compaction"`, "account=work", `why="resets later"`, "chosen=side"},
		},
		{
			name: "no account chosen, nothing read of any: unknown, none chosen",
			move: decide(unread).move,
			want: []string{"level=DEBUG", `msg="stays after compaction"`, "account=work", "why=unknown", `chosen=""`},
		},
		{
			name: "a move: nothing, as its routing says it",
			move: score.Move{Verdict: score.Moves, To: "side", Left: 0.3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			d := decision{account: "work", reason: reasonSticky, sticky: true, compacted: true, move: tt.move}

			noteCompaction(Request{ID: someRequest, Session: "0b5c6f2e", Model: opus}, d)

			judged := slices.DeleteFunc(log.Lines(), func(line string) bool { return !strings.Contains(line, "after compaction") })
			switch {
			case tt.want == nil && len(judged) > 0:
				t.Errorf("log reads\n%s\nwant no line of a judgement", log)
			case tt.want != nil && (len(judged) != 1 || !log.Has(tt.want...)):
				t.Errorf("log reads\n%s\nwant one line of a judgement, with %q", log, tt.want)
			case tt.move.Verdict != score.StaysNotAtRisk && log.Has("left="):
				t.Errorf("log reads\n%s\nwant no share left, the verdict not judging by it", log)
			}
		})
	}
}

var risingSession = quota.Window{Key: "5h", Label: "Session", Utilization: 0.1, ResetsAt: start.Add(3 * time.Hour)}

// Side's week rises from 50% to 50.2% over the 20 minutes before start, 0.6% an
// hour. The clock is left at start.
func readRising(r *Router, clock *testClock, workUsed float64, sideResets time.Time, sideFresh bool) {
	workWeek := quota.Window{Key: "7d", Label: "Week", Utilization: workUsed, ResetsAt: start.Add(5 * 24 * time.Hour)}
	for i, u := range []float64{0.5, 0.502} {
		clock.now = start.Add(time.Duration(i-1) * 20 * time.Minute)
		r.state.record("work", []quota.Window{risingSession, workWeek}, r.state.mark())
		if i == 0 && sideFresh {
			continue
		}
		sideWeek := quota.Window{Key: "7d", Label: "Week", Utilization: u, ResetsAt: sideResets}
		r.state.record("side", []quota.Window{risingSession, sideWeek}, r.state.mark())
	}
}

type eventMove struct {
	from, to, reason string
}

func movesOf(r *Router) []eventMove {
	var moves []eventMove
	for _, e := range r.recent.events() {
		if e.Kind == status.EventMoved && e.Session == "one" {
			moves = append(moves, eventMove{from: e.From, to: e.To, reason: e.Reason})
		}
	}
	slices.Reverse(moves)
	return moves
}

func logged(value string) string {
	if strings.Contains(value, " ") {
		return strconv.Quote(value)
	}
	return value
}

// by is what started the compaction.
func afterCompaction(class, by string) map[string]string {
	return map[string]string{claude.ClassHeader: class, claude.CompactedHeader: by}
}

func routeWith(t *testing.T, r *Router, model string, headers map[string]string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"`+model+`","max_tokens":1}`))
	req.Header.Set("Authorization", "Bearer "+workToken)
	req.Header.Set(claude.SessionHeader, "one")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	r.Proxy().ServeHTTP(httptest.NewRecorder(), req)
}
