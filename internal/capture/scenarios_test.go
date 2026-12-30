package capture

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

// The keys and times are those of the tapes in demo/: retimed, both change together.
func TestEachTapePlaysItsScenarioAsItsCuesAreTimedFor(t *testing.T) {
	type press struct {
		at   float64
		keys []tea.KeyPressMsg
	}
	type shows struct {
		at   float64
		says []string
		not  []string
		// "" where unchecked.
		tab string
		// "" where unchecked.
		theme string
	}
	shiftTab := []tea.KeyPressMsg{{Code: tea.KeyTab, Mod: tea.ModShift}}
	up, down := []tea.KeyPressMsg{upKey}, []tea.KeyPressMsg{downKey}
	tests := []struct {
		tape, scenario, theme string
		size                  watch.Size
		keys                  []press
		shows                 []shows
	}{
		{
			tape: "tour", scenario: "routing", theme: "tokyo-night", size: wide(37),
			keys: []press{
				{4.5, shiftTab}, {7.4, up}, {8.1, keysOf("s")},
				{11.6, shiftTab}, {14.6, keysOf("y", "w")}, {17.6, shiftTab},
				{20.6, shiftTab}, {24.6, keysOf("]")}, {27.6, shiftTab},
				{30.6, shiftTab}, {33.6, shiftTab},
			},
			shows: []shows{
				{at: 0, says: []string{"auto  ·  6 sessions  ·  new sessions → ▲ side", "ROUTING   auto"}},
				{at: 7.3, says: []string{"Requests", "● following"}},
				{at: 8.5, says: []string{"SESSION   ", "esc back"}},
				{at: 11.5, says: []string{"SESSION   ", "esc back"}},
				{at: 11.7, says: []string{"WEEK"}, not: []string{"SESSION   ", "Requests", "RUNWAY"}, tab: "Trends"},
				{at: 14.5, says: []string{"WEEK"}, not: []string{"RUNWAY", "YEAR"}, tab: "Trends"},
				{at: 14.7, says: []string{"YEAR", "LAST 12 MONTHS"}, not: []string{"WEEK", "RUNWAY"}, tab: "Trends"},
				{at: 17.5, says: []string{"YEAR", "LAST 12 MONTHS"}, not: []string{"WEEK", "RUNWAY"}, tab: "Trends"},
				{at: 20.5, says: []string{"RUNWAY", "LATELY"}, not: []string{"< week >"}},
				{at: 24.5, says: []string{"SESSIONS    Switchboard"}, not: []string{"ended today"}},
				{at: 25, says: []string{"SESSIONS    Switchboard  List", "ended today"}},
				{at: 27.5, says: []string{"SESSIONS    Switchboard  List", "ended today"}},
				{at: 30.5, says: []string{"PROJECTS", "all projects"}, tab: "Projects"},
				{at: 33.5, says: []string{"ACCOUNTS    Compare"}},
				{at: 36, says: []string{"7 sessions", "ROUTING   auto", "▲ cli started on side"}},
			},
		},
		{
			tape: "routing", scenario: "routing", theme: "tokyo-night", size: wide(37),
			keys: []press{{9, keysOf("p")}, {10.5, tickBelow(3)}, {12, keysOf("m")}, {14.5, []tea.KeyPressMsg{enterKey}}},
			shows: []shows{
				{at: 0, says: []string{"auto  ·  6 sessions  ·  new sessions → ▲ side", "ROUTING   auto"}},
				{at: 5.5, says: []string{"7 sessions", "▲ cli started on side"}},
				{at: 13, says: []string{"The 2 sessions running elsewhere move there too.", "Rebuilding their caches costs ≈ $"}},
				{at: 15.5, says: []string{
					"pinned to side  ·  7 sessions", "ROUTING   pinned to side since 14:42   p back to auto",
					"● pin set by hand: new and running sessions go to side",
				}},
				{at: 20.5, says: []string{"▸ docs moved personal → side: pinned to side"}, not: []string{"website moved"}},
				{at: 25.5, says: []string{"pinned to side  ·  7 sessions", "▸ website moved personal → side: pinned to side"}},
			},
		},
		{
			tape: "dashboard", scenario: "dashboard", theme: "tokyo-night", size: wide(37),
			keys: []press{{6, shiftTab}, {6.3, shiftTab}, {11.3, shiftTab}},
			shows: []shows{
				{at: 0, says: []string{"5 sessions  ·  new sessions → ▲ work", "~16:05     work reaches its cap", "◔ work came under pressure"}},
				{at: 6.2, says: []string{"Requests"}, tab: "Log"},
				{at: 11.2, says: []string{"WEEK", "work"}, not: []string{"RUNWAY", "5-HOUR"}, tab: "Trends"},
				{at: 15.5, says: []string{"RUNWAY", "work    ◆ ▲", "week ", "COMING UP", "LATELY"}, not: []string{"Σ pool", "< week >"}},
			},
		},
		{
			tape: "repatch", scenario: "repatch", theme: "tokyo-night", size: wide(37),
			keys: []press{{0, repeated(tabKey, 3)}},
			shows: []shows{
				{at: 2, says: []string{"SESSIONS    Switchboard", "personal    ◆ ● under pressure"}},
				{at: 15.5, says: []string{"■ limit reached · back 16:30", "100%  limit · back 16:30"}, not: []string{"╌"}},
				{at: 20.5, says: []string{"╌╌○ personal"}, not: []string{"╌╌○  Week"}},
				{at: 25.5, says: []string{"╌╌○ personal", "╌╌○  Week"}},
			},
		},
		{
			tape: "themes", scenario: "routing", theme: "tokyo-night", size: wide(37),
			keys: []press{
				{1.2, keysOf("t")}, {2.2, up}, {3.4, up}, {4.6, up},
				{5.8, down}, {6, down}, {6.2, down}, {6.4, down}, {7.7, down}, {8.9, down}, {9.15, down},
				{10.45, []tea.KeyPressMsg{{Code: tea.KeyEscape}}},
			},
			shows: []shows{
				{at: 1.1, says: []string{"ROUTING   auto"}, theme: "tokyo-night"},
				{at: 2.1, says: []string{"╭─ THEMES ─", "● dark", "● light", "enter make fixed"}, not: []string{"● fixed"}, theme: "tokyo-night"},
				{at: 3.3, says: []string{"enter use for dark"}, theme: "rose-pine"},
				{at: 4.5, theme: "nord-wave"},
				{at: 5.7, theme: "nord"},
				{at: 6.3, theme: "tokyo-night"},
				{at: 7.6, says: []string{"╭─ THEMES ─", "Light"}, theme: "catppuccin-latte"},
				{at: 8.8, theme: "github-light"},
				{at: 9, theme: "gitlab-light"},
				{at: 10.4, theme: "gruvbox-light"},
				{at: 11.4, says: []string{"ROUTING   auto"}, not: []string{"THEMES"}, theme: "tokyo-night"},
			},
		},
		{
			tape: "theme-picker", scenario: "routing", theme: "tokyo-night", size: wide(37),
			keys:  []press{{3, keysOf("t")}, {3.3, repeated(downKey, 6)}},
			shows: []shows{{at: 5, says: []string{"╭─ THEMES ─", "● dark", "● light", "enter use for light"}, theme: "rose-pine-dawn"}},
		},
		{
			tape: "runway-week", scenario: "routing", theme: "tokyo-night", size: wide(37),
			keys:  []press{{2, repeated(tabKey, 4)}},
			shows: []shows{{at: 5, says: []string{"RUNWAY", "work", "personal    ◆", "side        ▲"}, not: []string{"< week >"}}},
		},
		{
			tape: "phone", scenario: "routing", theme: "tokyo-night", size: watch.Size{Width: 52, Height: 36},
			shows: []shows{{at: 6, says: []string{"7 sessions"}}},
		},
		{
			tape: "notifications", scenario: "repatch", theme: "tokyo-night", size: wide(37),
			shows: []shows{{at: 28, says: []string{
				"■ personal reached its 5-hour limit: 2 sessions moved to side", "personal back from its limit",
			}, tab: "Overview"}},
		},
		{
			tape: "help", scenario: "routing", theme: "tokyo-night", size: wide(37),
			keys:  []press{{3, keysOf("?")}},
			shows: []shows{{at: 4.7, says: []string{"HELP · OVERVIEW"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.tape, func(t *testing.T) {
			s, err := ScenarioNamed(tt.scenario)
			if err != nil {
				t.Fatal(err)
			}
			th, ok := theme.Builtin(tt.theme)
			if !ok {
				t.Fatalf("the tape's theme, %q, is no built-in", tt.theme)
			}
			s.Size = tt.size
			p := played(t, s.InTheme(th))
			if shown := p.themeShown(); shown != tt.theme {
				t.Errorf("it starts drawn in %q, want the tape's %q", shown, tt.theme)
			}
			keys := slices.Clone(tt.keys)
			for _, want := range tt.shows {
				for len(keys) > 0 && keys[0].at <= want.at {
					p.press(keys[0].at, keys[0].keys...)
					keys = keys[1:]
				}
				p.until(want.at)
				screen := p.screen()
				for _, says := range want.says {
					if !strings.Contains(screen, says) {
						t.Errorf("%vs in, it shows\n%s\nwant %q", want.at, screen, says)
					}
				}
				for _, not := range want.not {
					if strings.Contains(screen, not) {
						t.Errorf("%vs in, it shows\n%s\nwant no %q", want.at, screen, not)
					}
				}
				if want.tab != "" {
					if shown := p.tabShown(); shown != want.tab {
						t.Errorf("%vs in, the title row shows %q, want %q", want.at, shown, want.tab)
					}
				}
				if shown := p.themeShown(); want.theme != "" && shown != want.theme {
					t.Errorf("%vs in, it's drawn in %q, want %q", want.at, shown, want.theme)
				}
			}
		})
	}
}

func TestAScenarioPlaysWithAPairOnlyInADarkTheme(t *testing.T) {
	tests := []struct {
		theme     string
		says, not []string
	}{
		{theme: "amber", says: []string{"● dark", "● light", "enter make fixed"}, not: []string{"● fixed"}},
		{theme: "rose-pine-dawn", says: []string{"● fixed", "enter light only"}, not: []string{"● dark", "● light"}},
		{theme: "terminal", says: []string{"● fixed", "enter use the pair"}, not: []string{"● dark", "● light"}},
	}
	for _, tt := range tests {
		t.Run(tt.theme, func(t *testing.T) {
			s, err := ScenarioNamed("routing")
			if err != nil {
				t.Fatal(err)
			}
			th, ok := theme.Builtin(tt.theme)
			if !ok {
				t.Fatalf("no built-in theme %q", tt.theme)
			}
			p := played(t, s.InTheme(th))
			p.press(1, keysOf("t")...)
			screen := p.screen()
			for _, says := range tt.says {
				if !strings.Contains(screen, says) {
					t.Errorf("the themes show\n%s\nwant %q", screen, says)
				}
			}
			for _, not := range tt.not {
				if strings.Contains(screen, not) {
					t.Errorf("the themes show\n%s\nwant no %q", screen, not)
				}
			}
		})
	}
}

func TestEachScenarioIsMadeForTheFramesSize(t *testing.T) {
	for _, s := range scenarios() {
		if s.Size != wide(37) {
			t.Errorf("%s is made for %v, want 160 × 37, the frames' size", s.Name, s.Size)
		}
	}
}

// Not cell for cell: eases and pulses differ.
func TestTheScenariosAgreeWithTheFramesTheyPlay(t *testing.T) {
	worlds := worldsNow()
	tests := []struct {
		name, scenario string
		at             time.Duration
		frame          accountWorld
		frameAt        time.Time
	}{
		{name: "routing as it starts, overview-default-160 and routing-auto-160", scenario: "routing", frame: worlds.auto(), frameAt: worlds.now},
		{name: "repatch at sessions-refused-160", scenario: "repatch", at: repatchLead, frame: worlds.refusedAt(), frameAt: worlds.now.Add(refusedAfter)},
		{name: "repatch at sessions-moved-160", scenario: "repatch", at: repatchLead + time.Second, frame: worlds.movedAt(), frameAt: worlds.now.Add(movedAfter)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := ScenarioNamed(tt.scenario)
			if err != nil {
				t.Fatal(err)
			}
			b := s.based()
			now := b.start.Add(tt.at)
			if !now.Equal(tt.frameAt) {
				t.Fatalf("the scenario is at %s, want the frame's moment, %s", now, tt.frameAt)
			}
			p := b.played(nil, now)
			frame := routerOf(tt.frame, now)
			agree(t, p.world.document(now), frame.doc, p.world.used)
			if got, want := placed(p.world.listing(now, p.told)), placed(frame.sessions); !maps.Equal(got, want) {
				t.Errorf("the sessions are on %v, want %v", got, want)
			}
		})
	}
}

func agree(t *testing.T, played, frame status.Document, used map[windowOf]float64) {
	t.Helper()
	if played.Best != frame.Best || !slices.Equal(played.Pin.Accounts, frame.Pin.Accounts) || played.Pin.Move != frame.Pin.Move {
		t.Errorf("the best is %q, the pin %+v, want %q and %+v", played.Best, played.Pin, frame.Best, frame.Pin)
	}
	if len(played.Accounts) != len(frame.Accounts) {
		t.Fatalf("the accounts are %d, want %d", len(played.Accounts), len(frame.Accounts))
	}
	for i, a := range played.Accounts {
		f := frame.Accounts[i]
		if a.ID != f.ID || a.Limit.ID != f.Limit.ID || !a.Limit.Until.Equal(f.Limit.Until) || !slices.Equal(a.Limit.Windows, f.Limit.Windows) {
			t.Errorf("%s's limit is %+v, want %s's, %+v", a.ID, a.Limit, f.ID, f.Limit)
		}
		for _, w := range f.Windows {
			got, ok := a.Window(w.Key)
			if slack := used[windowOf{account: a.ID, key: w.Key}] + 0.005; !ok || math.Abs(got.Utilization-w.Utilization) > slack || !got.ResetsAt.Equal(w.ResetsAt) {
				t.Errorf("%s's %s reads %v, to reset at %s, want %v, but for its own answers', %v, at %s",
					a.ID, w.Key, got.Utilization, got.ResetsAt, w.Utilization, slack, w.ResetsAt)
			}
		}
	}
	told, extra := told(played.Events), told(frame.Events)
	for _, e := range extra {
		i := slices.Index(told, e)
		if i < 0 {
			t.Errorf("the router tells %q, want %q among it", told, e)
			continue
		}
		told = slices.Delete(told, i, i+1)
	}
	for _, e := range told {
		if !strings.HasPrefix(e, status.EventMoved+" ") || !strings.Contains(e, "counted") {
			t.Errorf("the router tells %q, which the frame's doesn't, want only the moves its limit counts", e)
		}
	}
}

func told(events []status.Event) []string {
	var said []string
	for _, e := range events {
		s := fmt.Sprintf("%s %s %d", e.Kind, e.Account, e.Count)
		if e.Count > 0 {
			s += " to " + e.To
		}
		if e.Kind == status.EventMoved && e.Limit > 0 {
			s += " counted"
		}
		said = append(said, s)
	}
	return said
}

func placed(sessions []status.Session) map[string]string {
	on := make(map[string]string)
	for _, s := range sessions {
		for _, a := range s.Assignments {
			on[status.ShortID(s.ID)+" "+a.Model] = a.Account
		}
	}
	return on
}

// The watch's lookEvery.
const looksEvery = 5 * time.Second

func TestTheReadingsTheAnswersReadDrawOnRunwayAtTheNextLook(t *testing.T) {
	weekUp := answer{wait: brief.wait, streams: brief.streams, chars: int(0.012 / (sessionPerChar * weekPerSession))}
	p := played(t, testScenario(asks(2, idDB8A, opus, weekUp)))
	read := p.base.played(nil, time.Time{}).world.readings.read
	i := slices.IndexFunc(read, func(r readings.Reading) bool { return r.Account == "side" && r.Key == weekKey })
	if i < 0 {
		t.Fatal("the scenario's answers read nothing of side's week")
	}
	at := read[i].At.Sub(p.base.start).Seconds()
	p.press(1, toRunway()...)
	sides := regexp.MustCompile(`(?m)^side .*\n  week (\d+)%`)
	p.until(at - 0.001)
	if got := sides.FindStringSubmatch(p.screen()); got == nil || got[1] != "78" {
		t.Errorf("before the reading, Runway shows side's week at %v, want 78%%", got)
	}
	p.until(at + looksEvery.Seconds())
	if got := sides.FindStringSubmatch(p.screen()); got == nil || got[1] != "79" {
		t.Errorf("by the look after the reading, Runway shows side's week at %v, want 79%%, as read", got)
	}
}

// The race detector triples what a look allocates, so the bytes are held to a copy's, not under it.
func TestALookReadsTheBaseInPlace(t *testing.T) {
	s, err := ScenarioNamed("routing")
	if err != nil {
		t.Fatal(err)
	}
	tl, c := timelineOf(s, 14500*time.Millisecond)
	if err := tl.Pin(t.Context(), []string{"side"}, true); err != nil {
		t.Fatal(err)
	}
	c.advance(10 * time.Second)
	look := func() {
		if _, _, err := tl.Read(t.Context(), status.Read{}); err != nil {
			t.Fatal(err)
		}
		if _, err := tl.Sessions(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	doc, _, err := tl.Read(t.Context(), status.Read{})
	if err != nil {
		t.Fatal(err)
	}
	year, played := len(tl.base.world.history), playAllocs(t, doc)
	if allocs := testing.AllocsPerRun(5, look); allocs > float64(year)/10+played {
		t.Errorf("a look allocates %v times, want under a tenth of the year's %d readings and the %v of its forecast's play", allocs, year, played)
	}
	yearSize := uint64(year) * uint64(reflect.TypeFor[readings.Reading]().Size())
	if size := allocated(look); size > yearSize {
		t.Errorf("a look allocates %d bytes, want under the year's readings' own, %d, as a copy of them alone would", size, yearSize)
	}
}

// Read back from JSON, the document has no played weeks, so working its moment out plays them
// afresh.
func playAllocs(t *testing.T, doc status.Document) float64 {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var given status.Document
	if err := json.Unmarshal(data, &given); err != nil {
		t.Fatal(err)
	}
	at, policy := doc.GeneratedAt, claude.Policy()
	return testing.AllocsPerRun(5, func() { given.At(at, policy) }) - testing.AllocsPerRun(5, func() { doc.At(at, policy) })
}

func allocated(do func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	do()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
