package export

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	idFile  = "install-id"
	idBytes = 8
)

// InstallID makes the id once and never replaces it, so two exports at once end up
// with one. A damaged file fails, as a new id would give this Mac a new folder.
func InstallID(stateDir string) (string, error) {
	path := filepath.Join(stateDir, idFile)
	id, err := readID(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}
	if err := makeID(stateDir, path); err != nil {
		return "", fmt.Errorf("make the install's id: %w", err)
	}
	return readID(path)
}

// ReadInstallID fails with fs.ErrNotExist rather than make an id.
func ReadInstallID(stateDir string) (string, error) {
	return readID(filepath.Join(stateDir, idFile))
}

func readID(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id, ended := strings.CutSuffix(string(data), "\n")
	if !ended || !isID(id) {
		return "", fmt.Errorf("%s doesn't hold an install id, 16 lowercase hex characters: removing it gives this Mac a new id, and a folder of its own, though then this Mac's exports from before switchboard made account ids are refused an import, as another Mac's", path)
	}
	return id, nil
}

func isID(s string) bool {
	return len(s) == 2*idBytes && strings.Trim(s, "0123456789abcdef") == ""
}

// A link, not a rename, so an id another process put there first stays.
func makeID(dir, path string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+idFile+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	var b [idBytes]byte
	// crypto/rand's Read never fails: it crashes the program instead.
	_, _ = rand.Read(b[:])
	_, err = tmp.WriteString(hex.EncodeToString(b[:]) + "\n")
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
