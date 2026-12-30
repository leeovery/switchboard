package config_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
)

func TestLoad(t *testing.T) {
	path := writeConfig(t, `
listen           = "[::1]:9000"
upstream         = "http://127.0.0.1:8080"
week_starts      = "Sunday"
when_router_down = "direct"

[[account]]
id      = "work"
label   = "Work"
reserve = 0.05
plan    = "ultra"

[[account]]
id      = "personal"
label   = "Personal"
primary = true
reserve = 0.2

[[account]]
id   = "side"
plan = "pro"

[prime]
day = "07:30-22:45"

[notifications]
limits  = false
room    = true
warning = 0.75
moves   = true

[history]
keep = "30d"

[ledger]
keep = "120d"

[export]
dir = "~/Dropbox/Switchboard"

[pace]
tell = false

[usage]
by = "account"

[prices.plans]
max   = 90
pro   = 0

[prices.models.claude-opus-5-5]
input          = 3.2
output         = 16
cache_read     = 0.16
cache_write_5m = 4
cache_write_1h = 6.4

[prices.models.claude-test-1]
output = 12.5
`)
	want := &config.Config{
		Listen:         "[::1]:9000",
		Upstream:       "http://127.0.0.1:8080",
		WhenRouterDown: config.Direct,
		WeekStarts:     time.Sunday,
		Accounts: []config.Account{
			{ID: "work", Label: "Work", Reserve: 0.05, Plan: "ultra"},
			{ID: "personal", Label: "Personal", Primary: true, Reserve: 0.2},
			{ID: "side", Label: "side", Plan: "pro"},
		},
		Prime:         config.Prime{Day: config.Day{Start: 7*time.Hour + 30*time.Minute, End: 22*time.Hour + 45*time.Minute}},
		Notifications: config.Notifications{Room: true, Warning: 0.75, Moves: true},
		History:       config.History{Keep: 30 * 24 * time.Hour},
		Ledger:        config.Ledger{Keep: 120 * 24 * time.Hour},
		Export:        config.Export{Dir: "~/Dropbox/Switchboard"},
		Usage:         config.Usage{By: config.ByAccount},
		Prices: config.Prices{
			Plans: map[string]float64{"max": 90, "pro": 0},
			Models: map[string]config.ModelPrices{
				"claude-opus-5-5": {Input: new(3.2), Output: new(16.0), CacheRead: new(0.16), CacheWrite5m: new(4.0), CacheWrite1h: new(6.4)},
				"claude-test-1":   {Output: new(12.5)},
			},
		},
	}

	got, err := load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadTakesALabelUpToTheLongestALabelMayBe(t *testing.T) {
	tests := []struct {
		name  string
		label string
		want  string
	}{
		{name: "100 characters", label: strings.Repeat("w", 100), want: strings.Repeat("w", 100)},
		{name: "100 characters of two bytes each", label: strings.Repeat("é", 100), want: strings.Repeat("é", 100)},
		{name: "100 characters of three bytes each", label: strings.Repeat("仕", 100), want: strings.Repeat("仕", 100)},
		{name: "none, which shows the account by its id", label: "", want: "work"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, "[[account]]\nid = \"work\"\nlabel = \""+tt.label+"\"\n")

			got, err := load(path)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if label := got.Accounts[0].Label; label != tt.want {
				t.Errorf("Load() label = %q, want %q", label, tt.want)
			}
		})
	}
}

func TestLoadFillsDefaults(t *testing.T) {
	path := writeConfig(t, `
[[account]]
id = "work"

[[account]]
id    = "personal"
label = "Personal"
`)
	want := &config.Config{
		Listen:         "127.0.0.1:4747",
		Upstream:       "https://api.anthropic.com",
		WhenRouterDown: config.Stop,
		WeekStarts:     time.Monday,
		Accounts: []config.Account{
			{ID: "work", Label: "work", Primary: true},
			{ID: "personal", Label: "Personal"},
		},
		Notifications: config.Notifications{Limits: true, Room: true, Warning: 0.9},
		History:       config.History{Keep: 400 * 24 * time.Hour},
		Ledger:        config.Ledger{Keep: 400 * 24 * time.Hour},
		Usage:         config.Usage{By: config.ByWindow},
		Pace:          config.Pace{Tell: true},
	}

	got, err := load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
	if got.Prime.On() {
		t.Errorf("Load() primes on %+v, want priming off without a day", got.Prime.Day)
	}
	if got.Export.On() {
		t.Errorf("Load() exports into %q, want the export off without a folder", got.Export.Dir)
	}
}

func TestLoadThePrimary(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   []config.Account
	}{
		{
			name:   "the first, without one marked",
			config: accountTOML("work") + accountTOML("side"),
			want:   []config.Account{{ID: "work", Label: "work", Primary: true}, {ID: "side", Label: "side"}},
		},
		{
			name:   "the one marked",
			config: accountTOML("work") + accountTOML("side") + "primary = true\n",
			want:   []config.Account{{ID: "work", Label: "work"}, {ID: "side", Label: "side", Primary: true}},
		},
		{
			name:   "the first, with the others marked not to be",
			config: accountTOML("work") + "primary = false\n" + accountTOML("side") + "primary = false\n",
			want:   []config.Account{{ID: "work", Label: "work", Primary: true}, {ID: "side", Label: "side"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if !slices.Equal(cfg.Accounts, tt.want) {
				t.Errorf("Load() accounts = %+v, want %+v", cfg.Accounts, tt.want)
			}
		})
	}
}

func TestLoadTheReserves(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   []config.Account
	}{
		{
			name:   "none without one given, on the primary as on the others",
			config: accountTOML("work") + accountTOML("side"),
			want:   []config.Account{{ID: "work", Label: "work", Primary: true}, {ID: "side", Label: "side"}},
		},
		{
			name:   "the primary's, given",
			config: accountTOML("work") + "reserve = 0.25\n" + accountTOML("side"),
			want:   []config.Account{{ID: "work", Label: "work", Primary: true, Reserve: 0.25}, {ID: "side", Label: "side"}},
		},
		{
			name:   "another account's, given",
			config: accountTOML("work") + accountTOML("side") + "reserve = 0.05\n",
			want:   []config.Account{{ID: "work", Label: "work", Primary: true}, {ID: "side", Label: "side", Reserve: 0.05}},
		},
		{
			name:   "another account's, given, with the primary marked",
			config: accountTOML("work") + "reserve = 0.05\n" + accountTOML("side") + "primary = true\n",
			want:   []config.Account{{ID: "work", Label: "work", Reserve: 0.05}, {ID: "side", Label: "side", Primary: true}},
		},
		{
			name:   "each account's, given",
			config: accountTOML("work") + "reserve = 0.1\n" + accountTOML("side") + "reserve = 0.2\n",
			want:   []config.Account{{ID: "work", Label: "work", Primary: true, Reserve: 0.1}, {ID: "side", Label: "side", Reserve: 0.2}},
		},
		{
			name:   "none, given as 0",
			config: accountTOML("work") + "reserve = 0\n" + accountTOML("side"),
			want:   []config.Account{{ID: "work", Label: "work", Primary: true}, {ID: "side", Label: "side"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if !slices.Equal(cfg.Accounts, tt.want) {
				t.Errorf("Load() accounts = %+v, want %+v", cfg.Accounts, tt.want)
			}
		})
	}
}

func TestLoadThePrimingDay(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   config.Day
	}{
		{name: "none without the table", want: config.Day{}},
		{name: "none with the table empty", config: "[prime]\n", want: config.Day{}},
		{name: "within a day", config: "[prime]\nday = \"08:00-23:00\"\n", want: config.Day{Start: 8 * time.Hour, End: 23 * time.Hour}},
		{name: "past midnight", config: "[prime]\nday = \"22:15-02:30\"\n", want: config.Day{Start: 22*time.Hour + 15*time.Minute, End: 2*time.Hour + 30*time.Minute}},
		{name: "ending at midnight", config: "[prime]\nday = \"08:00-00:00\"\n", want: config.Day{Start: 8 * time.Hour}},
		{name: "from midnight", config: "[prime]\nday = \"00:00-23:59\"\n", want: config.Day{End: 23*time.Hour + 59*time.Minute}},
		{name: "as an inline table", config: "prime = { day = \"06:00-21:00\" }\n", want: config.Day{Start: 6 * time.Hour, End: 21 * time.Hour}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config+accountTOML("work")))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Prime.Day != tt.want {
				t.Errorf("Load() day = %+v, want %+v", cfg.Prime.Day, tt.want)
			}
			if on, want := cfg.Prime.On(), tt.want != (config.Day{}); on != want {
				t.Errorf("Load() primes: %v, want %v", on, want)
			}
		})
	}
}

func TestLoadTheDayTheWeeksStartOn(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   time.Weekday
	}{
		{name: "monday, without one given", want: time.Monday},
		{name: "monday, given", config: "week_starts = \"monday\"\n", want: time.Monday},
		{name: "sunday, its name capitalised", config: "week_starts = \"Sunday\"\n", want: time.Sunday},
		{name: "saturday, in capitals", config: "week_starts = \"SATURDAY\"\n", want: time.Saturday},
		{name: "wednesday, in mixed case", config: "week_starts = \"wEdNeSdAy\"\n", want: time.Wednesday},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config+accountTOML("work")))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.WeekStarts != tt.want {
				t.Errorf("Load() starts the weeks on %v, want %v", cfg.WeekStarts, tt.want)
			}
		})
	}
}

func TestLoadWhatClaudeDoesWithTheRouterDown(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   config.RouterDown
	}{
		{name: "stop, without one given", want: config.Stop},
		{name: "stop, given", config: "when_router_down = \"stop\"\n", want: config.Stop},
		{name: "direct, given", config: "when_router_down = \"direct\"\n", want: config.Direct},
		{name: "direct, given in any case", config: "when_router_down = \"Direct\"\n", want: config.Direct},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config+accountTOML("work")))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.WhenRouterDown != tt.want {
				t.Errorf("Load() has claude, with the router down, %q, want %q", cfg.WhenRouterDown, tt.want)
			}
		})
	}
}

func TestParseRouterDownReadsEachByItsNameAloneInAnyCase(t *testing.T) {
	tests := []struct {
		given string
		want  config.RouterDown
		ok    bool
	}{
		{given: "stop", want: config.Stop, ok: true},
		{given: "STOP", want: config.Stop, ok: true},
		{given: "direct", want: config.Direct, ok: true},
		{given: "dIrEcT", want: config.Direct, ok: true},
		{given: ""},
		{given: "go"},
		{given: " direct"},
		{given: "directly"},
	}
	for _, tt := range tests {
		t.Run(tt.given, func(t *testing.T) {
			if got, ok := config.ParseRouterDown(tt.given); got != tt.want || ok != tt.ok {
				t.Errorf("ParseRouterDown(%q) = %q, %v, want %q, %v", tt.given, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestLoadTheLayoutUsageOpensWith(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   config.Layout
	}{
		{name: "by window, without one given", want: config.ByWindow},
		{name: "by window, without one given in [usage]", config: "[usage]\n", want: config.ByWindow},
		{name: "by window, given", config: "[usage]\nby = \"window\"\n", want: config.ByWindow},
		{name: "by account, given", config: "[usage]\nby = \"account\"\n", want: config.ByAccount},
		{name: "by account, given in any case", config: "[usage]\nby = \"Account\"\n", want: config.ByAccount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, accountTOML("work")+"\n"+tt.config))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Usage.By != tt.want {
				t.Errorf("Load() lays usage out by %q, want %q", cfg.Usage.By, tt.want)
			}
		})
	}
}

func TestParseLayoutReadsEachLayoutByItsNameAloneInAnyCase(t *testing.T) {
	tests := []struct {
		given string
		want  config.Layout
		ok    bool
	}{
		{given: "window", want: config.ByWindow, ok: true},
		{given: "account", want: config.ByAccount, ok: true},
		{given: "Window", want: config.ByWindow, ok: true},
		{given: "ACCOUNT", want: config.ByAccount, ok: true},
		{given: ""},
		{given: "accounts"},
		{given: " window"},
		{given: "matrix"},
	}
	for _, tt := range tests {
		if got, ok := config.ParseLayout(tt.given); got != tt.want || ok != tt.ok {
			t.Errorf("ParseLayout(%q) = %q, %v, want %q, %v", tt.given, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLoadEachPlanAnAccountCanBeOn(t *testing.T) {
	tests := []struct{ given, want string }{
		{given: "pro", want: "pro"},
		{given: "max", want: "max"},
		{given: "ultra", want: "ultra"},
		{given: "max5x", want: "max"},
		{given: "max20x", want: "ultra"},
	}
	for _, tt := range tests {
		cfg, err := load(writeConfig(t, accountTOML("work")+"plan = \""+tt.given+"\"\n"+accountTOML("side")+"\n[prices.plans]\n"+tt.given+" = 1\n"))
		if err != nil {
			t.Fatalf("Load() of an account on %s error = %v", tt.given, err)
		}
		want := map[string]float64{tt.want: 1}
		if cfg.Accounts[0].Plan != tt.want || cfg.Accounts[1].Plan != "" || !maps.Equal(cfg.Prices.Plans, want) {
			t.Errorf("Load() of %s has work on %q and side on %q, the plans priced %v, want work on %s, side's plan unknown, and %v",
				tt.given, cfg.Accounts[0].Plan, cfg.Accounts[1].Plan, cfg.Prices.Plans, tt.want, want)
		}
	}
	if !slices.Equal(config.Plans, []string{"pro", "max", "ultra"}) {
		t.Errorf("Plans = %q, want pro, max and ultra", config.Plans)
	}
}

func TestLoadTakesAPriceUpToAMillionDollars(t *testing.T) {
	cfg, err := load(writeConfig(t, accountTOML("work")+"\n[prices.plans]\nultra = 1000000\n\n[prices.models.claude-opus-5-5]\ninput = 1000000\n"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if plan, input := cfg.Prices.Plans["ultra"], cfg.Prices.Models["claude-opus-5-5"].Input; plan != 1e6 || input == nil || *input != 1e6 {
		t.Errorf("Load() prices ultra at %v and opus's input at %v, want each at 1,000,000", plan, input)
	}
}

func TestAModelsPricesAreCompleteWithEveryKindOfTokenGiven(t *testing.T) {
	every := config.ModelPrices{Input: new(1.0), Output: new(2.0), CacheRead: new(0.0), CacheWrite5m: new(3.0), CacheWrite1h: new(4.0)}
	if !every.Complete() {
		t.Errorf("%+v isn't complete, want it to be, a price of 0 among them", every)
	}
	for name, without := range map[string]func(*config.ModelPrices){
		"input":          func(m *config.ModelPrices) { m.Input = nil },
		"output":         func(m *config.ModelPrices) { m.Output = nil },
		"cache_read":     func(m *config.ModelPrices) { m.CacheRead = nil },
		"cache_write_5m": func(m *config.ModelPrices) { m.CacheWrite5m = nil },
		"cache_write_1h": func(m *config.ModelPrices) { m.CacheWrite1h = nil },
	} {
		some := every
		without(&some)
		if some.Complete() {
			t.Errorf("the prices without %s are complete, want them not to be", name)
		}
	}
}

func TestADayReadsAsPrimeGivesIt(t *testing.T) {
	for _, text := range []string{"08:00-23:00", "22:15-02:30", "08:00-00:00", "00:00-23:59", "07:05-19:45"} {
		if day, err := config.ParseDay(text); err != nil || day.String() != text {
			t.Errorf("ParseDay(%q) = %v, %v; want a day that reads as it", text, day, err)
		}
	}
}

func TestADayRefusedSaysWhyApartFromItsKeyAndValue(t *testing.T) {
	tests := []struct {
		text, why string
	}{
		{text: "8-9", why: "must be two times of day, HH:MM, joined by -, such as 08:00-23:00"},
		{text: "08:00-08:00", why: "must end at another time than it starts; an end before the start is past midnight"},
	}
	for _, tt := range tests {
		_, err := config.ParseDay(tt.text)
		wrong, ok := errors.AsType[*config.WrongValue](err)
		if !ok || wrong.Why != tt.why {
			t.Errorf("ParseDay(%q) fails with %v, want a WrongValue saying %q", tt.text, err, tt.why)
			continue
		}
		if want := fmt.Sprintf("prime.day %q: %s", tt.text, tt.why); err.Error() != want {
			t.Errorf("ParseDay(%q) fails saying %q, want %q, the key and the value before why", tt.text, err, want)
		}
	}
}

func TestAWrongValueHidesATokenInItsValue(t *testing.T) {
	_, err := config.ParseDay("sk-ant-oat01-" + strings.Repeat("x", 40))
	if err == nil || strings.Contains(err.Error(), "sk-ant-oat01-") {
		t.Errorf("ParseDay of a token fails saying %v, want the token hidden", err)
	}
}

func TestAccountsIDs(t *testing.T) {
	accounts := config.Accounts{{ID: "work", Label: "Work"}, {ID: "side", Label: "Side"}}
	if got, want := accounts.IDs(), []string{"work", "side"}; !slices.Equal(got, want) {
		t.Errorf("IDs() = %q, want %q", got, want)
	}
}

func TestAccountsPrimary(t *testing.T) {
	tests := []struct {
		name     string
		accounts config.Accounts
		want     string
	}{
		{name: "the one marked", accounts: config.Accounts{{ID: "work"}, {ID: "side", Primary: true}}, want: "side"},
		{name: "the first, without one marked", accounts: config.Accounts{{ID: "work"}, {ID: "side"}}, want: "work"},
		{name: "the only one", accounts: config.Accounts{{ID: "work"}}, want: "work"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.accounts.Primary().ID; got != tt.want {
				t.Errorf("Primary() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestPrimaryIndex(t *testing.T) {
	tests := []struct {
		name  string
		marks []bool
		want  int
	}{
		{name: "the one marked", marks: []bool{false, false, true}, want: 2},
		{name: "the first, without one marked", marks: []bool{false, false}, want: 0},
		{name: "none: the first's place", marks: nil, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := config.PrimaryIndex(tt.marks, func(marked bool) bool { return marked }); got != tt.want {
				t.Errorf("PrimaryIndex(%v) = %d, want %d", tt.marks, got, tt.want)
			}
		})
	}
}

func TestLoadAcceptsLoopbackListenAndHTTPUpstream(t *testing.T) {
	tests := []struct {
		name     string
		listen   string
		upstream string
	}{
		{name: "IPv4 loopback", listen: "127.0.0.1:4747", upstream: "https://api.anthropic.com"},
		{name: "IPv6 loopback", listen: "[::1]:4747", upstream: "https://api.anthropic.com"},
		{name: "elsewhere in 127.0.0.0/8", listen: "127.0.0.2:65535", upstream: "https://api.anthropic.com"},
		{name: "plain http upstream on IPv4 loopback", listen: "127.0.0.1:4747", upstream: "http://127.0.0.1:8080"},
		{name: "plain http upstream on IPv6 loopback", listen: "127.0.0.1:4747", upstream: "http://[::1]:8080"},
		{name: "https upstream with a path", listen: "127.0.0.1:4747", upstream: "https://example.com/anthropic"},
		{name: "https upstream on localhost", listen: "127.0.0.1:4747", upstream: "https://localhost:8443"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := fmt.Sprintf("listen = %q\nupstream = %q\n", tt.listen, tt.upstream) + accountTOML("work")

			cfg, err := load(writeConfig(t, content))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Listen != tt.listen || cfg.Upstream != tt.upstream {
				t.Errorf("Load() listen, upstream = %q, %q, want %q, %q", cfg.Listen, cfg.Upstream, tt.listen, tt.upstream)
			}
		})
	}
}

func TestLoadNotifications(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   config.Notifications
	}{
		{name: "limits, room and warnings at 90% without the table", want: config.Notifications{Limits: true, Room: true, Warning: 0.9}},
		{name: "the same with the table empty", config: "[notifications]\n", want: config.Notifications{Limits: true, Room: true, Warning: 0.9}},
		{name: "without limits", config: "[notifications]\nlimits = false\n", want: config.Notifications{Room: true, Warning: 0.9}},
		{name: "without room again", config: "[notifications]\nroom = false\n", want: config.Notifications{Limits: true, Warning: 0.9}},
		{name: "warning at another share", config: "[notifications]\nwarning = 0.75\n", want: config.Notifications{Limits: true, Room: true, Warning: 0.75}},
		{name: "without warnings", config: "[notifications]\nwarning = 0\n", want: config.Notifications{Limits: true, Room: true}},
		{name: "with moves", config: "[notifications]\nmoves = true\n", want: config.Notifications{Limits: true, Room: true, Warning: 0.9, Moves: true}},
		{name: "as an inline table", config: "notifications = { moves = true }\n", want: config.Notifications{Limits: true, Room: true, Warning: 0.9, Moves: true}},
		{
			name:   "none at all",
			config: "[notifications]\nlimits  = false\nroom    = false\nwarning = 0\nmoves   = false\n",
			want:   config.Notifications{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config+accountTOML("work")))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Notifications != tt.want {
				t.Errorf("Load() notifications = %+v, want %+v", cfg.Notifications, tt.want)
			}
		})
	}
}

func TestLoadWhetherTheDashboardDrawsNerdFontGlyphs(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   config.Dashboard
	}{
		{name: "not without the table, as a font without them draws boxes"},
		{name: "not with the table empty", config: "[dashboard]\n"},
		{name: "where it's turned on", config: "[dashboard]\nnerd_font = true\n", want: config.Dashboard{NerdFont: true}},
		{name: "not where it's turned off", config: "[dashboard]\nnerd_font = false\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.config+accountTOML("work")))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Dashboard != tt.want {
				t.Errorf("Load() dashboard = %+v, want %+v", cfg.Dashboard, tt.want)
			}
		})
	}
}

func TestLoadWhichPoolsSessionsAreToldOfTheirPace(t *testing.T) {
	const tellsAcme, silencesAcme = "tell_pace = true\n", "tell_pace = false\n"
	tests := []struct {
		name, pace, acme string
		// The pool q7mt is Acme's.
		wantOthers, wantAcme bool
	}{
		{name: "every pool's without the table", wantOthers: true, wantAcme: true},
		{name: "every pool's with the table empty", pace: "[pace]\n", wantOthers: true, wantAcme: true},
		{name: "none with it off", pace: "[pace]\ntell = false\n"},
		{name: "one pool's alone with it off for the rest", pace: "[pace]\ntell = false\n", acme: tellsAcme, wantAcme: true},
		{name: "all but one pool's", acme: silencesAcme, wantOthers: true},
		{name: "a pool's own word that says the same", pace: "[pace]\ntell = true\n", acme: tellsAcme, wantOthers: true, wantAcme: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(writeConfig(t, tt.pace+`
[[account]]
id   = "work"
pool = "b2n8"

[[pool]]
id = "b2n8"

[[pool]]
id   = "q7mt"
dirs = ["/Volumes/Acme"]
`+tt.acme))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			for pool, want := range map[string]bool{"": tt.wantOthers, "b2n8": tt.wantOthers, "q7mt": tt.wantAcme} {
				if got := cfg.Pace.Tells(pool); got != want {
					t.Errorf("Load().Pace.Tells(%q) = %t, want %t", pool, got, want)
				}
			}
		})
	}
}

var keeps = []struct {
	table     string
	byDefault time.Duration
	kept      func(*config.Config) time.Duration
}{
	{table: "history", byDefault: 400 * 24 * time.Hour, kept: func(cfg *config.Config) time.Duration { return cfg.History.Keep }},
	{table: "ledger", byDefault: 400 * 24 * time.Hour, kept: func(cfg *config.Config) time.Duration { return cfg.Ledger.Keep }},
}

func TestLoadHowLongTheHistoryAndTheLedgerAreKept(t *testing.T) {
	const day = 24 * time.Hour
	for _, kept := range keeps {
		keep := func(given string) string { return "[" + kept.table + "]\nkeep = \"" + given + "\"\n" }
		tests := []struct {
			name   string
			config string
			want   time.Duration
		}{
			{name: "its default without the table", want: kept.byDefault},
			{name: "its default with the table empty", config: "[" + kept.table + "]\n", want: kept.byDefault},
			{name: "a week and a day, the least", config: keep("8d"), want: 8 * day},
			{name: "a thousand days", config: keep("1000d"), want: 1000 * day},
			{name: "the most days a duration holds", config: keep("106751d"), want: 106751 * day},
			{name: "forever", config: keep("forever"), want: dayfile.Forever},
			{name: "forever, given more days than a duration holds", config: keep("106752d"), want: dayfile.Forever},
			{name: "forever, given more days than a count holds", config: keep("99999999999999999999d"), want: dayfile.Forever},
			{name: "as an inline table", config: kept.table + " = { keep = \"30d\" }\n", want: 30 * day},
		}
		t.Run(kept.table, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					cfg, err := load(writeConfig(t, tt.config+accountTOML("work")))
					if err != nil {
						t.Fatalf("Load() error = %v", err)
					}
					if got := kept.kept(cfg); got != tt.want {
						t.Errorf("Load() keeps the %s %v, want %v", kept.table, got, tt.want)
					}
				})
			}
		})
	}
}

func TestLoadReportsAKeepThatIsntOne(t *testing.T) {
	tests := []struct {
		name  string
		given string
	}{
		{name: "short of a week and a day", given: "7d"},
		{name: "none", given: "0d"},
		{name: "without its unit", given: "14"},
		{name: "in weeks", given: "2w"},
		{name: "without a number", given: "d"},
		{name: "below none", given: "-1d"},
		{name: "with a sign", given: "+9d"},
		{name: "with its unit in capitals", given: "14D"},
		{name: "with a space", given: " 14d"},
		{name: "a fraction too great to be a count", given: "99999999999999999999.5d"},
		{name: "forever in capitals", given: "Forever"},
		{name: "given empty", given: ""},
	}
	for _, kept := range keeps {
		t.Run(kept.table, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					path := writeConfig(t, "["+kept.table+"]\nkeep = \""+tt.given+"\"\n"+accountTOML("work"))

					_, err := load(path)
					want := []string{fmt.Sprintf("%s.keep %q: must be a whole number of days from 8d, a week and a day, or forever, such as %dd",
						kept.table, tt.given, kept.byDefault/(24*time.Hour))}
					if got := problems(t, path, err); !slices.Equal(got, want) {
						t.Errorf("Load() problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
					}
				})
			}
		})
	}
}

func TestLoadReadsTheFolderToExportInto(t *testing.T) {
	tests := []struct {
		name, config string
		want         config.Export
	}{
		{name: "an absolute path", config: "[export]\ndir = \"/Volumes/Backup/Switchboard\"\n", want: config.Export{Dir: "/Volumes/Backup/Switchboard"}},
		{name: "a path in the home directory", config: "[export]\ndir = \"~/Dropbox/Switchboard\"\n", want: config.Export{Dir: "~/Dropbox/Switchboard"}},
		{name: "the home directory itself", config: "[export]\ndir = \"~/\"\n", want: config.Export{Dir: "~/"}},
		{name: "none, an [export] without a dir", config: "[export]\n"},
		{name: "none, a dir given empty", config: "[export]\ndir = \"\"\n"},
		{name: "none, without an [export]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.config+accountTOML("work"))

			got, err := load(path)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got.Export != tt.want || got.Export.On() != (tt.want.Dir != "") {
				t.Errorf("Load() exports as %+v, on %v; want %+v", got.Export, got.Export.On(), tt.want)
			}
		})
	}
}

func TestLoadReportsAFolderToExportIntoThatIsntOne(t *testing.T) {
	tests := []struct {
		name, given string
	}{
		{name: "relative", given: "Dropbox/Switchboard"},
		{name: "relative to the working directory", given: "./Switchboard"},
		{name: "the home directory without its slash", given: "~"},
		{name: "another user's home directory", given: "~work/Switchboard"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, "[export]\ndir = \""+tt.given+"\"\n"+accountTOML("work"))

			_, err := load(path)
			want := []string{fmt.Sprintf("export.dir %q: must be an absolute path, or one starting ~/, the home directory's, such as ~/Dropbox/Switchboard", tt.given)}
			if got := problems(t, path, err); !slices.Equal(got, want) {
				t.Errorf("Load() problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

func TestTheFolderToExportIntoIsFoundInTheHomeDirectory(t *testing.T) {
	home := func() (string, error) { return "/Users/test", nil }
	tests := []struct {
		name, dir, want string
	}{
		{name: "an absolute path, as it is", dir: "/Volumes/Backup/Switchboard", want: "/Volumes/Backup/Switchboard"},
		{name: "an absolute path, cleaned", dir: "/Volumes/Backup/./Switchboard/", want: "/Volumes/Backup/Switchboard"},
		{name: "a path in the home directory", dir: "~/Dropbox/Switchboard", want: "/Users/test/Dropbox/Switchboard"},
		{name: "the home directory itself", dir: "~/", want: "/Users/test"},
		{name: "none", dir: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := config.Export{Dir: tt.dir}.Folder(home)
			if err != nil || got != tt.want {
				t.Errorf("Folder() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestTheFolderToExportIntoCantBeFoundWithoutAHomeDirectory(t *testing.T) {
	tests := []struct {
		name    string
		homeDir func() (string, error)
	}{
		{name: "the home directory unknown", homeDir: func() (string, error) { return "", errors.New("$HOME is not defined") }},
		{name: "a home directory that isn't an absolute path", homeDir: func() (string, error) { return "home", nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := config.Export{Dir: "~/Dropbox/Switchboard"}.Folder(tt.homeDir)
			if err == nil || !strings.Contains(err.Error(), "find the home directory export.dir is in") {
				t.Errorf("Folder() = %q, %v; want it to fail, saying it can't find the home directory", got, err)
			}
		})
	}
}

func TestParseDaysReadsAWholeNumberOfDays(t *testing.T) {
	tests := []struct {
		given string
		want  uint64
		ok    bool
	}{
		{given: "14d", want: 14, ok: true},
		{given: "0d", want: 0, ok: true},
		{given: "014d", want: 14, ok: true},
		{given: "401d", want: 401, ok: true},
		{given: "18446744073709551615d", want: math.MaxUint64, ok: true},
		{given: "18446744073709551616d", want: math.MaxUint64, ok: true},
		{given: "99999999999999999999d", want: math.MaxUint64, ok: true},
		{given: "+2d"}, {given: "-2d"}, {given: "14"}, {given: "d"}, {given: "14D"}, {given: " 14d"}, {given: "2w"}, {given: "1.5d"},
		{given: "14dd"}, {given: "99999999999999999999.5d"}, {given: "99999999999999999999 d"}, {given: ""},
	}
	for _, tt := range tests {
		if got, ok := config.ParseDays(tt.given); got != tt.want || ok != tt.ok {
			t.Errorf("ParseDays(%q) = %d, %v, want %d, %v", tt.given, got, ok, tt.want, tt.ok)
		}
	}
}

func TestMostDaysIsTheMostWholeDaysADurationHolds(t *testing.T) {
	const day = 24 * time.Hour
	if most := time.Duration(config.MostDays) * day; most <= 0 || math.MaxInt64-most >= day {
		t.Errorf("MostDays = %d, %v long; want the most whole days a time.Duration holds", config.MostDays, most)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := load(filepath.Join(t.TempDir(), "config.toml"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load() error = %v, want one matching fs.ErrNotExist", err)
	}
}

func TestLoadUndecodableFile(t *testing.T) {
	tests := []struct {
		name   string
		config string
	}{
		{name: "syntax error", config: "listen = \"127.0.0.1:4747\n"},
		{name: "wrong type", config: "listen = 4747\n"},
		{name: "account as a single table", config: "[account]\nid = \"work\"\n"},
		{name: "a warning in words", config: "notifications = { warning = \"high\" }\n"},
		{name: "a pace to tell in words", config: "pace = { tell = \"no\" }\n"},
		{name: "a pool's pace to tell in words", config: "pool = [{ id = \"b2n8\", tell_pace = \"no\" }]\n"},
		{name: "a reserve in words", config: "account = [{ id = \"work\", reserve = \"some\" }]\n"},
		{name: "the primary in words", config: "account = [{ id = \"work\", primary = \"yes\" }]\n"},
		{name: "a day as a number", config: "prime = { day = 8 }\n"},
		{name: "a keep as a number", config: "history = { keep = 14 }\n"},
		{name: "the ledger's keep as a number", config: "ledger = { keep = 90 }\n"},
		{name: "the week's start as a number", config: "week_starts = 1\n"},
		{name: "the layout as a number", config: "usage = { by = 1 }\n"},
		{name: "the router down as a flag", config: "when_router_down = true\n"},
		{name: "a plan as a number", config: "account = [{ id = \"work\", plan = 5 }]\n"},
		{name: "a plan's price in words", config: "prices = { plans = { max = \"ninety\" } }\n"},
		{name: "a model's price in words", config: "prices = { models = { claude-opus-5-5 = { input = \"cheap\" } } }\n"},
		{name: "a model's prices as a number", config: "prices = { models = { claude-opus-5-5 = 3 } }\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.config)

			_, err := load(path)
			if err == nil {
				t.Fatal("Load() succeeded, want an error")
			}
			if want := "parse config " + path + ": toml: line 1"; !strings.HasPrefix(err.Error(), want) {
				t.Errorf("Load() error = %q, want it to start with %q", err, want)
			}
		})
	}
}

func TestLoadReportsProblems(t *testing.T) {
	work := accountTOML("work")
	notLoopback := func(listen string) string {
		return fmt.Sprintf("listen %q: host must be a loopback IP address, 127.0.0.1 or ::1, so no other machine can use the proxy's tokens; a name, even localhost, can lead a client to another address", listen)
	}
	plaintext := func(upstream string) string {
		return fmt.Sprintf("upstream %q: must use https unless its host is a loopback IP address, such as 127.0.0.1, so account tokens never cross a network in plaintext", upstream)
	}
	reserve := func(account string, share string) string {
		return fmt.Sprintf("account %q: reserve %s: must be at least 0 and less than 1, the share of every window the router leaves unused, such as 0.1", account, share)
	}
	day := func(given string) string {
		return fmt.Sprintf("prime.day %q: must be two times of day, HH:MM, joined by -, such as 08:00-23:00", given)
	}
	keep := func(key, given, example string) string {
		return fmt.Sprintf("%s %q: must be a whole number of days from 8d, a week and a day, or forever, such as %s", key, given, example)
	}
	weekStarts := func(given string) string {
		return fmt.Sprintf("week_starts %q: must be a day of the week, by its name in English, such as monday", given)
	}
	down := func(given string) string {
		return fmt.Sprintf("when_router_down %q: must be stop, claude starting nothing while the router is down, or direct, claude connecting directly on an account's token", given)
	}
	by := func(given string) string {
		return fmt.Sprintf("usage.by %q: must be window, the accounts compared a window at a time, or account, each account's windows together", given)
	}
	plan := func(account, given string) string {
		return fmt.Sprintf("account %q: plan %q: must be pro, max or ultra, the plan the account's subscription is on", account, given)
	}
	planPrice := func(plan, given string) string {
		return fmt.Sprintf("prices.plans.%s %q: must be a number from 0 to 1,000,000: the plan's price in US dollars a month", plan, given)
	}
	modelPrice := func(key, given string) string {
		return fmt.Sprintf("prices.models.%s %q: must be a number from 0 to 1,000,000: the price in US dollars a million tokens", key, given)
	}
	const tokenEnv = `unknown key "account.token_env": tokens now live in files, at <state dir>/tokens/<id>, ` +
		"the state dir being $XDG_STATE_HOME/switchboard, else ~/.local/state/switchboard"
	tests := []struct {
		name   string
		config string
		want   []string
	}{
		{
			name:   "unknown top-level key",
			config: "listn = \"127.0.0.1:4747\"\n" + work,
			want:   []string{`unknown key "listn"`},
		},
		{
			name:   "unknown account key, once however many accounts repeat it",
			config: accountTOML("work") + "labl = \"Work\"\n" + accountTOML("personal") + "labl = \"Personal\"\n",
			want:   []string{`unknown key "account.labl"`},
		},
		{
			name:   "unknown table, without its keys",
			config: work + "\n[proxy]\nport = 4747\nhost.name = \"localhost\"\n",
			want:   []string{`unknown key "proxy"`},
		},
		{
			name:   "unknown notifications key",
			config: "[notifications]\nsound = true\n" + work,
			want:   []string{`unknown key "notifications.sound"`},
		},
		{
			name:   "unknown dashboard key",
			config: "[dashboard]\nnerd_fonts = true\n" + work,
			want:   []string{`unknown key "dashboard.nerd_fonts"`},
		},
		{
			name:   "an unknown key of the pace, and one of a pool's",
			config: "[pace]\ntells = false\n[[account]]\nid = \"work\"\npool = \"b2n8\"\n[[pool]]\nid = \"b2n8\"\ntells_pace = false\n",
			want:   []string{`unknown key "pace.tells"`, `unknown key "pool.tells_pace"`},
		},
		{
			name:   "unknown prime key",
			config: "[prime]\nstart = \"08:00\"\n" + work,
			want:   []string{`unknown key "prime.start"`},
		},
		{
			name:   "unknown history key",
			config: "[history]\nkeep = \"14d\"\ndays = 14\n" + work,
			want:   []string{`unknown key "history.days"`},
		},
		{
			name:   "unknown ledger key",
			config: "[ledger]\nkeep = \"90d\"\nsummaries = \"400d\"\n" + work,
			want:   []string{`unknown key "ledger.summaries"`},
		},
		{
			name:   "unknown usage key",
			config: work + "\n[usage]\nby = \"window\"\nwindows = [\"5h\"]\n",
			want:   []string{`unknown key "usage.windows"`},
		},
		{
			name:   "the token variable of a config from before token files, once however many accounts give one",
			config: work + "token_env = \"CLAUDE_TOKEN_WORK\"\n" + accountTOML("personal") + "token_env = \"CLAUDE_TOKEN_PERSONAL\"\n",
			want:   []string{tokenEnv},
		},
		{
			name:   "a warning at the whole of a window's limit",
			config: "[notifications]\nwarning = 1\n" + work,
			want:   []string{"notifications.warning 1: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none"},
		},
		{
			name:   "a warning past the whole of a window's limit",
			config: "[notifications]\nwarning = 1.5\n" + work,
			want:   []string{"notifications.warning 1.5: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none"},
		},
		{
			name:   "a warning below none",
			config: "[notifications]\nwarning = -0.1\n" + work,
			want:   []string{"notifications.warning -0.1: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none"},
		},
		{
			name:   "a warning that isn't a number",
			config: "[notifications]\nwarning = nan\n" + work,
			want:   []string{"notifications.warning NaN: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none"},
		},
		{
			name:   "an endless warning",
			config: "[notifications]\nwarning = inf\n" + work,
			want:   []string{"notifications.warning +Inf: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none"},
		},
		{
			name:   "a reserve of the whole of each window",
			config: work + "reserve = 1\n",
			want:   []string{reserve("work", "1")},
		},
		{
			name:   "a reserve past the whole of each window",
			config: work + "reserve = 1.5\n",
			want:   []string{reserve("work", "1.5")},
		},
		{
			name:   "a reserve below none",
			config: work + accountTOML("side") + "reserve = -0.1\n",
			want:   []string{reserve("side", "-0.1")},
		},
		{
			name:   "a reserve that isn't a number",
			config: work + "reserve = nan\n",
			want:   []string{reserve("work", "NaN")},
		},
		{
			name:   "an endless reserve",
			config: work + "reserve = inf\n",
			want:   []string{reserve("work", "+Inf")},
		},
		{
			name:   "two primaries",
			config: work + "primary = true\n" + accountTOML("side") + "primary = true\n",
			want:   []string{`primary is set on account "work" and account "side": only one account can be the primary, the one the browser and the Claude apps use`},
		},
		{
			name: "three primaries, once, naming each",
			config: work + "primary = true\n" + accountTOML("personal") + "primary = false\n" +
				"\n[[account]]\nprimary = true\n" + accountTOML("side") + "primary = true\n",
			want: []string{
				"account #3: id is required",
				`primary is set on account "work", account #3 and account "side": only one account can be the primary, the one the browser and the Claude apps use`,
			},
		},
		{name: "a day without its end", config: "[prime]\nday = \"08:00\"\n" + work, want: []string{day("08:00")}},
		{name: "a day with a time of day that isn't one", config: "[prime]\nday = \"08:00-24:00\"\n" + work, want: []string{day("08:00-24:00")}},
		{name: "a day with an hour of one digit", config: "[prime]\nday = \"8:00-23:00\"\n" + work, want: []string{day("8:00-23:00")}},
		{name: "a day with seconds", config: "[prime]\nday = \"08:00:00-23:00:00\"\n" + work, want: []string{day("08:00:00-23:00:00")}},
		{name: "a day with spaces", config: "[prime]\nday = \"08:00 - 23:00\"\n" + work, want: []string{day("08:00 - 23:00")}},
		{name: "a day of three times", config: "[prime]\nday = \"08:00-12:00-23:00\"\n" + work, want: []string{day("08:00-12:00-23:00")}},
		{name: "a day in words", config: "[prime]\nday = \"mornings\"\n" + work, want: []string{day("mornings")}},
		{
			name:   "a day that ends as it starts",
			config: "[prime]\nday = \"08:00-08:00\"\n" + work,
			want:   []string{`prime.day "08:00-08:00": must end at another time than it starts; an end before the start is past midnight`},
		},
		{name: "a week starting on a day cut short", config: "week_starts = \"mon\"\n" + work, want: []string{weekStarts("mon")}},
		{name: "a week starting on days", config: "week_starts = \"Sundays\"\n" + work, want: []string{weekStarts("Sundays")}},
		{name: "a week starting on a day in another language", config: "week_starts = \"lundi\"\n" + work, want: []string{weekStarts("lundi")}},
		{name: "a week starting on a day's number", config: "week_starts = \"1\"\n" + work, want: []string{weekStarts("1")}},
		{name: "a week starting on a day with a space", config: "week_starts = \" monday\"\n" + work, want: []string{weekStarts(" monday")}},
		{name: "the router down, a mode it has none of", config: "when_router_down = \"wait\"\n" + work, want: []string{down("wait")}},
		{name: "the router down, given empty", config: "when_router_down = \"\"\n" + work, want: []string{down("")}},
		{name: "a layout of several", config: work + "\n[usage]\nby = \"windows\"\n", want: []string{by("windows")}},
		{name: "a layout usage has none of", config: work + "\n[usage]\nby = \"matrix\"\n", want: []string{by("matrix")}},
		{name: "a layout given empty", config: work + "\n[usage]\nby = \"\"\n", want: []string{by("")}},
		{name: "a plan the table doesn't know", config: work + "plan = \"max10x\"\n", want: []string{plan("work", "max10x")}},
		{name: "a plan in another case", config: work + "plan = \"Max5x\"\n", want: []string{plan("work", "Max5x")}},
		{name: "a plan by the name it's shown by", config: work + accountTOML("side") + "plan = \"Ultra\"\n", want: []string{plan("side", "Ultra")}},
		{
			name:   "a plan's price below none, by its old name",
			config: work + "\n[prices.plans]\nmax5x = -1\n",
			want:   []string{planPrice("max5x", "-1")},
		},
		{
			name:   "a plan's price that isn't a number",
			config: work + "\n[prices.plans]\npro = nan\n",
			want:   []string{planPrice("pro", "NaN")},
		},
		{
			name:   "an endless plan's price",
			config: work + "\n[prices.plans]\nultra = inf\n",
			want:   []string{planPrice("ultra", "+Inf")},
		},
		{
			name:   "a plan's price past a million dollars a month",
			config: work + "\n[prices.plans]\nmax = 1000000.01\n",
			want:   []string{planPrice("max", "1.00000001e+06")},
		},
		{
			name:   "a model's price past a million dollars a million tokens",
			config: work + "\n[prices.models.claude-opus-5-5]\noutput = 1000001\n",
			want:   []string{modelPrice("claude-opus-5-5.output", "1.000001e+06")},
		},
		{
			name:   "plans priced by their old names and their new",
			config: work + "\n[prices.plans]\nmax = 90\nmax5x = 90\nmax20x = 180\nultra = 190\npro = 20\n",
			want: []string{
				"prices.plans.max20x and prices.plans.ultra price the same plan: give it one price, by prices.plans.ultra",
				"prices.plans.max5x and prices.plans.max price the same plan: give it one price, by prices.plans.max",
			},
		},
		{
			name:   "the price of a plan the table doesn't know, its value never quoted",
			config: work + "\n[prices.plans]\nmax10x = 400\nteam = -1\n",
			want:   []string{`unknown key "prices.plans.max10x"`, `unknown key "prices.plans.team"`},
		},
		{
			name:   "a model's prices below none, and not a number, each in the config's order",
			config: work + "\n[prices.models.claude-opus-5-5]\ncache_write_1h = -6.4\ninput = -0.5\noutput = nan\ncache_read = 0.16\ncache_write_5m = -inf\n",
			want: []string{
				modelPrice("claude-opus-5-5.input", "-0.5"), modelPrice("claude-opus-5-5.output", "NaN"),
				modelPrice("claude-opus-5-5.cache_write_5m", "-Inf"), modelPrice("claude-opus-5-5.cache_write_1h", "-6.4"),
			},
		},
		{
			name:   "an endless price of a model the table doesn't know, by an id that needs quoting",
			config: work + "\n[prices.models.\"claude-test-1.5\"]\noutput = inf\n",
			want:   []string{modelPrice(`"claude-test-1.5".output`, "+Inf")},
		},
		{
			name:   "the models' prices, by their ids in order",
			config: work + "\n[prices.models.claude-sonnet-5]\ninput = -2\n\n[prices.models.claude-haiku-4-5]\ninput = -1\n",
			want:   []string{modelPrice("claude-haiku-4-5.input", "-1"), modelPrice("claude-sonnet-5.input", "-2")},
		},
		{
			name:   "a kind of token the table doesn't know, its value never quoted",
			config: work + "\n[prices.models.claude-opus-5-5]\ninput = 3\ncache_write_2h = -1\n",
			want:   []string{`unknown key "prices.models.claude-opus-5-5.cache_write_2h"`},
		},
		{
			name:   "an unknown table of prices",
			config: work + "\n[prices.tools]\nweb_search = 10\n",
			want:   []string{`unknown key "prices.tools"`},
		},
		{
			name:   "an unknown key of prices",
			config: "[prices]\ncurrency = \"GBP\"\n" + work,
			want:   []string{`unknown key "prices.currency"`},
		},
		{
			name:   "no accounts",
			config: "listen = \"127.0.0.1:4747\"\n",
			want:   []string{"no accounts: add an [[account]] table for each Claude subscription"},
		},
		{
			name:   "empty file",
			config: "",
			want:   []string{"no accounts: add an [[account]] table for each Claude subscription"},
		},
		{
			name:   "missing id",
			config: work + "\n[[account]]\nlabel = \"Personal\"\n",
			want:   []string{"account #2: id is required"},
		},
		{
			name:   "id starting with a dash",
			config: accountTOML("-work"),
			want:   []string{`account "-work": id must start with a letter or digit and contain only letters, digits, '-' and '_'`},
		},
		{
			name:   "id with a space",
			config: accountTOML("side project"),
			want:   []string{`account "side project": id must start with a letter or digit and contain only letters, digits, '-' and '_'`},
		},
		{
			name:   "id that's a path, which would name a token file elsewhere",
			config: accountTOML("../work"),
			want:   []string{`account "../work": id must start with a letter or digit and contain only letters, digits, '-' and '_'`},
		},
		{
			name:   "id with a dot",
			config: accountTOML("work.old"),
			want:   []string{`account "work.old": id must start with a letter or digit and contain only letters, digits, '-' and '_'`},
		},
		{
			name:   "the id pin takes to mean routing",
			config: accountTOML("auto"),
			want:   []string{`account "auto": id is reserved for switchboard pin auto`},
		},
		{
			name:   "the id pin takes to mean routing, in another case",
			config: accountTOML("Auto"),
			want:   []string{`account "Auto": id is reserved for switchboard pin auto`},
		},
		{
			name:   "duplicate id, once however often it repeats",
			config: work + accountTOML("work") + accountTOML("work"),
			want:   []string{`duplicate account id "work"`},
		},
		{
			name:   "ids that differ only in case, which would share a token file",
			config: work + accountTOML("Work"),
			want:   []string{`account ids "work" and "Work" differ only in case, so they'd share a token file, as macOS ignores case in file names`},
		},
		{
			name:   "ids that differ only in case, once for each however often it repeats",
			config: work + accountTOML("Work") + accountTOML("WORK") + accountTOML("Work"),
			want: []string{
				`account ids "work" and "Work" differ only in case, so they'd share a token file, as macOS ignores case in file names`,
				`account ids "work" and "WORK" differ only in case, so they'd share a token file, as macOS ignores case in file names`,
				`duplicate account id "Work"`,
			},
		},
		{
			name:   "an id that looks like a token, named by its place",
			config: work + accountTOML(tokenShaped),
			want:   []string{"account #2: id looks like a token, which an id mustn't, as it shows wherever the account does"},
		},
		{
			name:   "a label that looks like a token",
			config: work + "label = \"Work " + tokenShaped + "\"\n",
			want:   []string{`account "work": label looks like a token, which a label mustn't, as it shows wherever the account does`},
		},
		{
			name:   "a label that looks like a token once a character drawn as nothing within it is dropped, as it's shown",
			config: work + "label = \"Work sk\\u200b" + strings.TrimPrefix(tokenShaped, "sk") + "\"\n",
			want:   []string{`account "work": label looks like a token, which a label mustn't, as it shows wherever the account does`},
		},
		{
			name:   "a label past the longest a label may be, never quoted",
			config: work + "label = \"" + strings.Repeat("w", 101) + "\"\n",
			want:   []string{`account "work": label is 101 characters: must be at most 100`},
		},
		{
			name:   "a label past the longest a label may be, counted in characters, not bytes",
			config: work + "label = \"" + strings.Repeat("é", 101) + "\"\n",
			want:   []string{`account "work": label is 101 characters: must be at most 100`},
		},
		{
			name:   "a label that looks like a token and is too long, told only that it looks like a token",
			config: work + "label = \"" + tokenShaped + strings.Repeat("w", 101) + "\"\n",
			want:   []string{`account "work": label looks like a token, which a label mustn't, as it shows wherever the account does`},
		},
		{
			name:   "empty listen",
			config: "listen = \"\"\n" + work,
			want:   []string{`listen "": must be host:port, such as 127.0.0.1:4747 or [::1]:4747`},
		},
		{
			name:   "listen without a port",
			config: "listen = \"127.0.0.1\"\n" + work,
			want:   []string{`listen "127.0.0.1": must be host:port, such as 127.0.0.1:4747 or [::1]:4747`},
		},
		{
			name:   "listen on every interface",
			config: "listen = \":4747\"\n" + work,
			want:   []string{notLoopback(":4747")},
		},
		{
			name:   "listen on the unspecified address",
			config: "listen = \"0.0.0.0:4747\"\n" + work,
			want:   []string{notLoopback("0.0.0.0:4747")},
		},
		{
			name:   "listen on a LAN address",
			config: "listen = \"192.168.1.20:4747\"\n" + work,
			want:   []string{notLoopback("192.168.1.20:4747")},
		},
		{
			name:   "listen on a host name",
			config: "listen = \"example.com:4747\"\n" + work,
			want:   []string{notLoopback("example.com:4747")},
		},
		{
			name:   "listen on localhost, a name",
			config: "listen = \"localhost:4747\"\n" + work,
			want:   []string{notLoopback("localhost:4747")},
		},
		{
			name:   "listen on loopback with a zone",
			config: "listen = \"[::1%lo0]:4747\"\n" + work,
			want:   []string{notLoopback("[::1%lo0]:4747")},
		},
		{
			name:   "listen on port 0",
			config: "listen = \"127.0.0.1:0\"\n" + work,
			want:   []string{`listen "127.0.0.1:0": port must be a number from 1 to 65535`},
		},
		{
			name:   "listen on a port out of range",
			config: "listen = \"127.0.0.1:65536\"\n" + work,
			want:   []string{`listen "127.0.0.1:65536": port must be a number from 1 to 65535`},
		},
		{
			name:   "listen on a named port",
			config: "listen = \"127.0.0.1:http\"\n" + work,
			want:   []string{`listen "127.0.0.1:http": port must be a number from 1 to 65535`},
		},
		{
			name:   "upstream without a scheme",
			config: "upstream = \"api.anthropic.com\"\n" + work,
			want:   []string{`upstream "api.anthropic.com": must be an absolute http or https URL, such as https://api.anthropic.com`},
		},
		{
			name:   "upstream with another scheme",
			config: "upstream = \"ftp://api.anthropic.com\"\n" + work,
			want:   []string{`upstream "ftp://api.anthropic.com": must be an absolute http or https URL, such as https://api.anthropic.com`},
		},
		{
			name:   "upstream without a host",
			config: "upstream = \"https://\"\n" + work,
			want:   []string{`upstream "https://": must be an absolute http or https URL, such as https://api.anthropic.com`},
		},
		{
			name:   "unparseable upstream",
			config: "upstream = \"https://[::1\"\n" + work,
			want:   []string{`upstream "https://[::1": must be an absolute http or https URL, such as https://api.anthropic.com`},
		},
		{
			name:   "plain http upstream to a remote host",
			config: "upstream = \"http://api.anthropic.com\"\n" + work,
			want:   []string{plaintext("http://api.anthropic.com")},
		},
		{
			name:   "plain http upstream to a LAN address",
			config: "upstream = \"http://192.168.1.20:8080\"\n" + work,
			want:   []string{plaintext("http://192.168.1.20:8080")},
		},
		{
			name:   "plain http upstream to localhost, a name",
			config: "upstream = \"http://localhost:8080\"\n" + work,
			want:   []string{plaintext("http://localhost:8080")},
		},
		{
			name:   "plain http upstream with credentials, a query and a fragment, each hidden",
			config: "upstream = \"http://user:test-secret@gw.example.com/v1?key=test-secret#test-secret\"\n" + work,
			want:   []string{plaintext("http://[redacted]@gw.example.com/v1?[redacted]")},
		},
		{
			name:   "upstream without a scheme, with credentials, hidden",
			config: "upstream = \"user:test-secret@gw.example.com\"\n" + work,
			want:   []string{`upstream "[redacted]@gw.example.com": must be an absolute http or https URL, such as https://api.anthropic.com`},
		},
		{
			name:   "upstream with another scheme and a fragment, hidden",
			config: "upstream = \"ftp://gw.example.com/#test-secret\"\n" + work,
			want:   []string{`upstream "ftp://gw.example.com/#[redacted]": must be an absolute http or https URL, such as https://api.anthropic.com`},
		},
		{
			name: "several problems at once",
			config: "listen = \"0.0.0.0:4747\"\nupstream = \"api.anthropic.com\"\nweek_starts = \"someday\"\nverbose = true\n" +
				work + "primary = true\ntoken_env = \"CLAUDE_TOKEN_WORK\"\n" +
				"\n[[account]]\nreserve = 2.0\nplan = \"max10x\"\n" +
				accountTOML("work") + "primary = true\n" +
				"\n[prime]\nday = \"23:00-23:00\"\n" +
				"\n[notifications]\nwarning = 1\n" +
				"\n[history]\nkeep = \"7d\"\n" +
				"\n[ledger]\nkeep = \"1y\"\n" +
				"\n[usage]\nby = \"model\"\n" +
				"\n[prices.plans]\nultra = -90\n" +
				"\n[prices.models.claude-opus-5-5]\ninput = -3.2\n",
			want: []string{
				`unknown key "verbose"`,
				tokenEnv,
				notLoopback("0.0.0.0:4747"),
				`upstream "api.anthropic.com": must be an absolute http or https URL, such as https://api.anthropic.com`,
				weekStarts("someday"),
				"account #2: id is required",
				"account #2: reserve 2: must be at least 0 and less than 1, the share of every window the router leaves unused, such as 0.1",
				`account #2: plan "max10x": must be pro, max or ultra, the plan the account's subscription is on`,
				`duplicate account id "work"`,
				`primary is set on account "work" and account "work": only one account can be the primary, the one the browser and the Claude apps use`,
				`prime.day "23:00-23:00": must end at another time than it starts; an end before the start is past midnight`,
				"notifications.warning 1: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none",
				keep("history.keep", "7d", "400d"),
				keep("ledger.keep", "1y", "400d"),
				by("model"),
				planPrice("ultra", "-90"),
				modelPrice("claude-opus-5-5.input", "-3.2"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.config)

			_, err := load(path)
			if got := problems(t, path, err); !slices.Equal(got, tt.want) {
				t.Errorf("Load() problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestLoadNeverQuotesATokenGivenAsAnIDOrALabel(t *testing.T) {
	path := writeConfig(t, accountTOML(tokenShaped)+"primary = true\nreserve = 2.0\n"+
		accountTOML(tokenShaped)+"label = \""+tokenShaped+"\"\nprimary = true\n")

	_, err := load(path)
	want := []string{
		"account #1: id looks like a token, which an id mustn't, as it shows wherever the account does",
		"account #1: reserve 2: must be at least 0 and less than 1, the share of every window the router leaves unused, such as 0.1",
		"account #2: id looks like a token, which an id mustn't, as it shows wherever the account does",
		"account #2: label looks like a token, which a label mustn't, as it shows wherever the account does",
		"primary is set on account #1 and account #2: only one account can be the primary, the one the browser and the Claude apps use",
	}
	if got := problems(t, path, err); !slices.Equal(got, want) {
		t.Errorf("Load() problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLoadNeverQuotesATokenGivenAsAValueOrAKey(t *testing.T) {
	path := writeConfig(t, "listen = \""+tokenShaped+"\"\nupstream = \""+tokenShaped+"\"\n"+tokenShaped+" = 1\n"+
		"week_starts = \""+tokenShaped+"\"\nwhen_router_down = \""+tokenShaped+"\"\n"+
		accountTOML("work")+"plan = \""+tokenShaped+"\"\n"+
		"\n[prime]\nday = \""+tokenShaped+"\"\n"+
		"\n[history]\nkeep = \""+tokenShaped+"\"\n"+
		"\n[ledger]\nkeep = \""+tokenShaped+"\"\n"+
		"\n[export]\ndir = \"/Users/test/"+tokenShaped+"\"\n"+
		"\n[usage]\nby = \""+tokenShaped+"\"\n"+
		"\n[prices.plans]\n"+tokenShaped+" = 1\n"+
		"\n[prices.models."+tokenShaped+"]\ninput = -1\n"+tokenShaped+" = 1\n")

	_, err := load(path)
	want := []string{
		`unknown key "[redacted]"`,
		`unknown key "prices.models.[redacted].[redacted]"`,
		`listen "[redacted]": must be host:port, such as 127.0.0.1:4747 or [::1]:4747`,
		`upstream "[redacted]": must be an absolute http or https URL, such as https://api.anthropic.com`,
		`when_router_down "[redacted]": must be stop, claude starting nothing while the router is down, or direct, claude connecting directly on an account's token`,
		`week_starts "[redacted]": must be a day of the week, by its name in English, such as monday`,
		`account "work": plan "[redacted]": must be pro, max or ultra, the plan the account's subscription is on`,
		`prime.day "[redacted]": must be two times of day, HH:MM, joined by -, such as 08:00-23:00`,
		`history.keep "[redacted]": must be a whole number of days from 8d, a week and a day, or forever, such as 400d`,
		`ledger.keep "[redacted]": must be a whole number of days from 8d, a week and a day, or forever, such as 400d`,
		`export.dir "/Users/test/[redacted]": holds something shaped like a token, which switchboard never writes: give another folder`,
		`usage.by "[redacted]": must be window, the accounts compared a window at a time, or account, each account's windows together`,
		`unknown key "prices.plans.[redacted]"`,
		`prices.models.[redacted].input "-1": must be a number from 0 to 1,000,000: the price in US dollars a million tokens`,
	}
	if got := problems(t, path, err); !slices.Equal(got, want) {
		t.Errorf("Load() problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLoadNeverQuotesATokenItCantParse(t *testing.T) {
	tests := []struct {
		name   string
		config string
		// want is the error, after the config's path.
		want string
	}{
		{
			name:   "a key without a value",
			config: tokenShaped + " =\n",
			want:   `toml: line 1 (last key "[redacted]"): expected value but found '\n' instead`,
		},
		{
			name:   "a key given twice",
			config: tokenShaped + " = 1\n" + tokenShaped + " = 2\n",
			want:   `toml: line 2 (last key "[redacted]"): Key '[redacted]' has already been defined.`,
		},
		{
			name:   "a key given twice in an account's table",
			config: accountTOML("work") + tokenShaped + " = 1\n" + tokenShaped + " = 2\n",
			want:   `toml: line 5 (last key "account.[redacted]"): Key 'account.[redacted]' has already been defined.`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.config)

			_, err := load(path)
			if want := "parse config " + path + ": " + tt.want; err == nil || err.Error() != want {
				t.Errorf("Load() error = %v, want %q", err, want)
			}
		})
	}
}

func TestLoadNeverQuotesAnOldConfigsTokenVariable(t *testing.T) {
	const pasted = "test-token-pasted-by-mistake"
	path := writeConfig(t, accountTOML("work")+"token_env = \""+pasted+"\"\n")

	_, err := load(path)
	if err == nil {
		t.Fatal("Load() succeeded, want an error")
	}
	if strings.Contains(err.Error(), pasted) {
		t.Error("Load() error quotes the token_env value")
	}
}

// problems returns the lines of a validation error from Load, one per problem.
func problems(t *testing.T, path string, err error) []string {
	t.Helper()
	if err == nil {
		t.Fatal("Load() succeeded, want an error")
	}
	header := "invalid config " + path + ":\n"
	msg, ok := strings.CutPrefix(err.Error(), header)
	if !ok {
		t.Fatalf("Load() error = %q, want it to start with %q", err, header)
	}
	return strings.Split(msg, "\n")
}

// tokenShaped is shaped like a Claude token, though it's none, as a user
// might give one where an id or a label goes.
const tokenShaped = "sk-ant-oat01-fake_token-shaped"

// accountTOML returns an [[account]] table with the given id, which the
// test's own keys can follow.
func accountTOML(id string) string {
	return fmt.Sprintf("\n[[account]]\nid = %q\n", id)
}

// testHome is the home directory the tests' configs find a pool's directory
// starting ~/ in.
const testHome = "/Users/test"

// homeAt returns what returns home as the home directory.
func homeAt(home string) func() (string, error) {
	return func() (string, error) { return home, nil }
}

// load loads the config file at path, as Load does, in testHome.
func load(path string) (*config.Config, error) {
	return config.Load(path, homeAt(testHome))
}

// editConfig reads the config file at path to edit it, as Edit does, in
// testHome.
func editConfig(path string) (*config.Draft, error) {
	return config.Edit(path, homeAt(testHome))
}

// writeConfig writes a config file under the test's temp dir and returns its path.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
