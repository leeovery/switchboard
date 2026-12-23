package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

const (
	// Version goes up so an older switchboard refuses a folder it can't use: 2 for
	// made account ids, which it has no token files for, and 3 for pools.
	Version      = 3
	poolsVersion = 3
	folderPrefix = "mac-"
	manifestFile = "export.json"
)

// A Manifest is export.json. IDs says its days name accounts by made ids. A folder
// that says it holds the accounts record or the config, and doesn't, hasn't synced
// whole.
type Manifest struct {
	Version    int       `json:"version"`
	Install    string    `json:"install"`
	ExportedAt time.Time `json:"exported_at"`
	IDs        bool      `json:"ids,omitzero"`
	Accounts   bool      `json:"accounts,omitzero"`
	Config     bool      `json:"config,omitzero"`
}

func (m Manifest) BeforePools() bool {
	return m.Version < poolsVersion
}

func Folder(dir, id string) string {
	return filepath.Join(dir, FolderName(id))
}

func FolderName(id string) string {
	return folderPrefix + id
}

func ReadManifest(folder string) (Manifest, error) {
	path := filepath.Join(folder, manifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("read %s: %w", path, err)
	}
	if !isID(m.Install) {
		return Manifest{}, fmt.Errorf("read %s: %q isn't an install's id", path, m.Install)
	}
	return m, nil
}

// removeOlder runs before anything else is written, so an export cut short, or a
// sync that carries days first, never leaves them beside an export.json an older
// switchboard would import. One that doesn't read is left, as all pass it over.
func removeOlder(folder string) error {
	if m, err := ReadManifest(folder); err != nil || m.Version >= Version {
		return nil
	}
	if err := os.Remove(filepath.Join(folder, manifestFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the export.json of an older version: %w", err)
	}
	return nil
}

func writeManifest(folder, id string, at time.Time, accounts, configured bool) error {
	data, err := json.Marshal(Manifest{Version: Version, Install: id, ExportedAt: at.UTC().Truncate(time.Second), IDs: true, Accounts: accounts, Config: configured})
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(folder, manifestFile), append(data, '\n'), 0o600)
}
