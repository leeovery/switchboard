package swipe

import (
	"context"
	"errors"
	"os"
	"os/exec"

	"github.com/leeovery/switchboard/internal/childenv"
)

// By path, so no other program named defaults reads the setting.
const defaultsPath = "/usr/bin/defaults"

// Defaults reads the Mac's scroll setting, one for trackpad and mouse alike.
func Defaults(ctx context.Context) ([]byte, error) {
	return readSetting(ctx, defaultsPath)
}

// A program that exited cleanly has answered, even if one it left running held
// its output open.
func readSetting(ctx context.Context, path string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, "read", "-g", "com.apple.swipescrolldirection")
	cmd.Env = childenv.Minimal(os.Getenv)
	cmd.WaitDelay = waitDelay
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		return out, nil
	}
	return out, err
}
