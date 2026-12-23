package claude

import "time"

const Command = "claude"

// Claude Code makes a session's linked worktree at
// <repo>/.claude/worktrees/<name>.
const WorktreesDir = ".claude/worktrees"

const (
	BaseURLEnv = "ANTHROPIC_BASE_URL"
	// An OAuth token, such as a setup token, used in place of Claude Code's login.
	TokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"
	// One "Name: Value" line each.
	CustomHeadersEnv = "ANTHROPIC_CUSTOM_HEADERS"
	// 1 has Claude Code send a base URL the headers telling of each request, such as
	// its prompt; 0 sends them nowhere.
	HintHeadersEnv = "CLAUDE_CODE_GATEWAY_HINT_HEADERS"
)

// A setup token's expires_in is 31536000 seconds. It's never refreshed.
const SetupTokenLifetime = 365 * 24 * time.Hour

var keyEnvs = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}

func KeyEnv(getenv func(key string) string) string {
	for _, name := range keyEnvs {
		if getenv(name) != "" {
			return name
		}
	}
	return ""
}
