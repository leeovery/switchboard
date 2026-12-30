package cli_test

import (
	"fmt"
	"image/color"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const lakeTheme = `text.primary = #ECEFF4
text.secondary = #E5E9F0
text.tertiary = #D8DEE9
text.muted = #939EB2
text.subtle = #73819B
text.faint = #4C566A
text.on-selection = #FFFFFF
accent.primary = #B48EAD
accent.key = #81A1C1
accent.mode = #88C0D0
accent.attention = #EBCB8B
state.positive = #A7C492
state.destructive = #DD8188
canvas = #102030
bg.selection = #434C5E
bg.attention = #3D4046
bg.subtle = #3B4252
border = #4C566A
text.on-attention = #ECEFF4
`

var truecolour = map[string]string{"CLICOLOR_FORCE": "1", "TERM": "xterm-256color", "COLORTERM": "truecolor"}

func TestDashboardIsDrawnInTheThemesChosen(t *testing.T) {
	deps := statusDeps(t, fakeClaudeAPI(t), nil)
	writePrefs(t, deps, `{"theme_light": "lake", "theme_dark": "amber"}`)
	writeTheme(t, themesDir(t, deps), "lake", lakeTheme)
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")

	if want := (theme.Choice{Light: "lake", Dark: "amber"}); cfg.Choice != want {
		t.Errorf("choice = %+v, want %+v, as prefs.json keeps it", cfg.Choice, want)
	}
	if cfg.Pair.Light.Slug != "lake" || cfg.Pair.Dark.Slug != "amber" {
		t.Errorf("pair = %s and %s, want lake, from the themes directory, and amber", cfg.Pair.Light.Slug, cfg.Pair.Dark.Slug)
	}
	if cfg.Themes == nil {
		t.Fatal("no themes to pick from, want them")
	}
	if !slices.ContainsFunc(cfg.Themes.List().Entries, func(e theme.Entry) bool { return e.Slug == "lake" && e.Problem == nil }) {
		t.Error("the themes don't list lake, from the themes directory")
	}
	if cfg.Prefs == nil {
		t.Fatal("nowhere to keep the theme picked, want the preferences file")
	}
	if err := cfg.Prefs.Update(func(p *theme.Prefs) { p.Choice = theme.One("exchange") }); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(stateDir(t, deps), "prefs.json"))
	if err != nil || !strings.Contains(string(data), `"theme": "exchange"`) {
		t.Errorf("prefs.json holds %s, %v; want the choice kept", data, err)
	}
}

func TestTheDashboardsThemesKeepAChoiceAsItStandsNow(t *testing.T) {
	deps := statusDeps(t, fakeClaudeAPI(t), nil)
	writePrefs(t, deps, `{"theme_light": "exchange", "view": "accounts"}`)
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")
	writePrefs(t, deps, `{"theme_light": "tokyo-night", "view": "accounts"}`)

	if got, err := cfg.Themes.Chosen(); err != nil || got != (theme.Choice{Light: "tokyo-night"}) {
		t.Errorf("Chosen() = %+v, %v; want tokyo-night for light, as another dashboard kept it since", got, err)
	}
	var kept theme.Choice
	err := cfg.Prefs.Update(func(p *theme.Prefs) { p.Dark = "amber"; kept = p.Choice })
	if want := (theme.Choice{Light: "tokyo-night", Dark: "amber"}); err != nil || kept != want {
		t.Errorf("Update() kept %+v, %v; want %+v, the half set beside the one kept since", kept, err, want)
	}
	data, err := os.ReadFile(filepath.Join(stateDir(t, deps), "prefs.json"))
	if err != nil || !strings.Contains(string(data), `"theme_light": "tokyo-night"`) || !strings.Contains(string(data), `"view": "accounts"`) {
		t.Errorf("prefs.json holds %s, %v; want the choice kept beside the view", data, err)
	}
}

func TestTheDashboardAsksForAThemeUnlessItCouldAskTwice(t *testing.T) {
	asks := func(t *testing.T, env map[string]string, before func(cli.Deps)) bool {
		t.Helper()
		deps := statusDeps(t, fakeClaudeAPI(t), env)
		before(deps)
		cfg := recordWatch(t, &deps)
		run(t, deps, "dashboard")
		return cfg.AsksTheme
	}
	nothing := func(cli.Deps) {}
	unreadable := func(deps cli.Deps) {
		if err := os.MkdirAll(filepath.Join(stateDir(t, deps), "prefs.json"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if !asks(t, nil, nothing) {
		t.Error("started by somebody, it's told to ask for none, want it to ask")
	}
	if asks(t, map[string]string{"NO_COLOR": "1"}, nothing) {
		t.Error("under NO_COLOR it's told to ask, want it not to")
	}
	if asks(t, nil, unreadable) {
		t.Error("with preferences it can't read it's told to ask, which would be at every start, want it not to")
	}
}

func TestDashboardOpensOnTheTabKept(t *testing.T) {
	for _, env := range []map[string]string{nil, {"NO_COLOR": "1"}} {
		deps := statusDeps(t, fakeClaudeAPI(t), env)
		writePrefs(t, deps, `{"theme": "amber", "tab": "accounts"}`)
		cfg := recordWatch(t, &deps)
		run(t, deps, "dashboard")

		if cfg.View != dashboard.Accounts {
			t.Errorf("with %v, the dashboard opens on %q, want the tab prefs.json keeps", env, cfg.View)
		}
		if cfg.Prefs == nil {
			t.Fatalf("with %v, the dashboard has nowhere to keep the tab shown", env)
		}
		if err := cfg.Prefs.Update(func(p *theme.Prefs) { p.Tab = "sessions" }); err != nil {
			t.Fatalf("Update() error = %v", err)
		}
		data, err := os.ReadFile(filepath.Join(stateDir(t, deps), "prefs.json"))
		if err != nil || !strings.Contains(string(data), `"tab": "sessions"`) || !strings.Contains(string(data), `"theme": "amber"`) {
			t.Errorf("with %v, prefs.json holds %s, %v; want the tab kept beside the theme", env, data, err)
		}
	}
}

func TestDashboardOpensMilestone5sCardViewOnTheOverview(t *testing.T) {
	deps := statusDeps(t, fakeClaudeAPI(t), nil)
	writePrefs(t, deps, `{"theme": "amber", "view": "accounts"}`)
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")

	if cfg.View != "" {
		t.Errorf("the dashboard is given %q to open on, want no tab, for the Overview, as milestone 5's card view, kept, names none", cfg.View)
	}
}

func TestDashboardShowsTheOverviewsSectionsKept(t *testing.T) {
	tests := []struct {
		name, prefs string
		want        []string
	}{
		{name: "none kept: those shown at first", prefs: `{"tab": "overview"}`, want: []string{"usage", "routing", "coming", "lately"}},
		{name: "those kept", prefs: `{"sections": ["routing", "usage"]}`, want: []string{"usage", "routing"}},
		{name: "v0.2.7's, GRAPHS among them and its burn-down: the rest", prefs: `{"graphs": "burn-down", "sections": ["usage", "graphs", "routing", "lately"]}`, want: []string{"usage", "routing", "lately"}},
		{name: "v0.2.7's, GRAPHS alone: those shown at first", prefs: `{"sections": ["graphs"]}`, want: []string{"usage", "routing", "coming", "lately"}},
		{name: "names only of none: those shown at first", prefs: `{"sections": ["graphs", "a-later-section"]}`, want: []string{"usage", "routing", "coming", "lately"}},
		{name: "none shown, kept as none", prefs: `{"sections": []}`, want: []string{}},
		{name: "one a later switchboard names passed over", prefs: `{"sections": ["usage", "a-later-section"]}`, want: []string{"usage"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, fakeClaudeAPI(t), nil)
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if got := cfg.Sections.Names(); !slices.Equal(got, tt.want) {
				t.Errorf("the dashboard opens showing %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDashboardShowsGraphsSectionsKept(t *testing.T) {
	tests := []struct {
		name, prefs string
		want        []string
	}{
		{name: "none kept: those shown at first", prefs: `{"graphs": "burn-down"}`, want: []string{"week"}},
		{name: "the 5-hour alone, kept before it went: those shown at first", prefs: `{"graphs_tab": {"sections": ["5-hour"]}}`, want: []string{"week"}},
		{name: "those kept", prefs: `{"graphs_tab": {"sections": ["when", "pool"]}}`, want: []string{"pool", "when"}},
		{name: "none shown, kept as none", prefs: `{"graphs_tab": {"sections": []}}`, want: []string{}},
		{name: "one a later switchboard names passed over", prefs: `{"graphs_tab": {"sections": ["glance", "a-later-section"]}}`, want: []string{"glance"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, fakeClaudeAPI(t), nil)
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if got := cfg.Graphs.Names(); !slices.Equal(got, tt.want) {
				t.Errorf("the dashboard opens Graphs showing %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDashboardGroupsTheOverviewsWindowsAsKeptElseAsConfigured(t *testing.T) {
	tests := []struct {
		name, prefs string
		// "" for none.
		layout string
		want   dashboard.By
	}{
		{name: "neither saying: by window", prefs: `{}`, want: dashboard.ByWindow},
		{name: "as the config says", prefs: `{}`, layout: "account", want: dashboard.ByAccount},
		{name: "as kept", prefs: `{"by": "account"}`, want: dashboard.ByAccount},
		{name: "as kept, over the config", prefs: `{"by": "window"}`, layout: "account", want: dashboard.ByWindow},
		{name: "one kept it doesn't know: as the config says", prefs: `{"by": "a-later-grouping"}`, layout: "account", want: dashboard.ByAccount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := fakeClaudeAPI(t)
			text := fmt.Sprintf("upstream = %q\n", upstream) + threeAccounts
			if tt.layout != "" {
				text += "\n[usage]\nby = \"" + tt.layout + "\"\n"
			}
			deps := statusDeps(t, upstream, map[string]string{"SWITCHBOARD_CONFIG": writeConfig(t, text)})
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if cfg.By != tt.want {
				t.Errorf("the dashboard groups the Overview's windows by %v, want %v", cfg.By, tt.want)
			}
		})
	}
}

func TestDashboardOpensOnTrendsWhereHistoryWasKept(t *testing.T) {
	tests := []struct {
		name, prefs string
		sections    []string
		split       dashboard.TokensSplit
	}{
		{
			name:     "Trends' sections and Accounts' split none",
			prefs:    `{"tab": "history", "history": {"view": "tokens", "year": "side", "weeks": "columns", "tokens": {"split": "model"}}, "models": true}`,
			sections: []string{"week", "year"}, split: dashboard.TokensByModel,
		},
		{
			name: "Trends' sections and Accounts' split kept",
			prefs: `{"tab": "history", "history": {"tokens": {"split": "model"}}, "accounts": {"split": "none"}, ` +
				`"graphs_tab": {"sections": ["glance"]}, "models": true}`,
			sections: []string{"glance", "year"}, split: dashboard.TokensUnsplit,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, fakeClaudeAPI(t), nil)
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			if got := run(t, deps, "dashboard"); got != (result{}) {
				t.Fatalf("switchboard dashboard = %+v, want exit status 0 and nothing printed", got)
			}

			if cfg.View != dashboard.Graphs {
				t.Errorf("the dashboard opens on %q, want Trends, %q", cfg.View, dashboard.Graphs)
			}
			if got := cfg.Graphs.Names(); !slices.Equal(got, tt.sections) || !cfg.KeepGraphs {
				t.Errorf("Trends opens showing %q, to keep them %t; want %q, kept", got, cfg.KeepGraphs, tt.sections)
			}
			if got := cfg.AccountsShown.TokensSplit; got != tt.split {
				t.Errorf("Accounts' Tokens opens split %v, want %v", got, tt.split)
			}
		})
	}
}

func TestDashboardKeepsTrendsAsItOpensOnlyInHistorysPlace(t *testing.T) {
	deps := statusDeps(t, fakeClaudeAPI(t), nil)
	writePrefs(t, deps, `{"tab": "graphs", "graphs_tab": {"sections": ["glance"]}}`)
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")

	if got := cfg.Graphs.Names(); !slices.Equal(got, []string{"glance"}) || cfg.KeepGraphs {
		t.Errorf("Trends opens showing %q, to keep them %t; want glance alone, kept already", got, cfg.KeepGraphs)
	}
}

func TestDashboardShowsAccountsAsKept(t *testing.T) {
	tests := []struct {
		name, prefs string
		wantView    dashboard.AccountsView
		wantPeriod  views.Period
	}{
		{name: "none kept", prefs: `{}`},
		{name: "as kept", prefs: `{"period": "12-months", "accounts": {"view": "detail"}}`, wantView: dashboard.AccountsDetail, wantPeriod: views.LengthTwelveMonths.Now()},
		{name: "as a build from before kept it", prefs: `{"accounts": {"view": "detail", "period": "12-weeks"}}`, wantView: dashboard.AccountsDetail, wantPeriod: views.LengthTwelveWeeks.Now()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, fakeClaudeAPI(t), nil)
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if got := cfg.AccountsShown; got.Shown != tt.wantView || cfg.Period != tt.wantPeriod {
				t.Errorf("the dashboard opens Accounts on %+v over %q, want %d over %q", got, cfg.Period, tt.wantView, tt.wantPeriod)
			}
		})
	}
}

func TestDashboardShowsSessionsAsKept(t *testing.T) {
	tests := []struct {
		name, prefs string
		want        dashboard.SessionsView
	}{
		{name: "none kept", prefs: `{}`},
		{name: "as kept", prefs: `{"sessions": {"view": "list"}}`, want: dashboard.SessionsList},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, fakeClaudeAPI(t), nil)
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if got := cfg.SessionsShown.Shown; got != tt.want {
				t.Errorf("the dashboard opens Sessions on %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDashboardShowsTheLogsColumnsAsKept(t *testing.T) {
	tests := []struct {
		name, prefs string
		want        dashboard.LogTicks
	}{
		{name: "none kept", prefs: `{}`},
		{name: "as kept", prefs: `{"log": {"columns": ["session", "worth"]}}`, want: dashboard.LogKept(theme.LogPrefs{Columns: []string{"session", "worth"}})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, fakeClaudeAPI(t), nil)
			writePrefs(t, deps, tt.prefs)
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if cfg.Log != tt.want {
				t.Errorf("the dashboard shows the Log's columns %+v, want %+v", cfg.Log, tt.want)
			}
		})
	}
}

func TestDashboardKeepsTheLedgerAsTheConfigSays(t *testing.T) {
	tests := []struct {
		name, ledger string
		want         time.Duration
	}{
		{name: "not said", want: config.DefaultLedgerKeep},
		{name: "30 days", ledger: "\n[ledger]\nkeep = \"30d\"\n", want: 30 * 24 * time.Hour},
		{name: "forever", ledger: "\n[ledger]\nkeep = \"forever\"\n", want: dayfile.Forever},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := fakeClaudeAPI(t)
			deps := statusDeps(t, upstream, map[string]string{"SWITCHBOARD_CONFIG": writeConfig(t, fmt.Sprintf("upstream = %q\n", upstream)+threeAccounts+tt.ledger)})
			cfg := recordWatch(t, &deps)
			run(t, deps, "dashboard")

			if cfg.LedgerKeep != tt.want {
				t.Errorf("the dashboard keeps the ledger %v, want %v", cfg.LedgerKeep, tt.want)
			}
		})
	}
}

func TestDashboardFindsThemesWhereSwitchboardThemesDirSays(t *testing.T) {
	dotfiles := t.TempDir()
	deps := statusDeps(t, fakeClaudeAPI(t), map[string]string{"SWITCHBOARD_THEMES_DIR": dotfiles})
	writeTheme(t, dotfiles, "lake", lakeTheme)
	writePrefs(t, deps, `{"theme": "lake"}`)
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")

	if cfg.Pair.Dark.Slug != "lake" {
		t.Errorf("drawn in %s, want lake, from $SWITCHBOARD_THEMES_DIR", cfg.Pair.Dark.Slug)
	}
}

func TestDashboardUnderNoColourHasNoThemes(t *testing.T) {
	deps := statusDeps(t, fakeClaudeAPI(t), map[string]string{"NO_COLOR": "yes"})
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")

	if cfg.Themes != nil {
		t.Error("under NO_COLOR, the dashboard has themes, want none: no colour, and t doing nothing")
	}
}

func TestACorruptPreferencesFileLeavesTheDefaults(t *testing.T) {
	deps := statusDeps(t, fakeClaudeAPI(t), nil)
	writePrefs(t, deps, `{"theme": `)
	cfg := recordWatch(t, &deps)
	run(t, deps, "dashboard")

	if cfg.Choice != (theme.Choice{}) || cfg.Pair.Dark.Slug != theme.StarterDark {
		t.Errorf("choice = %+v, drawn in %s on a dark terminal; want the defaults", cfg.Choice, cfg.Pair.Dark.Slug)
	}
	matches, _ := filepath.Glob(filepath.Join(stateDir(t, deps), "prefs.json.corrupt-*"))
	if len(matches) != 1 {
		t.Errorf("set aside: %q, want the corrupt file set aside once", matches)
	}
}

func TestUsageIsPrintedInTheThemeForTheTerminalsBackground(t *testing.T) {
	tests := []struct {
		name string
		// "" for none.
		prefs      string
		background color.Color
		want       string
	}{
		{name: "a dark terminal: the dark starter, tokyo-night", background: color.Black, want: "tokyo-night"},
		{name: "a terminal that doesn't say: tokyo-night", want: "tokyo-night"},
		{name: "a light terminal: the light starter, tokyo-night-day", background: color.White, want: "tokyo-night-day"},
		{name: "one theme fixed, on a terminal as dark", prefs: `{"theme": "amber"}`, background: color.Black, want: "amber"},
		{
			name: "one dark theme fixed over no pair, on a light terminal: the light starter", prefs: `{"theme": "amber"}`, background: color.White,
			want: "tokyo-night-day",
		},
		{
			name: "one light theme fixed over no pair, on a terminal that doesn't say: the dark starter", prefs: `{"theme": "tokyo-night-day"}`,
			want: "tokyo-night",
		},
		{
			name: "one dark theme fixed over a pair, on a light terminal: the pair's light half", prefs: `{"theme": "amber", "theme_light": "nord"}`, background: color.White,
			want: "nord",
		},
		{
			name: "one light theme fixed over a pair, on a dark terminal: the pair's dark half", prefs: `{"theme": "tokyo-night-day", "theme_dark": "amber"}`, background: color.Black,
			want: "amber",
		},
		{
			name: "one theme fixed that doesn't load, over a pair: the pair's half, whatever its own mode", prefs: `{"theme": "gone", "theme_light": "amber"}`, background: color.White,
			want: "amber",
		},
		{name: "one theme fixed that doesn't load, over no pair: the starter", prefs: `{"theme": "gone"}`, background: color.White, want: "tokyo-night-day"},
		{name: "a pair chosen, on a light terminal", prefs: `{"theme_light": "amber"}`, background: color.White, want: "amber"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := goldenDeps(t, truecolour)
			if tt.prefs != "" {
				writePrefs(t, deps, tt.prefs)
			}
			deps.Background = func(io.Writer) color.Color { return tt.background }

			got := run(t, deps, "usage")

			want, _ := theme.Builtin(tt.want)
			if text := "38;" + rgbOf(want.Colour(theme.TextPrimary)); got.code != 0 || !strings.Contains(got.stdout, text) {
				t.Errorf("switchboard usage = %+v, want it in %s, its text %q", got, tt.want, text)
			}
			if strings.Contains(got.stdout, "48;"+rgbOf(want.Colour(theme.Canvas))) {
				t.Errorf("switchboard usage paints the theme's canvas, want it printed on the terminal's own background")
			}
			for i, row := range strings.Split(ansi.Strip(got.stdout), "\n") {
				if strings.TrimRight(row, " ") != row {
					t.Errorf("switchboard usage printed row %d as %q, want it to end at its last glyph", i+1, row)
				}
			}
		})
	}
}

func TestUsageIsPrintedInTheTerminalThemeFixedOverAPair(t *testing.T) {
	for _, background := range []color.Color{color.Black, color.White} {
		deps := goldenDeps(t, truecolour)
		writePrefs(t, deps, `{"theme": "terminal", "theme_light": "nord", "theme_dark": "amber"}`)
		deps.Background = func(io.Writer) color.Color { return background }

		got := run(t, deps, "usage")

		if got.code != 0 || strings.Contains(got.stdout, "38;2;") || !strings.Contains(got.stdout, "\x1b[") {
			t.Errorf("on a background of %v, switchboard usage = %+v, want it in the terminal's own colours, neither half's", background, got)
		}
	}
}

func TestUsageSaysAThemeDoesntSuitOnlyOfTheOneFixed(t *testing.T) {
	tests := []struct {
		name, prefs string
		// "" for none.
		want string
	}{
		{name: "fixed, and doesn't suit", prefs: `{"theme": "amber", "theme_light": "nord"}`, want: "amber"},
		{name: "fixed, and doesn't load, the pair's half not suiting either", prefs: `{"theme": "gone", "theme_light": "amber"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := goldenDeps(t, truecolour)
			deps.Getenv, deps.Environ = withVariable(deps, "SWITCHBOARD_LOG_LEVEL", "debug")
			writePrefs(t, deps, tt.prefs)
			deps.Background = func(io.Writer) color.Color { return color.White }
			run(t, deps, "usage")

			var got string
			log := readLog(t, deps, "cli.log")
			if _, after, said := strings.Cut(log, `msg="the fixed theme doesn't suit`); said {
				_, after, _ = strings.Cut(after, " theme=")
				got, _, _ = strings.Cut(after, " ")
			}
			if got != tt.want {
				t.Errorf("cli.log says %q doesn't suit, want %q:\n%s", got, tt.want, log)
			}
		})
	}
}

// As a terminal is told a colour, after 38; for text or 48; for what's behind it.
func rgbOf(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("2;%d;%d;%d", r>>8, g>>8, b>>8)
}

func TestUsageUnderNoColourAsksTheTerminalNothing(t *testing.T) {
	env := map[string]string{"NO_COLOR": "yes", "TTY_FORCE": "1", "TERM": "xterm-256color"}
	deps := goldenDeps(t, env)
	deps.Background = func(io.Writer) color.Color {
		t.Error("under NO_COLOR, usage asked the terminal its background")
		return nil
	}

	got := run(t, deps, "usage")

	if got.code != 0 || strings.Contains(got.stdout, "\x1b[38;") || !strings.Contains(got.stdout, "\x1b[1m") {
		t.Errorf("switchboard usage under NO_COLOR = %+v, want no colour, but bold", got)
	}
}

func TestUsageOnATerminalThatShowsNoColourIsPrintedAsUnderNoColour(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "a dumb terminal", env: map[string]string{"TTY_FORCE": "1", "TERM": "dumb"}},
		{name: "a terminal that names no kind", env: map[string]string{"TTY_FORCE": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			noColour := maps.Clone(tt.env)
			noColour["NO_COLOR"] = "1"

			got := run(t, goldenDeps(t, tt.env), "usage")
			if want := run(t, goldenDeps(t, noColour), "usage"); got.code != 0 || got != want {
				t.Errorf("switchboard usage =\n%+v\nwant what it prints under NO_COLOR\n%+v", got, want)
			}
		})
	}
}

func TestUsageAsksTheTerminalItsBackgroundOnlyWhereItShowsColour(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		asks bool
	}{
		{name: "a terminal of 256 colours", env: map[string]string{"TTY_FORCE": "1", "TERM": "xterm-256color"}, asks: true},
		{name: "a dumb terminal", env: map[string]string{"TTY_FORCE": "1", "TERM": "dumb"}},
		{name: "a terminal that names no kind", env: map[string]string{"TTY_FORCE": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := goldenDeps(t, tt.env)
			asked := false
			deps.Background = func(io.Writer) color.Color {
				asked = true
				return nil
			}

			if got := run(t, deps, "usage"); got.code != 0 {
				t.Fatalf("switchboard usage = %+v", got)
			}
			if asked != tt.asks {
				t.Errorf("the terminal was asked its background: %v, want %v", asked, tt.asks)
			}
		})
	}
}

func TestTheTerminalsBackgroundIsntAskedOfAnythingButATerminal(t *testing.T) {
	var out strings.Builder
	if got := cli.TerminalBackground(&out); got != nil || out.Len() > 0 {
		t.Errorf("TerminalBackground() of no terminal = %v, writing %q; want nothing asked", got, out.String())
	}
}

func writePrefs(t *testing.T, deps cli.Deps, content string) {
	t.Helper()
	path := filepath.Join(stateDir(t, deps), "prefs.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTheme(t *testing.T, dir, slug, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, slug+".theme"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func themesDir(t *testing.T, deps cli.Deps) string {
	t.Helper()
	dir, err := config.ThemesDir(deps.Getenv, deps.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
