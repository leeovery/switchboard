// Package notify posts desktop notifications: the router's, and the
// dashboard's.
package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/childenv"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/redact"
)

const (
	title   = "Switchboard"
	timeout = 5 * time.Second
	// The app's exit status for a post macOS doesn't allow.
	notAllowed = 2
	reasonSize = 512
	// What a program started can hold its stderr open after it's killed or exits.
	waitDelay = time.Second
)

var ErrNotAllowed = errors.New("macOS won't let Switchboard post notifications")

var logger = logs.For("notify")

// Off posts nothing.
type Off struct{}

func (Off) Notify(context.Context, string) error { return nil }

func (Off) Prepare(context.Context) {}

func (Off) Uninstall(context.Context) error { return nil }

// Desktop posts through switchboard's own app, or failing that osascript. Off
// macOS it posts nothing.
type Desktop struct {
	goos     string
	env      []string
	run      func(ctx context.Context, env []string, name string, args ...string) error
	appPath  func() (string, error)
	lockWait time.Duration
	// nil if the build embeds no app.
	app *app
}

// NewDesktop runs programs in a minimal environment, as getenv's can hold a
// token, like a Claude Code session's.
func NewDesktop(getenv func(string) string, homeDir func() (string, error)) Desktop {
	return Desktop{
		goos:     runtime.GOOS,
		env:      childenv.Minimal(getenv),
		run:      runCommand,
		appPath:  func() (string, error) { return config.AppPath(getenv, homeDir) },
		lockWait: lockWait,
		app:      newApp(embedded),
	}
}

func (d Desktop) Notify(ctx context.Context, message string) error {
	if d.goos != "darwin" {
		return nil
	}
	exe, err := d.ready(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("post notification: stopped waiting for its app to be readied: %w", err)
	case exe != "":
		return d.post(ctx, exe, message)
	}
	return d.script(ctx, message)
}

// Prepare readies the app early, so macOS asks its question as the router
// starts.
func (d Desktop) Prepare(ctx context.Context) {
	if d.goos == "darwin" {
		_, _ = d.ready(ctx)
	}
}

func (d Desktop) post(ctx context.Context, exe, message string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := d.run(ctx, d.env, exe, "--post", message)
	if notAllowedBy(err) {
		err = ErrNotAllowed
	}
	if err != nil {
		return fmt.Errorf("post notification: %w", err)
	}
	return nil
}

func notAllowedBy(err error) bool {
	var exit interface{ ExitCode() int }
	return errors.As(err, &exit) && exit.ExitCode() == notAllowed
}

func (d Desktop) script(ctx context.Context, message string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := d.run(ctx, d.env, "osascript", "-e", displayNotification(message)); err != nil {
		return fmt.Errorf("post notification: %w", err)
	}
	return nil
}

func displayNotification(message string) string {
	return "display notification " + quote(message) + " with title " + quote(title)
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func runCommand(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.WaitDelay = waitDelay
	var stderr tail
	cmd.Stderr = &stderr
	return withReason(cmd.Run(), stderr.b)
}

func withReason(err error, stderr []byte) error {
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(stderr)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return fmt.Errorf("%w: %s", err, redact.Text(last))
	}
	return err
}

type tail struct {
	b []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if extra := len(t.b) - reasonSize; extra > 0 {
		t.b = bytes.Clone(fromRuneStart(t.b[extra:]))
	}
	return len(p), nil
}

// If none of the first few bytes starts a rune, b isn't UTF-8, so wasn't cut.
func fromRuneStart(b []byte) []byte {
	for i := range min(len(b), utf8.UTFMax) {
		if utf8.RuneStart(b[i]) {
			return b[i:]
		}
	}
	return b
}
