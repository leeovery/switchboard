//go:build darwin

package setuptoken_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/setuptoken"
)

// Stands in for claude setup-token as Claude Code 2.1.327 draws it, leaving a
// process deaf to its hang-up. refused draws nothing after $BROWSER, as a session
// leader's exit waits till its drawing is read, which Make's Opener would hold up.
const fakeSetupToken = `#!/bin/sh
d=$FAKE_DIR
note() { printf '%s\n' "$2" > "$d/$1.tmp" && /bin/mv "$d/$1.tmp" "$d/$1"; }
note args "$*"
env > "$d/env"
note tty "$(/usr/bin/tty)"
note controlling "$( (: < /dev/tty) 2>/dev/null && echo yes)"
note size "$(/bin/stty size)"
(trap '' HUP; exec /bin/sleep 60) &
note child "$!"
note pid "$$"

shown=0
frame() {
	[ "$shown" -gt 0 ] && printf '\033[%dA\033[J' "$shown"
	printf '%b' "$1"
	shown=$(( $(printf '%b' "$1" | /usr/bin/wc -l) ))
}
over() {
	printf '\033[%dA' "$shown"
	printf '%b' "$1" | while IFS= read -r row || [ -n "$row" ]; do printf '\033[2K%s\n' "$row"; done
}

[ "$FAKE_MODE" = stall ] && exec /bin/sleep 60
frame '\033[?25l \033[2mOpening browser to sign in…\033[22m\n'
if [ "$FAKE_MODE" = on-hold ]; then
	frame ' \033[31mThis account is on hold.\033[39m\n'
	exit 1
fi
[ "$FAKE_MODE" = no-browser ] && exec /bin/sleep 60
"$BROWSER" "$FAKE_ADDRESS"
if [ "$FAKE_MODE" = refused ]; then
	while [ ! -e "$d/opened" ]; do /bin/sleep 0.05; done
	exit 1
fi
frame ' Opening browser to sign in…\n\n \033[2mBrowser didn'"'"'t open? Use the url below to sign in\033[22m\n\n \033]8;;'"$FAKE_MANUAL"'\a\033[2m'"$FAKE_MANUAL"'\033[22m\033]8;;\a\n\n Paste code here if prompted > \n'
while [ ! -e "$d/approved" ]; do /bin/sleep 0.05; done

if [ "$FAKE_MODE" = oauth-error ]; then
	frame ' \033[31mOAuth error: Request failed with status code 400\033[39m\n\n \033[35mPress \033[1mEnter\033[22m to retry.\033[39m\n'
	read -r _
	exec /bin/sleep 60
fi
made=' \033[32m✓ Long-lived authentication token created\033[39m\n\n Your OAuth token (valid for 1 year):\n\n'
after='\n\n \033[2mStore this token securely. You won'"'"'t be able to see it again.\033[22m\n\n \033[2mUse this token by setting: export CLAUDE_CODE_OAUTH_TOKEN=<token>\033[22m\n\n \033[2mYou can revoke it later at https://claude.ai/settings/claude-code\033[22m\n'
first=$(printf '%s' "$FAKE_TOKEN" | /usr/bin/cut -c1-40)
rest=$(printf '%s' "$FAKE_TOKEN" | /usr/bin/cut -c41-)
case $FAKE_MODE in
broken) frame "$made \\033[33m$first\n $rest\\033[39m$after" ;;
slow)
	printf '%b' "$made \\033[33m$first"
	/bin/sleep "$FAKE_PAUSE"
	printf '%b' "$rest\\033[39m$after"
	;;
in-place)
	over "$made \\033[33m$first"
	exec /bin/sleep 60
	;;
clears)
	drawn="$made \\033[33m$FAKE_TOKEN\\033[39m$after"
	{
		printf '\033[%dA\033[J' "$shown"
		printf '%b' "$drawn"
		printf '\033[%dA\033[J' $(( $(printf '%b' "$drawn" | /usr/bin/wc -l) ))
	} > "$d/frame"
	/bin/cat "$d/frame"
	;;
last) frame "$made \\033[33m$FAKE_TOKEN\\033[39m\n" ;;
big)
	printf '%b' "$made"
	i=0
	while [ "$i" -lt 40 ]; do
		printf ' %s\n' 'A line of a frame larger than its terminal holds unread, drawn a line at a time.'
		i=$((i + 1))
	done
	printf '%b' " \\033[33m$FAKE_TOKEN\\033[39m$after"
	;;
held)
	printf '%b' "$made"
	while [ ! -e "$d/go" ]; do /bin/sleep 0.05; done
	printf '%b' " \\033[33m$FAKE_TOKEN\\033[39m$after"
	;;
*) frame "$made \\033[33m$FAKE_TOKEN\\033[39m$after" ;;
esac
note drawn yes
/bin/sleep "${FAKE_EXIT_AFTER:-0.5}"
exit "${FAKE_STATUS:-0}"
`

var (
	fakeAddress = "https://claude.example/oauth/authorize?code=true&redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback&code_challenge=test-challenge&state=test-state-work"
	fakeManual  = "https://claude.example/oauth/authorize?code=true&redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&code_challenge=test-challenge&state=test-state-work"
	fakeToken   = "sk-ant-oat01-test-token-work-" + strings.Repeat("0123456789", 8)
)

type fake struct {
	dir string
	// shims is the temporary directory, where Make makes its shim.
	shims string
	maker setuptoken.Maker
}

func newFake(t *testing.T, mode string, env ...string) fake {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeSetupToken), 0o700); err != nil {
		t.Fatal(err)
	}
	f := fake{dir: filepath.Join(root, "fake"), shims: filepath.Join(root, "tmp")}
	for _, dir := range []string{f.dir, f.shims} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	switchboard := claudetest.Program(t, filepath.Join(root, "switchboard", "switchboard"))
	f.maker = setuptoken.Maker{
		Environ: with([]string{
			"PATH=" + bin + ":/usr/bin:/bin",
			"HOME=" + filepath.Join(root, "home"),
			"FAKE_DIR=" + f.dir,
			"FAKE_MODE=" + mode,
			"FAKE_ADDRESS=" + fakeAddress,
			"FAKE_MANUAL=" + fakeManual,
			"FAKE_TOKEN=" + fakeToken,
			"FAKE_EXIT_AFTER=0",
			"FAKE_PAUSE=0.3",
		}, env...),
		Executable: func() (string, error) { return switchboard, nil },
	}
	t.Setenv("TMPDIR", f.shims)
	return f
}

func with(env []string, vars ...string) []string {
	env = slices.Clone(env)
	for _, variable := range vars {
		key, _, _ := strings.Cut(variable, "=")
		env = append(slices.DeleteFunc(env, func(v string) bool { return strings.HasPrefix(v, key+"=") }), variable)
	}
	return env
}

func (f fake) approve(t *testing.T) {
	t.Helper()
	f.mark(t, "approved")
}

func (f fake) release(t *testing.T) {
	t.Helper()
	f.mark(t, "go")
}

func (f fake) mark(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), nil, 0o600); err != nil {
		t.Error(err)
	}
}

func (f fake) noted(t *testing.T, name string) string {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(filepath.Join(f.dir, name)); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	t.Errorf("the fake setup-token never noted its %s", name)
	return ""
}

func (f fake) ran() bool {
	return f.hasNoted("pid")
}

func (f fake) hasNoted(name string) bool {
	_, err := os.Stat(filepath.Join(f.dir, name))
	return err == nil
}

type opener struct {
	opened setuptoken.Opening
	err    error
	asked  []string
}

func (o *opener) Open(_ context.Context, address setuptoken.Address) (setuptoken.Opening, error) {
	o.asked = append(o.asked, address.Reveal())
	return o.opened, o.err
}

func approving(t *testing.T, f fake, events *[]setuptoken.Event) func(setuptoken.Event) {
	return func(e setuptoken.Event) {
		*events = append(*events, e)
		if e.Step == setuptoken.StepWaiting {
			f.approve(t)
		}
	}
}

func steps(events []setuptoken.Event) []setuptoken.Step {
	var steps []setuptoken.Step
	for _, e := range events {
		steps = append(steps, e.Step)
	}
	return steps
}

type leaks struct {
	files, goroutines int
}

func watchLeaks(t *testing.T) leaks {
	t.Helper()
	// The runtime opens its poller's files at the first poll and keeps them, so a pipe
	// has them opened before the count.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = r.Close(), w.Close()
	return leaks{files: openFiles(t), goroutines: runtime.NumGoroutine()}
}

func (l leaks) check(t *testing.T, f fake) {
	t.Helper()
	if f.ran() {
		for _, name := range []string{"pid", "child"} {
			if pid, err := strconv.Atoi(f.noted(t, name)); err != nil || !gone(pid) {
				t.Errorf("the fake setup-token's %s, %d, outlived Make (%v)", name, pid, err)
			}
		}
	}
	if got := openFiles(t); got != l.files {
		t.Errorf("Make left %d files open, want none", got-l.files)
	}
	if !settles(func() bool { return runtime.NumGoroutine() <= l.goroutines }) {
		t.Errorf("Make left %d goroutines running, want none", runtime.NumGoroutine()-l.goroutines)
	}
	if left, err := os.ReadDir(f.shims); err != nil || len(left) > 0 {
		t.Errorf("Make left %d in the temporary directory (%v), want its shim removed", len(left), err)
	}
}

func openFiles(t *testing.T) int {
	t.Helper()
	files, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// One whose parent went first takes a while to be reaped.
func gone(pid int) bool {
	return settles(func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

func settles(done func() bool) bool {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done() {
			return true
		}
	}
	return done()
}
