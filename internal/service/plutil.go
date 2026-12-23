package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/leeovery/switchboard/internal/childenv"
)

// By its path, so no other plutil on PATH reads a plist.
const plutilPath = "/usr/bin/plutil"

// Plutil's error holds both outputs, as which one plutil writes a failure to may
// vary with what it's asked.
func Plutil(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, plutilPath, args...)
	cmd.Env = childenv.Minimal(os.Getenv)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		if said := strings.Join(strings.Fields(stderr.String()+" "+out.String()), " "); said != "" {
			return out.Bytes(), fmt.Errorf("%s (%w)", said, err)
		}
	}
	return out.Bytes(), err
}
