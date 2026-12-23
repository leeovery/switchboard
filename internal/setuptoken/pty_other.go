//go:build !darwin

package setuptoken

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

func openTerminal(uint16, uint16) (*os.File, *os.File, error) {
	return nil, nil, fmt.Errorf("can't open a pseudo-terminal on %s", runtime.GOOS)
}

func start(context.Context, string, []string, []string, *os.File) (*exec.Cmd, error) {
	return nil, fmt.Errorf("can't start a program on a pseudo-terminal on %s", runtime.GOOS)
}

func killGroup(int) error {
	return os.ErrProcessDone
}
