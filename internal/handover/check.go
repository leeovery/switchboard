package handover

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
)

// A program run with --check exits 0 if it could start from what it would
// start from, or Refused, printing why. One version asks and the next answers,
// so this can change only in ways the next can still read.
const CheckFlag = "check"

// EX_CONFIG in sysexits.h. A program that doesn't know the flag exits 1.
const Refused = 78

// What a program leaves running can hold its output open after it exits or is
// killed.
const runWaitDelay = 500 * time.Millisecond

// A Runner's error for a nonzero exit must have an ExitCode method, as
// *exec.ExitError does.
type Runner func(ctx context.Context, path string, argv, env []string) ([]byte, error)

func Run(ctx context.Context, path string, argv, env []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path)
	cmd.Args, cmd.Env, cmd.WaitDelay = argv, env, runWaitDelay
	return cmd.Output()
}

type exitError interface {
	error
	ExitCode() int
}

// Ask takes Variable out of env, as the asked program takes up no listener. It
// fails if the program can't answer; refusal is "" if it could start.
func Ask(ctx context.Context, run Runner, path string, argv, env []string) (refusal string, err error) {
	out, err := run(ctx, path, append(slices.Clone(argv), "--"+CheckFlag), without(env))
	if exit, ok := errors.AsType[exitError](err); ok && exit.ExitCode() == Refused {
		return reason(out), nil
	}
	return "", err
}

func reason(out []byte) string {
	why := redact.Text(strings.TrimSpace(string(out)))
	if prose.Clean(why) == "" {
		return "it gave no reason"
	}
	return why
}
