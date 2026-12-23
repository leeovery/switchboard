package export

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/leeovery/switchboard/internal/config"
)

const configName = "config.toml"

func ConfigFile(folder string) string {
	return filepath.Join(folder, configName)
}

// config keeps an earlier copy if the config can't be read or doesn't load, as a
// restore wants the last one that loaded. If config.Copy refuses it, as holding a
// secret, the copy goes: an older one would read as current.
func (x *exporting) config(path string, homeDir func() (string, error), folder string) error {
	dst := ConfigFile(folder)
	if path == "" {
		return x.keptConfig(dst)
	}
	data, modified, err := copyOfConfig(path, homeDir)
	switch {
	case err == nil:
		if err := x.writeConfig(dst, data, modified); err != nil {
			return fmt.Errorf("export the config: %w", err)
		}
		x.configured = true
	case errors.Is(err, config.ErrSecretValue) || errors.Is(err, config.ErrCopyDiffers):
		x.uncopied = err
		if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove the copy of the config an export before made: %w", err)
		}
	default:
		if err := x.keptConfig(dst); err != nil {
			return err
		}
		if x.configured || !errors.Is(err, fs.ErrNotExist) {
			x.uncopied = err
		}
	}
	return nil
}

func (x *exporting) keptConfig(dst string) error {
	_, err := os.Lstat(dst)
	switch {
	case err == nil:
		x.configured = true
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("look for the copy of the config an export before made: %w", err)
	}
	return nil
}

func copyOfConfig(path string, homeDir func() (string, error)) ([]byte, time.Time, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read config: %w", err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read config: %w", err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read config: %w", err)
	}
	copied, err := config.Copy(path, data, homeDir)
	return copied, info.ModTime(), err
}

func (x *exporting) writeConfig(dst string, data []byte, modified time.Time) error {
	if was, err := os.Stat(dst); err == nil && was.Size() == int64(len(data)) && keptAs(modified, was.ModTime()) {
		return nil
	}
	return writeFile(dst, modified, x.mkdir, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
