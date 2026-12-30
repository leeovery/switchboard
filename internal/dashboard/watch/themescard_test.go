package watch

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/swipe"
	"github.com/leeovery/switchboard/internal/theme"
)

var aPair = theme.Choice{Light: "nord-light", Dark: "nord"}

func fixed(slug string) theme.Choice {
	return theme.Choice{Theme: slug, Light: aPair.Light, Dark: aPair.Dark}
}

// says fails unless the card is up and says each.
func (h *harness) says(wants ...string) {
	h.t.Helper()
	view := h.view()
	if !h.themesUp() {
		h.t.Errorf("the themes aren't open, the screen reading\n%s", view)
		return
	}
	for _, want := range wants {
		if !strings.Contains(view, want) {
			h.t.Errorf("the screen reads\n%s\nwant %q", view, want)
		}
	}
}

func TestTOpensTheThemesOverThePage(t *testing.T) {
	h, themes := settledThemedHarness(t, aPair)
	keys := h.keyLine()
	h.typed("t")

	h.says("╭─ THEMES ─", "● dark", "● light", "⚠ bad colour", "enter make fixed   ↑↓ move   esc done", "USAGE")
	if got := h.keyLine(); got != keys {
		t.Errorf("under the themes, the key line reads %q, want the page's still, %q", got, keys)
	}
	if h.drawnIn() != "nord" {
		t.Errorf("the page is drawn in %s, want nord, in force", h.drawnIn())
	}
	h.typed("t")
	if h.themesUp() {
		t.Error("t left the themes open, want them closed")
	}
	h.typed("t")
	if themes.lists != 2 {
		t.Errorf("the themes were listed %d times, want afresh each time they open", themes.lists)
	}
}

func TestTheThemesOpenOnTheChoiceAsItIsKeptNow(t *testing.T) {
	h, themes := settledThemedHarness(t, aPair)
	themes.prefs.Choice = theme.Choice{Light: "github-light", Dark: "amber"}
	h.typed("t")
	if h.drawnIn() != "amber" || h.model.choice != themes.prefs.Choice {
		t.Errorf("opened on %+v, drawn in %s; want what another dashboard kept since, in amber", h.model.choice, h.drawnIn())
	}
	h.typed("t")

	themes.unread = errors.New("permission denied")
	h.typed("t")
	if want := themes.prefs.Choice; h.model.choice != want || h.drawnIn() != "amber" {
		t.Errorf("with what's kept unread, opened on %+v in %s, want %+v, as read before", h.model.choice, h.drawnIn(), want)
	}
}

func TestThePageIsDrawnInEachThemeAsTheHighlightReachesIt(t *testing.T) {
	h, themes := settledThemedHarness(t, aPair)
	h.typed("t")
	h.highlight("horizon")

	var reached []string
	for _, key := range []string{"down", "j", "down", "down", "down", "k"} {
		h.typed(key)
		reached = append(reached, h.drawnIn())
	}
	if want := []string{"nord", "nord-wave", "rose-pine", "tokyo-night", "catppuccin-latte", "tokyo-night"}; !slices.Equal(reached, want) {
		t.Errorf("moving down from horizon and back one, the page is drawn in %q, want %q, past Light's heading", reached, want)
	}
	h.highlight("terminal")
	h.typed("down")
	if h.drawnIn() != "terminal" {
		t.Errorf("past the last theme that loads, the page is drawn in %s, want terminal still", h.drawnIn())
	}
	if len(themes.kept) != 0 {
		t.Errorf("moving the highlight kept %+v, want nothing kept", themes.kept)
	}
	h.typed("esc")
	if h.themesUp() || h.drawnIn() != "nord" || len(themes.kept) != 0 {
		t.Errorf("after esc, the themes are open %v, the page in %s, %+v kept; want them closed, nord in force, nothing kept", h.themesUp(), h.drawnIn(), themes.kept)
	}
}

func TestTheWheelMovesTheHighlightAsTheFingersGo(t *testing.T) {
	for _, tt := range []struct {
		scrolls swipe.Direction
		want    string
	}{{scrolls: swipe.Natural, want: "horizon"}, {scrolls: swipe.Traditional, want: "nord-wave"}} {
		h, _ := settledThemedHarness(t, aPair)
		h.model.cfg.Scrolling = tt.scrolls
		h.typed("t")
		h.deliver(tea.WindowSizeMsg{Width: 150, Height: 20}, tea.MouseWheelMsg{X: 75, Y: 10, Button: tea.MouseWheelDown})
		if got := h.drawnIn(); got != tt.want || h.model.scroll != 0 {
			t.Errorf("scrolling %v, a turn down from nord has the page in %s, scrolled %d; want %s, unscrolled", tt.scrolls, got, h.model.scroll, tt.want)
		}
	}
}

func TestEnterDoesWhatTheCardSays(t *testing.T) {
	tests := []struct {
		name   string
		choice theme.Choice
		on     string
		says   string
		want   theme.Choice
		then   []string
	}{
		{name: "one not picked", choice: aPair, on: "amber", says: "enter use for dark", want: theme.Choice{Light: "nord-light", Dark: "amber"}, then: []string{"● dark", "● light", "enter make fixed"}},
		{name: "a light one, on a dark terminal", choice: aPair, on: "github-light", says: "enter use for light", want: theme.Choice{Light: "github-light", Dark: "nord"}, then: []string{"● dark", "● light", "enter make fixed"}},
		{name: "the one picked", choice: aPair, on: "nord", says: "enter make fixed", want: fixed("nord"), then: []string{"● fixed", "enter dark only"}},
		{name: "the one fixed", choice: fixed("nord"), on: "nord", says: "enter dark only", want: aPair, then: []string{"● dark", "● light", "enter make fixed"}},
		{name: "another than the one fixed", choice: fixed("nord"), on: "amber", says: "enter make fixed", want: fixed("amber"), then: []string{"● fixed", "enter dark only"}},
		{name: "terminal", choice: aPair, on: "terminal", says: "enter make fixed", want: fixed("terminal"), then: []string{"● fixed", "enter use the pair"}},
		{name: "terminal, fixed", choice: fixed("terminal"), on: "terminal", says: "enter use the pair", want: aPair, then: []string{"● dark", "● light", "enter make fixed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, themes := settledThemedHarness(t, tt.choice)
			h.typed("t")
			h.highlight(tt.on)
			h.says(tt.says)
			h.typed("enter")

			if want := []theme.Choice{tt.want}; !slices.Equal(themes.kept, want) {
				t.Errorf("kept %+v, want %+v", themes.kept, want)
			}
			h.says(tt.then...)
			if h.drawnIn() != tt.on {
				t.Errorf("after enter, the page is drawn in %s, want %s still", h.drawnIn(), tt.on)
			}
			h.typed("esc")
			if want := themes.listing.Pair(tt.want).Dark.Slug; h.drawnIn() != want {
				t.Errorf("closed on a dark terminal, the page is drawn in %s, want %s, now in force", h.drawnIn(), want)
			}
		})
	}
}

func TestEnterPressedTwiceAtOnceDoesWhatTheCardSaidEachTime(t *testing.T) {
	h, themes := settledThemedHarness(t, aPair)
	h.typed("t")
	h.highlight("amber")
	h.says("enter use for dark")
	held := h.press("enter")
	h.says("enter make fixed")
	if view := h.view(); strings.Count(view, "●  healthy")+strings.Count(view, "● dark") != 1 || h.model.choice != aPair {
		t.Errorf("before it's kept, the choice is %+v and the screen reads\n%s\nwant the marks unmoved", h.model.choice, view)
	}
	held = append(held, h.press("enter")...)
	h.says("enter dark only")
	h.deliver(held...)

	if want := []theme.Choice{{Light: "nord-light", Dark: "amber"}, {Theme: "amber", Light: "nord-light", Dark: "amber"}}; !slices.Equal(themes.kept, want) {
		t.Errorf("kept %+v, want %+v", themes.kept, want)
	}
	h.says("● fixed", "enter dark only")
}

func TestEnterChangesTheChoiceAsItStandsNow(t *testing.T) {
	tests := []struct {
		name   string
		choice theme.Choice
		now    theme.Choice
		on     string
		want   theme.Choice
	}{
		{name: "a half, beside the other half kept since", choice: aPair, now: theme.Choice{Light: "github-light", Dark: "nord"}, on: "amber", want: theme.Choice{Light: "github-light", Dark: "amber"}},
		{name: "a half, under one fixed since", choice: aPair, now: fixed("horizon"), on: "amber", want: theme.Choice{Theme: "horizon", Light: "nord-light", Dark: "amber"}},
		{name: "one fixed, over a pair kept since", choice: aPair, now: theme.Choice{Light: "github-light", Dark: "horizon"}, on: "nord", want: theme.Choice{Theme: "nord", Light: "github-light", Dark: "horizon"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, themes := settledThemedHarness(t, tt.choice)
			h.typed("t")
			h.highlight(tt.on)
			themes.prefs.Choice = tt.now
			h.typed("enter")
			if want := []theme.Choice{tt.want}; !slices.Equal(themes.kept, want) || h.model.choice != tt.want {
				t.Errorf("kept %+v, drawn by %+v; want %+v for both", themes.kept, h.model.choice, tt.want)
			}
		})
	}
}

func TestAThemeThatCantBeKeptMovesNoMarkAndIsNotedTillTheNextKey(t *testing.T) {
	log := logstest.Capture(t)
	h, themes := settledThemedHarness(t, aPair)
	themes.err = errors.New("read-only file system")
	h.typed("t")
	h.highlight("amber")
	h.typed("enter")

	h.says("⚠ couldn't keep the theme: see the log", "enter use for dark")
	if h.model.choice != aPair {
		t.Errorf("the choice is %+v, want it as it was", h.model.choice)
	}
	if !log.Has("level=WARN", `msg="couldn't keep the theme chosen"`, "theme=amber", `error="read-only file system"`) {
		t.Errorf("the log reads\n%s\nwant why the theme wasn't kept", log)
	}
	h.typed("down")
	if strings.Contains(h.view(), themeNotKept) {
		t.Error("the note outlasted the next key")
	}

	held := h.press("enter")
	h.press("esc")
	h.deliver(held...)
	if got := h.keyLine(); got != themeNotKept || h.drawnIn() != "nord" {
		t.Errorf("one not kept once the themes closed leaves the key line reading %q, the page in %s; want it said there, nord in force", got, h.drawnIn())
	}
}

func TestAThemesDirectoryThatCantBeReadIsNoted(t *testing.T) {
	h, themes := settledThemedHarness(t, aPair)
	themes.listing.Problem = errors.New("permission denied")
	h.typed("t")
	h.says("⚠ can't read the themes directory")
	h.typed("down")
	if strings.Contains(h.view(), "can't read the themes directory") {
		t.Error("the note outlasted the next key")
	}
}

func TestTheThemesAreReadAndKeptOutsideUpdate(t *testing.T) {
	h, themes := settledThemedHarness(t, aPair)
	for _, key := range []tea.KeyPressMsg{{Code: 't', Text: "t"}, {Code: tea.KeyDown}, {Code: tea.KeyEnter}} {
		lists, kept := themes.lists, len(themes.kept)
		next, cmd := h.model.Update(key)
		if themes.lists != lists || len(themes.kept) != kept {
			t.Errorf("%s listed the themes or kept a choice in Update, which blocks every key and frame till it's done, want it done in a command", key)
		}
		h.model = next.(Model)
		h.deliver(h.run(cmd)...)
	}
	if want := []theme.Choice{{Light: "nord-light", Dark: "nord-wave"}}; themes.lists != 1 || !slices.Equal(themes.kept, want) {
		t.Errorf("listed %d times, kept %+v; want once, and %+v", themes.lists, themes.kept, want)
	}
}

func TestTheThemesTakeEveryKeyButQuit(t *testing.T) {
	h, _ := settledThemedHarness(t, aPair)
	h.typed("t")
	reads := len(h.source.asked)
	h.typed("R", "r", "1", "d", "l", "y", "n", "m", "s", "P", "/")
	if len(h.source.asked) != reads || len(h.source.orders) != 0 || !h.themesUp() || h.model.sections != (dashboard.Sections{}) || h.model.choice != aPair {
		t.Errorf("with the themes open, keys read %d more times, gave orders %q, sections %v, chose %+v, the themes open %v; want them all taken",
			len(h.source.asked)-reads, h.source.orders, h.model.sections.Names(), h.model.choice, h.themesUp())
	}
	for _, key := range []string{"q", "ctrl+c"} {
		if !quits(h.press(key)) {
			t.Errorf("with the themes open, %s didn't quit", key)
		}
	}
}

func TestTheThemesNeedRoom(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 20, Height: 50}, {Width: 150, Height: 9}} {
		h, _ := settledThemedHarness(t, aPair)
		h.update(size)
		h.typed("t")
		if h.themesUp() || h.model.note != tooSmall {
			t.Errorf("at %d×%d, t opened the themes: %v, the key line saying %q; want them closed, saying %q", size.Width, size.Height, h.themesUp(), h.model.note, tooSmall)
		}
	}

	h, _ := settledThemedHarness(t, aPair)
	h.typed("t", "down")
	h.update(tea.WindowSizeMsg{Width: 52, Height: 20})
	h.says("nord-wave", "▼")
	h.update(tea.WindowSizeMsg{Width: 150, Height: 8})
	if h.themesUp() || h.drawnIn() != "nord" || !strings.Contains(h.keyLine(), tooSmall) {
		t.Errorf("shrunk too short, the themes are open: %v, the page in %s, the key line reading %q; want them closed, nord back, saying why", h.themesUp(), h.drawnIn(), h.keyLine())
	}
}

func TestTheThemesWaitForTheTerminalsBackground(t *testing.T) {
	h, _ := themedHarness(t, theme.Choice{})
	h.start()
	h.typed("t")
	if h.themesUp() {
		t.Error("t opened the themes before the screen was drawn")
	}
}

func TestThePageBehindTheThemesGoesOnUpdating(t *testing.T) {
	h, _ := settledThemedHarness(t, aPair)
	h.model.cfg.NeverCalm = true
	h.settle()
	h.typed("t", "down")
	was := h.view()
	h.source.doc = document(account("work", "Work", session(0.87, 3*time.Hour), week(0.5)))
	h.tickUntilRead()
	if _, ok := h.pendingFrame(); !ok {
		t.Error("a read under the themes eases no bar, want the page live")
	}
	h.settle()
	if got := h.view(); strings.Contains(was, "87%") || !strings.Contains(got, "87%") || clockOf(got) == clockOf(was) {
		t.Errorf("once a read lands, the screen is\n%s\nwant the page behind as read since", got)
	}
	h.says("enter use for dark")
}

func TestATurnOfThePoolKeepsTheThemesOpen(t *testing.T) {
	h, _ := settledThemedHarness(t, aPair)
	h.typed("t", "down")
	h.deliver(turnedMsg{pooled: Pooled{Pool: acmeShown, Source: h.source, Grounds: h.model.cfg.LedgerGrounds}})
	if h.model.cfg.Pool.ID != acmeShown.ID {
		t.Fatalf("the pool shown is %q, want Acme's", h.model.cfg.Pool.ID)
	}
	h.says("╭─ THEMES ─", "enter use for dark")
	if h.drawnIn() != "nord-wave" {
		t.Errorf("the page is drawn in %s, want nord-wave, still highlighted", h.drawnIn())
	}
}

func askingHarness(t *testing.T, choice theme.Choice) (*harness, *fakeThemes) {
	t.Helper()
	return themedHarnessOf(t, choice, func(cfg *Config) { cfg.AsksTheme = true })
}

func TestTheDashboardAsksForAThemeWithNonePickedForTheTerminalAsItIs(t *testing.T) {
	const both, dark, light = "One for dark and one for light.", "Your terminal is dark now.", "Your terminal is light now."
	tests := []struct {
		name   string
		choice theme.Choice
		light  bool
		silent bool
		// Empty where it doesn't ask.
		says []string
		in   string
		kept []theme.Choice
	}{
		{name: "none, on a dark terminal", says: []string{"╭─ PICK YOUR THEME ─", both, "enter use for dark"}, in: "tokyo-night", kept: []theme.Choice{{Light: "tokyo-night-day", Dark: "tokyo-night"}}},
		{name: "none, on a light terminal", light: true, says: []string{"╭─ PICK YOUR THEME ─", both, "enter use for light"}, in: "tokyo-night-day", kept: []theme.Choice{{Light: "tokyo-night-day", Dark: "tokyo-night"}}},
		{name: "none, on a terminal that doesn't say", silent: true, says: []string{"╭─ PICK YOUR THEME ─", both}, in: "tokyo-night", kept: []theme.Choice{{Light: "tokyo-night-day", Dark: "tokyo-night"}}},
		{name: "one for light, on a dark terminal", choice: theme.Choice{Light: "nord-light"}, says: []string{"╭─ THEMES ─", dark, "● light"}, in: "tokyo-night", kept: []theme.Choice{{Light: "nord-light", Dark: "tokyo-night"}}},
		{name: "one for dark, on a light terminal", choice: theme.Choice{Dark: "nord"}, light: true, says: []string{"╭─ THEMES ─", light, "● dark"}, in: "tokyo-night-day", kept: []theme.Choice{{Light: "tokyo-night-day", Dark: "nord"}}},
		{name: "one for dark, on a dark terminal", choice: theme.Choice{Dark: "nord"}, in: "nord"},
		{name: "one fixed", choice: theme.One("amber"), light: true, in: "amber"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, themes := askingHarness(t, tt.choice)
			h.start()
			switch {
			case tt.silent:
				h.answer(nil)
			case tt.light:
				h.answer(lightBackground)
			default:
				h.answer(darkBackground)
			}
			if h.themesUp() != (tt.says != nil) || h.drawnIn() != tt.in {
				t.Fatalf("the themes are open: %v, the page in %s; want %v, in %s", h.themesUp(), h.drawnIn(), tt.says != nil, tt.in)
			}
			if tt.says == nil {
				return
			}
			h.says(tt.says...)
			if len(themes.kept) > 0 {
				t.Errorf("asking kept %+v, want nothing yet", themes.kept)
			}
			h.typed("esc")
			if h.themesUp() || !slices.Equal(themes.kept, tt.kept) {
				t.Errorf("after esc, the themes are open: %v, kept %+v; want them closed, kept %+v", h.themesUp(), themes.kept, tt.kept)
			}
		})
	}
}

func TestClosingTheCardThatAskedKeepsAWholePairWhateverWasPressed(t *testing.T) {
	starters := theme.Choice{Light: "tokyo-night-day", Dark: "tokyo-night"}
	tests := []struct {
		name string
		keys []string
		want []theme.Choice
	}{
		{name: "the arrows alone", keys: []string{"up", "up", "esc"}, want: []theme.Choice{starters}},
		{name: "enter, then esc", keys: []string{"up", "enter", "esc"}, want: []theme.Choice{{Light: "tokyo-night-day", Dark: "rose-pine"}}},
		{name: "quitting", keys: []string{"up", "q"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, themes := askingHarness(t, theme.Choice{})
			h.start()
			h.answer(darkBackground)
			h.typed(tt.keys...)
			h.model.keepLeft()
			if !slices.Equal(themes.kept, tt.want) {
				t.Errorf("kept %+v, want %+v", themes.kept, tt.want)
			}
		})
	}
}

func TestThePlainCardClosedWithNonePickedKeepsNothing(t *testing.T) {
	h, themes := settledThemedHarness(t, theme.Choice{})
	h.typed("t")
	h.says("╭─ THEMES ─")
	if strings.Contains(h.view(), "● dark") {
		t.Error("a starter nobody picked is marked")
	}
	h.typed("esc")
	if len(themes.kept) > 0 {
		t.Errorf("kept %+v, want nothing", themes.kept)
	}
}

func TestTheDashboardNeverAsksForATheme(t *testing.T) {
	answered := func(h *harness) { h.answer(darkBackground) }
	tests := []struct {
		name string
		with func(*Config)
		do   func(*harness)
	}{
		{name: "unless it's told to, as once restarted", with: func(cfg *Config) { cfg.AsksTheme = false }, do: answered},
		{name: "under NO_COLOR", with: func(cfg *Config) { cfg.Themes = nil }, do: func(*harness) {}},
		{name: "with nowhere to keep one", with: func(cfg *Config) { cfg.Prefs = nil }, do: answered},
		{name: "on a terminal too small", with: func(cfg *Config) { cfg.Size = Size{Width: 150, Height: 11} }, do: answered},
		{name: "after a key", do: func(h *harness) { h.typed("s"); answered(h) }},
		{name: "after a paste", do: func(h *harness) { h.deliver(tea.PasteMsg{Content: "x"}); answered(h) }},
		{name: "after a click", do: func(h *harness) {
			h.deliver(tea.MouseClickMsg{X: 1, Y: 1, Button: tea.MouseLeft})
			answered(h)
		}},
		{name: "after a turn of the wheel", do: func(h *harness) {
			h.deliver(tea.MouseWheelMsg{X: 1, Y: 1, Button: tea.MouseWheelDown})
			answered(h)
		}},
		{name: "after a key while the themes are listed", do: func(h *harness) {
			listing := h.update(tea.BackgroundColorMsg{Color: darkBackground})
			h.press("s")
			h.deliver(listing...)
		}},
		{name: "with what's kept unreadable since it started", do: func(h *harness) {
			h.model.cfg.Themes.(*fakeThemes).unread = errors.New("permission denied")
			answered(h)
		}},
		{name: "with one another dashboard picked meanwhile", do: func(h *harness) {
			h.model.cfg.Themes.(*fakeThemes).prefs.Dark = "nord"
			answered(h)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, themes := themedHarnessOf(t, theme.Choice{}, func(cfg *Config) {
				cfg.AsksTheme = true
				if tt.with != nil {
					tt.with(cfg)
				}
			})
			h.start()
			tt.do(h)
			if h.themesUp() || h.model.note != "" || len(themes.kept) > 0 {
				t.Errorf("the themes are open: %v, noting %q, kept %+v; want none of it", h.themesUp(), h.model.note, themes.kept)
			}
		})
	}
}

func TestATurnToAModeWithNonePickedDrawsTheStarterAndAsksNothing(t *testing.T) {
	h, _ := askingHarness(t, theme.Choice{Dark: "nord"})
	h.start()
	h.answer(darkBackground)
	h.deliver(backdrop.SaysDark{})
	h.clock.now = h.clock.now.Add(themeAskedWithin)
	h.turned(backdrop.SaysLight{}, lightBackground)
	if h.themesUp() || h.drawnIn() != "tokyo-night-day" {
		t.Errorf("turned light, the themes are open: %v, the page in %s; want tokyo-night-day alone", h.themesUp(), h.drawnIn())
	}
}

// Over a slow connection a terminal answers once the wait has run out.
func TestACardThatAskedFollowsTheTerminalTillItIsTouched(t *testing.T) {
	asked := func(choice theme.Choice, keys ...string) *harness {
		h, themes := askingHarness(t, choice)
		h.start()
		h.answer(nil)
		h.typed(keys...)
		h.deliver(tea.BackgroundColorMsg{Color: lightBackground})
		if len(themes.kept) > 0 {
			t.Errorf("a turn kept %+v, want nothing", themes.kept)
		}
		return h
	}
	h := asked(theme.Choice{})
	h.says("PICK YOUR THEME", "enter use for light")
	if h.drawnIn() != "tokyo-night-day" {
		t.Errorf("with none picked, the page is drawn in %s, want the light starter", h.drawnIn())
	}
	if h := asked(theme.Choice{Light: "nord-light"}); h.themesUp() || h.drawnIn() != "nord-light" {
		t.Errorf("with one picked for the mode it turned out to be, the themes are open: %v, the page in %s; want them closed, in nord-light", h.themesUp(), h.drawnIn())
	}
	if h := asked(theme.Choice{Light: "nord-light"}, "up"); !h.themesUp() || h.drawnIn() != "rose-pine" {
		t.Errorf("once moved, the themes are open: %v, the page in %s; want them open, in rose-pine still", h.themesUp(), h.drawnIn())
	}
}

func TestACardThatAskedAsksForTheModeNowAndNothingOnceItHasATheme(t *testing.T) {
	h, _ := askingHarness(t, theme.Choice{Light: "nord-light"})
	h.start()
	h.answer(darkBackground)
	h.deliver(backdrop.SaysDark{})
	h.says("Your terminal is dark now.")
	h.typed("up")
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.says("╭─ THEMES ─", "enter use for dark")
	if strings.Contains(h.view(), "Your terminal is") || h.drawnIn() != "rose-pine" {
		t.Errorf("turned light, for which one is picked, the screen reads\n%s\nin %s; want nothing asked, in rose-pine still", h.view(), h.drawnIn())
	}
	h.turned(backdrop.SaysDark{}, darkBackground)
	h.says("Your terminal is dark now.")
	h.typed("enter")
	h.says("● dark", "● light")
	if strings.Contains(h.view(), "Your terminal is") {
		t.Errorf("once one is picked for it, the card still asks:\n%s", h.view())
	}
}

func TestATurnThatLeavesTheCardNoRoomToAskClosesIt(t *testing.T) {
	h, _ := askingHarness(t, theme.Choice{Light: "nord-light"})
	h.start()
	h.answer(darkBackground)
	h.deliver(backdrop.SaysDark{})
	h.typed("up")
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.update(tea.WindowSizeMsg{Width: 150, Height: 10})
	if !h.themesUp() {
		t.Fatal("asking nothing, the card closed at 10 rows, want it open")
	}
	h.turned(backdrop.SaysDark{}, darkBackground)
	if h.themesUp() || h.model.note != tooSmall {
		t.Errorf("with a line to say again and no room for it, the themes are open: %v, noting %q; want them closed, saying why", h.themesUp(), h.model.note)
	}
}

func TestATerminalAnsweringLateIsAskedForTheModeItSays(t *testing.T) {
	late := func(before func(*harness)) *harness {
		h, _ := askingHarness(t, theme.Choice{Dark: "nord"})
		h.start()
		h.answer(nil)
		if h.themesUp() {
			t.Fatal("taken for dark, for which one is picked, it asks already")
		}
		before(h)
		return h
	}
	h := late(func(h *harness) { h.deliver(tea.BackgroundColorMsg{Color: lightBackground}) })
	h.says("Your terminal is light now.", "enter use for light")

	h = late(func(h *harness) {
		h.typed("s")
		h.deliver(tea.BackgroundColorMsg{Color: lightBackground})
	})
	if h.themesUp() {
		t.Error("after a key, a late answer has it ask, want nothing over what the user is doing")
	}

	h = late(func(h *harness) {
		h.update(backdrop.ModeDue{})
		h.turned(backdrop.SaysLight{}, lightBackground)
	})
	h.says("Your terminal is light now.", "enter use for light")

	for within, asks := range map[time.Duration]bool{themeAskedWithin - time.Second: true, themeAskedWithin: false} {
		for name, says := range map[string]func(*harness){
			"by an answer": func(h *harness) { h.deliver(tea.BackgroundColorMsg{Color: lightBackground}) },
			"by a report": func(h *harness) {
				h.update(backdrop.ModeDue{})
				h.turned(backdrop.SaysLight{}, lightBackground)
			},
		} {
			h = late(func(h *harness) {
				h.clock.now = h.clock.now.Add(within)
				says(h)
			})
			if h.themesUp() != asks || h.drawnIn() != "tokyo-night-day" {
				t.Errorf("said to be light %s, %v after the start, the themes are open: %v, the page in %s; want %v, in the light starter", name, within, h.themesUp(), h.drawnIn(), asks)
			}
		}
	}
}

func TestACanvasLeftBehindAsksForNoThemeButTheTerminals(t *testing.T) {
	nord, _ := theme.Builtin("nord")
	h, _ := askingHarness(t, theme.Choice{Dark: "nord"})
	h.start()
	h.answer(nord.Colour(theme.Canvas))
	h.turned(backdrop.SaysLight{}, lightBackground)
	h.says("Your terminal is light now.")

	h, _ = askingHarness(t, theme.Choice{Light: "nord-light"})
	h.start()
	h.deliver(backdrop.SaysLight{})
	h.turned(tea.BackgroundColorMsg{Color: nord.Colour(theme.Canvas)}, lightBackground)
	if h.themesUp() || h.drawnIn() != "nord-light" {
		t.Errorf("light under a dark canvas left behind, the themes are open: %v, the page in %s; want nord-light alone", h.themesUp(), h.drawnIn())
	}
}

func TestDownScrollsOnToThemesThatDontLoadAndUpComesBack(t *testing.T) {
	h, _ := scrolledPastHarness(t)
	h.says("lake-h")
	if h.drawnIn() != "terminal" || strings.Contains(h.view(), "▼") {
		t.Errorf("past the last theme, the page is in %s, the screen reading\n%s\nwant terminal still, the list at its end", h.drawnIn(), h.view())
	}
	h.typed("up")
	h.says("    terminal")
	if h.drawnIn() != "terminal" {
		t.Errorf("up from there, the page is in %s, want the highlight brought back before it moves", h.drawnIn())
	}

	h, themes := scrolledPastHarness(t)
	if strings.Contains(h.view(), "enter ") {
		t.Errorf("with the highlight out of view, the card offers enter:\n%s", h.view())
	}
	h.typed("enter")
	h.says("    terminal", "enter ")
	if len(themes.kept) > 0 {
		t.Errorf("enter with the highlight out of view kept %+v, want it brought back alone", themes.kept)
	}
	h.typed("enter")
	if len(themes.kept) != 1 {
		t.Errorf("enter once it was back kept %+v, want terminal", themes.kept)
	}
}

func TestACardThatAskedUntouchedClosesWithoutAWordWhereItNoLongerFits(t *testing.T) {
	for touched, want := range map[bool]string{false: "", true: tooSmall} {
		h, _ := askingHarness(t, theme.Choice{})
		h.start()
		h.answer(darkBackground)
		if touched {
			h.typed("down")
		}
		h.update(tea.WindowSizeMsg{Width: 150, Height: 10})
		if h.themesUp() || h.model.note != want {
			t.Errorf("touched: %v, the themes are open: %v, noting %q; want them closed, noting %q", touched, h.themesUp(), h.model.note, want)
		}
	}
}

func scrolledPastHarness(t *testing.T) (*harness, *fakeThemes) {
	t.Helper()
	h, themes := settledThemedHarness(t, aPair)
	for _, slug := range []string{"lake-a", "lake-b", "lake-c", "lake-d", "lake-e", "lake-f", "lake-g", "lake-h"} {
		themes.listing.Entries = append(themes.listing.Entries, theme.Entry{Name: slug, Slug: slug, Problem: &theme.Problem{Reason: "bad colour"}})
	}
	h.update(tea.WindowSizeMsg{Width: 150, Height: 14})
	h.typed("t")
	h.highlight("terminal")
	for range 8 {
		h.typed("down")
	}
	return h, themes
}
