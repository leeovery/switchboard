package setuptoken

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/childenv"
)

const openFor = 10 * time.Second

type Opener interface {
	Open(ctx context.Context, address Address) (Opening, error)
}

// macOS's own, by its path, so nothing on PATH can stand in for it.
type program string

const (
	openProgram      program = "/usr/bin/open"
	osascriptProgram program = "/usr/bin/osascript"
)

type Runner func(ctx context.Context, p program, args ...string) ([]byte, error)

// Programs runs them in a minimal environment, as this one can hold a token.
func Programs(getenv func(string) string) Runner {
	env := childenv.Minimal(getenv)
	return func(ctx context.Context, p program, args ...string) ([]byte, error) {
		return runCommand(ctx, env, p, args...)
	}
}

func runCommand(ctx context.Context, env []string, p program, args ...string) ([]byte, error) {
	if p != openProgram && p != osascriptProgram {
		return nil, fmt.Errorf("%s isn't a program an Opener runs", p)
	}
	cmd := exec.CommandContext(ctx, string(p), args...)
	cmd.Env = env
	return output(cmd)
}

// Not CombinedOutput: open's errors name the address it couldn't open.
func output(cmd *exec.Cmd) ([]byte, error) {
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), err
}

type Browser struct {
	Run Runner
}

func (b Browser) Open(ctx context.Context, address Address) (Opening, error) {
	ctx, cancel := context.WithTimeout(ctx, openFor)
	defer cancel()
	if _, err := b.Run(ctx, openProgram, address.Reveal()); err != nil {
		return Opening{}, fmt.Errorf("open the sign-in address: %w", err)
	}
	return Opening{Opened: OpenedInBrowser}, nil
}

// PrivateWindow fails with a *NoPrivateWindowError for a browser it can't open a
// private window of, such as Safari.
type PrivateWindow struct {
	Run Runner
}

type NoPrivateWindowError struct {
	Browser string
}

func (e *NoPrivateWindowError) Error() string {
	return "switchboard can't open a private window of " + e.Browser
}

// Matched by how the application's name begins, so Google Chrome Canary counts.
var privateWindows = []struct{ app, flag string }{
	{app: "Google Chrome", flag: "--incognito"},
	{app: "Chromium", flag: "--incognito"},
	{app: "Brave Browser", flag: "--incognito"},
	{app: "Vivaldi", flag: "--incognito"},
	{app: "Microsoft Edge", flag: "--inprivate"},
	{app: "Firefox", flag: "-private-window"},
}

// It asks about another address, so the sign-in address isn't on osascript's
// command line.
const findDefaultBrowser = `ObjC.import("AppKit");
const app = $.NSWorkspace.sharedWorkspace.URLForApplicationToOpenURL($.NSURL.URLWithString("https://claude.ai"));
app.isNil() ? "" : app.path.js;`

var errNoDefaultBrowser = errors.New("there's no default browser")

// Open uses open -n, as a browser already running takes the flag from a new
// instance.
func (p PrivateWindow) Open(ctx context.Context, address Address) (Opening, error) {
	ctx, cancel := context.WithTimeout(ctx, openFor)
	defer cancel()
	app, err := p.defaultBrowser(ctx)
	if err != nil {
		return Opening{}, err
	}
	name := strings.TrimSuffix(filepath.Base(app), ".app")
	flag, ok := privateFlag(name)
	if !ok {
		return Opening{}, &NoPrivateWindowError{Browser: name}
	}
	if _, err := p.Run(ctx, openProgram, "-na", app, "--args", flag, address.Reveal()); err != nil {
		return Opening{}, fmt.Errorf("open the sign-in address in a private window of %s: %w", name, err)
	}
	return Opening{Opened: OpenedPrivately, Browser: name}, nil
}

func (p PrivateWindow) defaultBrowser(ctx context.Context) (string, error) {
	out, err := p.Run(ctx, osascriptProgram, "-l", "JavaScript", "-e", findDefaultBrowser)
	if err != nil {
		return "", fmt.Errorf("find the default browser: %w", err)
	}
	app := strings.TrimSpace(string(out))
	if app == "" {
		return "", errNoDefaultBrowser
	}
	return app, nil
}

func privateFlag(name string) (string, bool) {
	for _, browser := range privateWindows {
		if strings.HasPrefix(name, browser.app) {
			return browser.flag, true
		}
	}
	return "", false
}
