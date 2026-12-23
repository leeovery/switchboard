//go:build darwin

package setuptoken

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func openTerminal(columns, rows uint16) (master, tty *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	tty, err = openItsTerminal(master, unlock)
	if err == nil {
		// Darwin sizes a pseudo-terminal by its terminal alone: its master refuses.
		err = unix.IoctlSetWinsize(int(tty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: columns, Row: rows})
	}
	if err != nil {
		_ = master.Close()
		if tty != nil {
			_ = tty.Close()
		}
		return nil, nil, err
	}
	return master, tty, nil
}

func openItsTerminal(master *os.File, unlock func(master *os.File) error) (*os.File, error) {
	name, minor, err := terminalName(master)
	if err != nil {
		return nil, err
	}
	if err := request(master, unix.TIOCPTYGRANT); err != nil {
		return nil, err
	}
	// Granting leaves the terminal writable by group tty, which write(1) runs as, so
	// anyone could draw a token on it. It's made its owner's alone while still locked,
	// so nothing can have opened it first.
	if err := os.Chmod(name, 0o600); err != nil {
		return nil, err
	}
	if err := unlock(master); err != nil {
		return nil, err
	}
	tty, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	if its, err := deviceMinor(tty); err != nil || its != minor {
		_ = tty.Close()
		return nil, errors.Join(fmt.Errorf("%s isn't the pseudo-terminal opened", name), err)
	}
	return tty, nil
}

// ptsname's request needs a direct system call, so the name is made from the minor
// number, which darwin names it by.
func terminalName(master *os.File) (string, uint32, error) {
	minor, err := deviceMinor(master)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("/dev/ttys%03d", minor), minor, nil
}

func unlock(master *os.File) error {
	return request(master, unix.TIOCPTYUNLK)
}

func request(master *os.File, req uint) error {
	conn, err := master.SyscallConn()
	if err != nil {
		return err
	}
	var reqErr error
	err = conn.Control(func(fd uintptr) { reqErr = unix.IoctlSetInt(int(fd), req, 0) })
	return errors.Join(err, reqErr)
}

func deviceMinor(f *os.File) (uint32, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode()&os.ModeCharDevice == 0 {
		return 0, fmt.Errorf("%s isn't a terminal", f.Name())
	}
	return unix.Minor(uint64(stat.Rdev)), nil
}

func start(ctx context.Context, path string, argv, env []string, tty *os.File) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, path)
	cmd.Args = argv
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func killGroup(leader int) error {
	err := syscall.Kill(-leader, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
