package ledger

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const partsPrefix, partsSuffix = "parts-", ".gz"

func partsFile(dir, date string) string {
	return filepath.Join(dir, partsPrefix+date+partsSuffix)
}

// The date of any file built from a day's lines: digest, parts, head or rows.
func builtName(name string) (string, bool) {
	built := []struct{ prefix, suffix string }{{digestPrefix, digestSuffix}, {partsPrefix, partsSuffix}, {logdayPrefix, logdaySuffix}, {rowsPrefix, rowsSuffix}}
	for _, b := range built {
		if date, ok := datedName(name, b.prefix, b.suffix); ok {
			return date, true
		}
	}
	return "", false
}

// part and times are whole gzip members, times nil if there are none.
type builtPart struct {
	on          string
	part, times []byte
}

// on is "" if it was folded onto no state. An empty part gives none at all.
func builtPartOf(on string, part, times json.RawMessage) (builtPart, error) {
	if len(part) == 0 {
		return builtPart{}, nil
	}
	built := builtPart{on: on}
	var err error
	if built.part, err = compactMember(part); err != nil {
		return builtPart{}, fmt.Errorf("the part: %w", err)
	}
	if len(times) > 0 {
		if built.times, err = compactMember(times); err != nil {
			return builtPart{}, fmt.Errorf("the part's times: %w", err)
		}
	}
	return built, nil
}

func compactMember(data json.RawMessage) ([]byte, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return nil, err
	}
	return memberOf(compact.Bytes()), nil
}

// apart is 0 for the session's own state, i for the ith of its Apart, from 1.
type stateKey struct {
	id    string
	apart int
}

func (k stateKey) compare(o stateKey) int {
	return cmp.Or(strings.Compare(k.id, o.id), cmp.Compare(k.apart, o.apart))
}

// The same parts always make the same file, byte for byte.
func partsFileOf(parts map[stateKey]builtPart) ([]byte, map[stateKey]PartRef) {
	keys := slices.SortedFunc(maps.Keys(parts), stateKey.compare)
	var members [][]byte
	for _, k := range keys {
		members = append(members, parts[k].part)
		if parts[k].times != nil {
			members = append(members, parts[k].times)
		}
	}
	file, at := membersOf(members)
	refs := make(map[stateKey]PartRef, len(parts))
	for _, k := range keys {
		ref := PartRef{On: parts[k].on, Member: at[0]}
		at = at[1:]
		if parts[k].times != nil {
			times := at[0]
			ref.Times, at = &times, at[1:]
		}
		refs[k] = ref
	}
	return file, refs
}

func (d days) writeParts(date string, file []byte) error {
	return writeMembers(partsFile(d.files.Dir, date), file)
}

func (d days) partsHeld(date string, size int64) bool {
	return membersHeld(partsFile(d.files.Dir, date), size)
}

func (d days) readMember(date string, m Member) (json.RawMessage, error) {
	data, err := memberIn(partsFile(d.files.Dir, date), m)
	if err != nil {
		return nil, fmt.Errorf("a part of %s: %w", date, err)
	}
	return data, nil
}

// The members' bytes are copied, not inflated.
func (d days) keptPart(date string, ref PartRef) (builtPart, error) {
	path := partsFile(d.files.Dir, date)
	kept := builtPart{on: ref.On}
	var err error
	if kept.part, err = memberBytes(path, ref.Member); err == nil && ref.Times != nil {
		kept.times, err = memberBytes(path, *ref.Times)
	}
	if err != nil {
		return builtPart{}, fmt.Errorf("a part of %s: %w", date, err)
	}
	return kept, nil
}

// A file already gone is no failure.
func removed(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
