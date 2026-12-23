package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
)

var ErrNotTerminal = errors.New("output isn't a terminal")

// Run shows the dashboard full screen on out, which must be a terminal, until the user
// quits.
func Run(ctx context.Context, cfg Config, out io.Writer, environ []string) error {
	if f, ok := out.(term.File); !ok || !term.IsTerminal(f.Fd()) {
		return ErrNotTerminal
	}
	return run(ctx, cfg, out, backdrop.Unread(os.Stdin), tea.WithEnvironment(environ), tea.WithFilter(backdrop.Heeded))
}

// The preferences not yet kept are kept last, once the terminal is back as it was.
func run(ctx context.Context, cfg Config, out io.Writer, unread func(), opts ...tea.ProgramOption) error {
	logger.Info("watch started", "interval", cfg.Interval)
	started := time.Now()
	cfg.unread = unread
	last, err := backdrop.Run(turns{New(ctx, cfg)}, out, unread, append(opts, tea.WithContext(ctx))...)
	last.keepLeft()
	logger.Info("watch stopped", "ran", time.Since(started).Round(time.Second))
	// In raw mode ctrl+c arrives as a key, so an interrupt comes from outside the
	// terminal, and ends a watch as q does.
	if err != nil && !errors.Is(err, tea.ErrInterrupted) {
		return fmt.Errorf("run the dashboard: %w", err)
	}
	return nil
}
