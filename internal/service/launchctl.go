package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/childenv"
)

const (
	launchctlTimeout = 10 * time.Second
	bootoutTimeout   = exitTimeout + launchctlTimeout
)

// launchctl print exits with this for a service launchd hasn't loaded, as seen on
// macOS itself.
const unknownService = 113

// A Runner fails with an error that has an ExitCode method, as *exec.ExitError
// does, when the program exits with a status other than 0.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Launchctl gives it a minimal environment, as this one can hold a token. Its own
// process group keeps an interrupt typed at the terminal from killing it mid-swap.
func Launchctl(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "launchctl", args...)
	cmd.Env = childenv.Minimal(os.Getenv)
	cmd.SysProcAttr = groupOfItsOwn()
	return cmd.CombinedOutput()
}

type exitError interface {
	error
	ExitCode() int
}

func (s *Service) launchctl(ctx context.Context, args ...string) error {
	return s.launchctlWithin(ctx, launchctlTimeout, args...)
}

func (s *Service) launchctlWithin(ctx context.Context, limit time.Duration, args ...string) error {
	_, err := s.launchctlOutput(ctx, limit, args...)
	return err
}

func (s *Service) launchctlOutput(ctx context.Context, limit time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := s.cfg.Launchctl(ctx, args...)
	command := strings.Join(args, " ")
	logger.Debug("ran launchctl", "args", command, "error", err)
	if err == nil {
		return out, nil
	}
	if said := strings.TrimSpace(string(out)); said != "" {
		return out, fmt.Errorf("launchctl %s: %s (%w)", command, said, err)
	}
	return out, fmt.Errorf("launchctl %s: %w", command, err)
}

type job struct {
	// pid is 0 if no router runs or it can't be read. unread is print giving neither
	// state nor pid, so whether one runs is unknown.
	loaded, running, unread bool
	pid                     int
	// program is as launchd read the plist when it loaded it, the only time it does:
	// nil if print doesn't say it in a way job reads.
	program []string
}

// launchctl print gives a job's own lines one tab in, the pid only while it runs.
var (
	jobPID     = regexp.MustCompile(`(?m)^\tpid = (\d+)$`)
	jobState   = regexp.MustCompile(`(?m)^\tstate = `)
	jobRunning = regexp.MustCompile(`(?m)^\tstate = running$`)
)

// It lists the arguments two tabs in, one a line, the program's path first.
var (
	jobProgram   = regexp.MustCompile(`(?m)^\tprogram = (.+)$`)
	jobArguments = regexp.MustCompile(`(?ms)^\targuments = \{\n(.*?)^\t\}$`)
)

func (s *Service) job(ctx context.Context) (job, error) {
	out, err := s.launchctlOutput(ctx, launchctlTimeout, "print", s.target())
	if exit, ok := errors.AsType[exitError](err); ok && exit.ExitCode() == unknownService {
		return job{}, nil
	}
	if err != nil {
		return job{}, err
	}
	j := job{loaded: true, running: jobRunning.Match(out)}
	if m := jobPID.FindSubmatch(out); m != nil {
		j.pid, _ = strconv.Atoi(string(m[1]))
	}
	j.running = j.running || j.pid != 0
	j.unread = j.pid == 0 && !jobState.Match(out)
	j.program = programOf(out)
	return j, nil
}

func programOf(out []byte) []string {
	program, listed := jobProgram.FindSubmatch(out), jobArguments.FindSubmatch(out)
	if program == nil || listed == nil {
		return nil
	}
	var args []string
	for line := range strings.Lines(string(listed[1])) {
		arg, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "\t\t")
		if !ok {
			return nil
		}
		args = append(args, arg)
	}
	if len(args) == 0 {
		return nil
	}
	return append([]string{string(program[1])}, args[1:]...)
}

func (s *Service) loaded(ctx context.Context) (bool, error) {
	j, err := s.job(ctx)
	return j.loaded, err
}
