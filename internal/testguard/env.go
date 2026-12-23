package testguard

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Variables no test may see: they can hold real tokens, lead to the real tmux
// or zmx session, or carry a request through a loopback proxy to the network.
// scripts/test-isolated unsets the same.
var (
	clearedPrefixes = []string{"SWITCHBOARD_", "CLAUDE_", "ANTHROPIC_", "TMUX", "ZMX_"}
	// Proxies' lower-case names are honoured too.
	clearedSuffix = "_PROXY"
)

func isolateEnv(home, stubs string) error {
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if !cleared(name) {
			continue
		}
		if err := os.Unsetenv(name); err != nil {
			return fmt.Errorf("clear %s: %w", name, err)
		}
	}
	for name, value := range map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME":  filepath.Join(home, ".cache"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"PATH":            stubs,
	} {
		if err := os.Setenv(name, value); err != nil {
			return fmt.Errorf("set %s: %w", name, err)
		}
	}
	return nil
}

func cleared(name string) bool {
	hasPrefix := func(prefix string) bool { return strings.HasPrefix(name, prefix) }
	return slices.ContainsFunc(clearedPrefixes, hasPrefix) || strings.HasSuffix(strings.ToUpper(name), clearedSuffix)
}
