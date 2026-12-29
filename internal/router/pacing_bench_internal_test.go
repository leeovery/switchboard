package router

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

// Each benchmark's day is 2,500 requests an hour, by 40 subagents of 5 sessions.
const paceAnHour = 2500

func benchedLine(i int, at time.Time) ledger.Line {
	return ledger.Line{
		At: at, TotalMS: 20_000, FirstMS: new(int64(900)), Kind: ledger.KindMessage, Request: fmt.Sprintf("%016x", i), Session: fmt.Sprintf("0b5c6f2e-7d41-4a3b-9c8e-00000000000%d", i%5), Name: "API build", Model: opus,
		Dir: "~/Code/api-build", Project: "~/Code/api-build", Account: "work", Reason: reasonSticky, Status: 200, Attempts: 1, Agent: testAgent,
		AgentID: fmt.Sprintf("a%015d", i%40), Shape: ledger.Shape{Bytes: 480_000, Tools: 40, Messages: 210},
		Usage: json.RawMessage(`{"input_tokens":3,"cache_creation_input_tokens":2400,"cache_read_input_tokens":180000,"cache_creation":{"ephemeral_5m_input_tokens":2400,"ephemeral_1h_input_tokens":0},"output_tokens":900,"service_tier":"standard","inference_geo":"global"}`),
	}
}

// Its week rises a hundredth every quarter of an hour.
func benchedRouter(b *testing.B) (*Router, *testClock) {
	b.Helper()
	clock := &testClock{now: start}
	r := newTestRouterOf(b, testConfig(clock.read, &stubProber{}, testTokens.Read))
	for i, id := range []string{"work", "personal", "side"} {
		week := quota.Window{Key: "7d", Utilization: 0.3, ResetsAt: start.Add(time.Duration(2+2*i) * 24 * time.Hour)}
		r.state.record(id, []quota.Window{week}, r.state.mark())
	}
	for i := range 24 * paceAnHour {
		at := start.Add(time.Duration(i-24*paceAnHour) * time.Hour / paceAnHour)
		line := benchedLine(i, at.Add(-20*time.Second))
		r.pacing.ended(&line)
		if i%(paceAnHour/4) == 0 {
			r.state.paces.rose("", 0.01, at)
		}
		if i%(paceAnHour/60) == 0 {
			r.state.paces.judge("", steady{rate: 0.01}, at)
		}
	}
	return r, clock
}

func BenchmarkTheNoteOfARequestsWorth(b *testing.B) {
	r, _ := benchedRouter(b)
	line := benchedLine(0, start)
	b.ReportAllocs()
	for b.Loop() {
		r.pacing.ended(&line)
	}
}

func BenchmarkAMinutesJudgement(b *testing.B) {
	r, _ := benchedRouter(b)
	b.ReportAllocs()
	for b.Loop() {
		r.pacing.judge()
	}
	if r.state.paces.lastPlayed("").rate <= 0 {
		b.Fatal("the pool wasn't played")
	}
}

func BenchmarkAMinutesJudgementOfAnIdlePool(b *testing.B) {
	r, clock := benchedRouter(b)
	clock.now = start.Add(2 * time.Hour)
	b.ReportAllocs()
	for b.Loop() {
		r.pacing.judge()
	}
}

// The day's requests are filed, and ten hundredths of the week came in its last
// two and a half hours.
func BenchmarkTakingUpWhatAPoolUsed(b *testing.B) {
	dir := b.TempDir()
	day := time.Date(2026, 9, 28, 23, 59, 0, 0, time.Local)
	f, err := os.Create(filepath.Join(dir, "requests-"+day.Format(time.DateOnly)+".jsonl"))
	if err != nil {
		b.Fatal(err)
	}
	filed := json.NewEncoder(f)
	for i := range 23 * paceAnHour {
		line := benchedLine(i, day.Add(time.Duration(i-23*paceAnHour)*time.Hour/paceAnHour))
		if err := filed.Encode(&line); err != nil {
			b.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		b.Fatal(err)
	}
	clock := &testClock{now: day}
	r := newTestRouterOf(b, testConfig(clock.read, &stubProber{}, testTokens.Read))
	r.ledger.open(dir, ledger.HistoryIn(r.history.files))
	for i := range 11 {
		r.state.paces.rose("", 0.01, day.Add(-time.Duration(15*i)*time.Minute))
	}
	b.ReportAllocs()
	for b.Loop() {
		r.pacing.takeUp(b.Context())
	}
}
