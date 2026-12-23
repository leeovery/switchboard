package claude

import "time"

// A large machine can take seconds to start a program.
const standInTimeout = time.Minute

func InstalledVersionOfStandIn(getenv func(key string) string, homeDir, executable func() (string, error)) func() string {
	return installedVersion(getenv, homeDir, executable, standInTimeout)
}
