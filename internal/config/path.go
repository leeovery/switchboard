package config

import (
	"fmt"
	"path/filepath"
)

func Path(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	if path := getenv("SWITCHBOARD_CONFIG"); path != "" {
		return path, nil
	}
	dir, err := baseDir(getenv, homeDir, "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", fmt.Errorf("locate config: %w", err)
	}
	return filepath.Join(dir, "switchboard", "config.toml"), nil
}

func Dir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	dir, err := baseDir(getenv, homeDir, "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", fmt.Errorf("locate the config directory: %w", err)
	}
	return filepath.Join(dir, "switchboard"), nil
}

func ThemesDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	if dir := getenv("SWITCHBOARD_THEMES_DIR"); dir != "" {
		return dir, nil
	}
	dir, err := baseDir(getenv, homeDir, "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", fmt.Errorf("locate the themes directory: %w", err)
	}
	return filepath.Join(dir, "switchboard", "themes"), nil
}

func StateDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	dir, err := baseDir(getenv, homeDir, "XDG_STATE_HOME", filepath.Join(".local", "state"))
	if err != nil {
		return "", fmt.Errorf("locate state directory: %w", err)
	}
	return filepath.Join(dir, "switchboard"), nil
}

func DataDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	return dataDir(getenv, homeDir, "", "switchboard's data directory")
}

func BinDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	return dataDir(getenv, homeDir, "bin", "switchboard's bin directory")
}

func ShellDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	return dataDir(getenv, homeDir, "shell", "switchboard's shell directory")
}

// Never the bin directory: that's on PATH, where the copy would stand in for
// the installed switchboard.
func RouterDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	return dataDir(getenv, homeDir, "router", "the router's directory")
}

func AppPath(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	return dataDir(getenv, homeDir, "Switchboard.app", "the notifications' app")
}

func dataDir(getenv func(string) string, homeDir func() (string, error), name, what string) (string, error) {
	dir, err := baseDir(getenv, homeDir, "XDG_DATA_HOME", filepath.Join(".local", "share"))
	if err != nil {
		return "", fmt.Errorf("locate %s: %w", what, err)
	}
	return filepath.Join(dir, "switchboard", name), nil
}

// The XDG spec says to ignore a relative value, which would make the location
// depend on the working directory.
func baseDir(getenv func(string) string, homeDir func() (string, error), variable, fallback string) (string, error) {
	if dir := getenv(variable); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback), nil
}
