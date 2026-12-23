package claude

import (
	"regexp"
	"slices"
)

// claude setup-token as of Claude Code 2.1.327: no options. It opens a sign-in
// address whose page returns to a localhost callback, shows the token once and
// saves it nowhere.
const (
	SetupTokenCommand = "setup-token"
	// Run with the sign-in address as its one argument, without a shell.
	BrowserEnv = "BROWSER"
	// Claude Code 2.1.326 dropped the " successfully!" that ended the line, so it's
	// matched without it.
	SetupTokenMade = "Long-lived authentication token created"
	// Begins the line shown next below the token, past a blank one.
	SetupTokenBelow = "Store this token securely."
	// Shown below a retryable error, where it waits.
	SetupTokenRetry = "Press Enter to retry"
)

var (
	// Never the refresh token Claude Code's own scanner also matches.
	setupToken     = regexp.MustCompile(`^sk-ant-oat\d{2}-[A-Za-z0-9_-]{20,}$`)
	setupTokenPart = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// A token's start matches too, as its length isn't fixed.
func IsSetupToken(text string) bool {
	return setupToken.MatchString(text)
}

// For the rest of a token broken across two rows.
func IsSetupTokenPart(text string) bool {
	return setupTokenPart.MatchString(text)
}

// The base URL would send its API calls elsewhere; a token or key only adds a
// warning to what it draws.
func SetupTokenUnset() []string {
	return slices.Concat([]string{BaseURLEnv, TokenEnv}, keyEnvs)
}
