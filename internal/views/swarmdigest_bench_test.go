package views

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

// swarmLines are the lines of a day of a great many short sessions, as a
// swarm of agents makes: two requests each, turn about on four accounts,
// their answers reading the account's windows as they fill.
func swarmLines(start time.Time, sessions int) []ledger.Line {
	first, status := int64(900), 200
	lines := make([]ledger.Line, 0, 2*sessions)
	every := 20 * time.Hour / time.Duration(2*sessions)
	week := start.AddDate(0, 0, 4)
	for i := range 2 * sessions {
		at := start.Add(time.Hour + time.Duration(i)*every).Truncate(time.Millisecond)
		reset := at.Truncate(5 * time.Hour).Add(5 * time.Hour)
		through := 1 - float64(reset.Sub(at))/float64(5*time.Hour)
		session := fmt.Sprintf("%08x-1111-4222-8333-%012x", i%sessions, i%sessions)
		lines = append(lines, ledger.Line{
			At: at, Request: fmt.Sprintf("request-%d", i), Kind: ledger.KindMessage, Session: session, Dir: "/work/swarm", Project: "swarm",
			Model: "claude-opus-5-6", Account: fmt.Sprintf("account-%d", i%4), Reason: "most room", Status: status, Attempts: 1, FirstMS: &first, TotalMS: 9000,
			Usage: json.RawMessage(`{"input_tokens":300,"output_tokens":400,"cache_read_input_tokens":12000,"cache_creation_input_tokens":900}`),
			Limits: map[string]string{
				"5h-utilization": fmt.Sprintf("%.2f", through), "5h-reset": fmt.Sprint(reset.Unix()), "5h-status": "allowed",
				"7d-utilization": fmt.Sprintf("%.2f", float64(i)/float64(4*sessions)), "7d-reset": fmt.Sprint(week.Unix()), "7d-status": "allowed",
			},
		})
	}
	return lines
}

// BenchmarkDigestingASwarmsDay times the digest and the head of a finished
// day of a great many short sessions. Twice the sessions take near four times
// as long: each one's page shares out its points over the day's every answer.
func BenchmarkDigestingASwarmsDay(b *testing.B) {
	for _, sessions := range []int{1000, 2000, 4000} {
		b.Run(fmt.Sprintf("%d sessions", sessions), func(b *testing.B) {
			state, logger := b.TempDir(), slog.New(slog.DiscardHandler)
			dir, history := ledger.Dir(state), readings.Dir(state)
			start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
			now := start.AddDate(0, 0, 1).Add(10 * time.Hour)
			for _, d := range []string{dir, history} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					b.Fatal(err)
				}
			}
			date := dayfile.DateOf(start)
			var data []byte
			for _, l := range swarmLines(start, sessions) {
				line, err := json.Marshal(l)
				if err != nil {
					b.Fatal(err)
				}
				data = append(append(data, line...), '\n')
			}
			if err := os.WriteFile(filepath.Join(dir, "requests-"+date+".jsonl"), data, 0o600); err != nil {
				b.Fatal(err)
			}
			l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return now }, ledger.HistoryIn(readings.Files(history, logger)), ledger.Caps{}, logger, ledger.Digesting(Digests{}))
			for l.SummariseSome(now) {
			}
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				built, _ := filepath.Glob(filepath.Join(dir, "*-"+date+"*.gz"))
				for _, path := range built {
					if err := os.Remove(path); err != nil {
						b.Fatal(err)
					}
				}
				b.StartTimer()
				l.DigestEnded(b.Context(), now)
			}
		})
	}
}
