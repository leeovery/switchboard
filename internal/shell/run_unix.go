//go:build unix

package shell

import (
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Run gives the program a session of its own, so an interactive shell finds no
// terminal to take and stop for. It kills the process group when the program
// exits or ctx ends, so nothing startup files started holds the output open.
func Run(ctx context.Context, path string, args, env []string) ([]byte, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = read.Close() }()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env, cmd.Stdout = env, write
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return killGroup(cmd.Process) }
	err = cmd.Start()
	_ = write.Close()
	if err != nil {
		return nil, err
	}
	out := make(chan []byte, 1)
	go func() {
		said, _ := io.ReadAll(read)
		out <- said
	}()
	// Stdout is a file, so Wait returns as the program exits, not once all that holds
	// its output open has.
	err = cmd.Wait()
	_ = killGroup(cmd.Process)
	select {
	case said := <-out:
		return said, err
	case <-time.After(runWaitDelay):
		_ = read.Close()
		return <-out, err
	}
}

// Something that left the group can still hold the output open.
const runWaitDelay = time.Second

func killGroup(p *os.Process) error {
	return syscall.Kill(-p.Pid, syscall.SIGKILL)
}
