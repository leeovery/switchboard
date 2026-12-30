package theme

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/filelock"
)

const prefsName = "prefs.json"

type Prefs struct {
	Choice
	// "", or a name that isn't a tab, opens the Overview.
	Tab string `json:"tab,omitempty"`
	// Nil is those shown at first, [] none. A list of only unknown names opens on those at first.
	Sections []string `json:"sections,omitzero"`
	// "" is the config's [usage] by.
	By string `json:"by,omitempty"`
	// "" is this week, unless Accounts.Period holds an older build's.
	Period   string        `json:"period,omitempty"`
	Accounts AccountsPrefs `json:"accounts,omitzero"`
	Sessions SessionsPrefs `json:"sessions,omitzero"`
	Runway   RunwayPrefs   `json:"runway,omitzero"`
	// Not "graphs": earlier builds keep a string there, and would read an object as a corrupt file.
	GraphsTab GraphsPrefs `json:"graphs_tab,omitzero"`
	Log       LogPrefs    `json:"log,omitzero"`
}

// GraphsPrefs' Sections are nil for those shown at first, and [] for none.
type GraphsPrefs struct {
	Sections []string `json:"sections,omitzero"`
}

// LogPrefs' Columns are nil for those shown at first, and [] for none but at, which always shows.
type LogPrefs struct {
	Columns []string `json:"columns,omitzero"`
}

// Period is where older builds kept it: read only where Prefs.Period is "", and dropped at the next
// write of the period.
type AccountsPrefs struct {
	View   string `json:"view,omitempty"`
	Split  string `json:"split,omitempty"`
	Period string `json:"period,omitempty"`
}

type SessionsPrefs struct {
	View string `json:"view,omitempty"`
}

type RunwayPrefs struct {
	Collapsed bool `json:"collapsed,omitempty"`
}

// PrefsFile is in the state directory, not the config directory, which is often a link into the
// user's dotfiles.
type PrefsFile struct {
	path string
	now  func() time.Time
}

func NewPrefsFile(stateDir string, now func() time.Time) PrefsFile {
	return PrefsFile{path: filepath.Join(stateDir, prefsName), now: now}
}

var prefsKeys = func() []string {
	var keys []string
	for _, field := range reflect.VisibleFields(reflect.TypeFor[Prefs]()) {
		if key, _, _ := strings.Cut(field.Tag.Get("json"), ","); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}()

var retiredKeys = []string{"graphs", "history", "models"}

var retiredSections = []string{"graphs"}

// Read gives the defaults for a missing or unreadable file, and sets a corrupt one aside as
// prefs.json.corrupt-<unix time>.
func (f PrefsFile) Read() Prefs {
	p, _ := f.read()
	return p
}

// Load is Read, but fails where the file is there and can't be read, so nobody knows what it
// keeps. A corrupt one, set aside, keeps nothing.
func (f PrefsFile) Load() (Prefs, error) {
	p, _, err := f.load()
	return p, err
}

func (f PrefsFile) read() (Prefs, map[string]json.RawMessage) {
	p, others, err := f.load()
	if err != nil {
		logger.Warn("can't read the preferences file; the defaults stand", "path", f.path, "error", err)
	}
	return p, others
}

func (f PrefsFile) load() (Prefs, map[string]json.RawMessage, error) {
	data, err := os.ReadFile(f.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Prefs{}, nil, nil
	case err != nil:
		return Prefs{}, nil, fmt.Errorf("read the preferences: %w", err)
	}
	p, others, err := prefsOf(data)
	if err != nil {
		f.setAside(err)
		return Prefs{}, nil, nil
	}
	return p, others, nil
}

func PrefsOf(data []byte) (Prefs, error) {
	p, _, err := prefsOf(data)
	return p, err
}

func prefsOf(data []byte) (Prefs, map[string]json.RawMessage, error) {
	var p Prefs
	var others map[string]json.RawMessage
	err := json.Unmarshal(data, &p)
	if err == nil {
		err = json.Unmarshal(data, &others)
	}
	if err != nil {
		return Prefs{}, nil, err
	}
	p.Accounts.Split = cmp.Or(p.Accounts.Split, historySplit(others["history"]))
	for _, key := range slices.Concat(prefsKeys, retiredKeys) {
		delete(others, key)
	}
	p.Sections = withoutRetired(p.Sections)
	return p, others, nil
}

func historySplit(history json.RawMessage) string {
	var kept struct {
		Tokens struct {
			Split string `json:"split"`
		} `json:"tokens"`
	}
	if json.Unmarshal(history, &kept) != nil {
		return ""
	}
	return kept.Tokens.Split
}

// Nil, not empty, when only retired names were listed, so the Overview opens on those at first.
func withoutRetired(sections []string) []string {
	kept := slices.DeleteFunc(sections, func(name string) bool { return slices.Contains(retiredSections, name) })
	if len(kept) == 0 && len(sections) > 0 {
		return nil
	}
	return kept
}

func (f PrefsFile) setAside(corruption error) {
	aside, err := f.moveAside()
	if aside == "" {
		logger.Warn("preferences file corrupt, and can't be set aside; the defaults stand", "path", f.path, "error", corruption, "rename_error", err)
		return
	}
	logger.Warn("preferences file corrupt; set aside, the defaults stand", "path", f.path, "aside", aside, "error", corruption)
	if err != nil {
		logger.Warn("can't remove the older preferences files set aside", "path", f.path, "error", err)
	}
}

// A link is kept, and the file it leads to set aside.
func (f PrefsFile) moveAside() (string, error) {
	file, err := atomicfile.Target(f.path)
	if err != nil {
		return "", err
	}
	return atomicfile.SetAside(file, f.now())
}

// Update reads afresh under the state directory's lock, so what another dashboard kept since
// stands, as do the keys of a newer build.
func (f PrefsFile) Update(change func(*Prefs)) error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("keep the preferences: %w", err)
	}
	defer filelock.TakeDir(dir)()
	p, others := f.read()
	change(&p)
	data, err := encode(p, others)
	if err != nil {
		return fmt.Errorf("encode the preferences: %w", err)
	}
	target, err := atomicfile.Target(f.path)
	if err != nil {
		return fmt.Errorf("keep the preferences: %w", err)
	}
	if err := atomicfile.Write(target, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("keep the preferences: %w", err)
	}
	return nil
}

func encode(p Prefs, others map[string]json.RawMessage) ([]byte, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &others); err != nil {
		return nil, err
	}
	return json.MarshalIndent(others, "", "  ")
}
