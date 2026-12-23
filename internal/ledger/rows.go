package ledger

import (
	"encoding/json"
	"fmt"
	"path/filepath"
)

const rowsPrefix, rowsSuffix = "rows-", ".gz"

func rowsFile(dir, date string) string {
	return filepath.Join(dir, rowsPrefix+date+rowsSuffix)
}

// Size is the rows file's, in bytes, 0 if there's none. Count is all the chunks' rows, so it can be
// checked with the chunks unread.
type DayRows struct {
	Size   int64
	Count  int
	Chunks []RowsChunk
}

// Only a reader checks it: the writer holds a head without its chunks.
func (r DayRows) counted() bool {
	n := 0
	for _, c := range r.Chunks {
		n += c.Count
	}
	return n == r.Count
}

// Meta is nil if the builder gave none.
type RowsChunk struct {
	Member
	Count int
	Meta  json.RawMessage
}

type storedChunk struct {
	storedMember
	Count int             `json:"count,omitzero"`
	Meta  json.RawMessage `json:"meta,omitempty"`
}

func (c RowsChunk) stored() storedChunk {
	return storedChunk{storedMember: c.Member.stored(), Count: c.Count, Meta: c.Meta}
}

func (s storedChunk) chunk() RowsChunk {
	return RowsChunk{Member: s.member(), Count: s.Count, Meta: s.Meta}
}

// The same chunks always make the same file, byte for byte.
func rowsFileOf(chunks []BuiltChunk) ([]byte, DayRows) {
	members := make([][]byte, len(chunks))
	for i, c := range chunks {
		members[i] = memberOf(c.Rows)
	}
	file, at := membersOf(members)
	rows := DayRows{Size: int64(len(file)), Count: rowsIn(chunks)}
	for i, c := range chunks {
		rows.Chunks = append(rows.Chunks, RowsChunk{Member: at[i], Count: c.Count, Meta: c.Meta})
	}
	return file, rows
}

func rowsIn(chunks []BuiltChunk) int {
	n := 0
	for _, c := range chunks {
		n += c.Count
	}
	return n
}

func (d days) writeRows(date string, file []byte) error {
	return writeMembers(rowsFile(d.files.Dir, date), file)
}

func (d days) rowsHeld(date string, size int64) bool {
	return membersHeld(rowsFile(d.files.Dir, date), size)
}

// It means resting on the rows reads what the day's lines would. The file is judged by its size
// alone: damage that keeps the size shows when a chunk is read, by its CRC. An oversized head
// stands with no rows, so it isn't built again.
func (d days) rowsStand(g digestGrounds, head DayHead) bool {
	return g.dayHeadStands(head) && (head.Oversized || head.Rows.Count == head.Lines) && d.rowsHeld(head.Day, head.Rows.Size)
}

// false if no head whose rows stand is held: the reader then reads the day's lines, as it must if a
// chunk doesn't read.
func (f *Follower) DayRows(date string, body int) (DayRows, bool) {
	head, err := f.days.dayHead(date, body)
	if err != nil || !f.days.rowsStand(f.grounds(), head) || !head.Rows.counted() {
		return DayRows{}, false
	}
	return head.Rows, true
}

func (f *Follower) RowChunk(date string, chunk RowsChunk) ([]byte, error) {
	rows, err := memberIn(rowsFile(f.days.files.Dir, date), chunk.Member)
	if err != nil {
		return nil, fmt.Errorf("a chunk of the rows of %s: %w", date, err)
	}
	return rows, nil
}
