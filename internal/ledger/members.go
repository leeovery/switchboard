package ledger

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

// A corrupt or hostile pointer mustn't read a file whole into memory: a real member is at most a
// few hundred kilobytes.
const memberMax = 64 << 20

// CRC is the CRC-32 (IEEE) of the member's compressed bytes, checked before any is inflated.
type Member struct {
	Offset, Length int64
	CRC            uint32
}

// The JSON form of Member. Zeros are left out.
type storedMember struct {
	Offset int64  `json:"offset,omitzero"`
	Length int64  `json:"length,omitzero"`
	CRC    uint32 `json:"crc,omitzero"`
}

func (m Member) stored() storedMember {
	return storedMember(m)
}

func (m storedMember) member() Member {
	return Member(m)
}

var errMemberDamaged = errors.New("not the member written there")

func memberOf(content []byte) []byte {
	var member bytes.Buffer
	w := gzip.NewWriter(&member)
	// A bytes.Buffer's writes never fail, so neither can the member's.
	_, _ = w.Write(content)
	_ = w.Close()
	return member.Bytes()
}

// The same members always make the same file, byte for byte.
func membersOf(members [][]byte) ([]byte, []Member) {
	var file bytes.Buffer
	at := make([]Member, len(members))
	for i, m := range members {
		at[i] = Member{Offset: int64(file.Len()), Length: int64(len(m)), CRC: crc32.ChecksumIEEE(m)}
		file.Write(m)
	}
	return file.Bytes(), at
}

// An empty file removes any there, which membersHeld expects of a size of 0.
func writeMembers(path string, file []byte) error {
	if len(file) == 0 {
		return removed(path)
	}
	return atomicfile.Write(path, file, 0o600)
}

func membersHeld(path string, size int64) bool {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return size == 0
	}
	return err == nil && info.Size() == size
}

func memberIn(path string, m Member) ([]byte, error) {
	data, err := memberBytes(path, m)
	if err != nil {
		return nil, err
	}
	content, err := inflatedMember(data)
	if err != nil {
		return nil, fmt.Errorf("%d bytes at %d of %s: %w: %w", m.Length, m.Offset, path, errMemberDamaged, err)
	}
	return content, nil
}

// The bytes are still compressed. If the file is gone, it fails with fs.ErrNotExist; if it doesn't
// hold the member, errMemberDamaged.
func memberBytes(path string, m Member) ([]byte, error) {
	if m.Offset < 0 || m.Length <= 0 || m.Length > memberMax {
		return nil, fmt.Errorf("%d bytes at %d of %s: %w", m.Length, m.Offset, path, errMemberDamaged)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if m.Length > info.Size()-m.Offset {
		return nil, fmt.Errorf("%d bytes at %d of %s, of %d: %w", m.Length, m.Offset, path, info.Size(), errMemberDamaged)
	}
	data := make([]byte, m.Length)
	if _, err := file.ReadAt(data, m.Offset); err != nil {
		return nil, fmt.Errorf("%d bytes at %d of %s: %w: %w", m.Length, m.Offset, path, errMemberDamaged, err)
	}
	if crc32.ChecksumIEEE(data) != m.CRC {
		return nil, fmt.Errorf("%d bytes at %d of %s, by their CRC: %w", m.Length, m.Offset, path, errMemberDamaged)
	}
	return data, nil
}

var errMemberTooLarge = fmt.Errorf("inflates past %d bytes", memberMax)

// data must be one member and nothing after it.
func inflatedMember(data []byte) ([]byte, error) {
	r := bytes.NewReader(data)
	member, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	member.Multistream(false)
	content, err := io.ReadAll(io.LimitReader(member, memberMax+1))
	switch {
	case err != nil:
		return nil, err
	case len(content) > memberMax:
		return nil, errMemberTooLarge
	case r.Len() > 0:
		return nil, fmt.Errorf("%d bytes past its end", r.Len())
	}
	return content, nil
}
