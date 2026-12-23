package status_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

// policy scores the windows as Claude's are: the session and the week apply
// to every model, the week is perishable, and the session's reset decides
// between accounts scoring near enough equal.
var policy = score.Policy{Shared: []string{"5h", "7d"}, Perishable: "7d", Tiebreak: "5h", Started: "5h", Pressure: "5h"}

func TestCollect(t *testing.T) {
	now := time.Date(2026, 9, 28, 14, 12, 0, 0, time.FixedZone("UTC+1", 60*60))
	workUsage := quota.Usage{
		Windows: []quota.Window{
			{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC)},
			{Key: "7d", Label: "Week", Utilization: 0.5, ResetsAt: time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC)},
		},
		Failures: []quota.Failure{{Label: "Fable", Window: "7d_oi", Error: "HTTP 529 · Overloaded"}},
	}
	prober := &fakeProber{results: map[string]probeResult{
		"test-token-work": {usage: workUsage},
		"test-token-side": {err: claudetest.ErrTokenRefused},
	}}
	collector := status.Collector{
		Prober: prober,
		Policy: policy,
		Token:  tokenstest.Files{"work": "test-token-work", "side": " test-token-side\n"}.Read,
		Taken:  tokenstest.Taken{}.Read,
		Now:    func() time.Time { return now },
	}

	got := collector.Collect(t.Context(), accounts)
	want := status.Document{
		GeneratedAt: now.UTC(),
		Source:      "probe",
		Best:        "work",
		Accounts: []status.Account{
			{ID: "work", Label: "Work", TokenSet: true, FetchedAt: now.UTC(), Usage: workUsage},
			{ID: "personal", Label: "Personal", TokenSet: false, Error: tokenstest.Missing("personal").Error()},
			{ID: "side", Label: "Side", TokenSet: true, Error: "HTTP 401 · Invalid bearer token", RefusedRead: quota.TokenRefused},
		},
	}.WorkedOut(policy)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Collect() =\n%+v\nwant\n%+v", got, want)
	}
	if session := got.Accounts[0].Windows[0]; session.Pace == nil || session.Allowance.Per != quota.PerHour || len(got.Pool.Windows) != 2 || len(got.ComingUp) == 0 {
		t.Errorf("Collect() = %+v, want the session's even pace and allowance, the pool's windows and what's coming up worked out", got)
	}
	if got, want := prober.probed(), []string{"test-token-side", "test-token-work"}; !slices.Equal(got, want) {
		t.Errorf("probed tokens %q, want %q", got, want)
	}
}

func TestCollectGivesThePrimaryAndTheWindowsAtEachReserve(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: now.Add(5 * time.Hour)}
	week := func(utilization float64) quota.Window {
		return quota.Window{Key: "7d", Label: "Week", Utilization: utilization, ResetsAt: now.Add(24 * time.Hour)}
	}
	collector := status.Collector{
		Prober: &fakeProber{results: map[string]probeResult{
			"test-token-work": withWindows(session, week(0.93)),
			"test-token-side": withWindows(session, week(0.97)),
		}},
		Policy: policy,
		Token:  tokenstest.Files{"work": "test-token-work", "side": "test-token-side"}.Read,
		Taken:  tokenstest.Taken{}.Read,
		Now:    func() time.Time { return now },
	}
	accounts := []config.Account{
		{ID: "work", Label: "Work", Primary: true, Reserve: 0.1},
		{ID: "personal", Label: "Personal", Reserve: 0.05},
		{ID: "side", Label: "Side"},
	}

	doc := collector.Collect(t.Context(), accounts)
	if doc.Primary != "work" {
		t.Errorf("Collect().Primary = %q, want work, the account marked primary", doc.Primary)
	}
	want := map[string]status.Account{
		"work":     {ID: "work", Label: "Work", Primary: true, Reserve: 0.1, AtReserve: []string{"7d"}},
		"personal": {ID: "personal", Label: "Personal", Reserve: 0.05},
		"side":     {ID: "side", Label: "Side"},
	}
	for _, got := range doc.Accounts {
		w := want[got.ID]
		if got.Primary != w.Primary || got.Reserve != w.Reserve || !slices.Equal(got.AtReserve, w.AtReserve) {
			t.Errorf("account %s is primary %v, reserve %v, at its reserve in %q; want %v, %v, %q",
				got.ID, got.Primary, got.Reserve, got.AtReserve, w.Primary, w.Reserve, w.AtReserve)
		}
	}
	if doc.Best != "side" {
		t.Errorf("Collect().Best = %q, want side: work's quota would need using first, but its week has reached its reserve", doc.Best)
	}
}

func TestAnAccountsWindowsProjected(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	// The session began two hours ago, 30% used: its use since it started
	// ends it at 75%. The week and Fable's began five days ago, 50% used:
	// their use since they started ends them at 70%.
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.3, ResetsAt: now.Add(3 * time.Hour)}
	week := quota.Window{Key: "7d", Label: "Week", Utilization: 0.5, ResetsAt: now.Add(2 * 24 * time.Hour)}
	fable := quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 0.5, ResetsAt: now.Add(2 * 24 * time.Hour)}
	sinceStarted := func(atReset float64) status.Heading {
		return status.Heading{Kind: score.OnPace, AtReset: atReset}
	}
	// recent is the window's recent rate, over the last half hour.
	recent := func(key string, rate float64) status.Rate {
		return status.Rate{Window: key, Rate: rate, Since: now.Add(-30 * time.Minute)}
	}
	tests := []struct {
		name   string
		rates  []status.Rate
		window quota.Window
		want   status.Heading
	}{
		{
			name:   "the session, at its recent rate, running out",
			rates:  []status.Rate{recent("5h", 0.3)},
			window: session,
			want:   status.Heading{Kind: score.RunsOut, At: now.Add(2*time.Hour + 20*time.Minute), Recent: true},
		},
		{
			name:   "the session, at its recent rate, though its use since it started ends it more used",
			rates:  []status.Rate{recent("5h", 0.05)},
			window: session,
			want:   status.Heading{Kind: score.OnPace, AtReset: 0.45, Recent: true},
		},
		{name: "the session, without a recent rate, at its use since it started", window: session, want: sinceStarted(0.75)},
		{
			name:   "the week, at its use since it started, though its recent rate has it run out sooner",
			rates:  []status.Rate{recent("5h", 0.3), recent("7d", 0.03)},
			window: week,
			want:   sinceStarted(0.7),
		},
		{
			name:   "the week, at its use since it started, though its recent rate ends it more used",
			rates:  []status.Rate{recent("7d", 0.01)},
			window: week,
			want:   sinceStarted(0.7),
		},
		{
			name:   "the week, without a recent rate, at its use since it started",
			rates:  []status.Rate{recent("5h", 0.3)},
			window: week,
			want:   sinceStarted(0.7),
		},
		{
			name:   "a model's own week, at its use since it started, though its recent rate has it run out sooner",
			rates:  []status.Rate{recent("7d_oi", 0.03)},
			window: fable,
			want:   sinceStarted(0.7),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := status.Account{ID: "work", Windows: []quota.Window{session, week, fable}, Rates: tt.rates}
			got := a.Project(tt.window, now, policy)
			if got.Kind != tt.want.Kind || math.Abs(got.AtReset-tt.want.AtReset) > 1e-9 || !got.At.Equal(tt.want.At) || got.Recent != tt.want.Recent {
				t.Errorf("Project() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWhereAnAccountsWindowRunsOut(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	// The session, 58% used, at 30% an hour lately, reaches its limit in 1h
	// 24m and a 10% reserve in 1h 4m, before it resets in three.
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.58, ResetsAt: now.Add(3 * time.Hour)}
	pressed := status.Pressure{Window: "5h", Rate: 0.3, Recent: true}
	rates := []status.Rate{{Window: "5h", Rate: 0.3, Since: now.Add(-30 * time.Minute)}}
	tests := []struct {
		name        string
		reserve     float64
		pin         []string
		window      quota.Window
		want        time.Time
		wantReserve bool
		wantOK      bool
	}{
		{name: "at its limit, without a reserve", window: session, want: now.Add(84 * time.Minute), wantOK: true},
		{name: "where its reserve starts, which holds it back", reserve: 0.1, window: session, want: now.Add(64 * time.Minute), wantReserve: true, wantOK: true},
		{name: "at its limit, the pin spending its reserve", reserve: 0.1, pin: []string{"work"}, window: session, want: now.Add(84 * time.Minute), wantOK: true},
		{name: "not before it resets", reserve: 0.1, window: quota.Window{Key: "5h", Label: "Session", Utilization: 0.1, ResetsAt: now.Add(time.Hour)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := status.Account{ID: "work", Reserve: tt.reserve, Windows: []quota.Window{tt.window}, Pressure: pressed, Rates: rates}
			doc := status.Document{Pin: status.Pin{Accounts: tt.pin}, Accounts: []status.Account{a}}
			got, ok := doc.RunsOut(a, tt.window, now, policy)
			if ok != tt.wantOK || !got.At.Round(time.Second).Equal(tt.want) || (ok && got.Reserve != tt.wantReserve) {
				t.Errorf("RunsOut() = %+v, %v, want at %s, at the reserve %v, %v", got, ok, tt.want, tt.wantReserve, tt.wantOK)
			}
			if ok && (!got.Recent || !got.Since.Equal(now.Add(-30*time.Minute))) {
				t.Errorf("RunsOut() goes by %+v, want the recent rate the words say", got.Heading)
			}
			c := score.Candidate{ID: a.ID, Windows: a.Windows, Reserve: tt.reserve, Rate: pressed.Rate}
			if doc.Pin.Has(a.ID) {
				c.Reserve = 0
			}
			if p := (score.Policy{Pressure: "5h"}).PressureOf(c, now); ok && !got.At.Round(time.Second).Equal(p.RunsOut.Round(time.Second)) {
				t.Errorf("RunsOut() is at %s, want %s, where the router's pressure has it run out", got.At, p.RunsOut)
			}
		})
	}
}

func TestAProjectionStaysPutWhileTheDocumentDoes(t *testing.T) {
	read := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	// The session, 58% used two hours in, heads at its pace for 97% by its
	// reset in three, and at 30% an hour lately reaches its limit in 1h 24m;
	// the week, used at its pace, runs out in a day, and as the forecast
	// plays it, at 1% an hour, in 20 hours.
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.58, ResetsAt: read.Add(3 * time.Hour)}
	week := quota.Window{Key: "7d", Label: "Week", Utilization: 0.8, ResetsAt: read.Add(4 * 24 * time.Hour)}
	paced := status.Account{ID: "work", FetchedAt: read.Add(-time.Minute), Windows: []quota.Window{session, week}}
	rated := paced
	rated.Rates = []status.Rate{{Window: "5h", Rate: 0.3, Since: read.Add(-30 * time.Minute)}, {Window: "7d", Fast: 0.01}}
	forecast := status.Document{GeneratedAt: read, Demand: &status.Demand{Day: 0.01}, Accounts: []status.Account{rated}}
	for _, doc := range []status.Document{
		{GeneratedAt: read, Accounts: []status.Account{paced}},
		{GeneratedAt: read, Accounts: []status.Account{rated}},
		forecast,
		forecast.WorkedOut(policy),
	} {
		a := doc.Accounts[0]
		for _, w := range a.Windows {
			first, ok := doc.RunsOut(a, w, read, policy)
			heading := doc.Project(a, w, read, policy)
			for _, later := range []time.Duration{time.Second, 10 * time.Minute} {
				again, stillOK := doc.RunsOut(a, w, read.Add(later), policy)
				if ok != stillOK || !again.At.Equal(first.At) {
					t.Errorf("%s's %s runs out at %v, %v as read, and at %v, %v %s later, want it put", a.ID, w.Key, first.At, ok, again.At, stillOK, later)
				}
				if got := doc.Project(a, w, read.Add(later), policy); got != heading {
					t.Errorf("%s's %s heads for %+v as read, and %+v %s later, want it put", a.ID, w.Key, heading, got, later)
				}
			}
		}
	}
	doc := status.Document{GeneratedAt: read, Accounts: []status.Account{paced}}
	if got := doc.Project(paced, session, session.ResetsAt, policy); got != (status.Heading{}) {
		t.Errorf("once its session has reset, it heads for %+v, want nowhere", got)
	}
}

func TestAnAccountAsItStands(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	running := quota.Window{Key: "5h", Label: "Session", Utilization: 0.95, ResetsAt: now.Add(time.Hour), Status: quota.StatusAllowedWarning}
	lapsed := quota.Window{Key: "5h", Label: "Session", Utilization: 0.95, ResetsAt: now.Add(-time.Minute), Status: quota.StatusAllowedWarning}
	empty := quota.Window{Key: "5h", Label: "Session"}
	week := quota.Window{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: now.Add(24 * time.Hour), Status: quota.StatusAllowedWarning}
	tests := []struct {
		name    string
		read    []quota.Window
		reserve float64
		// want are its windows as they stand, wantLapsed those that have
		// lapsed, and wantAtReserve those at its reserve.
		want          []quota.Window
		wantLapsed    []string
		wantAtReserve []string
	}{
		{name: "as read, while its session runs", read: []quota.Window{running, week}, want: []quota.Window{running, week}},
		{
			name:       "its session empty once it has lapsed, its week as read",
			read:       []quota.Window{lapsed, week},
			want:       []quota.Window{empty, week},
			wantLapsed: []string{"5h"},
		},
		{
			name:          "at its reserve in its week, and not in its session, which has lapsed",
			read:          []quota.Window{lapsed, week},
			reserve:       0.1,
			want:          []quota.Window{empty, week},
			wantLapsed:    []string{"5h"},
			wantAtReserve: []string{"7d"},
		},
		{
			name:          "at its reserve in both while its session runs",
			read:          []quota.Window{running, week},
			reserve:       0.1,
			want:          []quota.Window{running, week},
			wantAtReserve: []string{"5h", "7d"},
		},
		{name: "nothing, with nothing read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := slices.Clone(tt.read)
			a := status.Account{ID: "work", Label: "Work", Reserve: tt.reserve, TokenSet: true, Windows: read}

			got := a.AsOf(policy, now)
			if !slices.Equal(got.Windows, tt.want) || !slices.Equal(got.Lapsed, tt.wantLapsed) || !slices.Equal(got.AtReserve, tt.wantAtReserve) {
				t.Errorf("AsOf() reads %+v, lapsed %q, at its reserve %q; want %+v, %q, %q",
					got.Windows, got.Lapsed, got.AtReserve, tt.want, tt.wantLapsed, tt.wantAtReserve)
			}
			for _, w := range got.Windows {
				if got.HasLapsed(w.Key, now, policy) != slices.Contains(tt.wantLapsed, w.Key) {
					t.Errorf("HasLapsed(%s) = %v, want %v", w.Key, got.HasLapsed(w.Key, now, policy), !got.HasLapsed(w.Key, now, policy))
				}
			}
			if !slices.Equal(read, tt.read) {
				t.Errorf("the account's windows as read became %+v, want them as they were", read)
			}
		})
	}
}

// A window lapses on the clock: read running, the session has lapsed on the
// tick after it resets, before it's read again, though nothing noted it; a
// week reset by then hasn't, as no request need start it.
func TestAWindowHasLapsedAtNowThoughItWasReadRunning(t *testing.T) {
	read := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: read.Add(time.Hour)}
	week := quota.Window{Key: "7d", Label: "Week", Utilization: 0.3, ResetsAt: read.Add(time.Hour)}
	a := status.Account{ID: "work", TokenSet: true, FetchedAt: read, Windows: []quota.Window{session, week}}.AsOf(policy, read)
	tests := []struct {
		name string
		now  time.Time
		w    quota.Window
		want bool
	}{
		{name: "the session, the tick before it resets", now: session.ResetsAt.Add(-time.Second), w: session},
		{name: "the session, the tick after it resets", now: session.ResetsAt.Add(time.Second), w: session, want: true},
		{name: "the week, the tick after it resets", now: week.ResetsAt.Add(time.Second), w: week},
	}
	for _, tt := range tests {
		if got := a.HasLapsed(tt.w.Key, tt.now, policy); got != tt.want {
			t.Errorf("%s: HasLapsed() = %t, want %t", tt.name, got, tt.want)
		}
	}
}

func TestAnAccountsWindowByItsKey(t *testing.T) {
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.23}
	week := quota.Window{Key: "7d", Label: "Week", Utilization: 0.93}
	a := status.Account{ID: "work", Windows: []quota.Window{session, week}}
	tests := []struct {
		key    string
		want   quota.Window
		wantOK bool
	}{
		{key: "5h", want: session, wantOK: true},
		{key: "7d", want: week, wantOK: true},
		{key: "7d_oi"},
	}
	for _, tt := range tests {
		if got, ok := a.Window(tt.key); got != tt.want || ok != tt.wantOK {
			t.Errorf("Window(%q) = %+v, %v; want %+v, %v", tt.key, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestCollectLogsEachAccount(t *testing.T) {
	log := logstest.Capture(t)
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	collector := status.Collector{
		Prober: &fakeProber{results: map[string]probeResult{
			"test-token-work": {usage: quota.Usage{
				Windows: []quota.Window{
					{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: now.Add(5 * time.Hour)},
					{Key: "7d", Label: "Week", Utilization: 0.5, ResetsAt: now.Add(72 * time.Hour)},
				},
				Failures: []quota.Failure{{Label: "Fable", Window: "7d_oi", Error: "HTTP 529 · Overloaded"}},
			}},
			"test-token-side": {err: errors.New("HTTP 401 · Invalid bearer token")},
		}},
		Policy: policy,
		Token:  tokenstest.Files{"work": "test-token-work", "side": "test-token-side"}.Read,
		Taken:  tokenstest.Taken{}.Read,
		Now:    func() time.Time { return now },
	}

	collector.Collect(t.Context(), accounts)
	for _, want := range [][]string{
		{"level=DEBUG", `msg="probed account" component=status`, "account=work", "duration=", "windows=2"},
		{"level=WARN", `msg="window unread" component=status`, "account=work", "window=7d_oi", `error="HTTP 529 · Overloaded"`},
		{"level=DEBUG", `msg="not probed: no usable token" component=status`, "account=personal", `error="` + tokenstest.Missing("personal").Error() + `"`},
		{"level=WARN", `msg="probe failed" component=status`, "account=side", "duration=", `error="HTTP 401 · Invalid bearer token"`},
	} {
		if !log.Has(want...) {
			t.Errorf("log reads\n%s\nwant a line with %q", log, want)
		}
	}
	for _, private := range []string{"test-token-work", "test-token-side", "Work", "Personal", "Side"} {
		if strings.Contains(log.String(), private) {
			t.Errorf("log reads\n%s\nwant no tokens or labels, only ids, but it has %q", log, private)
		}
	}
}

func TestCollectProbesAccountsAtOnce(t *testing.T) {
	collector := status.Collector{
		Prober: &gatheringProber{waitFor: len(accounts), gathered: make(chan struct{})},
		Token:  tokenstest.Files{"work": "test-token-work", "personal": "test-token-personal", "side": "test-token-side"}.Read,
		Taken:  tokenstest.Taken{}.Read,
		Now:    time.Now,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	for _, account := range collector.Collect(ctx, accounts).Accounts {
		if account.Error != "" {
			t.Errorf("account %s: %s", account.ID, account.Error)
		}
	}
}

func TestCollectBest(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.1, ResetsAt: now.Add(3 * time.Hour)}
	sessionEndingSooner := session
	sessionEndingSooner.ResetsAt = now.Add(time.Hour)
	// sessionUsedUp, 70% used three hours in, runs out at that pace before it
	// resets in two.
	sessionUsedUp := quota.Window{Key: "5h", Label: "Session", Utilization: 0.7, ResetsAt: now.Add(2 * time.Hour)}
	week := func(utilization float64, resetsIn time.Duration) quota.Window {
		return quota.Window{Key: "7d", Label: "Week", Utilization: utilization, ResetsAt: now.Add(resetsIn)}
	}
	weekRefused := week(1, -time.Minute)
	weekRefused.Status = quota.StatusRejected
	fableRefused := quota.Window{Key: "7d_oi", Label: "Fable week", Utilization: 1, ResetsAt: now.Add(48 * time.Hour), Status: quota.StatusRejected}
	unreadable := probeResult{err: errors.New("HTTP 401 · Invalid bearer token")}
	tests := []struct {
		name       string
		work, side probeResult
		// workReserve is the share of work's every window left unused.
		workReserve float64
		want        string
	}{
		{
			name: "the account whose week resets soonest",
			work: withWindows(session, week(0.5, 5*24*time.Hour)),
			side: withWindows(session, week(0.5, 24*time.Hour)),
			want: "side",
		},
		{
			name: "of two scoring near enough equal, the one whose session resets soonest",
			work: withWindows(session, week(0.5, 50*time.Hour)),
			side: withWindows(sessionEndingSooner, week(0.55, 50*time.Hour)),
			want: "side",
		},
		{
			name:        "passing over an account at its reserve",
			work:        withWindows(session, week(0.9, 24*time.Hour)),
			side:        withWindows(session, week(0.5, 5*24*time.Hour)),
			workReserve: 0.1,
			want:        "side",
		},
		{
			name:        "judging an account by the room before its reserve",
			work:        withWindows(session, week(0.5, 24*time.Hour)),
			side:        withWindows(session, week(0.5, 30*time.Hour)),
			workReserve: 0.2,
			want:        "side",
		},
		{
			name: "judged on the windows every model shares",
			work: withWindows(session, week(0.5, 24*time.Hour), fableRefused),
			side: withWindows(session, week(0.5, 5*24*time.Hour)),
			want: "work",
		},
		{
			name: "passing over one under pressure at its use since its session started, all a probe knows of its pace",
			work: withWindows(sessionUsedUp, week(0.5, 24*time.Hour)),
			side: withWindows(session, week(0.5, 5*24*time.Hour)),
			want: "side",
		},
		{
			name: "a refused week that has reset by the clock",
			work: withWindows(session, weekRefused),
			side: unreadable,
			want: "work",
		},
		{
			name: "none when no account can take a request",
			work: withWindows(session, week(1, 24*time.Hour)),
			side: unreadable,
			want: "",
		},
		{
			name: "none when no account could be read",
			work: unreadable,
			side: unreadable,
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			collector := status.Collector{
				Prober: &fakeProber{results: map[string]probeResult{"test-token-work": tt.work, "test-token-side": tt.side}},
				Policy: policy,
				Token:  tokenstest.Files{"work": "test-token-work", "side": "test-token-side"}.Read,
				Taken:  tokenstest.Taken{}.Read,
				Now:    func() time.Time { return now },
			}
			accounts := []config.Account{{ID: "work", Label: "Work", Reserve: tt.workReserve}, {ID: "side", Label: "Side"}}

			if got := collector.Collect(t.Context(), accounts).Best; got != tt.want {
				t.Errorf("Collect().Best = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBestOfThePinnedWhileOneHasRoom(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.1, ResetsAt: now.Add(3 * time.Hour)}
	week := func(utilization float64, resetsIn time.Duration) []quota.Window {
		return []quota.Window{session, {Key: "7d", Label: "Week", Utilization: utilization, ResetsAt: now.Add(resetsIn)}}
	}
	account := func(id string, windows []quota.Window) status.Account {
		return status.Account{ID: id, Label: id, TokenSet: true, Windows: windows}
	}
	// Spare's week needs using first, then side's, then work's. Each
	// session resets in 3 hours: used at pressing an hour, it runs out before
	// then, and at atReserve, it reaches a reserve of a tenth before then,
	// but its limit after.
	const pressing, atReserve = 0.5, 0.28
	accounts := []status.Account{
		account("work", week(0.5, 5*24*time.Hour)),
		account("side", week(0.5, 3*24*time.Hour)),
		account("spare", week(0.5, 24*time.Hour)),
	}
	tests := []struct {
		name   string
		pinned []string
		// change changes the accounts before the best is chosen of them.
		change func(accounts []status.Account)
		want   string
	}{
		{name: "unpinned, the best of every account", want: "spare"},
		{name: "the one pinned", pinned: []string{"work"}, want: "work"},
		{name: "the best of those pinned", pinned: []string{"work", "side"}, want: "side"},
		{
			name:   "one pinned at its reserve, which the pin spends",
			pinned: []string{"work"},
			change: func(accounts []status.Account) {
				accounts[0].Reserve, accounts[0].Windows = 0.1, week(0.95, 5*24*time.Hour)
			},
			want: "work",
		},
		{
			name:   "the best of every account once none pinned has room",
			pinned: []string{"work", "side"},
			change: func(accounts []status.Account) {
				accounts[0].Windows, accounts[1].Windows = week(1, 5*24*time.Hour), week(1, 3*24*time.Hour)
			},
			want: "spare",
		},
		{
			name:   "the first pinned with room when none pinned can be scored",
			pinned: []string{"work", "side"},
			change: func(accounts []status.Account) {
				accounts[0].Windows, accounts[1].Windows = week(1, 5*24*time.Hour), nil
			},
			want: "side",
		},
		{
			name:   "none pinned without a usable token",
			pinned: []string{"work"},
			change: func(accounts []status.Account) { accounts[0] = status.Account{ID: "work", Label: "work"} },
			want:   "spare",
		},
		{
			name:   "unpinned, passing over the best under pressure",
			change: func(accounts []status.Account) { accounts[2].Pressure.Rate = pressing },
			want:   "side",
		},
		{
			name:   "unpinned, passing over the best under pressure at its reserve",
			change: func(accounts []status.Account) { accounts[2].Reserve, accounts[2].Pressure.Rate = 0.1, atReserve },
			want:   "side",
		},
		{
			name:   "the best of those pinned, passing over one under pressure for another pinned",
			pinned: []string{"work", "side"},
			change: func(accounts []status.Account) { accounts[1].Pressure.Rate = pressing },
			want:   "work",
		},
		{
			name:   "the best of those pinned, every one under pressure",
			pinned: []string{"work", "side"},
			change: func(accounts []status.Account) {
				accounts[0].Pressure.Rate, accounts[1].Pressure.Rate = pressing, pressing
			},
			want: "side",
		},
		{
			name:   "the best of those pinned, under pressure only at its reserve, which the pin spends",
			pinned: []string{"work", "side"},
			change: func(accounts []status.Account) { accounts[1].Reserve, accounts[1].Pressure.Rate = 0.1, atReserve },
			want:   "side",
		},
		{
			name: "unpinned, passing over one held back by a limit naming no window, its windows with room",
			change: func(accounts []status.Account) {
				accounts[2].Limit = status.Limit{Until: now.Add(time.Hour)}
			},
			want: "side",
		},
		{
			name:   "of those pinned, passing over one whose token is refused",
			pinned: []string{"work", "side"},
			change: func(accounts []status.Account) {
				accounts[1].Refused = status.Refusal{Until: now.Add(time.Hour), Status: 401}
			},
			want: "work",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accounts := slices.Clone(accounts)
			if tt.change != nil {
				tt.change(accounts)
			}
			if got := status.Best(policy, accounts, tt.pinned, now); got != tt.want {
				t.Errorf("Best() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDocumentJSON(t *testing.T) {
	generated := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	tests := []struct {
		name string
		doc  status.Document
		want string
	}{
		{
			name: "with an account to use next",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceProbe,
				Best:        "work",
				Accounts: []status.Account{
					{
						ID: "work", Label: "Work", TokenSet: true, FetchedAt: generated,
						TokenTaken: time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC), TokenGoodUntil: time.Date(2027, 3, 2, 9, 30, 0, 0, time.UTC),
						Windows: []quota.Window{
							{Key: "5h", Label: "Session", Utilization: 0.23, ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC), Status: quota.StatusAllowed},
							{Key: "7d", Label: "Week", Utilization: 0.93},
						},
						Failures: []quota.Failure{{Label: "Fable", Window: "7d_oi", Error: "HTTP 529 · Overloaded"}},
					},
					{ID: "personal", Label: "Personal", Error: "token missing: write it to /Users/tester/.local/state/switchboard/tokens/personal"},
					{ID: "side", Label: "Side", TokenSet: true, Error: "HTTP 401 · Invalid bearer token", RefusedRead: quota.TokenRefused},
				},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "probe",
  "best": "work",
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "token_taken": "2026-03-02T09:30:00Z",
      "token_good_until": "2027-03-02T09:30:00Z",
      "fetched_at": "2026-09-28T13:12:00Z",
      "windows": [
        {
          "key": "5h",
          "label": "Session",
          "utilization": 0.23,
          "resets_at": "2026-09-28T18:10:00Z",
          "status": "allowed"
        },
        {
          "key": "7d",
          "label": "Week",
          "utilization": 0.93
        }
      ],
      "failures": [
        {
          "label": "Fable",
          "window": "7d_oi",
          "error": "HTTP 529 · Overloaded"
        }
      ]
    },
    {
      "id": "personal",
      "label": "Personal",
      "token_set": false,
      "error": "token missing: write it to /Users/tester/.local/state/switchboard/tokens/personal"
    },
    {
      "id": "side",
      "label": "Side",
      "token_set": true,
      "error": "HTTP 401 · Invalid bearer token",
      "refused_read": "token_refused"
    }
  ]
}`,
		},
		{
			name: "without one",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceProbe,
				Accounts:    []status.Account{{ID: "personal", Label: "Personal", Error: "token missing: write it to /Users/tester/.local/state/switchboard/tokens/personal"}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "probe",
  "accounts": [
    {
      "id": "personal",
      "label": "Personal",
      "token_set": false,
      "error": "token missing: write it to /Users/tester/.local/state/switchboard/tokens/personal"
    }
  ]
}`,
		},
		{
			name: "with what's worked out of it: each window's even pace and allowance, the pool, its use left out where none's counted, and what's coming up",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Pool: status.Pool{Accounts: []string{"work", "side"}, Pinned: true, Windows: []status.PoolWindow{
					{Key: "5h", Label: "Session", Of: 2, Room: 1.5, Used: new(0.25), Pace: new(0.4)},
					{Key: "7d", Label: "Week", Of: 2, Room: 0.3333333333333333, Used: new(0.8333333333333334)},
					{Key: "7d_oi", Label: "Fable week", Of: 2, Room: 0},
				}},
				ComingUp: []status.Upcoming{
					{At: generated.Add(time.Minute), Account: "side", Kind: status.UpcomingPrime},
					{At: generated.Add(time.Hour), Account: "work", Kind: status.UpcomingBack},
					{At: generated.Add(2 * time.Hour), Account: "side", Kind: status.UpcomingRunsOut, Window: "5h", Cap: true},
					{At: generated.Add(3 * time.Hour), Account: "work", Kind: status.UpcomingReset, Window: "7d"},
					{At: generated.Add(4 * time.Hour), Account: "side", Kind: status.UpcomingBack, Window: "7d_oi", Cap: true},
				},
				Accounts: []status.Account{{
					ID: "work", Label: "Work", TokenSet: true, FetchedAt: generated,
					Windows: []quota.Window{
						{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: generated.Add(5 * time.Hour), Pace: new(0.0), Allowance: quota.Allowance{Share: 0.12}},
						{Key: "7d", Label: "Week", Utilization: 0.5, ResetsAt: generated.Add(48 * time.Hour), Pace: new(0.7142857142857143), Allowance: quota.Allowance{Share: 0.25, Per: quota.PerDay}},
						{Key: "7d_oi", Label: "Fable week", Utilization: 1, ResetsAt: generated.Add(48 * time.Hour), Pace: new(0.7142857142857143)},
					},
				}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "pool": {
    "accounts": [
      "work",
      "side"
    ],
    "pinned": true,
    "windows": [
      {
        "key": "5h",
        "label": "Session",
        "of": 2,
        "room": 1.5,
        "used": 0.25,
        "pace": 0.4
      },
      {
        "key": "7d",
        "label": "Week",
        "of": 2,
        "room": 0.3333333333333333,
        "used": 0.8333333333333334
      },
      {
        "key": "7d_oi",
        "label": "Fable week",
        "of": 2,
        "room": 0
      }
    ]
  },
  "coming_up": [
    {
      "at": "2026-09-28T13:13:00Z",
      "account": "side",
      "kind": "prime"
    },
    {
      "at": "2026-09-28T14:12:00Z",
      "account": "work",
      "kind": "back"
    },
    {
      "at": "2026-09-28T15:12:00Z",
      "account": "side",
      "kind": "runs_out",
      "window": "5h",
      "cap": true
    },
    {
      "at": "2026-09-28T16:12:00Z",
      "account": "work",
      "kind": "reset",
      "window": "7d"
    },
    {
      "at": "2026-09-28T17:12:00Z",
      "account": "side",
      "kind": "back",
      "window": "7d_oi",
      "cap": true
    }
  ],
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "fetched_at": "2026-09-28T13:12:00Z",
      "windows": [
        {
          "key": "5h",
          "label": "Session",
          "utilization": 0.4,
          "resets_at": "2026-09-28T18:12:00Z",
          "pace": 0,
          "allowance": {
            "share": 0.12
          }
        },
        {
          "key": "7d",
          "label": "Week",
          "utilization": 0.5,
          "resets_at": "2026-09-30T13:12:00Z",
          "pace": 0.7142857142857143,
          "allowance": {
            "share": 0.25,
            "per": "day"
          }
        },
        {
          "key": "7d_oi",
          "label": "Fable week",
          "utilization": 1,
          "resets_at": "2026-09-30T13:12:00Z",
          "pace": 0.7142857142857143
        }
      ]
    }
  ]
}`,
		},
		{
			name: "probed, as the router isn't running",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceProbe,
				Fallback:    status.Fallback{Router: status.RouterNotRunning},
				Accounts:    []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "probe",
  "fallback": {
    "router": "not running"
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "probed, as the router didn't answer as it should",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceProbe,
				Fallback:    status.Fallback{Router: status.RouterUnhealthy, Reason: "no answer within 5s"},
				Accounts:    []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "probe",
  "fallback": {
    "router": "unhealthy",
    "reason": "no answer within 5s"
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "the router's, with a week started again",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Accounts: []status.Account{{
					ID: "work", Label: "Work", TokenSet: true, FetchedAt: generated,
					Windows: []quota.Window{{
						Key: "7d", Label: "Week", Utilization: 0.01, ResetsAt: time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC),
						Status: quota.StatusAllowed, RestartedAt: generated.Add(-time.Hour),
					}},
				}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "fetched_at": "2026-09-28T13:12:00Z",
      "windows": [
        {
          "key": "7d",
          "label": "Week",
          "utilization": 0.01,
          "resets_at": "2026-10-02T21:00:00Z",
          "status": "allowed",
          "restarted_at": "2026-09-28T12:12:00Z"
        }
      ]
    }
  ]
}`,
		},
		{
			name: "the router's, with each account's pressure and recent rates",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Accounts: []status.Account{
					{
						ID: "work", Label: "Work", TokenSet: true,
						Pressure: status.Pressure{Window: "5h", Rate: 0.3, Recent: true, Since: generated.Add(-30 * time.Minute), RunsOut: generated.Add(80 * time.Minute), Under: true},
						Rates:    []status.Rate{{Window: "5h", Rate: 0.3, Since: generated.Add(-30 * time.Minute)}, {Window: "7d", Rate: 0.03, Since: generated.Add(-2 * time.Hour)}},
					},
					{ID: "side", Label: "Side", TokenSet: true, Pressure: status.Pressure{Window: "5h", Rate: 0.1, RunsOut: generated.Add(9 * time.Hour)}},
					{ID: "spare", Label: "Spare", TokenSet: true, Pressure: status.Pressure{Window: "5h"}},
				},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "pressure": {
        "window": "5h",
        "rate": 0.3,
        "recent": true,
        "since": "2026-09-28T12:42:00Z",
        "runs_out": "2026-09-28T14:32:00Z",
        "under": true
      },
      "rates": [
        {
          "window": "5h",
          "rate": 0.3,
          "since": "2026-09-28T12:42:00Z"
        },
        {
          "window": "7d",
          "rate": 0.03,
          "since": "2026-09-28T11:12:00Z"
        }
      ]
    },
    {
      "id": "side",
      "label": "Side",
      "token_set": true,
      "pressure": {
        "window": "5h",
        "rate": 0.1,
        "runs_out": "2026-09-28T22:12:00Z"
      }
    },
    {
      "id": "spare",
      "label": "Spare",
      "token_set": true,
      "pressure": {
        "window": "5h",
        "rate": 0
      }
    }
  ]
}`,
		},
		{
			name: "the router's, with its pin, its health and the sessions",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Pin:         status.Pin{Accounts: []string{"work", "side"}, Since: generated.Add(-time.Hour), Move: true},
				Router:      status.Health{Requests: 8, Failures: 6, Reason: "6 of the 8 requests in the last 5 minutes failed"},
				Sessions:    2,
				Accounts: []status.Account{
					{ID: "work", Label: "Work", TokenSet: true, Sessions: 2},
					{ID: "side", Label: "Side", TokenSet: true, Limit: status.Limit{
						Windows: []string{"5h", "7d_oi"}, Until: generated.Add(2 * time.Hour), Resets: map[string]time.Time{"5h": generated.Add(time.Hour)},
					}},
				},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "pin": {
    "accounts": [
      "work",
      "side"
    ],
    "since": "2026-09-28T12:12:00Z",
    "move": true
  },
  "router": {
    "healthy": false,
    "requests": 8,
    "failures": 6,
    "reason": "6 of the 8 requests in the last 5 minutes failed"
  },
  "sessions": 2,
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "sessions": 2
    },
    {
      "id": "side",
      "label": "Side",
      "token_set": true,
      "limit": {
        "windows": [
          "5h",
          "7d_oi"
        ],
        "until": "2026-09-28T15:12:00Z",
        "resets": {
          "5h": "2026-09-28T14:12:00Z"
        }
      }
    }
  ]
}`,
		},
		{
			name: "the router's, with refusals",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true, Requests: 2},
				Accounts: []status.Account{
					{ID: "work", Label: "Work", TokenSet: true, Refused: status.Refusal{Until: generated.Add(10 * time.Minute), Status: 401}},
					{ID: "side", Label: "Side", TokenSet: true, Refused: status.Refusal{Until: generated.Add(9 * time.Minute), Status: 403, Family: "opus"}},
				},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 2,
    "failures": 0
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "refused": {
        "until": "2026-09-28T13:22:00Z",
        "status": 401
      }
    },
    {
      "id": "side",
      "label": "Side",
      "token_set": true,
      "refused": {
        "until": "2026-09-28T13:21:00Z",
        "status": 403,
        "family": "opus"
      }
    }
  ]
}`,
		},
		{
			name: "with the primary, its reserve, and the windows that have reached it",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceProbe,
				Primary:     "work",
				Accounts: []status.Account{
					{
						ID: "work", Label: "Work", Primary: true, Reserve: 0.1, TokenSet: true, FetchedAt: generated,
						Windows:   []quota.Window{{Key: "5h", Label: "Session", Utilization: 0.95, ResetsAt: time.Date(2026, 9, 28, 18, 10, 0, 0, time.UTC)}},
						AtReserve: []string{"5h"},
					},
					{ID: "side", Label: "Side", TokenSet: true},
				},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "probe",
  "primary": "work",
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "primary": true,
      "reserve": 0.1,
      "token_set": true,
      "fetched_at": "2026-09-28T13:12:00Z",
      "windows": [
        {
          "key": "5h",
          "label": "Session",
          "utilization": 0.95,
          "resets_at": "2026-09-28T18:10:00Z"
        }
      ],
      "at_reserve": [
        "5h"
      ]
    },
    {
      "id": "side",
      "label": "Side",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "the router's, priming",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Prime: status.Prime{Day: "08:00-23:00", Window: "5h", Slots: []status.Slot{
					{Account: "work", At: "04:10", Next: time.Date(2026, 9, 28, 17, 10, 0, 0, time.UTC)},
					{Account: "side", At: "06:40", Next: time.Date(2026, 9, 29, 5, 45, 0, 0, time.UTC)},
				}},
				Accounts: []status.Account{{ID: "work", Label: "Work", TokenSet: true}, {ID: "side", Label: "Side", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "prime": {
    "day": "08:00-23:00",
    "window": "5h",
    "slots": [
      {
        "account": "work",
        "at": "04:10",
        "next": "2026-09-28T17:10:00Z"
      },
      {
        "account": "side",
        "at": "06:40",
        "next": "2026-09-29T05:45:00Z"
      }
    ]
  },
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    },
    {
      "id": "side",
      "label": "Side",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "probed, priming, which says nothing of when each account is next primed",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceProbe,
				Prime:       status.Prime{Day: "22:00-06:00", Window: "5h", Slots: []status.Slot{{Account: "work", At: "19:30"}}},
				Accounts:    []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "probe",
  "prime": {
    "day": "22:00-06:00",
    "window": "5h",
    "slots": [
      {
        "account": "work",
        "at": "19:30"
      }
    ]
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "the router's, with a session that has lapsed",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Accounts: []status.Account{
					{
						ID: "work", Label: "Work", TokenSet: true, FetchedAt: generated.Add(-6 * time.Hour),
						Windows: []quota.Window{
							{Key: "5h", Label: "Session"},
							{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: time.Date(2026, 10, 2, 21, 0, 0, 0, time.UTC), Status: quota.StatusAllowedWarning},
						},
						Lapsed: []string{"5h"},
					},
				},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true,
      "fetched_at": "2026-09-28T07:12:00Z",
      "windows": [
        {
          "key": "5h",
          "label": "Session",
          "utilization": 0
        },
        {
          "key": "7d",
          "label": "Week",
          "utilization": 0.93,
          "resets_at": "2026-10-02T21:00:00Z",
          "status": "allowed_warning"
        }
      ],
      "lapsed": [
        "5h"
      ]
    }
  ]
}`,
		},
		{
			name: "the router's, healthy",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true, Requests: 12, Failures: 1},
				Accounts:    []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 12,
    "failures": 1
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "the router's, exporting since its last export failed",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Export: status.Export{
					Dir:     "/Volumes/Backup/Switchboard",
					At:      generated.Add(-2 * time.Hour),
					Error:   "/Volumes/Backup/Switchboard isn't there",
					Running: generated.Add(-time.Minute),
				},
				Accounts: []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "export": {
    "dir": "/Volumes/Backup/Switchboard",
    "at": "2026-09-28T11:12:00Z",
    "running": "2026-09-28T13:11:00Z",
    "error": "/Volumes/Backup/Switchboard isn't there"
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "the router's, exporting into a folder it hasn't yet exported into",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Export:      status.Export{Dir: "/Users/test/Dropbox/Switchboard"},
				Accounts:    []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "export": {
    "dir": "/Users/test/Dropbox/Switchboard"
  },
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
		{
			name: "the router's, with what has happened lately",
			doc: status.Document{
				GeneratedAt: generated,
				Source:      status.SourceRouter,
				Router:      status.Health{Healthy: true},
				Events: []status.Event{
					{ID: 10, At: generated, Kind: status.EventRoom, Account: "side", Windows: []string{"5h"}},
					{ID: 9, At: generated, Kind: status.EventMoved, Session: "7f3a1c2e-0b5c-4a3b-9c8e-1f2a3b4c5d6e", Model: "claude-opus-5-5", From: "side", To: "work", Reason: "moved: side is at its reserve", ForcedBy: 8},
					{ID: 8, At: generated.Add(-time.Hour), Kind: status.EventCap, Account: "side", To: "work", Windows: []string{"5h", "7d"}, Joined: map[string]time.Time{"7d": generated}, Until: generated.Add(3 * time.Hour), Count: 1, Reserve: 0.05},
					{ID: 7, At: generated, Kind: status.EventPin, Account: "work", Accounts: []string{"work", "side"}, Move: true, Force: true, By: "cli"},
					{ID: 6, At: generated, Kind: status.EventAuto, Account: "side", Session: "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e", By: "dashboard"},
					{ID: 5, At: generated, Kind: status.EventMoved, Session: "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e", Model: "claude-opus-5-5", From: "work", To: "side", Reason: "moved: work hit its limit", Limit: 3, ForcedBy: 3},
					{ID: 4, At: generated, Kind: status.EventPressure, Account: "side", Windows: []string{"5h"}, Until: generated.Add(2 * time.Hour), Since: generated.Add(-30 * time.Minute)},
					{ID: 3, At: generated.Add(-time.Minute), Kind: status.EventLimit, Account: "work", To: "side", Windows: []string{"5h"}, Until: generated.Add(time.Hour), Count: 2},
					{ID: 2, At: generated.Add(-2 * time.Minute), Kind: status.EventRefused, Account: "work", Until: generated.Add(8 * time.Minute), Status: 403, Family: "opus"},
					{ID: 1, At: generated.Add(-3 * time.Minute), Kind: status.EventStarted, Account: "work", Session: "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e", Model: "claude-opus-5-5", Reason: "new"},
				},
				Accounts: []status.Account{{ID: "work", Label: "Work", TokenSet: true}},
			},
			want: `{
  "generated_at": "2026-09-28T13:12:00Z",
  "source": "router",
  "router": {
    "healthy": true,
    "requests": 0,
    "failures": 0
  },
  "events": [
    {
      "id": 10,
      "at": "2026-09-28T13:12:00Z",
      "kind": "room",
      "account": "side",
      "windows": [
        "5h"
      ]
    },
    {
      "id": 9,
      "at": "2026-09-28T13:12:00Z",
      "kind": "moved",
      "session": "7f3a1c2e-0b5c-4a3b-9c8e-1f2a3b4c5d6e",
      "model": "claude-opus-5-5",
      "from": "side",
      "to": "work",
      "reason": "moved: side is at its reserve",
      "forced_by": 8
    },
    {
      "id": 8,
      "at": "2026-09-28T12:12:00Z",
      "kind": "cap",
      "account": "side",
      "to": "work",
      "windows": [
        "5h",
        "7d"
      ],
      "joined": {
        "7d": "2026-09-28T13:12:00Z"
      },
      "until": "2026-09-28T16:12:00Z",
      "count": 1,
      "reserve": 0.05
    },
    {
      "id": 7,
      "at": "2026-09-28T13:12:00Z",
      "kind": "pin",
      "account": "work",
      "accounts": [
        "work",
        "side"
      ],
      "move": true,
      "force": true,
      "by": "cli"
    },
    {
      "id": 6,
      "at": "2026-09-28T13:12:00Z",
      "kind": "auto",
      "account": "side",
      "session": "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e",
      "by": "dashboard"
    },
    {
      "id": 5,
      "at": "2026-09-28T13:12:00Z",
      "kind": "moved",
      "session": "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e",
      "model": "claude-opus-5-5",
      "from": "work",
      "to": "side",
      "reason": "moved: work hit its limit",
      "limit": 3,
      "forced_by": 3
    },
    {
      "id": 4,
      "at": "2026-09-28T13:12:00Z",
      "kind": "pressure",
      "account": "side",
      "windows": [
        "5h"
      ],
      "until": "2026-09-28T15:12:00Z",
      "since": "2026-09-28T12:42:00Z"
    },
    {
      "id": 3,
      "at": "2026-09-28T13:11:00Z",
      "kind": "limit",
      "account": "work",
      "to": "side",
      "windows": [
        "5h"
      ],
      "until": "2026-09-28T14:12:00Z",
      "count": 2
    },
    {
      "id": 2,
      "at": "2026-09-28T13:10:00Z",
      "kind": "refused",
      "account": "work",
      "until": "2026-09-28T13:20:00Z",
      "status": 403,
      "family": "opus"
    },
    {
      "id": 1,
      "at": "2026-09-28T13:09:00Z",
      "kind": "started",
      "account": "work",
      "session": "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e",
      "model": "claude-opus-5-5",
      "reason": "new"
    }
  ],
  "accounts": [
    {
      "id": "work",
      "label": "Work",
      "token_set": true
    }
  ]
}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.MarshalIndent(tt.doc, "", "  ")
			if err != nil {
				t.Fatalf("MarshalIndent() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("MarshalIndent() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestPinJSON(t *testing.T) {
	since := time.Date(2026, 9, 28, 12, 12, 0, 0, time.UTC)
	tests := []struct {
		name string
		json string
		want status.Pin
	}{
		{
			name: "one account",
			json: `{"accounts":["side"],"since":"2026-09-28T12:12:00Z","move":false}`,
			want: status.Pin{Accounts: []string{"side"}, Since: since},
		},
		{
			name: "several",
			json: `{"accounts":["work","side"],"since":"2026-09-28T12:12:00Z","move":true}`,
			want: status.Pin{Accounts: []string{"work", "side"}, Since: since, Move: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.want)
			if err != nil || string(got) != tt.json {
				t.Errorf("Marshal() = %s, %v, want %s", got, err, tt.json)
			}
			var read status.Pin
			if err := json.Unmarshal(got, &read); err != nil || !reflect.DeepEqual(read, tt.want) {
				t.Errorf("Unmarshal() = %+v, %v, want %+v", read, err, tt.want)
			}
		})
	}
}

func TestAPinThatNamesItsAccountAloneReadsAsAPinToThatOne(t *testing.T) {
	var read status.Pin
	// As a switchboard from before pins named several wrote it.
	err := json.Unmarshal([]byte(`{"account":"side","since":"2026-09-28T12:12:00Z","move":true}`), &read)
	want := status.Pin{Accounts: []string{"side"}, Since: time.Date(2026, 9, 28, 12, 12, 0, 0, time.UTC), Move: true}
	if err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("Unmarshal() = %+v, %v, want %+v", read, err, want)
	}
}

func TestADocumentWithoutEventsSaysNothingOfThem(t *testing.T) {
	for _, events := range [][]status.Event{nil, {}} {
		got, err := json.Marshal(status.Document{Source: status.SourceRouter, Events: events})
		if err != nil || strings.Contains(string(got), `"events"`) {
			t.Errorf("Marshal() with events %#v = %s, %v, want no events", events, got, err)
		}
	}
}

func TestAnAccountSaysItsTokenIsAnotherSubscriptionsOnlyWhereItIs(t *testing.T) {
	tests := []struct {
		account status.Account
		want    string
	}{
		{
			account: status.Account{ID: "work", Label: "Work", TokenForeign: true, Error: "its token is another subscription's"},
			want:    `{"id":"work","label":"Work","token_set":false,"token_foreign":true,"error":"its token is another subscription's"}`,
		},
		{account: status.Account{ID: "work", Label: "Work", TokenSet: true}, want: `{"id":"work","label":"Work","token_set":true}`},
	}
	for _, tt := range tests {
		if got, err := json.Marshal(tt.account); err != nil || string(got) != tt.want {
			t.Errorf("Marshal() = %s, %v, want %s", got, err, tt.want)
		}
	}
}

func TestADocumentWithNothingWorkedOutSaysNothingOfIt(t *testing.T) {
	doc := status.Document{Source: status.SourceRouter, ComingUp: []status.Upcoming{}, Accounts: []status.Account{{
		ID: "work", Label: "Work", TokenSet: true, Windows: []quota.Window{{Key: "5h", Label: "Session", Utilization: 0.4}},
	}}}
	got, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"pool"`, `"coming_up"`, `"pace"`, `"allowance"`} {
		if strings.Contains(string(got), field) {
			t.Errorf("Marshal() = %s, want no %s", got, field)
		}
	}
}

func TestADocumentWithoutAPinSaysNothingOfOne(t *testing.T) {
	got, err := json.Marshal(status.Document{Source: status.SourceRouter})
	if err != nil || strings.Contains(string(got), `"pin"`) {
		t.Errorf("Marshal() = %s, %v, want no pin", got, err)
	}
	var doc status.Document
	if err := json.Unmarshal(got, &doc); err != nil || !doc.Pin.IsZero() {
		t.Errorf("Unmarshal() = pin %+v, %v, want none", doc.Pin, err)
	}
}

type probeResult struct {
	usage quota.Usage
	err   error
}

// withWindows is a probe that reads windows.
func withWindows(windows ...quota.Window) probeResult {
	return probeResult{usage: quota.Usage{Windows: windows}}
}

// fakeProber answers each token with its result, and records the tokens it's given.
type fakeProber struct {
	results map[string]probeResult

	mu     sync.Mutex
	tokens []string
}

func (p *fakeProber) Probe(_ context.Context, token string) (quota.Probe, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens = append(p.tokens, token)
	result := p.results[token]
	return quota.Probe{Usage: result.usage}, result.err
}

// probed returns the tokens the prober was given, sorted.
func (p *fakeProber) probed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(slices.Values(p.tokens))
}

// gatheringProber holds each probe until waitFor of them have started, which
// they only can when they run at the same time.
type gatheringProber struct {
	waitFor  int
	gathered chan struct{}

	mu      sync.Mutex
	started int
}

func (p *gatheringProber) Probe(ctx context.Context, _ string) (quota.Probe, error) {
	p.mu.Lock()
	if p.started++; p.started == p.waitFor {
		close(p.gathered)
	}
	p.mu.Unlock()
	select {
	case <-p.gathered:
		return quota.Probe{}, nil
	case <-ctx.Done():
		return quota.Probe{}, errors.New("probed alone: the probes ran one at a time")
	}
}

func TestPressureOf(t *testing.T) {
	// The session is 40% used, resetting in 3 hours, work keeping 5% of it
	// back: at 25% an hour it reaches that in 2h 12m, at 15% in 3h 40m.
	session := []quota.Window{windowIn("5h", 0.4, 3*time.Hour)}
	since := built.Add(-30 * time.Minute).In(time.FixedZone("UTC+1", 60*60))
	tests := []struct {
		name  string
		rate  float64
		takes bool
		outIn time.Duration
		under bool
		// asked are the reserves it's asked whether the account takes a
		// request at.
		asked []float64
	}{
		{name: "reaching its reserve before its reset, and taking a request", rate: 0.25, takes: true, outIn: 132 * time.Minute, under: true, asked: []float64{0.05}},
		{name: "reaching its reserve before its reset, but taking none", rate: 0.25, outIn: 132 * time.Minute, asked: []float64{0.05}},
		{name: "reaching its reserve after its reset", rate: 0.15, takes: true, outIn: 220 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked []float64
			takes := func(reserve float64) bool {
				asked = append(asked, reserve)
				return tt.takes
			}
			pace := score.Pace{Rate: tt.rate, Recent: true, Since: since}
			got := status.PressureOf(policy, pace, score.Candidate{ID: "work", Windows: session, Reserve: 0.05, Rate: tt.rate}, takes, built)

			want := status.Pressure{Window: "5h", Rate: tt.rate, Recent: true, Since: since.UTC(), RunsOut: built.Add(tt.outIn), Under: tt.under}
			got.RunsOut = got.RunsOut.Round(time.Second)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("PressureOf() = %+v, want %+v", got, want)
			}
			if !slices.Equal(asked, tt.asked) {
				t.Errorf("PressureOf() asked whether it takes a request at reserves %v, want %v", asked, tt.asked)
			}
		})
	}
}

func TestRatesOf(t *testing.T) {
	windows := []quota.Window{windowIn("5h", 0.4, 3*time.Hour), windowIn("7d", 0.5, 2*day), windowIn("7d_oi", 0.1, 3*day)}
	// The session rose from 30%, read 40 minutes ago, to 40% now; the weeks
	// have no trail.
	trails := map[string][]score.Reading{"5h": {{At: built.Add(-40 * time.Minute), Utilization: 0.3}, {At: built, Utilization: 0.4}}}
	session := status.Rate{Window: "5h", Rate: 0.15, Since: built.Add(-40 * time.Minute)}
	tests := []struct {
		name string
		fast map[string]float64
		want []status.Rate
	}{
		{name: "without fast rates, the session's recent rate alone", want: []status.Rate{session}},
		{
			name: "with fast rates, each beside its recent rate, and the week's alone, without one",
			fast: map[string]float64{"5h": 0.2, "7d": 0.01},
			want: []status.Rate{{Window: "5h", Rate: 0.15, Since: session.Since, Fast: 0.2}, {Window: "7d", Fast: 0.01}},
		},
		{name: "a fast rate of 0, none", fast: map[string]float64{"7d": 0}, want: []status.Rate{session}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := status.RatesOf(windows, trails, tt.fast, built)
			same := slices.EqualFunc(got, tt.want, func(a, b status.Rate) bool {
				return a.Window == b.Window && math.Abs(a.Rate-b.Rate) < 1e-9 && a.Since.Equal(b.Since) && a.Fast == b.Fast
			})
			if !same {
				t.Errorf("RatesOf() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestAWindowWithAFastRateAloneIsProjectedAsWithoutARecentRate(t *testing.T) {
	now := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	// The session began two hours ago, 30% used: its use since it started
	// ends it at 75%. The router has a fast rate of it, but no recent rate.
	session := quota.Window{Key: "5h", Label: "Session", Utilization: 0.3, ResetsAt: now.Add(3 * time.Hour)}
	a := status.Account{
		ID: "work", Windows: []quota.Window{session}, Pressure: status.Pressure{Window: "5h"},
		Rates: []status.Rate{{Window: "5h", Fast: 0.2}},
	}

	got := a.Project(session, now, policy)
	if got.Recent || got.Kind != score.OnPace || math.Abs(got.AtReset-0.75) > 1e-9 {
		t.Errorf("Project() = %+v, want at its use since it started, to 75%%: a fast rate is no recent rate", got)
	}
}

func TestConfiguredGivesTheAccountAsTheConfigDoes(t *testing.T) {
	got := status.Configured(config.Account{ID: "work", Label: "Work", Primary: true, Reserve: 0.05, Plan: config.PlanMax})
	want := status.Account{ID: "work", Label: "Work", Primary: true, Reserve: 0.05, Plan: config.PlanMax}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Configured() = %+v, want %+v", got, want)
	}
}

func TestTheDocumentGivesTheDemandsHoursAtNoneAndLeavesOutAHoldCurveNotKept(t *testing.T) {
	data, err := json.Marshal(status.Document{Demand: &status.Demand{Day: 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"demand":{"day":0.5,"hours":0}`; !strings.Contains(string(data), want) {
		t.Errorf("the document reads %s, want %s: the pool's fast rate measured over no hours, and no hold curve", data, want)
	}
	if data, _ := json.Marshal(status.Document{}); strings.Contains(string(data), `"demand"`) {
		t.Errorf("a document without the pool's demand reads %s, want none", data)
	}
}

func TestTheDocumentSaysTheDemandIsLearningOnlyWhileItIs(t *testing.T) {
	tests := []struct {
		name     string
		learning bool
		want     string
	}{
		{"learning", true, `"demand":{"day":0.5,"hours":0,"learning":true}`},
		{"measured", false, `"demand":{"day":0.5,"hours":0}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(status.Document{Demand: &status.Demand{Day: 0.5, Learning: tt.learning}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), tt.want) {
				t.Errorf("the document reads %s, want %s", data, tt.want)
			}
		})
	}
}

func TestAnAccountsPlanIsLeftOutWhereItIsntKnown(t *testing.T) {
	data, err := json.Marshal(status.Configured(config.Account{ID: "work", Label: "Work"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"plan"`) {
		t.Errorf("an account without a plan reads %s, want no plan", data)
	}
}

// bothWindows is a limit of the session, which resets at session, and of the
// Fable week, which holds for a day.
func bothWindows(session time.Time) status.Limit {
	return status.Limit{ID: 1, Windows: []string{"5h", "7d_oi"}, Until: built.Add(24 * time.Hour), Resets: map[string]time.Time{"5h": session}}
}

func TestALimitAsOfAMomentNamesTheWindowsItHoldsStill(t *testing.T) {
	reset := built.Add(time.Hour)
	limit := bothWindows(reset)
	tests := []struct {
		name  string
		limit status.Limit
		at    time.Time
		want  status.Limit
	}{
		{name: "both", limit: limit, at: reset.Add(-time.Second), want: limit},
		{name: "one since reset", limit: limit, at: reset, want: status.Limit{ID: 1, Windows: []string{"7d_oi"}, Until: limit.Until}},
		{name: "both since reset", limit: limit, at: limit.Until},
		{name: "naming no window", limit: status.Limit{ID: 1, Until: reset}, at: built, want: status.Limit{ID: 1, Until: reset}},
		{name: "naming no window, since lifted", limit: status.Limit{ID: 1, Until: reset}, at: reset},
		{
			name: "from a router that gave no window's reset", limit: status.Limit{ID: 1, Windows: []string{"5h", "7d_oi"}, Until: limit.Until}, at: reset,
			want: status.Limit{ID: 1, Windows: []string{"5h", "7d_oi"}, Until: limit.Until},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.limit.AsOf(tt.at); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("AsOf() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWhenAnAccountIsBackFromALimit(t *testing.T) {
	reset := built.Add(time.Hour)
	tests := []struct {
		name  string
		limit status.Limit
		want  time.Time
	}{
		{name: "as the session it names resets, before a model's own week", limit: bothWindows(reset), want: reset},
		{name: "as it ends, where it names a model's own week alone", limit: status.Limit{Windows: []string{"7d_oi"}, Until: reset}, want: reset},
		{name: "as it ends, where it names no window", limit: status.Limit{Until: reset}, want: reset},
		{name: "as it ends, from a router that gave no window's reset", limit: status.Limit{Windows: []string{"5h", "7d_oi"}, Until: reset}, want: reset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.limit.Back(policy.IsShared); !got.Equal(tt.want) {
				t.Errorf("Back() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShut(t *testing.T) {
	later := built.Add(time.Hour)
	tests := []struct {
		name    string
		account status.Account
		want    bool
	}{
		{name: "free", account: status.Account{ID: "work"}},
		{name: "at a limit of a window every model shares", account: status.Account{Limit: status.Limit{Windows: []string{"5h"}, Until: later}}, want: true},
		{name: "at a limit naming no window", account: status.Account{Limit: status.Limit{Until: later}}, want: true},
		{name: "at a limit of a model's own window", account: status.Account{Limit: status.Limit{Windows: []string{"7d_oi"}, Until: later}}},
		{name: "at a limit of the session and of a model's own window", account: status.Account{Limit: bothWindows(built.Add(time.Minute))}, want: true},
		{name: "at such a limit, its session since reset", account: status.Account{Limit: bothWindows(built)}},
		{name: "past its limit", account: status.Account{Limit: status.Limit{Windows: []string{"5h"}, Until: built}}},
		{name: "its token refused", account: status.Account{Refused: status.Refusal{Until: later, Status: 401}}, want: true},
		{name: "refused a model family alone", account: status.Account{Refused: status.Refusal{Until: later, Status: 403, Family: "fable"}}},
		{name: "its subscription ended, as its last read says", account: with(status.Account{}, refusedRead(quota.SubscriptionEnded)), want: true},
		{name: "its token refused as it was last read", account: with(status.Account{}, refusedRead(quota.TokenRefused)), want: true},
		{name: "its last read's error reading as a refusal, none said", account: status.Account{Error: endedSubscription}},
		{name: "its last read refused otherwise", account: status.Account{Error: "HTTP 403 · Request not allowed"}},
		{name: "its last read unanswered", account: status.Account{Error: "timed out after 5s"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.account.Shut(built, policy); got != tt.want {
				t.Errorf("Shut() = %t, want %t", got, tt.want)
			}
		})
	}
}

// accounts are three accounts, which the tests give tokens as they need.
var accounts = []config.Account{
	{ID: "work", Label: "Work"},
	{ID: "personal", Label: "Personal"},
	{ID: "side", Label: "Side"},
}

func TestARouterNotReadRefusesAnOrderInItsStatesWords(t *testing.T) {
	tests := []struct {
		fallback status.Fallback
		want     error
	}{
		{fallback: status.Fallback{Router: status.RouterBeforePools}, want: status.ErrStartedBeforePools},
		{fallback: status.Fallback{Router: status.RouterNotRunning}, want: status.ErrNoRouter},
		{fallback: status.Fallback{Router: status.RouterUnhealthy, Reason: "no answer within 5s"}, want: status.ErrNoRouter},
		{want: status.ErrNoRouter},
	}
	for _, tt := range tests {
		if got := tt.fallback.Refusal(); !errors.Is(got, tt.want) {
			t.Errorf("Fallback%+v.Refusal() = %v, want %v", tt.fallback, got, tt.want)
		}
	}
}

func TestARouterReportingNoPoolsIsFromBeforePoolsWhereTheConfigHasThem(t *testing.T) {
	pooled := config.Pools{{ID: "b2n8", Label: "Default"}}
	tests := []struct {
		name         string
		reportsPools bool
		pools        config.Pools
		want         bool
	}{
		{name: "reporting none, the config with pools", pools: pooled, want: true},
		{name: "reporting none, the config without them", want: false},
		{name: "reporting its pools", reportsPools: true, pools: pooled, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked := 0
			pools := func() config.Pools {
				asked++
				return tt.pools
			}
			if got := status.BeforePools(tt.reportsPools, pools); got != tt.want {
				t.Errorf("BeforePools(%v) = %v, want %v", tt.reportsPools, got, tt.want)
			}
			if tt.reportsPools && asked > 0 {
				t.Errorf("BeforePools(true) asked for the config's pools %d times, want never: a router reporting its pools is no router from before", asked)
			}
		})
	}
}

// An account takes requests while nothing bars it, and Barred names the
// first cause that does: a token another subscription's, which is no usable
// token of its own; no usable token; its token refused by the upstream,
// though a refusal of a model family alone leaves it the rest; its last read
// refused, till a read comes back clean. A refusal this build doesn't know
// is none.
func TestAnAccountTakesRequestsWhileNothingBarsIt(t *testing.T) {
	now := time.Date(2026, 11, 17, 15, 0, 0, 0, time.UTC)
	refused := status.Refusal{Until: now.Add(time.Minute), Status: 401}
	tests := []struct {
		name    string
		account status.Account
		want    status.Bar
	}{
		{name: "a usable token", account: status.Account{TokenSet: true}},
		{name: "no usable token", account: status.Account{}, want: status.BarTokenless},
		{name: "another subscription's token", account: status.Account{TokenForeign: true}, want: status.BarForeign},
		{name: "another subscription's token, refused", account: status.Account{TokenForeign: true, Refused: refused}, want: status.BarForeign},
		{name: "no usable token, its last read refused", account: status.Account{RefusedRead: quota.SubscriptionEnded}, want: status.BarTokenless},
		{name: "its token refused", account: status.Account{TokenSet: true, Refused: refused}, want: status.BarTokenRefused},
		{name: "its token refused, its last read too", account: status.Account{TokenSet: true, Refused: refused, RefusedRead: quota.TokenRefused}, want: status.BarTokenRefused},
		{name: "its token refused till now", account: status.Account{TokenSet: true, Refused: status.Refusal{Until: now, Status: 401}}},
		{name: "a model family refused", account: status.Account{TokenSet: true, Refused: status.Refusal{Until: now.Add(time.Minute), Status: 403, Family: "opus"}}},
		{name: "its subscription ended", account: status.Account{TokenSet: true, RefusedRead: quota.SubscriptionEnded}, want: status.BarReadRefused},
		{name: "its read's token refused", account: status.Account{TokenSet: true, RefusedRead: quota.TokenRefused}, want: status.BarReadRefused},
		{name: "a refusal this build doesn't know", account: status.Account{TokenSet: true, RefusedRead: "something_new"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.account.Barred(now); got != tt.want {
				t.Errorf("Barred() = %d, want %d", got, tt.want)
			}
			if got, want := tt.account.Takes(now), tt.want == 0; got != want {
				t.Errorf("Takes() = %v, want %v", got, want)
			}
		})
	}
}
