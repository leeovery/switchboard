package launch

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// tmux answers in milliseconds. A stuck one mustn't hold up Claude Code's
// start.
const tmuxPatience = time.Second

// TmuxSession needs TMUX in this process's environment, which is how tmux finds
// its server.
func TmuxSession() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tmuxPatience)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p", "#S").Output()
	if err != nil {
		return "", fmt.Errorf("ask tmux its session's name: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
