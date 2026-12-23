package export

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leeovery/switchboard/internal/filelock"
)

const lockFile = "import.lock"

var ErrImportRunning = errors.New("an import is running already")

// LockImport doesn't wait. The file is never removed, as the lock goes with the
// process however it ends.
func LockImport(stateDir string) (unlock func(), err error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("take the import's lock: %w", err)
	}
	unlock, held, err := filelock.TryTake(filepath.Join(stateDir, lockFile))
	switch {
	case err != nil:
		return nil, fmt.Errorf("take the import's lock: %w", err)
	case !held:
		return nil, ErrImportRunning
	}
	return unlock, nil
}
