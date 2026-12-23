package dayfile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/leeovery/switchboard/internal/logs/logstest"
)

func upTo[T any](got *[]T, n int) func(T) bool {
	return func(v T) bool {
		*got = append(*got, v)
		return len(*got) < n
	}
}

func backTo[T any](f *Files, date string, decode func([]byte) (T, bool), n int) (got []T, lines, unread int, ok bool, err error) {
	lines, unread, ok, err = ReadBack(f, date, decode, upTo(&got, n))
	return got, lines, unread, ok, err
}

func forwardTo[T any](f *Files, date string, decode func([]byte) (T, bool), n int) (got []T, lines, unread int, err error) {
	lines, unread, err = ReadDay(f, date, decode, upTo(&got, n))
	return got, lines, unread, err
}

func turnedAbout[T any](values []T) []T {
	turned := slices.Clone(values)
	slices.Reverse(turned)
	return turned
}

func jsonLine(n, length int) string {
	head := `{"n":` + strconv.Itoa(n) + `,"pad":"`
	return head + strings.Repeat("x", max(length-len(head)-2, 0)) + `"}`
}

func torn(line string) string {
	return line[:len(line)/2]
}

var lineKinds = []func(n, length, most int) string{
	func(n, length, _ int) string { return jsonLine(n, length) + "\n" },
	func(n, length, _ int) string { return jsonLine(n, length) + "\r\n" },
	func(n, length, _ int) string { return jsonLine(n, length) + "\r\r\n" },
	func(int, int, int) string { return "\n" },
	func(int, int, int) string { return "\r\n" },
	func(int, int, int) string { return "not JSON\n" },
	func(n, length, _ int) string { return torn(jsonLine(n, length)) + "\n" },
	// The longest line held, its ending included.
	func(n, _, most int) string { return jsonLine(n, most-1) + "\n" },
	func(n, _, most int) string { return jsonLine(n, most-2) + "\r\n" },
	// A byte too long to hold.
	func(n, _, most int) string { return jsonLine(n, most) + "\n" },
	// Too long only by its carriage return.
	func(n, _, most int) string { return jsonLine(n, most-1) + "\r\n" },
	func(n, length, most int) string { return jsonLine(n, most+3*length) + "\n" },
}

var endings = []func(n, length, most int) string{
	func(int, int, int) string { return "" },
	func(n, length, _ int) string { return jsonLine(n, length) },
	func(n, length, _ int) string { return torn(jsonLine(n, length)) },
	func(int, int, int) string { return "\r" },
	func(n, length, _ int) string { return jsonLine(n, length) + "\r" },
	func(n, _, most int) string { return jsonLine(n, most-1) },
	func(n, _, most int) string { return jsonLine(n, most) },
}

type backShape struct {
	name string
	// most is the files' LineMax, and longest the longest of most lines.
	most, longest int
	// before is the least that comes ahead of the planted line too long to hold.
	before int
	// whole counts the seeds read whole, and stepped those also read to each line in turn, which
	// takes far longer.
	whole, stepped uint64
}

var backShapes = []backShape{
	{name: "lines as long as a request's", most: 4096, longest: 1500, before: backStretch, whole: 6 * uint64(len(endings)), stepped: 2 * uint64(len(endings))},
	{name: "lines longer than a stretch", most: 80 << 10, longest: 72 << 10, before: backStretch, whole: 2 * uint64(len(endings)), stepped: uint64(len(endings))},
}

func eachBackFile(t *testing.T, files func(backShape) uint64, test func(t *testing.T, shape backShape, seed uint64)) {
	t.Helper()
	for _, shape := range backShapes {
		t.Run(shape.name, func(t *testing.T) {
			for seed := range files(shape) {
				t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) { test(t, shape, seed) })
			}
		})
	}
}

func backFiles(t *testing.T, shape backShape) *Files {
	t.Helper()
	f := requestLedger(t.TempDir())
	f.LineMax = shape.most
	return f
}

func backFile(shape backShape, seed uint64) string {
	rng := rand.New(rand.NewPCG(seed, uint64(shape.most)))
	n := 0
	line := func(kind func(n, length, most int) string) string {
		n++
		return kind(n, lineLength(rng, shape.longest), shape.most)
	}
	var head []string
	for _, kind := range lineKinds {
		head = append(head, line(kind))
	}
	for size := 0; size < shape.before; size += len(head[len(head)-1]) {
		head = append(head, line(anyKind(rng)))
	}
	rng.Shuffle(len(head), func(i, j int) { head[i], head[j] = head[j], head[i] })
	ending := line(endings[seed%uint64(len(endings))])
	var tail []string
	size := len(ending)
	for next := line(anyKind(rng)); size+len(next) < backStretch-1; next = line(anyKind(rng)) {
		tail, size = append(tail, next), size+len(next)
	}
	planted := line(func(n, _, most int) string { return jsonLine(n, max(most, backStretch-size)+rng.IntN(most)) + "\n" })
	return strings.Join(head, "") + planted + strings.Join(tail, "") + ending
}

func anyKind(rng *rand.Rand) func(n, length, most int) string {
	if rng.IntN(4) > 0 {
		return lineKinds[0]
	}
	return lineKinds[rng.IntN(len(lineKinds))]
}

func lineLength(rng *rand.Rand, longest int) int {
	if rng.IntN(4) > 0 {
		return rng.IntN(min(longest, 1500))
	}
	return rng.IntN(longest)
}

// A cheap stand-in for valid JSON, for reading again and again.
func braced(line []byte) bool {
	return len(line) > 1 && line[0] == '{' && line[len(line)-1] == '}'
}

func asBraced(line []byte) (string, bool) {
	return string(line), braced(line)
}

type mark struct {
	length      int
	first, last [12]byte
}

func asMarked(line []byte) (mark, bool) {
	m := mark{length: len(line)}
	copy(m.first[:], line)
	copy(m.last[:], line[max(len(line)-len(m.last), 0):])
	return m, braced(line)
}

func TestReadBackReadingWholeHandsWhatReadDayHandsTurnedAbout(t *testing.T) {
	const date = "2026-09-25"
	decodes := []struct {
		name   string
		decode func(line []byte) (string, bool)
	}{
		{name: "every line, as its text", decode: asText},
		{name: "braced lines alone", decode: asBraced},
	}
	eachBackFile(t, func(s backShape) uint64 { return s.whole }, func(t *testing.T, shape backShape, seed uint64) {
		f := backFiles(t, shape)
		writeDay(t, f, plainFile(date), backFile(shape, seed))
		for _, d := range decodes {
			t.Run(d.name, func(t *testing.T) {
				forward, lines, unread, err := forwardTo(f, date, d.decode, math.MaxInt)
				if err != nil {
					t.Fatalf("%s, seed %d: ReadDay() failed: %v", shape.name, seed, err)
				}

				back, backLines, backUnread, ok, err := backTo(f, date, d.decode, math.MaxInt)
				if !slices.Equal(back, turnedAbout(forward)) || backLines != lines || backUnread != unread || !ok || err != nil {
					t.Errorf("%s, seed %d: ReadBack() handed on %d lines, = %d, %d, %v, %v; want ReadDay's %d turned about, %d, %d, true, nil",
						shape.name, seed, len(back), backLines, backUnread, ok, err, len(forward), lines, unread)
				}
			})
		}
	})
}

func heldForward(f *Files, text string, n int) (got []mark, lines, unread int) {
	file := openFile{dayFile: plainFile("2026-09-25"), ReadCloser: io.NopCloser(strings.NewReader(text))}
	lines, unread = readOpened(f, []openFile{file}, asMarked, upTo(&got, n))
	return got, lines, unread
}

func heldBack(f *Files, text string, n int) (got []mark, lines, unread int) {
	lines, unread = readBackOpened(f, plainFile("2026-09-25"), strings.NewReader(text), int64(len(text)), asMarked, upTo(&got, n))
	return got, lines, unread
}

// The files are held in memory: reading them every way from disk takes too long.
func TestReadBackToAnyLineReadsWhatReadDayReadsOfTheLastLines(t *testing.T) {
	eachBackFile(t, func(s backShape) uint64 { return s.stepped }, func(t *testing.T, shape backShape, seed uint64) {
		f := backFiles(t, shape)
		text := backFile(shape, seed)
		forward, lines, unread := heldForward(f, text, math.MaxInt)

		for k := 1; k <= len(forward); k++ {
			back, backLines, backUnread := heldBack(f, text, k)
			_, forwardLines, forwardUnread := heldForward(f, text, len(forward)-k+1)
			// The line read forward to and back to is counted twice.
			wantLines, wantUnread := lines-forwardLines+1, unread-forwardUnread
			if !slices.Equal(back, turnedAbout(forward[len(forward)-k:])) || backLines != wantLines || backUnread != wantUnread {
				t.Fatalf("%s, seed %d: read back to the %d-th line handed on = %d, %d; want the last %d read forward turned about, %d, %d: the file's, "+
					"less those read forward before them", shape.name, seed, k, backLines, backUnread, k, wantLines, wantUnread)
			}
		}
	})
}

func TestReadBackReadsAFileAsFarAsItWasLongAsItOpenedIt(t *testing.T) {
	const date = "2026-09-25"
	long := strings.Repeat("x", 40)
	text := "one\r\ntwo\n" + long + "\nthree"
	tests := []struct {
		name string
		size int
	}{
		{name: "holding nothing", size: 0},
		{name: "ending in a line ending", size: strings.Index(text, "two")},
		{name: "ending partway through a line", size: strings.Index(text, "two") + 2},
		{name: "ending between a carriage return and its line feed", size: strings.Index(text, "\n")},
		{name: "ending partway through a line too long to hold, cut short enough to hold", size: strings.Index(text, long) + 10},
		{name: "ending partway through a line too long to hold", size: strings.Index(text, long) + 20},
		{name: "ending in a line too long to hold, without its ending", size: strings.Index(text, long) + len(long)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := requestLedger(t.TempDir())
			f.LineMax = 16
			writeDay(t, f, plainFile(date), text[:tt.size])
			want, lines, unread, _ := forwardTo(f, date, asText, math.MaxInt)

			var got []string
			handed, long := f.readBack(plainFile(date), strings.NewReader(text), int64(tt.size), func(line []byte) bool {
				got = append(got, string(line))
				return true
			})
			if !slices.Equal(got, turnedAbout(want)) || handed+long != lines || long != unread {
				t.Errorf("read back %q, %d handed on, %d too long; want %q, ReadDay's of the file as it was turned about, %d read, %d unread",
					got, handed, long, turnedAbout(want), lines, unread)
			}
		})
	}
}

func TestReadBackNeverHandsALineAppendedAsItReads(t *testing.T) {
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile(date), numbered(0, 8000)+`{"n":8000`)
	want, wantLines, wantUnread, _ := forwardTo(f, date, asText, math.MaxInt)

	var got []string
	lines, unread, ok, err := ReadBack(f, date, asText, func(line string) bool {
		if len(got) == 0 {
			appendTo(t, f, plainFile(date), "}\n"+numbered(8001, 8100))
		}
		got = append(got, line)
		return true
	})
	if !slices.Equal(got, turnedAbout(want)) || lines != wantLines || unread != wantUnread || !ok || err != nil {
		t.Errorf("read back %d lines, the first %q, %d read, %d unread, %v, %v; want %d, the line cut short first, as ReadDay read the file before, %d read, %d unread",
			len(got), got[:min(len(got), 1)], lines, unread, ok, err, len(want), wantLines, wantUnread)
	}
}

func TestReadBackReadsNothingOfADayWithACompressedFile(t *testing.T) {
	const date = "2026-09-25"
	tests := []struct {
		name   string
		files  []dayFile
		locked []dayFile
	}{
		{name: "alone", files: []dayFile{compressedFile(date)}},
		{name: "beside its plain one, as after the clock was set back to it", files: []dayFile{compressedFile(date), plainFile(date)}},
		{name: "beside its plain one, which can't be opened", files: []dayFile{compressedFile(date), plainFile(date)}, locked: []dayFile{plainFile(date)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := requestLedger(t.TempDir())
			for _, file := range tt.files {
				writeDay(t, f, file, linesOf(`{"n":1}`))
			}
			for _, file := range tt.locked {
				if err := os.Chmod(f.path(file), 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(f.path(file), 0o600) })
			}

			got, lines, unread, ok, err := backTo(f, date, asText, math.MaxInt)
			if ok || err != nil || len(got) > 0 || lines != 0 || unread != 0 {
				t.Errorf("ReadBack() handed on %q, = %d, %d, %v, %v; want none, 0, 0, false, nil: the day read forward", got, lines, unread, ok, err)
			}
		})
	}
}

func TestReadBackReadsNothingOfADayCompressedAsItOpensItsPlainFile(t *testing.T) {
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile(date), linesOf(`{"n":1}`))
	f.opened = func(dayFile) {
		if err := requestLedger(f.Dir).compress(date); err != nil {
			t.Fatal(err)
		}
	}

	got, lines, unread, ok, err := backTo(f, date, asText, math.MaxInt)
	if ok || err != nil || len(got) > 0 || lines != 0 || unread != 0 {
		t.Errorf("ReadBack() handed on %q, = %d, %d, %v, %v; want none, 0, 0, false, nil: the compressed file looked for once the plain file is opened, "+
			"and the day read forward", got, lines, unread, ok, err)
	}
}

func TestADayWhoseCompressedFileCantBeLookedAtIsLeftToBeReadForward(t *testing.T) {
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile(date), linesOf(`{"n":1}`))
	compressed := f.path(compressedFile(date))
	if err := os.Symlink(filepath.Base(compressed), compressed); err != nil {
		t.Fatal(err)
	}

	got, lines, unread, ok, err := backTo(f, date, asText, math.MaxInt)
	if ok || err != nil || len(got) > 0 || lines != 0 || unread != 0 {
		t.Errorf("ReadBack() handed on %q, = %d, %d, %v, %v; want none, 0, 0, false, nil: the day read forward", got, lines, unread, ok, err)
	}
}

func TestADayWhosePlainFileCantBeLookedAtOnceOpenedIsLeftToBeReadForward(t *testing.T) {
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile(date), linesOf(`{"n":1}`))
	plain, failed := f.openOne(plainFile(date), nil)
	if plain == nil {
		t.Fatalf("the plain file couldn't be opened: %+v", failed)
	}
	// Closed, so it can't be looked at.
	if err := plain.Close(); err != nil {
		t.Fatal(err)
	}

	if size, ok, err := f.plainAlone(date, plain, failed); ok || err != nil {
		t.Errorf("plainAlone() = %d, %v, %v; want false, nil: the day read forward, as ReadDay, which never looks at it, reads it", size, ok, err)
	}
}

func TestReadBackOfADayWithoutFilesFailsAsReadDayDoes(t *testing.T) {
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile("2026-09-26"), linesOf(`{"n":1}`))

	got, lines, unread, ok, err := backTo(f, "2026-09-25", asText, math.MaxInt)
	if !errors.Is(err, fs.ErrNotExist) || !ok || len(got) > 0 || lines != 0 || unread != 0 {
		t.Errorf("ReadBack() handed on %q, = %d, %d, %v, %v; want none, 0, 0, true, and an error matching fs.ErrNotExist", got, lines, unread, ok, err)
	}
}

func TestReadBackOfAPlainFileThatCantBeOpenedFailsAsReadDayDoes(t *testing.T) {
	log := logstest.Capture(t)
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile(date), linesOf(`{"n":1}`))
	if err := os.Chmod(f.path(plainFile(date)), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.path(plainFile(date)), 0o600) })

	got, lines, unread, ok, err := backTo(f, date, asText, math.MaxInt)
	if !errors.Is(err, fs.ErrPermission) || !ok || len(got) > 0 || lines != 0 || unread != 0 {
		t.Errorf("ReadBack() handed on %q, = %d, %d, %v, %v; want none, 0, 0, true, and an error matching fs.ErrPermission", got, lines, unread, ok, err)
	}
	if log.Has("level=WARN") {
		t.Errorf("log reads\n%s\nwant nothing warned of: the error says why, as ReadDay's does", log)
	}
}

func TestADamagedFileIsReadBackAsFarAsTheDamage(t *testing.T) {
	log := logstest.Capture(t)
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	text := numbered(0, 20000)
	whole := turnedAbout(strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
	bad := badSector{data: []byte(text), from: 10, to: 11}

	var got []string
	f.readBack(plainFile(date), bad, int64(len(text)), func(line []byte) bool {
		got = append(got, string(line))
		return true
	})
	if len(got) == 0 || len(got) > len(whole)-2 || !slices.Equal(got, whole[:len(got)]) {
		t.Errorf("read back %d lines; want the file's last, turned about, as far as the damage, and none of the 2 it reaches", len(got))
	}
	if want := []string{"level=WARN", `msg="request ledger read short"`, "file=" + plainFile(date).name(f.Prefix), `error="bad sector"`}; !log.Has(want...) {
		t.Errorf("log reads\n%s\nwant the damage warned of, a line with %q", log, want)
	}
}

func TestAFileCutShortUnderAReadBackIsWarnedOfAndNoneOfItsLinesCutHandedOn(t *testing.T) {
	log := logstest.Capture(t)
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	text := numbered(0, 20000)
	// A byte short of the length the file had when opened, the least a read can fall short by.
	cut := strings.NewReader(text[:len(text)-1])

	var got []string
	f.readBack(plainFile(date), cut, int64(len(text)), func(line []byte) bool {
		got = append(got, string(line))
		return true
	})
	if len(got) > 0 {
		t.Errorf("read back %d lines, the first %q; want none: the lines it ended in are gone", len(got), got[0])
	}
	if want := []string{"level=WARN", `msg="request ledger read short"`, "file=" + plainFile(date).name(f.Prefix), `error="unexpected EOF"`}; !log.Has(want...) {
		t.Errorf("log reads\n%s\nwant the file cut short warned of, a line with %q", log, want)
	}
}

func TestReadBackReadsNoFurtherBackThanTakeWants(t *testing.T) {
	log := logstest.Capture(t)
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	text := numbered(0, 20000)
	bad := badSector{data: []byte(text), from: 0, to: 1}

	var got []string
	handed, _ := f.readBack(plainFile(date), bad, int64(len(text)), func(line []byte) bool {
		got = append(got, string(line))
		return false
	})
	if !slices.Equal(got, []string{`{"n":19999}`}) || handed != 1 || log.Has("level=WARN") {
		t.Errorf("read back %q, %d handed on, logging\n%s\nwant the last line alone, and nothing warned of", got, handed, log)
	}
}

func TestADamagedFileReadShortOfTheDamageIsWarnedOfOnceStill(t *testing.T) {
	const date = "2026-09-25"
	text := numbered(0, 20000)
	reads := []struct {
		name string
		read func(f *Files, take func(line []byte) bool)
	}{
		{
			name: "back, the file damaged at its start",
			read: func(f *Files, take func(line []byte) bool) {
				f.readBack(plainFile(date), badSector{data: []byte(text), from: 0, to: 1}, int64(len(text)), take)
			},
		},
		{
			name: "forward, the file damaged at its end",
			read: func(f *Files, take func(line []byte) bool) {
				damaged := io.MultiReader(strings.NewReader(text), iotest.ErrReader(errBadSector))
				f.readFile(openFile{dayFile: plainFile(date), ReadCloser: io.NopCloser(damaged)}, take)
			},
		},
	}
	for _, tt := range reads {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			f := requestLedger(t.TempDir())

			tt.read(f, every[[]byte])
			tt.read(f, func([]byte) bool { return false })
			tt.read(f, every[[]byte])
			if warned := linesWith(log, "file="+plainFile(date).name(f.Prefix)); len(warned) != 1 {
				t.Errorf("log reads\n%s\nwant the file warned of once: a read stopped short of the damage never read to its end", log)
			}
		})
	}
}

func TestADamagedFileReadBackIsWarnedOfOnceUntilItReadsBackWhole(t *testing.T) {
	log := logstest.Capture(t)
	const date = "2026-09-25"
	plain := plainFile(date)
	f := requestLedger(t.TempDir())
	damage := func() {
		if err := os.Mkdir(f.path(plain), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mend := func() {
		removeFile(t, f, plain)
		writeDay(t, f, plain, linesOf(`{"n":1}`))
	}
	read := func() { _, _, _, _ = ReadBack(f, date, asText, every[string]) }

	damage()
	read()
	read()
	read()
	warned := linesWith(log, "file="+plain.name(f.Prefix))
	if len(warned) != 1 || !strings.Contains(warned[0], "level=WARN") || !strings.Contains(warned[0], `msg="request ledger read short"`) {
		t.Fatalf("log reads\n%s\nwant the file warned of once, as first read back, as ReadDay warns of one read short", log)
	}

	mend()
	read()
	removeFile(t, f, plain)
	damage()
	read()
	read()
	if warned := linesWith(log, "file="+plain.name(f.Prefix)); len(warned) != 2 {
		t.Errorf("log reads\n%s\nwant the file warned of again once it's damaged after reading back whole, once", log)
	}
}

func TestReadBackHoldsTheFilesFromPruningAsItReads(t *testing.T) {
	const date = "2026-09-25"
	f := requestLedger(t.TempDir())
	writeDay(t, f, plainFile(date), numbered(0, 3))
	held := func(when string) {
		if f.mu.TryLock() {
			f.mu.Unlock()
			t.Errorf("the files could be pruned %s, want them held as ReadDay holds them", when)
		}
	}
	f.opened = func(dayFile) { held("as the day's plain file was opened") }

	_, _, _, _ = ReadBack(f, date, asText, func(string) bool {
		held("as a line was handed on")
		return true
	})
}
