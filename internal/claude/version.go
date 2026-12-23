package claude

import (
	"cmp"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/childenv"
	"github.com/leeovery/switchboard/internal/logs"
)

var logger = logs.For("claude")

// A version older than a model's minimum loses that model's window, so keep it
// current.
const fallbackVersion = "2.1.283"

const (
	versionTimeout = 5 * time.Second
	// Part of versionTimeout: a program the CLI leaves running can hold its output
	// open for as long as it runs.
	versionWaitDelay = 500 * time.Millisecond
	versionLifetime  = time.Hour
)

var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// The API rejects a version older than a model's minimum ("Claude Code X does
// not support this model"), so a pinned one would lose each new model's window.
func InstalledVersion(getenv func(key string) string, homeDir, executable func() (string, error)) func() string {
	return installedVersion(getenv, homeDir, executable, versionTimeout)
}

func installedVersion(getenv func(key string) string, homeDir, executable func() (string, error), timeout time.Duration) func() string {
	installed := &versionCache{
		ask: func() (string, error) {
			// Without a home directory, only the install paths outside it are tried.
			home, _ := homeDir()
			cli := systemCLI(getenv, home, executable)
			cli.timeout = timeout
			return cli.version(context.Background())
		},
		now: time.Now,
	}
	return installed.get
}

type versionCache struct {
	ask func() (string, error)
	now func() time.Time

	mu      sync.Mutex
	version string
	asked   time.Time
}

// A failed ask counts as one. A call during an ask waits for it.
func (c *versionCache) get() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.now(); c.asked.IsZero() || now.Sub(c.asked) >= versionLifetime {
		c.refresh()
		c.asked = now
	}
	return cmp.Or(c.version, fallbackVersion)
}

// A CLI that answered before and doesn't now is more likely mid-update than
// gone.
func (c *versionCache) refresh() {
	version, err := c.ask()
	switch {
	case err == nil:
		logger.Debug("read the claude CLI's version", "version", version)
		c.version = version
	case c.version != "":
		logger.Debug("claude CLI gave no version; keeping the last", "version", c.version, "error", err)
	default:
		logger.Warn("claude CLI gave no version; claiming the floor", "version", fallbackVersion, "error", err)
	}
}

type installedCLI struct {
	pathList   string
	paths      []string
	executable func() (string, error)
	// The CLI's own directories go first on PATH besides.
	env    []string
	output func(ctx context.Context, env []string, path string, args ...string) ([]byte, error)
	// Zero means versionTimeout.
	timeout time.Duration
}

// Runs in a minimal environment, as getenv's can hold a token, such as a Claude
// Code session's.
func systemCLI(getenv func(key string) string, home string, executable func() (string, error)) installedCLI {
	return installedCLI{
		pathList:   getenv("PATH"),
		paths:      InstallPaths(home),
		executable: executable,
		env:        childenv.Minimal(getenv),
		output:     commandOutput,
	}
}

// A program that exited cleanly has answered, though what it left running held
// its output open.
func commandOutput(ctx context.Context, env []string, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	cmd.WaitDelay = versionWaitDelay
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		return out, nil
	}
	return out, err
}

func (c installedCLI) version(ctx context.Context) (string, error) {
	out, err := c.versionOutput(ctx)
	if err != nil {
		return "", err
	}
	v := versionPattern.Find(out)
	if v == nil {
		return "", errors.New("claude --version printed no version")
	}
	return string(v), nil
}

func (c installedCLI) versionOutput(ctx context.Context) ([]byte, error) {
	path, err := Find(c.pathList, c.paths, c.executable)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(c.timeout, versionTimeout)-versionWaitDelay)
	defer cancel()
	return c.output(ctx, childenv.Beside(c.env, path), path, "--version")
}
