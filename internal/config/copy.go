package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/redact"
)

var (
	ErrSecretValue = errors.New("the config gives a value that may hold a secret, such as a token, which a copy of it never holds")
	ErrCopyDiffers = errors.New("the config, its values written anew, wouldn't load as it is, so no copy of it is made")
)

// A copy is kept off this Mac, so only the decoded values are written anew: no
// comment or layout reaches it.
func Copy(path string, data []byte, homeDir func() (string, error)) ([]byte, error) {
	cfg, err := Parse(path, data, homeDir)
	if err != nil {
		return nil, err
	}
	var values map[string]any
	if _, err := toml.Decode(string(data), &values); err != nil {
		return nil, unparsed(path, err)
	}
	if heldSecret(cfg, values) {
		return nil, ErrSecretValue
	}
	copied, err := encoded(values)
	if err != nil {
		return nil, ErrCopyDiffers
	}
	if again, err := Parse(path, copied, homeDir); err != nil || !reflect.DeepEqual(again, cfg) {
		return nil, ErrCopyDiffers
	}
	return copied, nil
}

func encoded(values map[string]any) ([]byte, error) {
	var text bytes.Buffer
	enc := toml.NewEncoder(&text)
	enc.Indent = ""
	if err := enc.Encode(values); err != nil {
		return nil, err
	}
	return text.Bytes(), nil
}

// Judged as TOML decodes them, so a token written with escapes or split across
// lines is still found.
func heldSecret(cfg *Config, values map[string]any) bool {
	return secretInUpstream(cfg.Upstream) || holdsToken(values)
}

// A fragment can carry a key too. A key in the host or path can't be told from
// any other name.
func secretInUpstream(upstream string) bool {
	return redact.HoldsSecret(upstream) || strings.Contains(upstream, "#")
}

func holdsToken(v any) bool {
	switch v := v.(type) {
	case string:
		return redact.HoldsToken(v)
	case map[string]any:
		for key, value := range v {
			if redact.HoldsToken(key) || holdsToken(value) {
				return true
			}
		}
	case []map[string]any:
		return slices.ContainsFunc(v, func(table map[string]any) bool { return holdsToken(table) })
	case []any:
		return slices.ContainsFunc(v, holdsToken)
	}
	return false
}

// Reads only ids and pools, so a config a newer switchboard wrote, with keys
// this one doesn't know, still reads.
func Members(data []byte) (Accounts, error) {
	var only struct {
		Accounts []struct {
			ID   string `toml:"id"`
			Pool string `toml:"pool"`
		} `toml:"account"`
	}
	if _, err := toml.Decode(string(data), &only); err != nil {
		return nil, fmt.Errorf("parse config: %s", redact.Text(err.Error()))
	}
	accounts := make(Accounts, len(only.Accounts))
	for i, a := range only.Accounts {
		accounts[i] = Account{ID: a.ID, Pool: a.Pool}
	}
	return accounts, nil
}

// Never replaces anything at path: the error matches fs.ErrExist.
func LayDown(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	staged, err := atomicfile.Stage(path, newFilePerm, func(w io.Writer) error {
		_, err := io.WriteString(w, idsMarked(data))
		return err
	})
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	defer func() { _ = os.Remove(staged) }()
	// A link, unlike a rename, fails if the name is taken.
	if err := os.Link(staged, path); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func idsMarked(data []byte) string {
	text := string(data)
	want, _, err := decode(text)
	if err != nil {
		return text
	}
	return newDocument(text).idsMarked(want).text()
}
