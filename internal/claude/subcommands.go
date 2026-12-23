package claude

import "slices"

// They hold no conversation for the router to route.
var localSubcommands = []string{
	SetupTokenCommand, "update", "upgrade", "install", "doctor", "mcp", "plugin", "plugins",
	"auth", "import", "project", "auto-mode", "gateway",
}

var localFlags = []string{"--version", "-v", "--help", "-h"}

// Only the first argument counts: in -p doctor, doctor is a prompt.
func IsLocal(args []string) bool {
	return len(args) > 0 && (slices.Contains(localSubcommands, args[0]) || slices.Contains(localFlags, args[0]))
}
