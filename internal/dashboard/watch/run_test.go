package watch

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/theme"
)

func TestTheBackgroundIsPutBackAndWhatWasTypedUnreadThrownAwayHoweverTheWatchStops(t *testing.T) {
	stops := []struct {
		name string
		// The filter turns key into as, if it's set: the message Bubble Tea makes of a signal,
		// or a panic.
		key       string
		as        func() tea.Msg
		wantError bool
	}{
		{name: "q", key: "q"},
		{name: "ctrl+c", key: "\x03"},
		{name: "an interrupt", key: "x", as: func() tea.Msg { return tea.InterruptMsg{} }},
		{name: "a terminate signal, which Bubble Tea takes as a quit", key: "x", as: func() tea.Msg { return tea.QuitMsg{} }},
		{name: "a panic Bubble Tea recovers from", key: "x", as: func() tea.Msg { panic("a bug") }, wantError: true},
	}
	terminals := []struct {
		name string
		// "" for a terminal that says nothing.
		answer string
		want   string
	}{
		{name: "the terminal said its background", answer: "\x1b]11;rgb:1a1a/1b1b/2626\x07", want: ansi.SetBackgroundColor("#1a1b26")},
		{name: "the terminal said its background and its mode", answer: "\x1b]11;rgb:1a1a/1b1b/2626\x07\x1b[?997;1n", want: ansi.ResetBackgroundColor},
		{name: "the terminal said nothing", want: ansi.ResetBackgroundColor},
	}
	for _, stop := range stops {
		for _, terminal := range terminals {
			t.Run(stop.name+", "+terminal.name, func(t *testing.T) {
				w, err := watchUntil(t, themedConfig(), terminal.answer, stop.key, stop.as)

				if (err != nil) != stop.wantError {
					t.Errorf("run() error = %v, want an error: %v", err, stop.wantError)
				}
				if want := ansi.ResetModeLightDark + terminal.want; !strings.HasSuffix(w.out, want) {
					t.Errorf("the watch's output ends %q, want the reports ended and the background put back with %q", tail(w.out), want)
				}
				if len(w.unread) != 1 || w.unread[0] != w.out {
					t.Errorf("what was typed unread was thrown away %d times, the output then ending %q; want once, after the watch's last",
						len(w.unread), tail(strings.Join(w.unread, "|")))
				}
			})
		}
	}
}

func TestAWatchsPanicLeavesNothingBehindWhateverTheEnvironmentSays(t *testing.T) {
	t.Setenv("TEA_DEBUG", "true")
	t.Chdir(t.TempDir())

	if _, err := watchUntil(t, themedConfig(), "", "x", func() tea.Msg { panic("a bug") }); err == nil {
		t.Fatal("run() error = nil, want the panic it recovered from")
	}
	if logs, _ := filepath.Glob("bubbletea-panic-*.log"); len(logs) > 0 {
		t.Errorf("the panic left %q behind, want nothing written, whatever TEA_DEBUG says", logs)
	}
}

func TestABackgroundNeverSetIsLeftAlone(t *testing.T) {
	cfg := themedConfig()
	cfg.Choice = theme.One(theme.Terminal)
	cfg.Pair = cfg.Themes.List().Pair(cfg.Choice)
	for name, cfg := range map[string]Config{"without colour": noColourConfig(), "in the terminal's own colours": cfg} {
		t.Run(name, func(t *testing.T) {
			w, err := watchUntil(t, cfg, "\x1b]11;rgb:1a1a/1b1b/2626\x07", "q", nil)
			if err != nil {
				t.Fatalf("run() error = %v", err)
			}
			if strings.Contains(w.out, "\x1b]11;#") || strings.Contains(w.out, ansi.ResetBackgroundColor) {
				t.Errorf("the watch's output %q sets or resets the background, want it left alone", tail(w.out))
			}
			if asks := strings.Contains(w.out, "2031"); asks != (cfg.Themes != nil) {
				t.Errorf("the watch's output %q has the terminal's turns reported: %v, want it only in colour", tail(w.out), asks)
			}
		})
	}
}

func watchUntil(t *testing.T, cfg Config, answer, key string, as func() tea.Msg) (watched, error) {
	t.Helper()
	// Bubble Tea reads these itself. Set, they have it write a trace, or a log of a panic
	// it recovers from, in the working directory.
	t.Setenv("TEA_TRACE", "")
	t.Setenv("TEA_DEBUG", "")
	var out lockedBuffer
	in, typing := io.Pipe()
	t.Cleanup(func() { _ = typing.Close() })
	var settle sync.Once
	settled := make(chan struct{})
	filter := func(_ tea.Model, msg tea.Msg) tea.Msg {
		switch msg := msg.(type) {
		case tea.BackgroundColorMsg, backdrop.Unanswered:
			settle.Do(func() { close(settled) })
		case tea.KeyPressMsg:
			if msg.String() == key && as != nil {
				return as()
			}
		}
		return msg
	}
	if answer == "" {
		cfg.After = func(_ time.Duration, msg tea.Msg) tea.Cmd {
			if _, ok := msg.(backdrop.Unanswered); ok {
				return func() tea.Msg { return msg }
			}
			return nil
		}
	}
	go func() {
		if answer != "" {
			_, _ = io.WriteString(typing, answer)
		}
		if cfg.Themes != nil {
			<-settled
		}
		_, _ = io.WriteString(typing, key)
	}()
	var w watched
	unread := func() { w.unread = append(w.unread, out.String()) }
	err := run(t.Context(), cfg, &out, unread, tea.WithInput(in), tea.WithoutSignals(), tea.WithFilter(filter))
	w.out = out.String()
	return w, err
}

// unread is what had been written each time the unread typing was thrown away.
type watched struct {
	out    string
	unread []string
}

func themedConfig() Config {
	cfg := noColourConfig()
	themes := &fakeThemes{listing: listing()}
	cfg.Themes, cfg.Choice = themes, theme.One("nord")
	cfg.Pair = themes.listing.Pair(cfg.Choice)
	return cfg
}

// Its timers never fire.
func noColourConfig() Config {
	clock := &fakeClock{now: start}
	return Config{
		Source: &fakeSource{doc: calm()}, Notifier: &fakeNotifier{}, Now: clock.Now, Interval: interval, Policy: policy,
		Size: Size{Width: 80, Height: 24}, After: func(time.Duration, tea.Msg) tea.Cmd { return nil }, Readings: readings.Empty{},
	}
}

func tail(out string) string {
	return out[max(len(out)-80, 0):]
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
