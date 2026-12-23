package ledger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/logs"
)

func TestReadingDaysAheadReadsNoMoreThanItsWindowAheadOfTheDayHandedOn(t *testing.T) {
	const ahead = 3
	var dates []string
	for day := range 12 {
		dates = append(dates, fmt.Sprintf("2026-10-%02d", day+1))
	}
	var begun atomic.Int32
	// It holds every day's, so no read waits on the first.
	beside := make(chan string, len(dates))
	read := func(date string) []Line {
		begun.Add(1)
		if date != dates[0] {
			beside <- date
			return []Line{{Request: date}}
		}
		deadline := time.After(10 * time.Second)
		for range ahead - 1 {
			select {
			case <-beside:
			case <-deadline:
				t.Error("the first day's read waits on the rest of its window's, want them read beside it")
				return []Line{{Request: date}}
			}
		}
		// It gives any read begun past the window time to show.
		time.Sleep(20 * time.Millisecond)
		return []Line{{Request: date}}
	}
	var taken []string
	readAhead(dates, ahead, read, func(date string, lines []Line) {
		if n, most := int(begun.Load()), len(taken)+1+ahead; n > most {
			t.Errorf("as %s is handed on, %d days' reads are begun, want %d at most: those handed on, it, and %d ahead", date, n, most, ahead)
		}
		if len(lines) != 1 || lines[0].Request != date {
			t.Errorf("%s is handed on with %+v, want its own lines", date, lines)
		}
		taken = append(taken, date)
	})
	if !slices.Equal(taken, dates) {
		t.Errorf("the days are handed on as %q, want them in the order given, %q", taken, dates)
	}
}

func TestASessionsLinesAloneAreHeldWithTheirJSON(t *testing.T) {
	tests := []struct {
		name, line string
		// held is whether it's read whole, with its JSON.
		read, held bool
	}{
		{name: "the session's", line: `{"at":"2026-10-05T09:00:00Z","request":"1","kind":"message","session":"one","reason":"sticky"}`, read: true, held: true},
		{name: "another session's", line: `{"at":"2026-10-05T09:00:00Z","request":"2","kind":"message","session":"two","reason":"sticky"}`, read: true},
		{name: "one of no session", line: `{"at":"2026-10-05T09:00:00Z","request":"3","kind":"count","reason":"sticky"}`, read: true},
		{name: "one cut short", line: `{"at":"2026-10-05T09:00:00Z","requ`},
	}
	decode := sessionHeldIn("one")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, read := decode([]byte(tt.line))
			if read != tt.read || (h.JSON != nil) != tt.held || tt.held && string(h.JSON) != tt.line {
				t.Errorf("read %v, its JSON %q; want read %v, its JSON held %v", read, h.JSON, tt.read, tt.held)
			}
			want, _ := lineIn([]byte(tt.line))
			if !tt.held {
				want = Line{}
			}
			if !reflect.DeepEqual(h.Line, want) {
				t.Errorf("gave %+v, want %+v", h.Line, want)
			}
		})
	}
}

func TestALineReadBackIsReadAsAForwardReadReadsItAndPeekedAtForItsEnd(t *testing.T) {
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name, line string
		// end is set only if timed.
		timed bool
		end   time.Time
	}{
		{name: "the session's", line: `{"at":"2026-10-05T09:00:00Z","request":"1","kind":"message","session":"one","reason":"sticky","total_ms":1500}`,
			timed: true, end: at.Add(1500 * time.Millisecond)},
		{name: "another session's", line: `{"at":"2026-10-05T09:00:00Z","request":"2","kind":"message","session":"two","reason":"sticky","total_ms":2000}`,
			timed: true, end: at.Add(2 * time.Second)},
		{name: "one of no session, taking no time", line: `{"at":"2026-10-05T09:00:00Z","request":"3","kind":"count","reason":"sticky"}`, timed: true, end: at},
		{name: "another session's, its time taken below none", line: `{"at":"2026-10-05T09:00:00Z","request":"4","kind":"message","session":"two","total_ms":-60000}`,
			timed: true, end: at},
		{name: "another session's whose arrival won't read", line: `{"at":"soon","request":"5","kind":"message","session":"two","reason":"sticky"}`},
		{name: "another session's whose time taken won't read", line: `{"at":"2026-10-05T09:00:00Z","request":"6","kind":"message","session":"two","total_ms":"long"}`},
		{name: "another session's whose status won't read", line: `{"at":"2026-10-05T09:00:00Z","request":"7","kind":"message","session":"two","status":"ok"}`,
			timed: true, end: at},
		{name: "the session's whose arrival won't read", line: `{"at":"soon","request":"8","kind":"message","session":"one","reason":"sticky"}`},
		{name: "the session's whose status won't read", line: `{"at":"2026-10-05T09:00:00Z","request":"9","kind":"message","session":"one","status":"ok"}`},
		{name: "one cut short", line: `{"at":"2026-10-05T09:00:00Z","requ`},
		{name: "one whose session isn't one", line: `{"at":"2026-10-05T09:00:00Z","request":"10","kind":"message","session":2}`},
	}
	peek, forward := sessionPeekedIn("one"), sessionHeldIn("one")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, read := peek([]byte(tt.line))
			want, wantRead := forward([]byte(tt.line))
			if read != wantRead || !reflect.DeepEqual(got.Held, want) {
				t.Errorf("read %v, giving %+v; want read %v, giving %+v, as a forward read reads it", read, got.Held, wantRead, want)
			}
			if read && (got.timed != tt.timed || !got.end.Equal(tt.end)) {
				t.Errorf("its end told %v, %v; want told %v, %v", got.timed, got.end, tt.timed, tt.end)
			}
		})
	}
}

func TestALineOfASessionNotKeptIsReadForItsSessionAlone(t *testing.T) {
	tests := []struct {
		name, line string
		// whole is whether the line is read whole, not for its session alone.
		read, whole bool
	}{
		{name: "a kept session's", line: `{"at":"2026-10-05T09:00:00Z","request":"1","kind":"message","session":"one","reason":"sticky"}`, read: true, whole: true},
		{name: "another session's", line: `{"at":"2026-10-05T09:00:00Z","request":"2","kind":"message","session":"two","reason":"sticky"}`, read: true},
		{name: "one of no session", line: `{"at":"2026-10-05T09:00:00Z","request":"3","kind":"count","reason":"sticky"}`, read: true},
		{name: "another session's, cut short", line: `{"at":"2026-10-05T09:00:00Z","request":"4","kind":"message","session":"two","rea`},
		{name: "one whose session isn't one", line: `{"at":"2026-10-05T09:00:00Z","request":"5","kind":"message","session":2}`},
	}
	decode := keptLineIn(map[string]bool{"one": true})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, read := decode([]byte(tt.line))
			want, _ := lineIn([]byte(tt.line))
			if !tt.whole {
				want = Line{}
			}
			if read != tt.read || !reflect.DeepEqual(got, want) {
				t.Errorf("read %v, giving %+v; want read %v, giving %+v", read, got, tt.read, want)
			}
		})
	}
}

func TestAWholeReadOfTodayReadsAgainAsFarAsTheFilesWereRead(t *testing.T) {
	state := t.TempDir()
	dir := Dir(state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.Local)
	write := func(request string, minute int) {
		data, err := json.Marshal(Line{At: now.Add(time.Duration(minute-60) * time.Minute), Request: request, Kind: KindMessage})
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(filepath.Join(dir, "requests-2026-10-05.jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		if _, err := file.Write(append(data, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFollower(state, func() time.Time { return now }, Caps{}, statesVersion, logs.For("cli"))
	write("1", 1)
	_, first, _ := f.Today(Mark{})
	write("2", 2)
	f.Today(first)
	write("3", 3)
	f.today.read(f.days, now)
	write("4", 4)

	whole, afresh := f.today.since(f.days, Mark{})
	slices.SortFunc(whole, byArrival)
	requests := make([]string, len(whole))
	for i, line := range whole {
		requests[i] = line.Request
	}
	if want := []string{"1", "2", "3"}; !slices.Equal(requests, want) || !afresh {
		t.Errorf("the whole read gave %q, afresh %v; want %q, afresh, as far as the file was read", requests, afresh, want)
	}
	gained, _, afresh := f.Today(f.today.mark())
	if len(gained) != 1 || gained[0].Request != "4" || afresh {
		t.Errorf("the read after it gave %+v, afresh %v; want the line the file gained since it was read, once, not afresh", gained, afresh)
	}
}
