package ledger_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
)

// A Monday.
const date = "2026-10-05"

const (
	opus  = "claude-opus-5-5"
	haiku = "claude-haiku-4-5"
)

func on(days, hour, minute int) time.Time {
	return time.Date(2026, 10, 5+days, hour, minute, 0, 0, time.Local)
}

// An hour after the day ended, as the router does it.
var dayDone = on(1, 1, 0)

// No account keeps a reserve.
var caps = ledger.Caps{Shared: []string{"5h", "7d"}}

type heldReadings []readings.Reading

func (h heldReadings) of(from, to time.Time) iter.Seq[readings.Reading] {
	return func(yield func(readings.Reading) bool) {
		for _, r := range h {
			if !r.At.Before(from) && r.At.Before(to) && !yield(r) {
				return
			}
		}
	}
}

func (h heldReadings) Between(from, to time.Time, _ *dayfile.Faults) iter.Seq[readings.Reading] {
	return h.of(from, to)
}

func (h heldReadings) Dates() ([]string, error) {
	dates := make([]string, len(h))
	for i, r := range h {
		dates[i] = r.At.Local().Format(time.DateOnly)
	}
	slices.Sort(dates)
	return slices.Compact(dates), nil
}

func readingsOf(read ...readings.Reading) heldReadings {
	return read
}

var noReadings = readingsOf()

type counted struct {
	held         heldReadings
	asked, given int
}

func (c *counted) Between(from, to time.Time, _ *dayfile.Faults) iter.Seq[readings.Reading] {
	c.asked++
	return func(yield func(readings.Reading) bool) {
		for r := range c.held.of(from, to) {
			c.given++
			if !yield(r) {
				return
			}
		}
	}
}

func (c *counted) Dates() ([]string, error) {
	return c.held.Dates()
}

func workRead(at time.Time, key string, u float64, resets time.Time, status quota.Status) readings.Reading {
	return readings.Reading{At: at, Account: "work", Key: key, Utilization: u, ResetsAt: resets, Status: status, Source: readings.FromAnswer}
}

func usage(s string) json.RawMessage {
	return json.RawMessage(s)
}

func summarised(t *testing.T, history heldReadings, lines ...ledger.Line) ledger.Summary {
	t.Helper()
	data := summaryJSON(t, history, lines...)
	var kept ledger.Summary
	if err := json.Unmarshal(data, &kept); err != nil {
		t.Fatal(err)
	}
	return kept
}

func summaryJSON(t *testing.T, history heldReadings, lines ...ledger.Line) []byte {
	t.Helper()
	s, err := ledger.Summarise(date, slices.Values(lines), history.of, nil, caps, dayDone)
	if err != nil {
		t.Fatalf("Summarise() error = %v", err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestASummaryHoldsEachAccountsRequestsByModel(t *testing.T) {
	lines := []ledger.Line{
		{At: on(0, 9, 0), Request: "1", Kind: ledger.KindMessage, Session: "one", Model: opus, Account: "work", Reason: "sticky", Status: 200, Attempts: 1,
			Usage: usage(`{"input_tokens":12,"cache_creation_input_tokens":3120,"cache_read_input_tokens":182340,` +
				`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":3120},"output_tokens":845,"service_tier":"standard"}`)},
		{At: on(0, 9, 5), Request: "2", Kind: ledger.KindMessage, Session: "one", Model: opus, Account: "work", Reason: "sticky", Status: 200, Attempts: 2,
			Usage: usage(`{"input_tokens":3,"cache_read_input_tokens":185460,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0},` +
				`"output_tokens":120,"server_tool_use":{"web_search_requests":2},"service_tier":"standard"}`)},
		{At: on(0, 9, 6), Request: "3", Kind: ledger.KindCount, Session: "one", Model: opus, Account: "work", Reason: "sticky", Status: 200, Attempts: 1},
		// A quota check, under a session id never used again: it's counted, but its usage isn't.
		{At: on(0, 9, 7), Request: "4", Kind: ledger.KindCheck, Session: "resuming", Model: haiku, Account: "work", Reason: "new", Status: 200, Attempts: 1,
			Usage: usage(`{"input_tokens":8,"output_tokens":1,"service_tier":"standard"}`)},
		{At: on(0, 9, 8), Request: "5", Kind: ledger.KindMessage, Model: opus, Account: "work", Reason: "sticky", Status: 529, Attempts: 1},
		{At: on(0, 10, 0), Request: "6", Kind: ledger.KindMessage, Session: "two", Model: opus, Account: "side", Reason: "sticky", Status: 200, Attempts: 1,
			Usage: usage(`{"input_tokens":5,"output_tokens":50}`)},
		{At: on(0, 11, 0), Request: "7", Kind: ledger.KindMessage, Session: "three", Model: opus, Reason: "no account has room", Status: 429},
		{At: on(0, 11, 1), Request: "8", Kind: ledger.KindMessage, Session: "four", Status: 413},
	}

	got := string(summaryJSON(t, noReadings, lines...))
	// Only requests that went upstream have hours.
	none, noHours := windowsRead{}.json(), hoursJSON()
	want := `{"version":8,"day":"2026-10-05","lines":8,"accounts":[` +
		`{"models":[{"upstream":0,"no_usage":0,"unsent":1,"checks":0,"counts":0,` + noHours + `,"sessions":1,"session_ids":["four"]},` +
		`{"model":"claude-opus-5-5","upstream":0,"no_usage":0,"unsent":1,"checks":0,"counts":0,` + noHours + `,"sessions":1,"session_ids":["three"]}],` +
		`"sessions":2,"session_ids":["four","three"],"moved_on":0,"moved_off":0` + none + `},` +
		`{"account":"side","models":[{"model":"claude-opus-5-5","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,` + hoursJSON(on(0, 10, 0)) +
		`,"sessions":1,"session_ids":["two"],` +
		usedByUnknown(1, 0, `{"input_tokens":5,"output_tokens":50}`) + `}],"sessions":1,"session_ids":["two"],"moved_on":0,"moved_off":0` + none + `},` +
		`{"account":"work","models":[{"model":"claude-haiku-4-5","upstream":0,"no_usage":0,"unsent":0,"checks":1,"counts":0,` + noHours +
		`,"sessions":0,"session_ids":[]},` +
		`{"model":"claude-opus-5-5","upstream":3,"no_usage":1,"unsent":0,"checks":0,"counts":1,` +
		hoursJSON(on(0, 9, 0), on(0, 9, 5), on(0, 9, 8)) + `,"sessions":1,"session_ids":["one"],` +
		usedByUnknown(3, 1, `{"cache_creation":{"ephemeral_1h_input_tokens":3120,"ephemeral_5m_input_tokens":0},"cache_creation_input_tokens":3120,`+
			`"cache_read_input_tokens":367800,"input_tokens":15,"output_tokens":965,"server_tool_use":{"web_search_requests":2}}`) + `}],` +
		`"sessions":1,"session_ids":["one"],"moved_on":0,"moved_off":0` + none + `}]}`
	if got != want {
		t.Errorf("the summary is\n%s\nwant\n%s", got, want)
	}
}

func TestASummaryKeepsApartAModelsRequestsThatAskedForAnotherInferenceGeo(t *testing.T) {
	asking := func(request, session, geo string) ledger.Line {
		return ledger.Line{At: on(0, 9, 0), Request: request, Kind: ledger.KindMessage, Session: session, Model: opus, Account: "work", Reason: "sticky",
			Status: 200, Attempts: 1, Shape: ledger.Shape{InferenceGeo: geo}, Usage: usage(`{"input_tokens":10,"output_tokens":20}`)}
	}
	lines := []ledger.Line{asking("1", "one", "us"), asking("2", "one", ""), asking("3", "two", "us"), asking("4", "two", "global"),
		{At: on(0, 9, 1), Request: "5", Kind: ledger.KindMessage, Session: "one", Model: haiku, Account: "work", Reason: "sticky", Status: 200, Attempts: 1}}

	got := string(summaryJSON(t, noReadings, lines...))
	one := usedByUnknown(1, 0, `{"input_tokens":10,"output_tokens":20}`)
	want := `{"version":8,"day":"2026-10-05","lines":5,"accounts":[{"account":"work","models":[` +
		`{"model":"claude-haiku-4-5","upstream":1,"no_usage":1,"unsent":0,"checks":0,"counts":0,` + hoursJSON(on(0, 9, 1)) +
		`,"sessions":1,"session_ids":["one"],` + usedByUnknown(1, 1, "") + `},` +
		`{"model":"claude-opus-5-5","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,` + hoursJSON(on(0, 9, 0)) +
		`,"sessions":1,"session_ids":["one"],` + one + `},` +
		`{"model":"claude-opus-5-5","inference_geo":"global","upstream":1,"no_usage":0,"unsent":0,"checks":0,"counts":0,` +
		hoursJSON(on(0, 9, 0)) + `,"sessions":1,"session_ids":["two"],` + one + `},` +
		`{"model":"claude-opus-5-5","inference_geo":"us","upstream":2,"no_usage":0,"unsent":0,"checks":0,"counts":0,` +
		hoursJSON(on(0, 9, 0), on(0, 9, 0)) + `,"sessions":2,"session_ids":["one","two"],` +
		usedByUnknown(2, 0, `{"input_tokens":20,"output_tokens":40}`) + `}],` +
		`"sessions":2,"session_ids":["one","two"],"moved_on":0,"moved_off":0` + windowsRead{}.json() + `}]}`
	if got != want {
		t.Errorf("the summary is\n%s\nwant\n%s: a model's requests kept apart by the inference geo they asked for, none first", got, want)
	}
}

func TestASummarySumsAnAnswersIterationsByType(t *testing.T) {
	answered := func(request, iterations string) ledger.Line {
		return ledger.Line{At: on(0, 9, 0), Request: request, Kind: ledger.KindMessage, Session: "one", Model: opus, Account: "work", Reason: "sticky",
			Status: 200, Attempts: 1, Usage: usage(`{"input_tokens":20,"output_tokens":7,"iterations":` + iterations + `,"service_tier":"standard"}`)}
	}
	lines := []ledger.Line{
		answered("1", `[{"type":"message","input_tokens":8,"output_tokens":3},{"type":"message","input_tokens":12,"output_tokens":4}]`),
		answered("2", `[{"type":"message","input_tokens":20,"output_tokens":7},`+
			`{"type":"advisor_message","model":"claude-opus-5","input_tokens":823,"output_tokens":1612},{"untyped":1},"text"]`),
	}

	got := string(summaryJSON(t, noReadings, lines...))
	want := `{"version":8,"day":"2026-10-05","lines":2,"accounts":[{"account":"work","models":[{"model":"claude-opus-5-5","upstream":2,"no_usage":0,"unsent":0,"checks":0,` +
		`"counts":0,` + hoursJSON(on(0, 9, 0), on(0, 9, 0)) + `,"sessions":1,"session_ids":["one"],` +
		usedByUnknown(2, 0, `{"input_tokens":40,"iterations":{"advisor_message":{"input_tokens":823,"output_tokens":1612},`+
			`"message":{"input_tokens":40,"output_tokens":14}},"output_tokens":14}`) + `}],"sessions":1,"session_ids":["one"],"moved_on":0,"moved_off":0` +
		windowsRead{}.json() + `}]}`
	if got != want {
		t.Errorf("the summary is\n%s\nwant\n%s: the iterations' counts summed by their types, what gives none passed over", got, want)
	}
}

func TestASummaryHoldsTheSessionsMovedOntoAndOffEachAccount(t *testing.T) {
	answer := usage(`{"input_tokens":10,"output_tokens":20}`)
	moved := func(request, session, from, to string) ledger.Line {
		return ledger.Line{At: on(0, 12, 0), Request: request, Kind: ledger.KindMessage, Session: session, Model: opus, Account: to,
			Reason: "moved: " + from + " hit its limit", From: from, Status: 200, Attempts: 2, Usage: answer}
	}
	lines := []ledger.Line{
		moved("1", "one", "work", "side"),
		{At: on(0, 12, 1), Request: "2", Kind: ledger.KindMessage, Session: "one", Model: opus, Account: "side", Reason: "sticky", Status: 200, Attempts: 1,
			Usage: answer},
		moved("3", "one", "work", "side"),
		moved("4", "two", "side", "work"),
		// gone answered no request that day.
		moved("5", "three", "gone", "personal"),
	}
	onOpus := func(upstream int, session string) []ledger.ModelDay {
		atNoon := [24]int{12: upstream}
		used := usage(fmt.Sprintf(`{"input_tokens":%d,"output_tokens":%d}`, 10*upstream, 20*upstream))
		return []ledger.ModelDay{{Model: opus, Upstream: upstream, Hours: &atNoon, Sessions: 1, SessionIDs: []string{session}, Usage: used,
			Askers: []ledger.AskerDay{{Asker: ledger.AskerUnknown, Upstream: upstream, Usage: used}}}}
	}

	got := summarised(t, noReadings, lines...)
	want := ledger.Summary{Version: 8, Day: date, Lines: 5, Accounts: []ledger.AccountDay{
		unread(ledger.AccountDay{Account: "gone", MovedOff: 1}),
		unread(ledger.AccountDay{Account: "personal", Models: onOpus(1, "three"), Sessions: 1, MovedOn: 1}, "three"),
		unread(ledger.AccountDay{Account: "side", Models: onOpus(3, "one"), Sessions: 1, MovedOn: 1, MovedOff: 1}, "one"),
		unread(ledger.AccountDay{Account: "work", Models: onOpus(1, "two"), Sessions: 1, MovedOn: 1, MovedOff: 1}, "two"),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the summary is\n%+v\nwant\n%+v: each session moved counted once on the account it moved onto, and once on the one it moved off", got, want)
	}
}

func TestASummaryHoldsEachWindowsHighestUse(t *testing.T) {
	tests := []struct {
		name     string
		readings []readings.Reading
		want     map[string]float64
	}{
		{
			name: "the highest the day read",
			readings: []readings.Reading{
				workRead(on(0, 9, 0), "5h", 0.2, on(0, 13, 0), quota.StatusAllowed),
				workRead(on(0, 10, 0), "5h", 0.5, on(0, 13, 0), quota.StatusAllowed),
				workRead(on(0, 14, 0), "5h", 0.3, on(0, 18, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"5h": 0.5},
		},
		{
			name: "the use the window began the day at, higher than it read after it reset that day",
			readings: []readings.Reading{
				workRead(on(-1, 22, 0), "5h", 0.8, on(0, 2, 0), quota.StatusAllowed),
				workRead(on(0, 3, 0), "5h", 0.1, on(0, 8, 0), quota.StatusAllowed),
				workRead(on(0, 6, 0), "5h", 0.5, on(0, 8, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"5h": 0.8},
		},
		{
			name: "not the use read before the day, as the window had reset by the time it began",
			readings: []readings.Reading{
				workRead(on(-1, 18, 0), "5h", 0.9, on(-1, 23, 0), quota.StatusAllowed),
				workRead(on(0, 10, 0), "5h", 0.2, on(0, 15, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"5h": 0.2},
		},
		{
			name: "the use the window began the day at, of one read days before and not since",
			readings: []readings.Reading{
				workRead(on(-3, 12, 0), "7d", 0.41, on(2, 10, 0), quota.StatusAllowed),
				workRead(on(0, 10, 0), "5h", 0.2, on(0, 15, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"5h": 0.2, "7d": 0.41},
		},
		{
			name: "the use the window last read before the day, after it was reset by hand",
			readings: []readings.Reading{
				workRead(on(-2, 12, 0), "7d", 0.5, on(2, 10, 0), quota.StatusAllowed),
				workRead(on(-1, 16, 0), "7d", 0, on(2, 10, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"7d": 0},
		},
		{
			name: "none of a window that began the day empty and wasn't read that day",
			readings: []readings.Reading{
				workRead(on(-1, 9, 0), "5h", 0.6, on(-1, 13, 0), quota.StatusAllowed),
				workRead(on(0, 10, 0), "7d", 0.3, on(2, 10, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"7d": 0.3},
		},
		{
			name: "none read after the day",
			readings: []readings.Reading{
				workRead(on(0, 23, 0), "5h", 0.2, on(1, 3, 0), quota.StatusAllowed),
				workRead(on(1, 0, 0), "5h", 0.9, on(1, 3, 0), quota.StatusAllowed),
			},
			want: map[string]float64{"5h": 0.2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summarised(t, readingsOf(tt.readings...), asked("1", on(0, 9, 0)))
			if len(got.Accounts) != 1 || !reflect.DeepEqual(got.Accounts[0].Highest, tt.want) {
				t.Errorf("the summary is\n%+v\nwant work's windows' highest use %v", got, tt.want)
			}
		})
	}
}

func TestASummaryHoldsTheLimitsEachAccountReached(t *testing.T) {
	rejected := func(at time.Time, resets time.Time) readings.Reading {
		return workRead(at, "5h", 1, resets, quota.StatusRejected)
	}
	allowed := func(at time.Time, u float64, resets time.Time) readings.Reading {
		return workRead(at, "5h", u, resets, quota.StatusAllowed)
	}
	reached := func(at, resets time.Time) ledger.Limit {
		return ledger.Limit{Window: "5h", At: at.UTC(), ResetsAt: resets.UTC()}
	}
	tests := []struct {
		name     string
		readings []readings.Reading
		want     []ledger.Limit
	}{
		{
			name:     "a window's status turning rejected",
			readings: []readings.Reading{allowed(on(0, 15, 0), 0.9, on(0, 18, 10)), rejected(on(0, 15, 37), on(0, 18, 10))},
			want:     []ledger.Limit{reached(on(0, 15, 37), on(0, 18, 10))},
		},
		{
			name: "once, rejected again while the limit holds",
			readings: []readings.Reading{allowed(on(0, 15, 0), 0.9, on(0, 18, 10)), rejected(on(0, 15, 37), on(0, 18, 10)),
				rejected(on(0, 16, 0), on(0, 18, 10))},
			want: []ledger.Limit{reached(on(0, 15, 37), on(0, 18, 10))},
		},
		{
			name: "again, in the window after its reset",
			readings: []readings.Reading{rejected(on(0, 15, 37), on(0, 18, 10)), allowed(on(0, 18, 20), 0.05, on(0, 23, 20)),
				rejected(on(0, 22, 0), on(0, 23, 20))},
			want: []ledger.Limit{reached(on(0, 15, 37), on(0, 18, 10)), reached(on(0, 22, 0), on(0, 23, 20))},
		},
		{
			name:     "again, in the window after its reset, nothing read between",
			readings: []readings.Reading{rejected(on(0, 15, 37), on(0, 18, 10)), rejected(on(0, 22, 0), on(0, 23, 20))},
			want:     []ledger.Limit{reached(on(0, 15, 37), on(0, 18, 10)), reached(on(0, 22, 0), on(0, 23, 20))},
		},
		{
			name: "again, once the window was reset by hand",
			readings: []readings.Reading{rejected(on(0, 15, 37), on(0, 18, 10)), allowed(on(0, 16, 0), 0, on(0, 18, 10)),
				rejected(on(0, 17, 30), on(0, 18, 10))},
			want: []ledger.Limit{reached(on(0, 15, 37), on(0, 18, 10)), reached(on(0, 17, 30), on(0, 18, 10))},
		},
		{
			name:     "none the day began with",
			readings: []readings.Reading{rejected(on(-1, 22, 0), on(0, 2, 0)), rejected(on(0, 1, 0), on(0, 2, 0))},
		},
		{
			name:     "one reached in the day, once a limit before it had reset by the day's start",
			readings: []readings.Reading{rejected(on(-1, 18, 0), on(-1, 23, 0)), rejected(on(0, 10, 0), on(0, 12, 0))},
			want:     []ledger.Limit{reached(on(0, 10, 0), on(0, 12, 0))},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summarised(t, readingsOf(tt.readings...), asked("1", on(0, 9, 0)))
			if len(got.Accounts) != 1 || !slices.EqualFunc(got.Accounts[0].Limits, tt.want, sameLimit) {
				t.Errorf("the summary is\n%+v\nwant work's limits %+v", got, tt.want)
			}
		})
	}
}

func sameLimit(a, b ledger.Limit) bool {
	return a.Window == b.Window && a.At.Equal(b.At) && a.ResetsAt.Equal(b.ResetsAt)
}

func TestASummaryAsksForTheReadingsOfItsDayAndTheWeekBefore(t *testing.T) {
	var from, to time.Time
	history := func(f, t time.Time) iter.Seq[readings.Reading] {
		from, to = f, t
		return noReadings.of(f, t)
	}

	if _, err := ledger.Summarise(date, slices.Values([]ledger.Line{asked("1", on(0, 9, 0))}), history, nil, caps, dayDone); err != nil {
		t.Fatalf("Summarise() error = %v", err)
	}
	// The longest a window runs.
	weekBefore := on(0, 0, 0).Add(-7 * 24 * time.Hour)
	if !from.Equal(weekBefore) || !to.Equal(on(1, 0, 0)) {
		t.Errorf("asked for the readings from %v to %v, want from a week before the day's start to its end, %v to %v", from, to, weekBefore, on(1, 0, 0))
	}
}

func quietDayJSON(account string, read windowsRead) string {
	return `{"account":"` + account + `","sessions":0,"session_ids":[],"moved_on":0,"moved_off":0` + read.json() + `}`
}

func limitJSON(key string, at, resets time.Time) string {
	return `{"window":"` + key + `","at":"` + at.UTC().Format(time.RFC3339) + `","resets_at":"` + resets.UTC().Format(time.RFC3339) + `"}`
}

func TestASummaryHoldsEveryAccountTheReadingsTellOfRequestsOrNot(t *testing.T) {
	probed := func(r readings.Reading) readings.Reading {
		r.Source = readings.FromProbe
		return r
	}
	tests := []struct {
		name     string
		lines    []ledger.Line
		readings []readings.Reading
		want     []string
	}{
		{
			name:     "an idle account's week, reset on a day it served no request, with its use before it",
			lines:    []ledger.Line{asked("1", on(0, 9, 0))},
			readings: []readings.Reading{personalRead(on(-3, 12, 0), "7d", 0.82, on(0, 10, 0))},
			want: []string{
				quietDayJSON("personal", windowsRead{read: true, highest: `{"7d":0.82}`, rise: `{"7d":0}`, resets: `[` + resetJSON("7d", on(0, 10, 0), 0.82) + `]`,
					before: `["7d"]`}),
				workDayJSON(windowsRead{}, on(0, 9, 0)),
			},
		},
		{
			name:     "a day of no requests at all, an account's week reset in it, with its use before it",
			readings: []readings.Reading{workRead(on(-2, 12, 0), "7d", 0.64, on(0, 10, 0), quota.StatusAllowed)},
			want: []string{quietDayJSON("work", windowsRead{read: true, highest: `{"7d":0.64}`, rise: `{"7d":0}`,
				resets: `[` + resetJSON("7d", on(0, 10, 0), 0.64) + `]`, before: `["7d"]`})},
		},
		{
			name: "a limit reached by use outside the router, on a day of no requests",
			readings: []readings.Reading{probed(workRead(on(0, 14, 0), "5h", 0.9, on(0, 17, 0), quota.StatusAllowed)),
				probed(workRead(on(0, 14, 30), "5h", 1, on(0, 17, 0), quota.StatusRejected))},
			// The session began at 12:00, within the day, and was at its limit from 14:30 to its
			// reset at 17:00: 150 minutes.
			want: []string{quietDayJSON("work", windowsRead{read: true, highest: `{"5h":1}`, rise: `{"5h":1}`, resets: `[` + resetJSON("5h", on(0, 17, 0), 1) + `]`,
				limits: `[` + limitJSON("5h", on(0, 14, 30), on(0, 17, 0)) + `]`, atLimit: 150})},
		},
		{
			name:     "an account read in a day of no requests",
			readings: []readings.Reading{probed(workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))},
			want: []string{quietDayJSON("work", windowsRead{read: true, highest: `{"5h":0.3}`, rise: `{"5h":0.3}`,
				resets: `[` + resetJSON("5h", on(0, 13, 0), 0.3) + `]`})},
		},
		{
			name:     "an account whose week, read before a day of no requests, ran on through it unread",
			readings: []readings.Reading{workRead(on(-2, 12, 0), "7d", 0.4, on(3, 10, 0), quota.StatusAllowed)},
			want:     []string{quietDayJSON("work", windowsRead{read: true, highest: `{"7d":0.4}`, rise: `{"7d":0}`, before: `["7d"]`})},
		},
		{
			name:     "none of an account whose windows reset before a day of no requests, unread in it",
			readings: []readings.Reading{workRead(on(-1, 9, 0), "5h", 0.6, on(-1, 13, 0), quota.StatusAllowed)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := string(summaryJSON(t, readingsOf(tt.readings...), tt.lines...))
			accounts := ""
			if len(tt.want) > 0 {
				accounts = `,"accounts":[` + strings.Join(tt.want, ",") + `]`
			}
			if want := fmt.Sprintf(`{"version":8,"day":"%s","lines":%d%s}`, date, len(tt.lines), accounts); got != want {
				t.Errorf("the summary is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestAnUpstreamRequestWhoseAnswerGaveNoUsageIsCounted(t *testing.T) {
	upstream := func(request string, edit func(l *ledger.Line)) ledger.Line {
		l := asked(request, on(0, 9, 0))
		l.Usage = nil
		edit(&l)
		return l
	}
	lines := []ledger.Line{
		asked("1", on(0, 9, 0)),
		upstream("2", func(l *ledger.Line) { l.Canceled = true }),
		upstream("3", func(l *ledger.Line) { l.CutOff = true }),
		upstream("4", func(l *ledger.Line) { l.Status, l.Answer.Error = 529, ledger.Error{Type: "overloaded_error"} }),
		// Neither has a known kind, so both count as requests.
		upstream("8", func(l *ledger.Line) { l.Kind, l.CutOff = "", true }),
		upstream("9", func(l *ledger.Line) { l.Kind, l.CutOff = "batch", true }),
		// None of these counts as upstream.
		upstream("5", func(l *ledger.Line) { l.Attempts, l.Status = 0, 429 }),
		upstream("6", func(l *ledger.Line) { l.Kind = ledger.KindCount }),
		upstream("7", func(l *ledger.Line) { l.Kind, l.Canceled = ledger.KindCheck, true }),
	}

	got := summarised(t, noReadings, lines...)
	if len(got.Accounts) != 1 || len(got.Accounts[0].Models) != 1 {
		t.Fatalf("the summary is %+v, want work's requests of one model", got)
	}
	if m := got.Accounts[0].Models[0]; m.Upstream != 6 || m.NoUsage != 5 || m.Tokens() != (quota.Tokens{Input: 10, Output: 20}) {
		t.Errorf("work's day of %s is %+v, want 6 requests upstream, the 5 whose answers gave no usage counted, and the usage of the one that gave it", opus, m)
	}
}

func TestALineThatWentUpstreamIsTalliedUpstreamWhateverItsKindButACheckOrACount(t *testing.T) {
	type tally struct{ upstream, unsent, checks, counts int }
	tests := []struct {
		name     string
		kind     string
		attempts int
		want     tally
	}{
		{name: "a message sent on", kind: ledger.KindMessage, attempts: 1, want: tally{upstream: 1}},
		{name: "a message the router answered itself", kind: ledger.KindMessage, want: tally{unsent: 1}},
		{name: "a line of no kind sent on", attempts: 1, want: tally{upstream: 1}},
		{name: "a line of no kind the router answered itself", want: tally{unsent: 1}},
		{name: "a kind a later router adds, sent on", kind: "batch", attempts: 2, want: tally{upstream: 1}},
		{name: "a kind a later router adds, answered by the router", kind: "batch", want: tally{unsent: 1}},
		{name: "the client's quota check sent on", kind: ledger.KindCheck, attempts: 1, want: tally{checks: 1}},
		{name: "the client's quota check answered by the router", kind: ledger.KindCheck, want: tally{checks: 1}},
		{name: "a count of tokens sent on", kind: ledger.KindCount, attempts: 1, want: tally{counts: 1}},
		{name: "a count of tokens answered by the router", kind: ledger.KindCount, want: tally{counts: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := asked("1", on(0, 9, 0))
			l.Kind, l.Attempts = tt.kind, tt.attempts
			got := summarised(t, noReadings, l)
			if len(got.Accounts) != 1 || len(got.Accounts[0].Models) != 1 {
				t.Fatalf("the summary is %+v, want work's request of one model", got)
			}
			m := got.Accounts[0].Models[0]
			tallied := tally{upstream: m.Upstream, unsent: m.Unsent, checks: m.Checks, counts: m.Counts}
			if tallied != tt.want {
				t.Errorf("the request is tallied %+v, want %+v", tallied, tt.want)
			}
			if want := [24]int{9: tt.want.upstream}; m.Hours == nil || *m.Hours != want {
				t.Errorf("the request is counted by the hour as %v, want %v: in its hour where it went upstream, else in none", m.Hours, want)
			}
		})
	}
}

func TestADateThatIsntOneIsntSummarised(t *testing.T) {
	if _, err := ledger.Summarise("2026-10-32", slices.Values([]ledger.Line(nil)), noReadings.of, nil, caps, dayDone); err == nil {
		t.Error("Summarise() of 2026-10-32 succeeded, want it to fail: it isn't a date")
	}
}

func asked(request string, at time.Time) ledger.Line {
	return ledger.Line{At: at, Request: request, Kind: ledger.KindMessage, Session: "one", Model: opus, Account: "work", Reason: "sticky",
		Status: 200, Attempts: 1, TotalMS: 1000, Usage: usage(`{"input_tokens":10,"output_tokens":20}`)}
}

func summaryOf(date string, lines int, read windowsRead, at ...time.Time) string {
	return fmt.Sprintf(`{"version":8,"day":"%s","lines":%d,"accounts":[%s]}`, date, lines, workDayJSON(read, at...))
}

func workDayJSON(read windowsRead, at ...time.Time) string {
	return `{"account":"work",` + workJSON(at...) + read.json() + `}`
}

func workJSON(at ...time.Time) string {
	requests := len(at)
	used := fmt.Sprintf(`{"input_tokens":%d,"output_tokens":%d}`, 10*requests, 20*requests)
	return fmt.Sprintf(`"models":[{"model":"claude-opus-5-5","upstream":%d,"no_usage":0,"unsent":0,"checks":0,"counts":0,%s,"sessions":1,`+
		`"session_ids":["one"],%s}],"sessions":1,"session_ids":["one"],"moved_on":0,"moved_off":0`, requests, hoursJSON(at...), usedByUnknown(requests, 0, used))
}

// A model's usage and askers where its requests named no class. used is "" for none.
func usedByUnknown(upstream, noUsage int, used string) string {
	if used == "" {
		return fmt.Sprintf(`"askers":[{"asker":"unknown","upstream":%d,"no_usage":%d}]`, upstream, noUsage)
	}
	return fmt.Sprintf(`"usage":%s,"askers":[{"asker":"unknown","upstream":%d,"no_usage":%d,"usage":%[1]s}]`, used, upstream, noUsage)
}

func hoursAt(at ...time.Time) *[24]int {
	var hours [24]int
	for _, t := range at {
		hours[t.Local().Hour()]++
	}
	return &hours
}

func hoursJSON(at ...time.Time) string {
	return `"hours":` + strings.ReplaceAll(fmt.Sprint(*hoursAt(at...)), " ", ",")
}

var theTwo = []time.Time{on(0, 9, 0), on(0, 10, 0)}

func summaryOfTwo(read windowsRead) string {
	return summaryOf(date, 2, read, theTwo...) + "\n"
}

// highest is the field as JSON, "" for none.
func versionOne(date string, requests, lines int, highest string) string {
	return fmt.Sprintf(`{"version":1,"day":"%s","lines":%d,"accounts":[{"account":"work","models":[{"model":"claude-opus-5-5","upstream":%d,"no_usage":0,`+
		`"unsent":0,"checks":0,"counts":0,"sessions":1,"usage":{"input_tokens":%d,"output_tokens":%d}}],"sessions":1,"moved_on":0,"moved_off":0%s}]}`,
		date, lines, requests, 10*requests, 20*requests, highest)
}

// Each field is JSON, left out if "". read is whether the history held any of its windows: without
// it, rises, resets and minutes are never read, not none.
type windowsRead struct {
	read                          bool
	highest, rise, resets, limits string
	atCap, atLimit                int
	before                        string
}

func resetJSON(key string, at time.Time, before float64) string {
	return fmt.Sprintf(`{"window":"%s","at":"%s","before":%v}`, key, at.UTC().Format(time.RFC3339), before)
}

// Nothing of its windows was ever read.
func unread(a ledger.AccountDay, sessions ...string) ledger.AccountDay {
	a.SessionIDs = append([]string{}, sessions...)
	return a
}

func (read windowsRead) json() string {
	field := func(name, value, none string) string {
		if value == "" {
			value = none
		}
		if value == "" {
			return ""
		}
		return `,"` + name + `":` + value
	}
	if !read.read {
		return field("highest", read.highest, "") + field("limits", read.limits, "") + field("read_before", read.before, "")
	}
	return field("highest", read.highest, "") + field("rise", read.rise, "{}") + field("resets", read.resets, "[]") +
		field("limits", read.limits, "") + fmt.Sprintf(`,"minutes_at_cap":%d,"minutes_at_limit":%d`, read.atCap, read.atLimit) +
		field("read_before", read.before, "")
}

func holdLines(t testing.TB, dir, date string, lines ...ledger.Line) {
	t.Helper()
	var data []byte
	for _, line := range lines {
		written, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		data = append(append(data, written...), '\n')
	}
	file, err := os.OpenFile(filepath.Join(dir, "requests-"+date+".jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func summaryFile(dir, date string) string {
	return filepath.Join(dir, "day-"+date+".json")
}

func heldSummary(t *testing.T, dir, date string) string {
	t.Helper()
	data, err := os.ReadFile(summaryFile(dir, date))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return unmarked(string(data))
}

var marking = regexp.MustCompile(`,"bytes":\{"plain":\d+,"compressed":\d+\}`)

func unmarked(summary string) string {
	return marking.ReplaceAllString(summary, "")
}

func heldBytes(t *testing.T, dir, date string) ledger.Bytes {
	t.Helper()
	data, err := os.ReadFile(summaryFile(dir, date))
	if err != nil {
		t.Fatal(err)
	}
	var held ledger.Summary
	if err := json.Unmarshal(data, &held); err != nil {
		t.Fatal(err)
	}
	return held.Bytes
}

func dayBytes(t *testing.T, dir, date string) ledger.Bytes {
	t.Helper()
	var sizes ledger.Bytes
	for name, size := range map[string]*int64{"requests-" + date + ".jsonl": &sizes.Plain, "requests-" + date + ".jsonl.gz": &sizes.Compressed} {
		info, err := os.Stat(filepath.Join(dir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			t.Fatal(err)
		default:
			*size = info.Size()
		}
	}
	return sizes
}

// It starts at from and runs on a synctest bubble's time.
func clockFrom(from time.Time) func() time.Time {
	began := time.Now()
	return func() time.Time { return from.Add(time.Since(began)) }
}

func TestADayIsSummarisedOnTheFirstRoundAnHourAfterItEndsAndTodayNever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		dir := t.TempDir()
		// The last request arrived as the day ended.
		holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 23, 59)))
		holdLines(t, dir, "2026-10-06", asked("3", on(1, 0, 5)))
		readings := readingsOf(workRead(on(0, 9, 0), "5h", 0.25, on(0, 13, 0), quota.StatusAllowed))
		l := ledger.Open(dir, 90*24*time.Hour, clockFrom(on(1, 0, 10)), readings, caps, logs.For("router"))
		stop := running(t, l)
		defer stop()

		synctest.Wait()
		if got := heldSummary(t, dir, date); got != "" {
			t.Fatalf("the day was summarised ten minutes after it ended, as\n%s\nwant it left an hour, for the requests still in flight as it ended to end", got)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		stop()
		// The window began within the day, and reset at 13:00.
		read := windowsRead{read: true, highest: `{"5h":0.25}`, rise: `{"5h":0.25}`, resets: `[` + resetJSON("5h", on(0, 13, 0), 0.25) + `]`}
		if got, want := heldSummary(t, dir, date), summaryOf(date, 2, read, on(0, 9, 0), on(0, 23, 59))+"\n"; got != want {
			t.Errorf("an hour on, the day's summary is\n%s\nwant\n%s", got, want)
		}
		if info, err := os.Stat(summaryFile(dir, date)); err != nil || info.Mode() != 0o600 {
			t.Errorf("the day's summary is %v (%v), want it the user's alone, %v", info.Mode(), err, fs.FileMode(0o600))
		}
		if got := heldSummary(t, dir, "2026-10-06"); got != "" {
			t.Errorf("today was summarised, as\n%s\nwant it never, as it hasn't ended", got)
		}
		if !log.Has("level=INFO", `msg="summarised a day of the request ledger"`, "day="+date, "lines=2") {
			t.Errorf("log reads\n%s\nwant the day summarised noted, with its requests", log)
		}
	})
}

func TestADaysSummaryIsWrittenAgainAsLinesComeToBeFiledUnderIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		dir := t.TempDir()
		holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
		l := ledger.Open(dir, 90*24*time.Hour, clockFrom(on(1, 10, 0)), noReadings, caps, logs.For("router"))
		stop := running(t, l)
		defer stop()

		synctest.Wait()
		if got, want := heldSummary(t, dir, date), summaryOfTwo(windowsRead{}); got != want {
			t.Fatalf("the day's summary is\n%s\nwant\n%s", got, want)
		}
		// Of a request over an hour in flight as the day ended.
		holdLines(t, dir, date, asked("3", on(0, 23, 59)))
		time.Sleep(time.Hour)
		synctest.Wait()
		if got, want := heldSummary(t, dir, date), summaryOf(date, 3, windowsRead{}, on(0, 9, 0), on(0, 10, 0), on(0, 23, 59))+"\n"; got != want {
			t.Errorf("at the round after the line came, the day's summary is\n%s\nwant it written again, of its three requests\n%s", got, want)
		}
		time.Sleep(3 * time.Hour)
		synctest.Wait()
		stop()
		if summarised := strings.Count(log.String(), `msg="summarised a day of the request ledger"`); summarised != 2 {
			t.Errorf("log reads\n%s\nwant the day summarised twice: as it ended, and as a line came to be filed under it, and not while its lines stayed as they were", log)
		}
	})
}

// A round that opens one then warns that it can't, which opened counts.
func unopenable(t *testing.T, dir, pattern string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if err := os.Chmod(file, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(file, 0o600) })
	}
}

func opened(log *logstest.Log) int {
	return strings.Count(log.String(), "permission denied")
}

func TestARoundOpensNoFileOfADayWhoseLinesHaventChangedSinceItsSummary(t *testing.T) {
	log := logstest.Capture(t)
	dir := t.TempDir()
	writeFile(t, dir, "requests-2026-10-03.jsonl.gz", gzipped(t, jsonOf(t, asked("1", on(-2, 9, 0)))+"\n"))
	holdLines(t, dir, "2026-10-04", asked("2", on(-1, 9, 0)))
	holdLines(t, dir, date, asked("3", on(0, 9, 0)))
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, noReadings, caps, logs.For("router"))
	l.SummariseEnded(on(1, 10, 0))
	unopenable(t, dir, "requests-*")

	l.SummariseEnded(on(1, 11, 0))
	if n := opened(log); n != 0 {
		t.Errorf("log reads\n%s\nthe round opened %d of the days' files, want none: no day's lines changed since it was summarised", log, n)
	}
	// Of a request over an hour in flight as the day ended.
	plain := filepath.Join(dir, "requests-"+date+".jsonl")
	if err := os.Chmod(plain, 0o600); err != nil {
		t.Fatal(err)
	}
	holdLines(t, dir, date, asked("4", on(0, 23, 59)))
	l.SummariseEnded(on(1, 12, 0))
	if got, want := heldSummary(t, dir, date), summaryOf(date, 2, windowsRead{}, on(0, 9, 0), on(0, 23, 59))+"\n"; got != want || opened(log) != 0 {
		t.Errorf("log reads\n%s\nthe 5th's summary is\n%s\nwant it written again, of its two requests, from its file alone\n%s", log, got, want)
	}
	unopenable(t, dir, "requests-*")
	l.SummariseEnded(on(1, 13, 0))
	if n := opened(log); n != 0 {
		t.Errorf("log reads\n%s\nthe round after opened %d of the days' files, want none: the 5th was summarised as its lines last changed", log, n)
	}
}

func TestASummaryFoundToStandByCountingItsDaysLinesIsStampedSoTheNextRoundOpensNone(t *testing.T) {
	tests := []struct {
		name string
		lay  func(t *testing.T, dir string)
	}{
		{
			name: "one written before summaries were stamped",
			lay: func(t *testing.T, dir string) {
				holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
				writeFile(t, dir, "day-"+date+".json", []byte(summaryOfTwo(windowsRead{})))
			},
		},
		{
			name: "one whose day's lines were compressed since",
			lay: func(t *testing.T, dir string) {
				holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
				writeAt(t, dir, on(3, 9, 0), noReadings)
			},
		},
		{
			name: "one made from more lines than its day's files hold now",
			lay: func(t *testing.T, dir string) {
				holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
				writeFile(t, dir, "day-"+date+".json", []byte(summaryOf(date, 3, windowsRead{}, on(0, 9, 0), on(0, 10, 0), on(0, 11, 0))+"\n"))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			dir := t.TempDir()
			tt.lay(t, dir)
			held := heldSummary(t, dir, date)
			l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(3, 10, 0) }, noReadings, caps, logs.For("router"))

			l.SummariseEnded(on(3, 10, 0))
			if got := heldSummary(t, dir, date); got != held {
				t.Errorf("the day's summary is\n%s\nwant it as it was, as it stands\n%s", got, held)
			}
			unopenable(t, dir, "requests-*")
			l.SummariseEnded(on(3, 11, 0))
			if n := opened(log); n != 0 {
				t.Errorf("log reads\n%s\nthe round after opened %d of the day's files, want none: the summary was stamped as its lines were counted", log, n)
			}
		})
	}
}

func TestASummaryMarkedAfreshAsItStandsKeepsEveryFieldItHolds(t *testing.T) {
	dir := t.TempDir()
	holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
	// Written by a later release: a later version, with a field this one doesn't know.
	held := strings.TrimSuffix(summaryOf(date, 2, windowsRead{}, theTwo...), "}") + `,"later":{"kept":[1,2]}}`
	writeFile(t, dir, "day-"+date+".json", []byte(held+"\n"))

	writeAt(t, dir, on(1, 10, 0), noReadings)
	data, err := os.ReadFile(summaryFile(dir, date))
	if err != nil {
		t.Fatal(err)
	}
	sizes := dayBytes(t, dir, date)
	marked := fmt.Sprintf(`{"version":8,"day":"%s","lines":2,"bytes":{"plain":%d,"compressed":%d},`, date, sizes.Plain, sizes.Compressed) +
		strings.TrimPrefix(held, fmt.Sprintf(`{"version":8,"day":"%s","lines":2,`, date)) + "\n"
	if string(data) != marked {
		t.Errorf("the day's summary is\n%s\nwant it as it was, marked with its day's files' sizes alone, every field it held kept\n%s", data, marked)
	}
}

func TestALineFiledUnderACompressedDayAfterTheClockWasSetBackIsSummarised(t *testing.T) {
	dir := t.TempDir()
	holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
	writeAt(t, dir, on(3, 9, 0), noReadings)
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(3, 10, 0) }, noReadings, caps, logs.For("router"))
	l.SummariseEnded(on(3, 10, 0))
	compressed, err := os.Stat(filepath.Join(dir, "requests-"+date+".jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	// The clock is set back, so the plain file is older than the compressed one.
	holdLines(t, dir, date, asked("3", on(0, 11, 0)))
	if err := os.Chtimes(filepath.Join(dir, "requests-"+date+".jsonl"), time.Time{}, compressed.ModTime().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	l.SummariseEnded(on(3, 11, 0))
	if got, want := heldSummary(t, dir, date), summaryOf(date, 3, windowsRead{}, on(0, 9, 0), on(0, 10, 0), on(0, 11, 0))+"\n"; got != want {
		t.Errorf("the day's summary is\n%s\nwant it written again, of its three requests\n%s", got, want)
	}
}

func TestADaysSummaryMadeFromMoreLinesThanItsFilesHoldNowStands(t *testing.T) {
	dir := t.TempDir()
	// It counts a line since lost to damage, and a use whose readings are since pruned.
	held := summaryOf(date, 3, windowsRead{read: true, highest: `{"5h":0.9}`, rise: `{"5h":0.4}`}, on(0, 9, 0), on(0, 10, 0), on(0, 11, 0)) + "\n"
	writeFile(t, dir, "day-"+date+".json", []byte(held))
	holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))

	writeAt(t, dir, on(1, 10, 0), noReadings)
	if got := heldSummary(t, dir, date); got != held {
		t.Errorf("the day's summary is\n%s\nwant it as it was, made from more lines than its files hold now\n%s", got, held)
	}
}

func TestARoundReadsNoSummaryOfADayWhoseFilesHaventChangedSinceItWasMarked(t *testing.T) {
	log := logstest.Capture(t)
	dir := t.TempDir()
	for back := range 3 {
		date := on(-back, 0, 0).Format(time.DateOnly)
		writeFile(t, dir, "requests-"+date+".jsonl.gz", gzipped(t, jsonOf(t, asked("1", on(-back, 9, 0)))+"\n"))
	}
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, noReadings, caps, logs.For("router"))
	l.SummariseEnded(on(1, 10, 0))
	// A round that reads one would warn.
	unopenable(t, dir, "day-*")

	l.SummariseEnded(on(1, 11, 0))
	if n := opened(log); n != 0 {
		t.Errorf("log reads\n%s\nthe round read %d of the days' summaries, want none: a look at them, and their days' files, tells they stand", log, n)
	}
}

func TestALineAppendedWithinTheTickADaysFileWasLastModifiedInIsSummarised(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "requests-"+date+".jsonl")
	// HFS+ keeps whole seconds.
	tick := on(1, 0, 30)
	lastModifiedIn := func() {
		t.Helper()
		if err := os.Chtimes(plain, time.Time{}, tick); err != nil {
			t.Fatal(err)
		}
	}
	holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
	lastModifiedIn()
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, noReadings, caps, logs.For("router"))
	l.SummariseEnded(on(1, 10, 0))
	// Within the second the file was last modified in.
	holdLines(t, dir, date, asked("3", on(0, 23, 59)))
	lastModifiedIn()

	l.SummariseEnded(on(1, 11, 0))
	if got, want := heldSummary(t, dir, date), summaryOf(date, 3, windowsRead{}, on(0, 9, 0), on(0, 10, 0), on(0, 23, 59))+"\n"; got != want {
		t.Errorf("the day's summary is\n%s\nwant it written again, of its three requests\n%s", got, want)
	}
	if got, want := heldBytes(t, dir, date), dayBytes(t, dir, date); got != want {
		t.Errorf("the day's summary is marked with %+v, want its files' sizes, %+v", got, want)
	}
}

func TestADaySummarisedAgainKnowsNoLessThanTheSummaryItReplaces(t *testing.T) {
	limitAt, resets := on(0, 9, 30), on(0, 13, 0)
	reached := `[{"window":"5h","at":"` + limitAt.UTC().Format(time.RFC3339) + `","resets_at":"` + resets.UTC().Format(time.RFC3339) + `"}]`
	rejected := workRead(limitAt, "5h", 1, resets, quota.StatusRejected)
	// At its limit from 09:30 to its reset at 13:00: 210 minutes.
	limited := windowsRead{read: true, highest: `{"5h":1}`, rise: `{"5h":1}`, resets: `[` + resetJSON("5h", resets, 1) + `]`, limits: reached, atLimit: 210}
	withBefore := func(read windowsRead) windowsRead {
		read.before = `["5h"]`
		return read
	}
	twoLines := func(t *testing.T, dir string) {
		holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
	}
	three := []time.Time{on(0, 9, 0), on(0, 10, 0), on(0, 23, 59)}
	aTornLine := func(t *testing.T, dir string) {
		writeFile(t, dir, "requests-"+date+".jsonl", []byte(`{"at":"2026-10-05T09:00:00Z","requ`+"\n"))
	}
	tests := []struct {
		name string
		lay  func(t *testing.T, dir string)
		// What the history holds when it's first summarised, and when again.
		then, now []readings.Reading
		at        []time.Time
		lines     int
		readings  windowsRead
	}{
		{
			name: "its windows' highest use, rise, resets, limits and minutes, the readings they came from pruned since", lay: twoLines,
			then: []readings.Reading{workRead(on(0, 9, 0), "5h", 0.9, resets, quota.StatusAllowed), rejected},
			at:   three, lines: 3, readings: limited,
		},
		{
			name: "no limit read first, the reading before it pruned since", lay: twoLines,
			then: []readings.Reading{workRead(on(-1, 23, 0), "5h", 1, on(0, 2, 0), quota.StatusRejected), workRead(on(0, 1, 0), "5h", 1, on(0, 2, 0), quota.StatusRejected)},
			now:  []readings.Reading{workRead(on(0, 1, 0), "5h", 1, on(0, 2, 0), quota.StatusRejected)}, at: three, lines: 3,
			// At its limit from the day's start, by the reading carried into it, to its reset at
			// 02:00: 120 minutes.
			readings: windowsRead{read: true, highest: `{"5h":1}`, rise: `{"5h":0}`, resets: `[` + resetJSON("5h", on(0, 2, 0), 1) + `]`, atLimit: 120, before: `["5h"]`},
		},
		{
			name: "a limit read first it held, the reading before it pruned since", lay: twoLines,
			then: []readings.Reading{workRead(on(-3, 9, 0), "5h", 0.5, on(-3, 13, 0), quota.StatusAllowed), rejected},
			now:  []readings.Reading{rejected},
			at:   three, lines: 3, readings: withBefore(limited),
		},
		{
			name: "a limit read first, the summary it replaces read no readings, its day's one line torn", lay: aTornLine,
			then: []readings.Reading{rejected}, now: []readings.Reading{rejected}, at: three[2:], lines: 2, readings: limited,
		},
		{
			name: "a limit read first, the summary it replaces read no readings, the history's files unreadable then", lay: twoLines,
			now: []readings.Reading{rejected}, at: three, lines: 3, readings: limited,
		},
	}
	for _, tt := range tests {
		for _, by := range []string{"the router", "a reader"} {
			t.Run(tt.name+", by "+by, func(t *testing.T) {
				state, dir, _ := stateDirs(t)
				tt.lay(t, dir)
				writeAt(t, dir, on(1, 10, 0), readingsOf(tt.then...))
				holdLines(t, dir, date, asked("3", on(0, 23, 59)))

				got := summaryAgain(t, by, state, dir, on(1, 11, 0), tt.now)
				if want := summaryOf(date, tt.lines, tt.readings, tt.at...); got != want {
					t.Errorf("the day's summary is\n%s\nwant it of its requests, knowing what the one it replaces did of the readings\n%s", got, want)
				}
			})
		}
	}
}

func TestADaySummarisedAgainCountsNoLessThanTheSummaryItReplacesWhereLinesWereLostSince(t *testing.T) {
	inHaiku := func(request string, at time.Time) ledger.Line {
		l := asked(request, at)
		l.Model, l.Session = haiku, "two"
		return l
	}
	for _, by := range []string{"the router", "a reader"} {
		t.Run("by "+by, func(t *testing.T) {
			state, dir, _ := stateDirs(t)
			writeFile(t, dir, "requests-"+date+".jsonl.gz", gzipped(t, jsonOf(t, asked("1", on(0, 9, 0)))+"\n",
				jsonOf(t, asked("2", on(0, 10, 0)))+"\n"+jsonOf(t, asked("3", on(0, 11, 0)))+"\n"))
			writeAt(t, dir, on(3, 10, 0), noReadings)
			// Its second member is lost, and three lines are filed since, as after a clock is set
			// back.
			compressed := filepath.Join(dir, "requests-"+date+".jsonl.gz")
			if err := os.WriteFile(compressed, append(gzipped(t, jsonOf(t, asked("1", on(0, 9, 0)))+"\n"), gzipped(t, "lost\n")[:5]...), 0o600); err != nil {
				t.Fatal(err)
			}
			holdLines(t, dir, date, inHaiku("4", on(0, 12, 0)), inHaiku("5", on(0, 12, 1)), inHaiku("6", on(0, 12, 2)))

			got := summaryAgain(t, by, state, dir, on(3, 11, 0), nil)
			model := func(name, session string, at ...time.Time) string {
				return `{"model":"` + name + `","upstream":3,"no_usage":0,"unsent":0,"checks":0,"counts":0,` + hoursJSON(at...) + `,"sessions":1,` +
					`"session_ids":["` + session + `"],` + usedByUnknown(3, 0, `{"input_tokens":30,"output_tokens":60}`) + `}`
			}
			// Opus counts the three it held, in the hours it held them.
			want := `{"version":8,"day":"2026-10-05","lines":6,"accounts":[{"account":"work","models":[` +
				model(haiku, "two", on(0, 12, 0), on(0, 12, 1), on(0, 12, 2)) + `,` + model(opus, "one", on(0, 9, 0), on(0, 10, 0), on(0, 11, 0)) + `],` +
				`"sessions":2,"session_ids":["one","two"],"moved_on":0,"moved_off":0` + windowsRead{}.json() + `}]}`
			if got != want {
				t.Errorf("the day's summary is\n%s\nwant its three requests of %s it held still, and the three of %s filed since, made from no fewer lines\n%s",
					got, opus, haiku, want)
			}
		})
	}
}

func summaryAgain(t *testing.T, by, state, dir string, at time.Time, held []readings.Reading) string {
	t.Helper()
	if by == "the router" {
		writeAt(t, dir, at, readingsOf(held...))
		return strings.TrimSuffix(heldSummary(t, dir, date), "\n")
	}
	for _, r := range held {
		holdReadings(t, readings.Dir(state), r.At.Local().Format(time.DateOnly), r)
	}
	return summariesJSON(t, readerAt(state, at).Days(on(0, 0, 0))[:1])[0]
}

func TestARoundReadsTheReadingsOfEachDayItSummarisesAndTheWeekBeforeAlone(t *testing.T) {
	dir := t.TempDir()
	// Readings run every hour from the week before the first to yesterday's end.
	old, yesterday := on(-30, 0, 0), on(0, 0, 0)
	oldFile := filepath.Join(dir, "requests-"+old.Format(time.DateOnly)+".jsonl")
	holdLines(t, dir, old.Format(time.DateOnly), asked("1", on(-30, 9, 0)))
	holdLines(t, dir, date, asked("2", on(0, 9, 0)))
	var held []readings.Reading
	for at := old.AddDate(0, 0, -7); at.Before(on(1, 0, 0)); at = at.Add(time.Hour) {
		held = append(held, workRead(at, "5h", 0.1, at.Add(5*time.Hour), quota.StatusAllowed))
	}
	history := &counted{held: held}
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, history, caps, logs.For("router"))
	// The first can't be summarised, as its file can't be opened.
	unopenable(t, dir, filepath.Base(oldFile))
	l.SummariseEnded(on(1, 10, 0))
	if err := os.Chmod(oldFile, 0o600); err != nil {
		t.Fatal(err)
	}
	holdLines(t, dir, date, asked("3", on(0, 23, 59)))
	history.given = 0

	l.SummariseEnded(on(1, 11, 0))
	for _, day := range []time.Time{old, yesterday} {
		if heldSummary(t, dir, day.Format(time.DateOnly)) == "" {
			t.Fatalf("no summary of %s", day.Format(time.DateOnly))
		}
	}
	// Eight days of 24 readings for each, and the one read to know the day has ended.
	if most := 2 * (8*24 + 1); history.given > most {
		t.Errorf("the readings history gave %d readings, want %d at most: those of each day and the week before it, none of the month between, "+
			"whose days' summaries stand", history.given, most)
	}
}

func TestADayOneOfWhoseFilesCantBeOpenedIsLeftForALaterRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		dir := t.TempDir()
		// The plain file, with a line added since, can't be opened.
		compressed, err := json.Marshal(asked("1", on(0, 9, 0)))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "requests-"+date+".jsonl.gz", gzipped(t, string(compressed)+"\n"))
		holdLines(t, dir, date, asked("2", on(0, 10, 0)))
		plain := filepath.Join(dir, "requests-"+date+".jsonl")
		if err := os.Chmod(plain, 0o000); err != nil {
			t.Fatal(err)
		}
		l := ledger.Open(dir, 90*24*time.Hour, clockFrom(on(3, 9, 0)), noReadings, caps, logs.For("router"))
		stop := running(t, l)
		defer stop()

		synctest.Wait()
		if got := heldSummary(t, dir, date); got != "" {
			t.Fatalf("the day was summarised as one of its files couldn't be opened, as\n%s\nwant it left for a round that reads it whole", got)
		}
		if !log.Has("level=WARN", `msg="can't summarise the request ledger"`, "day="+date, "requests-"+date+".jsonl") {
			t.Errorf("log reads\n%s\nwant the day that can't be summarised warned of, naming the file that can't be opened", log)
		}
		if err := os.Chmod(plain, 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		stop()
		if got, want := heldSummary(t, dir, date), summaryOfTwo(windowsRead{}); got != want {
			t.Errorf("at the round after, the day's summary is\n%s\nwant\n%s", got, want)
		}
	})
}

func TestADayOfNoLineThatReadsIsSummarisedOnceUntilALineComesThatDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		dir := t.TempDir()
		const torn = "2026-10-04"
		writeFile(t, dir, "requests-"+torn+".jsonl", []byte(`{"at":"2026-10-04T09:00:00Z","requ`))
		l := ledger.Open(dir, 90*24*time.Hour, clockFrom(on(1, 9, 0)), noReadings, caps, logs.For("router"))
		stop := running(t, l)
		defer stop()

		synctest.Wait()
		if got, want := heldSummary(t, dir, torn), `{"version":8,"day":"2026-10-04","lines":1}`+"\n"; got != want {
			t.Errorf("the day's summary is\n%s\nwant one of no requests, made from its one line\n%s", got, want)
		}
		time.Sleep(3 * time.Hour)
		synctest.Wait()
		if warned := strings.Count(log.String(), `msg="request ledger lines unread"`); warned != 1 || !log.Has("level=WARN", "day="+torn, "lines=1") {
			t.Errorf("log reads\n%s\nwant the line that doesn't read warned of once, as the day was summarised, not at each round", log)
		}
		// Of a request over an hour in flight as the day ended.
		late := asked("1", on(-1, 23, 30))
		l.Note(&late)
		time.Sleep(time.Hour)
		synctest.Wait()
		stop()
		if got, want := heldSummary(t, dir, torn), summaryOf(torn, 2, windowsRead{}, on(-1, 23, 30))+"\n"; got != want {
			t.Errorf("once a line that reads came, the day's summary is\n%s\nwant it written again, of its request\n%s", got, want)
		}
	})
}

func TestASummaryThatCantBeReadIsWarnedOfAtEachRoundUntilItCanBe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		dir := t.TempDir()
		holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
		// A link to itself.
		summary := summaryFile(dir, date)
		if err := os.Symlink(filepath.Base(summary), summary); err != nil {
			t.Fatal(err)
		}
		l := ledger.Open(dir, 90*24*time.Hour, clockFrom(on(1, 10, 0)), noReadings, caps, logs.For("router"))
		stop := running(t, l)
		defer stop()

		synctest.Wait()
		time.Sleep(time.Hour)
		synctest.Wait()
		if warned := strings.Count(log.String(), `msg="can't summarise the request ledger"`); warned != 2 || !log.Has("level=WARN", "day="+date) {
			t.Errorf("log reads\n%s\nwant the summary that can't be read warned of at each of the two rounds", log)
		}
		if info, err := os.Lstat(summary); err != nil || info.Mode().Type() != fs.ModeSymlink {
			t.Fatalf("the day's summary is %v (%v), want it left as it was for the round after", info, err)
		}
		if err := os.Remove(summary); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		stop()
		if got, want := heldSummary(t, dir, date), summaryOfTwo(windowsRead{}); got != want {
			t.Errorf("once it could be read, the day's summary is\n%s\nwant\n%s", got, want)
		}
	})
}

func TestASummaryThatDoesntReadAsItsDaysIsSummarisedAgain(t *testing.T) {
	tests := []struct {
		name string
		held string
	}{
		{name: "of another day", held: summaryOf("2026-10-04", 2, windowsRead{}, on(-1, 9, 0), on(-1, 10, 0))},
		{name: "of no day", held: `{"version":1,"lines":2}`},
		{name: "cut short", held: `{"version":1,"day":`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			dir := t.TempDir()
			holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
			writeFile(t, dir, "day-"+date+".json", []byte(tt.held+"\n"))

			writeAt(t, dir, on(1, 10, 0), noReadings)
			if got, want := heldSummary(t, dir, date), summaryOfTwo(windowsRead{}); got != want {
				t.Errorf("the day's summary is\n%s\nwant it written again from its lines\n%s", got, want)
			}
			if !log.Has("level=WARN", `msg="can't read the request ledger's summary of a day; summarising it from its lines"`, "day="+date) {
				t.Errorf("log reads\n%s\nwant the summary that doesn't read as the day's warned of", log)
			}
		})
	}
}

func TestASummaryOfADayWithNoLinesThatDoesntReadAsItsOwnIsLeftAsItIs(t *testing.T) {
	tests := []struct {
		name string
		held string
	}{
		{name: "cut short", held: `{"version":2,"day":`},
		{name: "of another day", held: summaryOf("2026-10-04", 2, windowsRead{}, on(-1, 9, 0), on(-1, 10, 0))},
	}
	const left = `msg="can't read the request ledger's summary of a day; its lines are gone, so it's left as it is"`
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			dir := t.TempDir()
			writeFile(t, dir, "day-"+date+".json", []byte(tt.held))
			l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(3, 10, 0) },
				readingsOf(historyBegan, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed)), caps, logs.For("router"))

			l.SummariseEnded(on(3, 10, 0))
			l.SummariseEnded(on(3, 11, 0))
			if got, err := os.ReadFile(summaryFile(dir, date)); err != nil || string(got) != tt.held {
				t.Errorf("the day's summary is %q (%v), want it as it was, %q: what it held can't be had again", got, err, tt.held)
			}
			if warned := strings.Count(log.String(), left); warned != 1 || !log.Has("level=WARN", left, "day="+date) {
				t.Errorf("log reads\n%s\nwant the summary that doesn't read as the day's warned of once, not at each round", log)
			}
			// Changed, so it's warned of again.
			writeFile(t, dir, "day-"+date+".json", []byte(tt.held+" "))
			l.SummariseEnded(on(3, 12, 0))
			if warned := strings.Count(log.String(), left); warned != 2 {
				t.Errorf("log reads\n%s\nwant the summary warned of again once its file changed", log)
			}
		})
	}
}

func TestADamagedSummaryIsNeverReplacedByOneOfReadingsAloneAsItsLinesGo(t *testing.T) {
	tests := []struct {
		name string
		// prune runs after the round finds the summary is to be made again.
		open func(dir string, history ledger.History, prune func()) *ledger.Ledger
	}{
		{
			name: "pruned before the round looks at them, as its read of the readings begins",
			open: func(dir string, history ledger.History, prune func()) *ledger.Ledger {
				return ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, &onRead{History: history, read: prune}, caps,
					logs.For("router"))
			},
		},
		{
			name: "pruned between the round's look at them and its read of them",
			open: func(dir string, history ledger.History, prune func()) *ledger.Ledger {
				l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, history, caps, logs.For("router"))
				l.SetLooked(func(string) { prune() })
				return l
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, dir, history := stateDirs(t)
			holdLines(t, dir, date, asked("1", on(0, 9, 0)))
			writeFile(t, dir, "day-"+date+".json", []byte(`{"version":2,"day":`))
			holdReadings(t, history, date, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))

			tt.open(dir, historyIn(history), func() { removeFile(t, dir, "requests-"+date+".jsonl") }).SummariseEnded(on(1, 10, 0))
			if got := heldSummary(t, dir, date); got != `{"version":2,"day":` {
				t.Errorf("the day's summary is %q, want it as it was: none of the readings alone written over it", got)
			}
		})
	}
}

// do runs as its readings are first asked for.
type onRead struct {
	ledger.History
	read func()
	once sync.Once
}

func (o *onRead) Between(from, to time.Time, faults *dayfile.Faults) iter.Seq[readings.Reading] {
	o.once.Do(o.read)
	return o.History.Between(from, to, faults)
}

// prune runs between a round's listing and its read.
type prunedOnListing struct {
	ledger.History
	prune func()
	once  sync.Once
}

func (p *prunedOnListing) Dates() ([]string, error) {
	dates, err := p.History.Dates()
	p.once.Do(p.prune)
	return dates, err
}

// More than a week and a day before the 5th, so no summary reads it, but it makes the history cover
// the 5th.
var historyBegan = workRead(on(-9, 10, 0), "5h", 0.1, on(-9, 13, 0), quota.StatusAllowed)

func quietDay(t *testing.T, dir, history string) {
	holdLines(t, dir, "2026-10-04", asked("1", on(-1, 9, 0)))
	holdReadings(t, history, "2026-09-26", historyBegan)
	holdReadings(t, history, "2026-10-03", workRead(on(-2, 10, 0), "5h", 0.1, on(-2, 13, 0), quota.StatusAllowed))
	holdReadings(t, history, date, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))
}

var quietDayRead = windowsRead{read: true, highest: `{"5h":0.3}`, rise: `{"5h":0.3}`, resets: `[` + resetJSON("5h", on(0, 13, 0), 0.3) + `]`,
	before: `["5h"]`}

func TestADayOfNoRequestsIsWrittenFromWhatItsReadingsHoldWhereSomeNeverRead(t *testing.T) {
	file := "readings-" + date + ".jsonl"
	tests := []struct {
		name string
		lay  func(t *testing.T, history string)
	}{
		{
			name: "a file of them damaged",
			lay: func(t *testing.T, history string) {
				compressFile(t, history, file)
				data, err := os.ReadFile(filepath.Join(history, file+".gz"))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, history, file+".gz", append(data, gzipped(t, "lost\n")[:5]...))
			},
		},
		{name: "a line of them torn", lay: func(t *testing.T, history string) { appendTo(t, history, file, `{"at":"2026-10-05T11:`+"\n") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, dir, history := stateDirs(t)
			quietDay(t, dir, history)
			tt.lay(t, history)

			summariseAt(dir, history, on(1, 10, 0))
			if got, want := strings.TrimSuffix(heldSummary(t, dir, date), "\n"), `{"version":8,"day":"2026-10-05","lines":0,"accounts":[`+
				quietDayJSON("work", quietDayRead)+`]}`; got != want {
				t.Errorf("the day's summary is\n%s\nwant\n%s, from what its readings hold: they'll read no better later", got, want)
			}
		})
	}
}

func TestADayOfNoRequestsIsLeftForALaterRoundWhereItsReadingsCantBeReadForNow(t *testing.T) {
	file := "readings-" + date + ".jsonl"
	tests := []struct {
		name string
		// The trouble lasts rounds rounds. gone is whether a file is pruned between a round's
		// listing and its read.
		lay, mend func(t *testing.T, history string)
		rounds    int
		gone      bool
	}{
		{
			name: "a file of them that can't be opened", rounds: 2,
			lay: func(t *testing.T, history string) { unopenable(t, history, file) },
			mend: func(t *testing.T, history string) {
				if err := os.Chmod(filepath.Join(history, file), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{name: "a file of them gone since the round listed them", rounds: 1, lay: func(*testing.T, string) {}, mend: func(*testing.T, string) {}, gone: true},
	}
	const postponed = `msg="can't summarise the request ledger"`
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			_, dir, history := stateDirs(t)
			quietDay(t, dir, history)
			tt.lay(t, history)
			h := &prunedOnListing{History: historyIn(history), prune: func() {
				if tt.gone {
					removeFile(t, history, "readings-2026-10-03.jsonl")
				}
			}}
			l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, h, caps, logs.For("router"))

			for round := range tt.rounds {
				l.SummariseEnded(on(1, 10+round, 0))
				if got := heldSummary(t, dir, date); got != "" {
					t.Fatalf("at round %d, the day's summary is\n%s\nwant none written, its readings not read", round+1, got)
				}
			}
			if warned := strings.Count(log.String(), postponed); warned != 1 || !log.Has("level=WARN", postponed, "day="+date, "can't all be read for now") {
				t.Errorf("log reads\n%s\nwant the day left for a later round warned of once, not at each round", log)
			}
			tt.mend(t, history)
			l.SummariseEnded(on(1, 10+tt.rounds, 0))
			read := quietDayRead
			if tt.gone {
				read.before = ""
			}
			if got, want := strings.TrimSuffix(heldSummary(t, dir, date), "\n"), `{"version":8,"day":"2026-10-05","lines":0,"accounts":[`+quietDayJSON("work", read)+`]}`; got != want {
				t.Errorf("at the round after, the day's summary is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// Its files still open by name.
func unlistable(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

func TestARoundSummarisesNoDayWhileTheReadingsHistoryCantBeListed(t *testing.T) {
	log := logstest.Capture(t)
	_, dir, history := stateDirs(t)
	holdLines(t, dir, date, asked("1", on(0, 9, 0)))
	holdReadings(t, history, date, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))
	unlistable(t, history)
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, historyIn(history), caps, logs.For("router"))

	l.SummariseEnded(on(1, 10, 0))
	l.SummariseEnded(on(1, 11, 0))
	if got := heldSummary(t, dir, date); got != "" {
		t.Fatalf("the day's summary is\n%s\nwant none: a listing that failed tells of no day the history holds no readings of", got)
	}
	const unlisted = `msg="can't read the readings history; the request ledger's days are summarised once it can be"`
	if warned := strings.Count(log.String(), unlisted); warned != 1 {
		t.Errorf("log reads\n%s\nwant the history that can't be listed warned of once, not at each round", log)
	}
	if err := os.Chmod(history, 0o700); err != nil {
		t.Fatal(err)
	}
	l.SummariseEnded(on(1, 12, 0))
	read := windowsRead{read: true, highest: `{"5h":0.3}`, rise: `{"5h":0.3}`, resets: `[` + resetJSON("5h", on(0, 13, 0), 0.3) + `]`}
	if got, want := heldSummary(t, dir, date), summaryOf(date, 1, read, on(0, 9, 0))+"\n"; got != want {
		t.Errorf("once the history can be listed, the day's summary is\n%s\nwant\n%s", got, want)
	}
}

func TestARoundWarnsOfTheLedgerThatCantBeListedOnceUntilItCanBe(t *testing.T) {
	log := logstest.Capture(t)
	_, dir, history := stateDirs(t)
	holdLines(t, dir, date, asked("1", on(0, 9, 0)))
	holdReadings(t, history, date, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, historyIn(history), caps, logs.For("router"))
	unlisted := func() int { return strings.Count(log.String(), `msg="can't read the request ledger"`) }

	unlistable(t, dir)
	l.SummariseEnded(on(1, 10, 0))
	l.SummariseEnded(on(1, 11, 0))
	l.SummariseEnded(on(1, 12, 0))
	if warned := unlisted(); warned != 1 {
		t.Errorf("log reads\n%s\nwant the ledger that can't be listed warned of once over three rounds, not at each", log)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l.SummariseEnded(on(1, 13, 0))
	l.SummariseEnded(on(1, 14, 0))
	if warned := unlisted(); warned != 1 {
		t.Errorf("log reads\n%s\nwant no warning while the ledger can be listed", log)
	}
	unlistable(t, dir)
	l.SummariseEnded(on(1, 15, 0))
	l.SummariseEnded(on(1, 16, 0))
	if warned := unlisted(); warned != 2 {
		t.Errorf("log reads\n%s\nwant the ledger warned of again, once, as it can't be listed afresh", log)
	}
}

func TestADaysLinesArePrunedOnlyOnceItsSummaryIsWrittenAndStands(t *testing.T) {
	_, dir, history := stateDirs(t)
	holdLines(t, dir, date, asked("1", on(0, 9, 0)))
	holdReadings(t, history, date, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))
	unlistable(t, history)
	// A day's keep: the day is past it from the 7th.
	var at time.Time
	l := ledger.Open(dir, 24*time.Hour, func() time.Time { return at }, historyIn(history), caps, logs.For("router"))
	// It also prunes, as the writer does when it starts.
	round := func(when time.Time) {
		at = when
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		l.Run(ctx)
	}

	for day := 3; day <= 5; day++ {
		round(on(day, 10, 0))
	}
	if got := heldSummary(t, dir, date); got != "" || dayBytes(t, dir, date) == (ledger.Bytes{}) {
		t.Fatalf("the day's summary is %q, and its lines held %+v; want none written, as the history can't be listed, and its lines kept past "+
			"keeping until it is", got, dayBytes(t, dir, date))
	}
	if err := os.Chmod(history, 0o700); err != nil {
		t.Fatal(err)
	}
	round(on(6, 10, 0))
	read := windowsRead{read: true, highest: `{"5h":0.3}`, rise: `{"5h":0.3}`, resets: `[` + resetJSON("5h", on(0, 13, 0), 0.3) + `]`}
	if got, want := heldSummary(t, dir, date), summaryOf(date, 1, read, on(0, 9, 0))+"\n"; got != want || dayBytes(t, dir, date) != (ledger.Bytes{}) {
		t.Errorf("once the history can be listed, the day's summary is\n%s\nand its lines held %+v; want\n%s\nand its lines pruned, its summary written",
			got, dayBytes(t, dir, date), want)
	}
}

type swapped struct {
	ledger.History
}

func TestARoundLetsGoOfTheDaysItLeftOnceTheyreNoLongerDue(t *testing.T) {
	tests := []struct {
		name string
		// lay returns the history to open the ledger with.
		lay     func(t *testing.T, dir, history string) ledger.History
		warning string
	}{
		{
			name: "a summary of a day with no lines left as it is, as it doesn't read as the day's",
			lay: func(t *testing.T, dir, _ string) ledger.History {
				writeFile(t, dir, "day-"+date+".json", []byte(`{"version":2,"day":`))
				return readingsOf(historyBegan, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed))
			},
			warning: `msg="can't read the request ledger's summary of a day; its lines are gone, so it's left as it is"`,
		},
		{
			name: "a day of no requests left for a later round, as a file of its readings can't be opened",
			lay: func(t *testing.T, dir, history string) ledger.History {
				quietDay(t, dir, history)
				unopenable(t, history, "readings-"+date+".jsonl")
				return historyIn(history)
			},
			warning: `msg="can't summarise the request ledger"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			_, dir, history := stateDirs(t)
			held := tt.lay(t, dir, history)
			h := &swapped{History: held}
			l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, h, caps, logs.For("router"))

			l.SummariseEnded(on(1, 10, 0))
			l.SummariseEnded(on(1, 11, 0))
			// It's no longer due, then due again, so it's warned of again.
			h.History = noReadings
			l.SummariseEnded(on(1, 12, 0))
			h.History = held
			l.SummariseEnded(on(1, 13, 0))
			if warned := strings.Count(log.String(), tt.warning); warned != 2 {
				t.Errorf("log reads\n%s\nwant the day warned of once as it was left, and again once it came to be due again: %d times", log, warned)
			}
		})
	}
}

func TestADayOfNoRequestsLeftForALaterRoundIsWrittenFromWhatCanBeReadADayOn(t *testing.T) {
	log := logstest.Capture(t)
	_, dir, history := stateDirs(t)
	quietDay(t, dir, history)
	// For good, so after 24 hours the day is summarised from what could be read.
	unopenable(t, history, "readings-"+date+".jsonl")
	l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return on(1, 10, 0) }, historyIn(history), caps, logs.For("router"))

	l.SummariseEnded(on(1, 10, 0))
	l.SummariseEnded(on(2, 9, 59))
	if got := heldSummary(t, dir, date); got != "" {
		t.Fatalf("within a day of the round that first left it, the day's summary is\n%s\nwant none written", got)
	}
	l.SummariseEnded(on(2, 10, 0))
	// The week before's reading had reset by the day, so it tells of no account.
	if got, want := strings.TrimSuffix(heldSummary(t, dir, date), "\n"), `{"version":8,"day":"2026-10-05","lines":0}`; got != want {
		t.Errorf("a day on, the day's summary is\n%s\nwant it written from what could be read, none of the day's own readings\n%s", got, want)
	}
	if !log.Has("level=WARN", `msg="summarised a day of the request ledger from what of its readings could be read; the rest couldn't be for a day"`,
		"day="+date) {
		t.Errorf("log reads\n%s\nwant the day written from what could be read warned of", log)
	}
}

func TestARoundReadsTheReadingsHistoryOnceForTheDaysItSummarises(t *testing.T) {
	dir := t.TempDir()
	for day := range 3 {
		holdLines(t, dir, on(day, 0, 0).Format(time.DateOnly), asked("1", on(day, 9, 0)))
	}
	history := &counted{held: readingsOf(workRead(on(0, 9, 0), "5h", 0.2, on(0, 13, 0), quota.StatusAllowed),
		workRead(on(2, 9, 0), "5h", 0.4, on(2, 13, 0), quota.StatusAllowed))}

	writeAt(t, dir, on(4, 9, 0), history)
	read := []windowsRead{
		{read: true, highest: `{"5h":0.2}`, rise: `{"5h":0.2}`, resets: `[` + resetJSON("5h", on(0, 13, 0), 0.2) + `]`},
		{read: true, before: `["5h"]`},
		{read: true, highest: `{"5h":0.4}`, rise: `{"5h":0.4}`, resets: `[` + resetJSON("5h", on(2, 13, 0), 0.4) + `]`, before: `["5h"]`},
	}
	for day, read := range read {
		date := on(day, 0, 0).Format(time.DateOnly)
		if got, want := heldSummary(t, dir, date), summaryOf(date, 1, read, on(day, 9, 0))+"\n"; got != want {
			t.Errorf("the summary of %s is\n%s\nwant\n%s", date, got, want)
		}
	}
	if history.asked != 1 {
		t.Errorf("the readings history was asked for readings %d times, want once for the three days", history.asked)
	}
}

func TestADayTheRouterWasStoppedAsItEndedIsSummarisedByItsNextRound(t *testing.T) {
	dir := t.TempDir()
	first, second := asked("1", on(0, 23, 40)), asked("2", on(0, 23, 45))
	// The router was off as the day ended, and for two days after.
	writeAt(t, dir, on(0, 23, 50), noReadings, &first, &second)
	if got := heldSummary(t, dir, date); got != "" {
		t.Fatalf("the day was summarised before it ended, as\n%s\nwant it left until it had", got)
	}

	writeAt(t, dir, on(2, 9, 0), noReadings)
	if got, want := heldSummary(t, dir, date), summaryOf(date, 2, windowsRead{}, first.At, second.At)+"\n"; got != want {
		t.Errorf("the day's summary is\n%s\nwant it written as the router started again\n%s", got, want)
	}
	if got := heldSummary(t, dir, "2026-10-06"); got != "" {
		t.Errorf("the day after was summarised, as\n%s\nwant none: the ledger holds no lines of it", got)
	}
}

func TestARoundSummarisesADayOfNoRequestsTheReadingsHistoryTellsOf(t *testing.T) {
	read := windowsRead{read: true, highest: `{"5h":0.3}`, rise: `{"5h":0.3}`, resets: `[` + resetJSON("5h", on(0, 13, 0), 0.3) + `]`}
	reset := windowsRead{read: true, highest: `{"7d":0.64}`, rise: `{"7d":0}`, resets: `[` + resetJSON("7d", on(0, 10, 0), 0.64) + `]`, before: `["7d"]`}
	tests := []struct {
		name  string
		first string
		at    time.Time
		read  []readings.Reading
		// "" for none.
		want string
	}{
		{
			name: "an account read in it", first: "2026-10-04", at: on(1, 10, 0),
			read: []readings.Reading{historyBegan, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed)},
			want: `{"version":8,"day":"2026-10-05","lines":0,"accounts":[` + quietDayJSON("work", read) + `]}`,
		},
		{
			name:  "an account's week reset in it by its last reading's reset, nothing read in it, as when the router was stopped",
			first: "2026-10-04", at: on(2, 10, 0),
			read: []readings.Reading{historyBegan, workRead(on(-1, 12, 0), "7d", 0.64, on(0, 10, 0), quota.StatusAllowed)},
			want: `{"version":8,"day":"2026-10-05","lines":0,"accounts":[` + quietDayJSON("work", reset) + `]}`,
		},
		{
			name: "none before the first day the ledger holds, as nothing before it is in it", first: "2026-10-06", at: on(2, 10, 0),
			read: []readings.Reading{historyBegan, workRead(on(0, 10, 0), "5h", 0.3, on(0, 13, 0), quota.StatusAllowed)},
		},
		{
			name: "none where the readings history holds none of it, or of the week before it, as once it has pruned them", first: "2026-10-04", at: on(1, 10, 0),
			read: []readings.Reading{workRead(on(-12, 10, 0), "7d", 0.3, on(-8, 13, 0), quota.StatusAllowed)},
		},
		{
			name: "none where the history began within the week before it, so it holds none of the week before the history began, " +
				"as a window already at its limit as it began would read as one reached that day",
			first: "2026-10-04", at: on(1, 10, 0),
			read: []readings.Reading{workRead(on(-2, 10, 0), "5h", 1, on(-2, 13, 0), quota.StatusRejected),
				workRead(on(0, 10, 0), "7d", 1, on(3, 10, 0), quota.StatusRejected)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			dir := t.TempDir()
			first, _, _ := dayfile.Day(tt.first)
			holdLines(t, dir, tt.first, asked("1", first.Add(9*time.Hour)))
			l := ledger.Open(dir, 400*24*time.Hour, func() time.Time { return tt.at }, readingsOf(tt.read...), caps, logs.For("router"))

			l.SummariseEnded(tt.at)
			got := strings.TrimSuffix(heldSummary(t, dir, date), "\n")
			if got != tt.want {
				t.Fatalf("the day's summary is\n%s\nwant\n%s", got, tt.want)
			}
			if got == "" {
				return
			}
			wholeSeconds(t, summaryFile(dir, date))
			unopenable(t, dir, "day-"+date+".json")
			l.SummariseEnded(tt.at.Add(time.Hour))
			if n := opened(log); n != 0 || !log.Has("level=INFO", `msg="summarised a day of the request ledger"`, "day="+date, "lines=0") {
				t.Errorf("log reads\n%s\nwant the day summarised noted, and the round after reading its summary %d times, none: its stamp tells it stands", log, n)
			}
		})
	}
}

func TestTheFirstDaysOfNoRequestsAfterTheHistoryBeganAreSummarisedOfNoReadings(t *testing.T) {
	state, dir, history := stateDirs(t)
	// The history begins the day after the ledger, with work's week already at its limit.
	holdLines(t, dir, "2026-09-30", asked("1", on(-5, 9, 0)))
	for day := -4; day <= 4; day++ {
		holdReadings(t, history, on(day, 0, 0).Format(time.DateOnly), workRead(on(day, 10, 0), "7d", 1, on(10, 10, 0), quota.StatusRejected))
	}

	summariseAt(dir, history, on(5, 10, 0))
	for day := -4; day <= 3; day++ {
		if got := heldSummary(t, dir, on(day, 0, 0).Format(time.DateOnly)); got != "" {
			t.Errorf("the summary of %s is\n%s\nwant none: the history holds none of the week before it began", on(day, 0, 0).Format(time.DateOnly), got)
		}
	}
	if got := heldSummary(t, dir, "2026-10-09"); !strings.Contains(got, `"account":"work"`) || strings.Contains(got, `"limits"`) {
		t.Errorf("the summary of the 9th, the history's first day a week and a day before it, is\n%s\nwant work's day in it, at no limit reached", got)
	}
	for _, by := range []string{"a reader", "a follower"} {
		days := readerAt(state, on(5, 12, 0)).Days
		if by == "a follower" {
			days = followerOf(state, &testClock{at: on(5, 12, 0)}, caps).Days
		}
		if got := summariesJSON(t, days(on(-4, 0, 0))[:1])[0]; got != `{"version":8,"day":"2026-10-01","lines":0}` {
			t.Errorf("by %s, the history's first day is\n%s\nwant one of no accounts, its limit, reached before the history began, never read as reached that day", by, got)
		}
	}
}

func TestADayWhoseLinesAreCompressedIsSummarised(t *testing.T) {
	dir := t.TempDir()
	var lines bytes.Buffer
	for _, line := range []ledger.Line{asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0))} {
		if err := json.NewEncoder(&lines).Encode(line); err != nil {
			t.Fatal(err)
		}
	}
	// As a router from before summaries left it.
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write(lines.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "requests-"+date+".jsonl.gz"), compressed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	writeAt(t, dir, on(4, 9, 0), noReadings)
	if got, want := heldSummary(t, dir, date), summaryOfTwo(windowsRead{}); got != want {
		t.Errorf("the day's summary is\n%s\nwant\n%s", got, want)
	}
}

func TestLinesThatDontReadArePassedOverAsADayIsSummarised(t *testing.T) {
	log := logstest.Capture(t)
	dir := t.TempDir()
	holdLines(t, dir, date, asked("1", on(0, 9, 0)))
	damaged := `{"at":"2026-10-05T09:0` + "\n" + "not a line\n"
	held := filepath.Join(dir, "requests-"+date+".jsonl")
	file, err := os.OpenFile(held, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(damaged); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	holdLines(t, dir, date, asked("2", on(0, 10, 0)))
	// As a crash partway through its write leaves it.
	file, err = os.OpenFile(held, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"at":"2026-10-05T23:59:59Z","request":"3","ki`); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	writeAt(t, dir, on(1, 9, 0), noReadings)
	if got, want := heldSummary(t, dir, date), summaryOf(date, 5, windowsRead{}, theTwo...)+"\n"; got != want {
		t.Errorf("the day's summary is\n%s\nwant it of the two lines that read, made from all five\n%s", got, want)
	}
	if !log.Has("level=WARN", `msg="request ledger lines unread"`, "day="+date, "lines=3") {
		t.Errorf("log reads\n%s\nwant the three lines that don't read noted", log)
	}
}

func TestTheSummariesAreFoundByTheirDates(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"day-2026-10-05.json", "day-2026-10-03.json", "requests-2026-10-04.jsonl", "digest-2026-10-04.json.gz",
		".day-2026-10-06.json.123", "day-soon.json", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The link leads out of the ledger. Neither is a summary.
	outside := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "day-2026-10-06.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "day-2026-10-07.json"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := ledger.SummaryDates(dir)
	if want := []string{"2026-10-03", "2026-10-05"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("SummaryDates() = %q, %v; want %q", got, err, want)
	}
	if got, want := ledger.SummaryFile(dir, "2026-10-03"), summaryFile(dir, "2026-10-03"); got != want {
		t.Errorf("SummaryFile() = %q, want %q", got, want)
	}
}

func TestALedgerNotThereHoldsNoSummaries(t *testing.T) {
	if got, err := ledger.SummaryDates(filepath.Join(t.TempDir(), "ledger")); err != nil || len(got) > 0 {
		t.Errorf("SummaryDates() of a ledger not there = %q, %v; want none", got, err)
	}
}

func TestASummaryThatCantBeWrittenIsLoggedAndWrittenOnALaterRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		dir := t.TempDir()
		holdLines(t, dir, date, asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0)))
		l := ledger.Open(dir, 90*24*time.Hour, clockFrom(on(1, 0, 30)), noReadings, caps, logs.For("router"))
		stop := running(t, l)
		defer stop()
		synctest.Wait()
		// The day can't be summarised, so its lines mustn't be pruned.
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		time.Sleep(time.Hour)
		synctest.Wait()
		if !log.Has("level=WARN", `msg="can't summarise the request ledger"`, "day="+date) {
			t.Errorf("log reads\n%s\nwant the summary that couldn't be written noted", log)
		}
		if got := heldSummary(t, dir, date); got != "" {
			t.Fatalf("the day's summary is\n%s\nwant none written", got)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		stop()
		if got, want := heldSummary(t, dir, date), summaryOfTwo(windowsRead{}); got != want {
			t.Errorf("at the round after, the day's summary is\n%s\nwant\n%s", got, want)
		}
	})
}
