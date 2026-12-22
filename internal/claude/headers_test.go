package claude_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

func TestAWindowIsNamedByItsLabelOrElseItsKey(t *testing.T) {
	for key, want := range map[string]string{"5h": "Session", "7d": "Week", "7d_oi": "Fable week", "7d_new": "7d_new"} {
		if got := claude.WindowLabel(key); got != want {
			t.Errorf("WindowLabel(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestParseUsageReadsTheWindows(t *testing.T) {
	sessionReset := time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC)
	weekReset := time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		header http.Header
		want   []quota.Window
	}{
		{
			name: "every field of every window, shortest window first",
			header: header(
				"anthropic-ratelimit-unified-7d-utilization", "0.93",
				"anthropic-ratelimit-unified-7d-reset", "1790974800",
				"anthropic-ratelimit-unified-7d-status", "allowed_warning",
				"anthropic-ratelimit-unified-5h-utilization", "0.23",
				"anthropic-ratelimit-unified-5h-reset", "1790619000",
				"anthropic-ratelimit-unified-5h-status", "allowed",
			),
			want: []quota.Window{
				{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: sessionReset, Status: quota.StatusAllowed},
				{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: weekReset, Status: quota.StatusAllowedWarning},
			},
		},
		{
			name: "every known label",
			header: header(
				"anthropic-ratelimit-unified-5h-utilization", "0.1",
				"anthropic-ratelimit-unified-7d-utilization", "0.2",
				"anthropic-ratelimit-unified-7d_oi-utilization", "0.3",
				"anthropic-ratelimit-unified-7d_opus-utilization", "0.4",
				"anthropic-ratelimit-unified-7d_sonnet-utilization", "0.5",
			),
			want: []quota.Window{
				{Key: "5h", Label: "Session", Utilization: 0.1},
				{Key: "7d", Label: "Week", Utilization: 0.2},
				{Key: "7d_oi", Label: "Fable week", Utilization: 0.3},
				{Key: "7d_opus", Label: "Opus week", Utilization: 0.4},
				{Key: "7d_sonnet", Label: "Sonnet week", Utilization: 0.5},
			},
		},
		{
			name: "unknown windows discovered and labelled by key, whatever follows their length",
			header: header(
				"anthropic-ratelimit-unified-7d_new-utilization", "0.7",
				"anthropic-ratelimit-unified-7d-new-utilization", "0.8",
				"anthropic-ratelimit-unified-30d-utilization", "0.6",
				"anthropic-ratelimit-unified-7d-utilization", "0.2",
				"anthropic-ratelimit-unified-12h-utilization", "1.25",
				"anthropic-ratelimit-unified-12h-status", "rejected",
			),
			want: []quota.Window{
				{Key: "12h", Label: "12h", Utilization: 1.25, Status: quota.StatusRejected},
				{Key: "7d", Label: "Week", Utilization: 0.2},
				{Key: "7d_new", Label: "7d_new", Utilization: 0.7},
				{Key: "30d", Label: "30d", Utilization: 0.6},
				{Key: "7d-new", Label: "7d-new", Utilization: 0.8},
			},
		},
		{
			name: "a key that doesn't start with a length passed over",
			header: header(
				"anthropic-ratelimit-unified-grace-5h-utilization", "0.7",
				"anthropic-ratelimit-unified-grace-5h-status", "rejected",
				"anthropic-ratelimit-unified-slow-budget-utilization", "0.6",
				"anthropic-ratelimit-unified-5-utilization", "0.5",
				"anthropic-ratelimit-unified-5x-utilization", "0.4",
				"anthropic-ratelimit-unified-d-utilization", "0.3",
				"anthropic-ratelimit-unified-7d-utilization", "0.2",
			),
			want: []quota.Window{{Key: "7d", Label: "Week", Utilization: 0.2}},
		},
		{
			name: "extra usage never a window, nor the headers that aren't windows",
			header: header(
				"anthropic-ratelimit-unified-overage-utilization", "0.5",
				"anthropic-ratelimit-unified-overage-reset", "1790619000",
				"anthropic-ratelimit-unified-overage-status", "rejected",
				"anthropic-ratelimit-unified-overage-disabled-reason", "out_of_credits",
				"anthropic-ratelimit-unified-status", "allowed",
				"anthropic-ratelimit-unified-reset", "1790619000",
				"anthropic-ratelimit-unified-representative-claim", "five_hour",
				"anthropic-ratelimit-unified-fallback-percentage", "0.5",
				"anthropic-ratelimit-requests-remaining", "10",
				"anthropic-ratelimit-unified-5h-utilization", "0.23",
			),
			want: []quota.Window{{Key: "5h", Label: "Session", Utilization: 0.23}},
		},
		{
			name: "windows without a readable utilization dropped",
			header: header(
				"anthropic-ratelimit-unified-5h-reset", "1790619000",
				"anthropic-ratelimit-unified-5h-status", "allowed",
				"anthropic-ratelimit-unified-7d-utilization", "",
				"anthropic-ratelimit-unified-7d_oi-utilization", "high",
				"anthropic-ratelimit-unified-7d_opus-utilization", "NaN",
				"anthropic-ratelimit-unified-7d_sonnet-utilization", "+Inf",
				"anthropic-ratelimit-unified-30d-utilization", "0",
			),
			want: []quota.Window{{Key: "30d", Label: "30d", Utilization: 0}},
		},
		{
			name: "unreadable reset left unknown",
			header: header(
				"anthropic-ratelimit-unified-5h-utilization", "0.23",
				"anthropic-ratelimit-unified-5h-reset", "tomorrow",
			),
			want: []quota.Window{{Key: "5h", Label: "Session", Utilization: 0.23}},
		},
		{
			name: "mixed-case header names",
			header: http.Header{
				"ANTHROPIC-RATELIMIT-UNIFIED-5H-UTILIZATION":      {"0.23"},
				"Anthropic-RateLimit-Unified-5h-Reset":            {"1790619000"},
				"anthropic-ratelimit-unified-5h-STATUS":           {"allowed"},
				"Anthropic-Ratelimit-Unified-7D_OI-Utilization":   {"0.05"},
				"anthropic-ratelimit-unified-OVERAGE-utilization": {"0.5"},
			},
			want: []quota.Window{
				{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: sessionReset, Status: quota.StatusAllowed},
				{Key: "7d_oi", Label: "Fable week", Utilization: 0.05},
			},
		},
		{
			name:   "no usage headers",
			header: header("content-type", "application/json"),
			want:   nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := claude.ParseUsage(tt.header).Windows; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseUsage().Windows =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestParseUsageReadsExtraUsage(t *testing.T) {
	reset := time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC)
	tests := []struct {
		name   string
		header http.Header
		want   quota.ExtraUsage
	}{
		{
			name: "every field given",
			header: header(
				"anthropic-ratelimit-unified-overage-status", "allowed_warning",
				"anthropic-ratelimit-unified-overage-utilization", "0.42",
				"anthropic-ratelimit-unified-overage-reset", "1790619000",
			),
			want: quota.ExtraUsage{Status: quota.StatusAllowedWarning, Utilization: new(0.42), ResetsAt: reset},
		},
		{
			name: "none used, which is given",
			header: header(
				"anthropic-ratelimit-unified-overage-status", "allowed",
				"anthropic-ratelimit-unified-overage-utilization", "0",
			),
			want: quota.ExtraUsage{Status: quota.StatusAllowed, Utilization: new(0.0)},
		},
		{
			name:   "the status alone, as an account without extra usage gives it",
			header: header("anthropic-ratelimit-unified-overage-status", "rejected"),
			want:   quota.ExtraUsage{Status: quota.StatusRejected},
		},
		{
			name:   "the utilization alone",
			header: header("anthropic-ratelimit-unified-overage-utilization", "1.25"),
			want:   quota.ExtraUsage{Utilization: new(1.25)},
		},
		{
			name:   "the reset alone",
			header: header("anthropic-ratelimit-unified-overage-reset", "1790619000"),
			want:   quota.ExtraUsage{ResetsAt: reset},
		},
		{
			name:   "a status as given, though no window's is so",
			header: header("anthropic-ratelimit-unified-overage-status", "paused"),
			want:   quota.ExtraUsage{Status: "paused"},
		},
		{
			name: "an unreadable utilization left out, the rest read",
			header: header(
				"anthropic-ratelimit-unified-overage-status", "allowed",
				"anthropic-ratelimit-unified-overage-utilization", "high",
				"anthropic-ratelimit-unified-overage-reset", "1790619000",
			),
			want: quota.ExtraUsage{Status: quota.StatusAllowed, ResetsAt: reset},
		},
		{
			name:   "a utilization that isn't finite left out",
			header: header("anthropic-ratelimit-unified-overage-utilization", "NaN"),
			want:   quota.ExtraUsage{},
		},
		{
			name:   "an infinite utilization left out",
			header: header("anthropic-ratelimit-unified-overage-utilization", "+Inf"),
			want:   quota.ExtraUsage{},
		},
		{
			name: "an unreadable reset left out, the rest read",
			header: header(
				"anthropic-ratelimit-unified-overage-status", "allowed",
				"anthropic-ratelimit-unified-overage-utilization", "0.42",
				"anthropic-ratelimit-unified-overage-reset", "tomorrow",
			),
			want: quota.ExtraUsage{Status: quota.StatusAllowed, Utilization: new(0.42)},
		},
		{
			name:   "a reset in a form the windows' never come in left out",
			header: header("anthropic-ratelimit-unified-overage-reset", "2026-09-28T18:10:00Z"),
			want:   quota.ExtraUsage{},
		},
		{
			name: "empty fields left out",
			header: header(
				"anthropic-ratelimit-unified-overage-status", "",
				"anthropic-ratelimit-unified-overage-utilization", "",
				"anthropic-ratelimit-unified-overage-reset", "",
			),
			want: quota.ExtraUsage{},
		},
		{
			name: "mixed-case header names",
			header: http.Header{
				"ANTHROPIC-RATELIMIT-UNIFIED-OVERAGE-STATUS":      {"allowed"},
				"Anthropic-Ratelimit-Unified-Overage-Utilization": {"0.42"},
				"anthropic-ratelimit-unified-OVERAGE-reset":       {"1790619000"},
			},
			want: quota.ExtraUsage{Status: quota.StatusAllowed, Utilization: new(0.42), ResetsAt: reset},
		},
		{
			name: "the headers that aren't its fields passed over",
			header: header(
				"anthropic-ratelimit-unified-overage-disabled-reason", "out_of_credits",
				"anthropic-ratelimit-unified-status", "rejected",
				"anthropic-ratelimit-unified-reset", "1790619000",
				"anthropic-ratelimit-unified-5h-utilization", "0.23",
				"anthropic-ratelimit-unified-5h-status", "allowed",
			),
			want: quota.ExtraUsage{},
		},
		{
			name:   "no usage headers",
			header: header("content-type", "application/json"),
			want:   quota.ExtraUsage{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := claude.ParseUsage(tt.header).Extra; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseUsage().Extra = %s, want %s", extraText(got), extraText(tt.want))
			}
		})
	}
}

func TestExtraUsageUnreadableNeverFailsTheWindows(t *testing.T) {
	got := claude.ParseUsage(header(
		"anthropic-ratelimit-unified-overage-status", "",
		"anthropic-ratelimit-unified-overage-utilization", "high",
		"anthropic-ratelimit-unified-overage-reset", "tomorrow",
		"anthropic-ratelimit-unified-5h-utilization", "0.23",
		"anthropic-ratelimit-unified-5h-reset", "1790619000",
		"anthropic-ratelimit-unified-5h-status", "allowed",
	))
	want := quota.Usage{Windows: []quota.Window{{
		Key: "5h", Label: "Session", Utilization: 0.23,
		ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC), Status: quota.StatusAllowed,
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseUsage() = %+v, want %+v", got, want)
	}
}

func TestALedgerLinesLimitsGiveTheWindowsItsAnswersHeadersDid(t *testing.T) {
	limits := map[string]string{
		"5h-utilization": "0.23", "5h-reset": "1790619000", "5h-status": "allowed",
		"7d-utilization": "0.93", "7d-reset": "1790974800",
		"7d_oi-utilization":   "high",
		"overage-utilization": "0.5", "overage-status": "rejected",
		"grace-5h-utilization": "0.7", "slow-budget-utilization": "0.6",
		"status": "allowed", "reset": "1790619000", "representative-claim": "five_hour",
	}
	want := []quota.Window{
		{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC), Status: quota.StatusAllowed},
		{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC)},
	}
	if got := claude.LimitWindows(limits); !reflect.DeepEqual(got, want) {
		t.Errorf("LimitWindows() =\n%+v\nwant\n%+v", got, want)
	}
	if got := claude.LimitWindows(nil); got != nil {
		t.Errorf("LimitWindows(nil) = %+v, want none", got)
	}
}

// A line's windows kept, as a reader that holds the line keeps them, are
// the windows LimitWindows reads of its limits, each as it was: its key,
// label, use, status, and its reset, the zero time where it said none; each
// kept in 32 bytes, a fifth of a quota.Window.
func TestALedgerLinesWindowsKeptAreTheWindowsItsLimitsGive(t *testing.T) {
	if size := unsafe.Sizeof(claude.KeptWindow{}); size > 32 {
		t.Errorf("a window kept takes %d bytes, want 32 at most", size)
	}
	for _, limits := range []map[string]string{
		{"5h-utilization": "0.23", "5h-reset": "1790619000", "5h-status": "allowed", "7d-utilization": "0.93", "7d-reset": "1790974800", "status": "allowed"},
		{"7d-utilization": "0.97", "7d_oi-utilization": "0.4", "7d_oi-status": "rejected"},
		nil,
	} {
		var got []quota.Window
		for _, k := range claude.KeptWindows(limits) {
			got = append(got, k.Window())
		}
		if want := claude.LimitWindows(limits); !reflect.DeepEqual(got, want) {
			t.Errorf("KeptWindows(%v), as kept, are\n%+v\nwant\n%+v", limits, got, want)
		}
	}
}

// A window kept is stored as its key, status, use and reset, each by a
// short key, every zero left out, its reset none where the header said
// none, apart from one at the epoch; and read back, it's the window kept it
// was.
func TestAWindowKeptIsStoredByShortKeysAndReadBackAsItWas(t *testing.T) {
	tests := []struct {
		name   string
		limits map[string]string
		want   string
	}{
		{name: "every field said", limits: map[string]string{"5h-utilization": "0.23", "5h-reset": "1790619000", "5h-status": "allowed"},
			want: `{"k":"5h","s":"allowed","u":0.23,"r":1790619000}`},
		{name: "no status said", limits: map[string]string{"7d-utilization": "0.97", "7d-reset": "1790974800"}, want: `{"k":"7d","u":0.97,"r":1790974800}`},
		{name: "no reset said", limits: map[string]string{"7d_oi-utilization": "0.4", "7d_oi-status": "rejected"}, want: `{"k":"7d_oi","s":"rejected","u":0.4}`},
		{name: "none used, resetting at the epoch", limits: map[string]string{"5h-utilization": "0", "5h-reset": "0"}, want: `{"k":"5h","r":0}`},
		{name: "resetting before the epoch", limits: map[string]string{"5h-utilization": "1.5", "5h-reset": "-86400"}, want: `{"k":"5h","u":1.5,"r":-86400}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kept := claude.KeptWindows(tt.limits)
			if len(kept) != 1 {
				t.Fatalf("KeptWindows(%v) keeps %d windows, want one", tt.limits, len(kept))
			}
			got, err := json.Marshal(kept[0])
			if err != nil || string(got) != tt.want {
				t.Fatalf("stored as %s, %v, want %s", got, err, tt.want)
			}
			var back claude.KeptWindow
			if err := json.Unmarshal(got, &back); err != nil || back != kept[0] {
				t.Errorf("%s read back as %+v, %v, want %+v", got, back.Window(), err, kept[0].Window())
			}
		})
	}
}

// Each key of a window kept's stored form reads back into a window kept that
// writes it again as it was, and each is a window kept otherwise than every
// other: so nothing stored is lost between the file and the window.
func TestEachKeyOfAWindowKeptsStoredFormIsKept(t *testing.T) {
	stored := []string{`{}`, `{"k":"5h"}`, `{"s":"allowed"}`, `{"u":0.5}`, `{"r":0}`, `{"r":1790619000}`}
	read := make([]claude.KeptWindow, len(stored))
	for i, s := range stored {
		if err := json.Unmarshal([]byte(s), &read[i]); err != nil {
			t.Fatalf("reading %s: %v", s, err)
		}
		if again, err := json.Marshal(read[i]); err != nil || string(again) != s {
			t.Errorf("%s read back writes as %s, %v, want it as it was", s, again, err)
		}
		for j := range i {
			if read[j] == read[i] {
				t.Errorf("%s reads back as %s does, want each otherwise", s, stored[j])
			}
		}
	}
}

// A ledger line's limits give each window as its answer read it, in
// LimitWindows' order: its key, its use, its reset, zero where the answer
// didn't say, and how far it held its account back, its reserve the one
// given.
func TestALedgerLinesLimitsGiveEachWindowAsItsAnswerReadIt(t *testing.T) {
	resets := time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC)
	fiveHour := func(use, status string) map[string]string {
		return map[string]string{"5h-utilization": use, "5h-reset": "1790619000", "5h-status": status}
	}
	tests := []struct {
		name   string
		limits map[string]string
		want   []claude.WindowRead
	}{
		{name: "under both its cap and its limit", limits: fiveHour("0.5", "allowed"),
			want: []claude.WindowRead{{Key: "5h", Use: 0.5, Resets: resets, Held: score.NotHeld}}},
		{name: "at its reserve", limits: fiveHour("0.95", "allowed"),
			want: []claude.WindowRead{{Key: "5h", Use: 0.95, Resets: resets, Held: score.HeldAtCap}}},
		{name: "spent", limits: fiveHour("1.0", "allowed"),
			want: []claude.WindowRead{{Key: "5h", Use: 1, Resets: resets, Held: score.HeldAtLimit}}},
		{name: "refused short of its cap", limits: fiveHour("0.6", "rejected"),
			want: []claude.WindowRead{{Key: "5h", Use: 0.6, Resets: resets, Held: score.HeldAtLimit}}},
		{name: "with no reset", limits: map[string]string{"7d-utilization": "0.97"},
			want: []claude.WindowRead{{Key: "7d", Use: 0.97, Held: score.HeldAtCap}}},
		{name: "two windows, each judged", limits: map[string]string{"7d-utilization": "0.3", "5h-utilization": "0.96", "5h-reset": "1790619000"},
			want: []claude.WindowRead{{Key: "5h", Use: 0.96, Resets: resets, Held: score.HeldAtCap}, {Key: "7d", Use: 0.3, Held: score.NotHeld}}},
		{name: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := claude.WindowsRead(tt.limits, 0.05); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("WindowsRead(%v, 0.05) =\n%+v\nwant\n%+v", tt.limits, got, tt.want)
			}
			if got := claude.WindowsReadOf(claude.KeptWindows(tt.limits), 0.05); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("WindowsReadOf(KeptWindows(%v), 0.05) =\n%+v\nwant\n%+v", tt.limits, got, tt.want)
			}
		})
	}
}

// A ledger line's limits, as Count keeps them off its answer's headers, give
// the answer's status as the overall status gave it: none where it gave
// none, a window's own status not the answer's.
func TestALedgerLinesLimitsGiveTheStatusItsAnswersHeadersDid(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		want   quota.Status
	}{
		{name: "allowed", header: header("anthropic-ratelimit-unified-status", "allowed"), want: quota.StatusAllowed},
		{name: "near a limit, beside a window's own", want: quota.StatusAllowedWarning,
			header: header("anthropic-ratelimit-unified-status", "allowed_warning", "anthropic-ratelimit-unified-5h-status", "allowed")},
		{name: "rejected", header: header("anthropic-ratelimit-unified-status", "rejected"), want: quota.StatusRejected},
		{name: "a window's alone", header: header("anthropic-ratelimit-unified-5h-status", "rejected")},
		{name: "none", header: header()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, reply := (claude.Provider{}).Count(tt.header, strings.NewReader(""), func(int) {})
			if got := claude.LimitStatus(reply.Limits); got != tt.want {
				t.Errorf("LimitStatus(%v) = %q, want %q", reply.Limits, got, tt.want)
			}
		})
	}
}

func TestALedgerLineKeepsTheUsageHeadersThatArentWindows(t *testing.T) {
	h := header("anthropic-ratelimit-unified-grace-5h-utilization", "0.7", "anthropic-ratelimit-unified-slow-budget-status", "allowed")
	want := map[string]string{"grace-5h-utilization": "0.7", "slow-budget-status": "allowed"}
	if _, reply := (claude.Provider{}).Count(h, strings.NewReader(""), func(int) {}); !reflect.DeepEqual(reply.Limits, want) {
		t.Errorf("Count() keeps the limits %v, want %v", reply.Limits, want)
	}
}

// extraText gives extra usage as JSON, its utilization's value rather than
// its address.
func extraText(e quota.ExtraUsage) string {
	data, err := json.Marshal(e)
	if err != nil {
		return err.Error()
	}
	return string(data)
}

// header builds a response header from name, value pairs.
func header(pairs ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(pairs); i += 2 {
		h.Set(pairs[i], pairs[i+1])
	}
	return h
}
