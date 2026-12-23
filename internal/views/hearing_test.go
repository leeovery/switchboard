package views_test

import (
	"fmt"
	"maps"
	"runtime"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func anHoursStream(sessions, requests int) ([]status.Session, views.Stream) {
	var listed []status.Session
	s := views.Stream{Live: true, Requests: make(map[string]views.Told)}
	for i := range sessions {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", i)
		listed = append(listed, status.Session{ID: id, Assignments: []status.Assignment{seatOn(opus, "opus", "work", status.ReasonNew, time.Hour, 0, "")}})
		for k := range requests {
			sent := now.Add(-time.Duration(k) * 6 * time.Second)
			r := fmt.Sprintf("r%d-%d", i, k)
			s.Requests[r] = views.Told{
				Request: r, Session: id, Model: opus, Account: "work", Class: "main",
				Sent: sent, First: sent.Add(time.Second), Ended: sent.Add(3 * time.Second), Heard: sent.Add(3 * time.Second),
			}
		}
	}
	return listed, s.HeardBy(new(views.Hearing))
}

func BenchmarkRunningOfAnHoursStream(b *testing.B) {
	sessions, s := anHoursStream(10, 600)
	m := runningDoc().At(now, claude.Policy())
	b.ReportAllocs()
	for b.Loop() {
		views.RunningOf(m, views.ListLive{Running: sessions, Stream: s}, views.HeldSessions{})
	}
}

func TestAFrameOfAnHoursStreamCostsWhatOneOfAMinutesDoes(t *testing.T) {
	m := runningDoc().At(now, claude.Policy())
	frame := func(requests int) (allocs float64, bytes uint64) {
		sessions, s := anHoursStream(10, requests)
		drawn := func() { views.RunningOf(m, views.ListLive{Running: sessions, Stream: s}, views.HeldSessions{}) }
		return testing.AllocsPerRun(20, drawn), bytesPerRun(20, drawn)
	}
	hour, hourBytes := frame(600)
	minute, minuteBytes := frame(1)
	if hour > minute || hourBytes > minuteBytes+minuteBytes/10 {
		t.Errorf("a frame of an hour's stream allocates %.0f times, %d bytes; one of a request each %.0f, %d: the stream is heard again at each frame",
			hour, hourBytes, minute, minuteBytes)
	}
}

func bytesPerRun(runs int, f func()) uint64 {
	f()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		f()
	}
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) / uint64(runs)
}

func TestAStreamHeardOnceIsHeardAgainAsWhatItToldChanges(t *testing.T) {
	sessions := []status.Session{{ID: asking, Assignments: []status.Assignment{seatOn(opus, "opus", "side", status.ReasonNew, 30*time.Minute, time.Minute, "")}}}
	m := runningDoc().At(now, claude.Policy())
	doing := func(s views.Stream) views.Doing {
		rows := views.RunningOf(m, views.ListLive{Running: sessions, Stream: s}, views.HeldSessions{})
		if len(rows) != 1 {
			t.Fatalf("RunningOf gave %d rows, want 1", len(rows))
		}
		return rows[0].Activity.Doing
	}
	sent := views.Told{Request: "r1", Session: asking, Model: opus, Account: "side", Class: "main", Sent: now.Add(-time.Second), Heard: now.Add(-time.Second)}
	h := new(views.Hearing)
	s := views.Stream{Live: true, Requests: map[string]views.Told{"r1": sent}}.HeardBy(h)
	if got := doing(s); got != views.Asking {
		t.Fatalf("heard first, it's doing %d, want asking", got)
	}
	ended := sent
	ended.Ended, ended.Heard = now, now
	// Changed in place, which no real Stream does, to show the held hearing stands.
	s.Requests["r1"] = ended
	if got := doing(s); got != views.Asking {
		t.Errorf("its map changed where it lies, it's doing %d, want asking still, as heard the once", got)
	}
	s.Requests = maps.Clone(s.Requests)
	if got := doing(s); got != views.Idle {
		t.Errorf("another map, its request ended, it's doing %d, want idle, heard again", got)
	}
	s.Requests["r1"], s.Live = sent, false
	if got := doing(s); got != views.Idle {
		t.Errorf("no longer live, it's doing %d, want idle, heard again, nothing known in flight", got)
	}
	if got := doing(views.Stream{Live: true, Requests: s.Requests}.HeardBy(h)); got != views.Asking {
		t.Errorf("live again, given the same Hearing, it's doing %d, want asking, heard again", got)
	}
}
