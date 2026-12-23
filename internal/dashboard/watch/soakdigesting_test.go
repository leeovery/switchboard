package watch

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

var soakDigesting = flag.Bool("soak.digesting", false, "time the router's digesting of the soak's world, -soak.days of it: none skips it")

// Live, or not yet swept.
const heapObjects = "/memory/classes/heap/objects:bytes"

// Times each kind of pass the router makes, unpaced: over a ledger opened afresh,
// which reads every digest to judge it; with nothing changed, as most kicks find; one
// day built; one day with the parts before it damaged, so it rests on none and every
// line is read; and every day, as after a release that brings digests or rows in.
func TestTheRoutersDigestingOverASoaksWorld(t *testing.T) {
	if !*soakDigesting {
		t.Skip("the digesting's timing runs only as -soak.digesting asks")
	}
	began := time.Now()
	w := newSoakWorld(t, soakStart, *soakDays, ownersPace)
	t.Logf("%d days at %d requests a day, written and digested in %.1fs", *soakDays, ownersPace.rate, time.Since(began).Seconds())
	dir := ledger.Dir(w.state)
	yesterday := dayfile.DateOf(dayfile.DayStart(soakStart, -1))
	left, parts, heads := digestsIn(t, dir, "digest-*"), digestsIn(t, dir, "parts-*"), digestsIn(t, dir, "logday-*")
	t.Logf("%d digests, %.1f KB of them, %d parts files, %.1f KB, and %d heads, %.1f KB", len(left), float64(sizeOf(t, left))/(1<<10),
		len(parts), float64(sizeOf(t, parts))/(1<<10), len(heads), float64(sizeOf(t, heads))/(1<<10))
	rows := digestsIn(t, dir, "rows-*")
	t.Logf("%d rows files, %.1f MB of them, %.2f MB a day", len(rows), mb(sizeOf(t, rows)), mb(sizeOf(t, rows))/float64(max(len(rows), 1)))
	var l *ledger.Ledger
	passes := []struct {
		name   string
		before func()
	}{
		{"the first pass after a start", func() { l = w.opened() }},
		{"a pass finding nothing changed", func() {}},
		{"yesterday's digest built", func() { removeDigests(t, dir, "digest-"+yesterday+"*") }},
		{"yesterday's, the long one whole", func() {
			damagePartsOf(t, dir, busySession(busyLong), yesterday)
			removeDigests(t, dir, "digest-"+yesterday+"*")
		}},
		{"yesterday's, every session whole", func() {
			damageParts(t, dir, yesterday)
			removeDigests(t, dir, "digest-"+yesterday+"*")
		}},
		{"a backfill of every day", func() { removeDigests(t, dir, "digest-*"); l = w.opened() }},
		{"yesterday's head and rows built", func() {
			removeDigests(t, dir, "logday-"+yesterday+"*")
			removeDigests(t, dir, "rows-"+yesterday+"*")
		}},
		{"a backfill of every head and rows", func() {
			removeDigests(t, dir, "logday-*")
			removeDigests(t, dir, "rows-*")
			l = w.opened()
		}},
	}
	for _, p := range passes {
		p.before()
		took, peak := measured(func() { l.DigestEnded(t.Context(), soakStart) })
		t.Logf("%-32s took %9v, the heap at most %7.1f MB above", p.name, took.Round(100*time.Microsecond), mb(peak))
		if built := digestsIn(t, dir, "digest-*"); len(built) != len(left) {
			t.Errorf("%s left %d digests, want the %d the world's router left", p.name, len(built), len(left))
		}
		if built := digestsIn(t, dir, "logday-*"); len(built) != len(left) {
			t.Errorf("%s left %d heads, want one of each of the %d days digested", p.name, len(built), len(left))
		}
		if built := digestsIn(t, dir, "rows-*"); len(built) != len(left) {
			t.Errorf("%s left %d rows files, want one of each of the %d days digested", p.name, len(built), len(left))
		}
	}
}

// The most is above what the heap held, collected, as it began, sampled every
// millisecond.
func measured(do func()) (time.Duration, uint64) {
	runtime.GC()
	base := heapNow()
	done, peak := make(chan struct{}), make(chan uint64)
	go func() {
		most := base
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				peak <- max(most, heapNow()) - base
				return
			case <-tick.C:
				most = max(most, heapNow())
			}
		}
	}()
	began := time.Now()
	do()
	took := time.Since(began)
	close(done)
	return took, <-peak
}

func heapNow() uint64 {
	sample := []metrics.Sample{{Name: heapObjects}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

func removeDigests(t *testing.T, dir, pattern string) {
	t.Helper()
	for _, path := range digestsIn(t, dir, pattern) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

// Zeros of the same length: a part's CRC fails, but no day is due, as the digesting
// looks only at the files' sizes.
func damageParts(t *testing.T, dir, but string) {
	t.Helper()
	for _, path := range digestsIn(t, dir, "parts-*") {
		if filepath.Base(path) == "parts-"+but+".gz" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, info.Size()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// As damageParts, for one session's part.
func damagePartsOf(t *testing.T, dir, id, but string) {
	t.Helper()
	for _, path := range digestsIn(t, dir, "digest-*") {
		date := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "digest-"), ".json.gz")
		if date == but {
			continue
		}
		var digest struct {
			Sessions map[string]struct {
				Part *struct {
					Offset int64 `json:"offset"`
					Length int64 `json:"length"`
				} `json:"part"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal(gunzippedFile(t, path), &digest); err != nil {
			t.Fatal(err)
		}
		part := digest.Sessions[id].Part
		if part == nil {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, "parts-"+date+".gz"), os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteAt(make([]byte, part.Length), part.Offset)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func gunzippedFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func sizeOf(t *testing.T, paths []string) uint64 {
	t.Helper()
	var size uint64
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		size += uint64(info.Size())
	}
	return size
}

func digestsIn(t *testing.T, dir, pattern string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}
