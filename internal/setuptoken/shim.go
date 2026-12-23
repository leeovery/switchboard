package setuptoken

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	shimScript  = "browser"
	shimAddress = "address"
)

// shim is the browser setup-token is given: a script that writes the sign-in
// address to a file. It renames it into place, so it's never read half written,
// and it never waits on Make, as it would writing to a pipe.
type shim struct {
	dir string
}

func newShim() (shim, error) {
	dir, err := os.MkdirTemp("", "switchboard-setup-token-")
	if err != nil {
		return shim{}, err
	}
	s := shim{dir: dir}
	script := fmt.Sprintf("#!/bin/sh\ncd %s || exit 1\nprintf '%%s\\n' \"$1\" > %s.$$ && /bin/mv -f %s.$$ %s\n",
		shellQuote(dir), shimAddress, shimAddress, shimAddress)
	if err := os.WriteFile(s.browser(), []byte(script), 0o700); err != nil {
		s.remove()
		return shim{}, err
	}
	return s, nil
}

func (s shim) browser() string {
	return filepath.Join(s.dir, shimScript)
}

func (s shim) address() (string, bool) {
	data, err := os.ReadFile(filepath.Join(s.dir, shimAddress))
	address := strings.TrimSpace(string(data))
	return address, err == nil && address != ""
}

func (s shim) remove() {
	if err := os.RemoveAll(s.dir); err != nil {
		logger.Warn("couldn't remove setup-token's browser", "dir", s.dir, "error", err)
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
