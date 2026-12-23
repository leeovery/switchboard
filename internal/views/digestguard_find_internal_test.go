package views

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// The find over days' sides must show what it shows over their lines. A side
// that shouldn't be read is planted with a session no line names, so reading it
// shows.

const (
	foundOnSide        = "the find reading a past day's side, its head standing, never its lines"
	foundDirChanged    = "the find reading the side of a day a session named two directories on"
	foundManyDays      = "the find reading the sides of several days a session ran on, judging it on its newest"
	foundYesterdayRaw  = "past midnight, the find reading the day before's lines, its head yet to be built"
	foundYesterdaySide = "at 01:30, the find reading the day before's side"
	foundLate          = "a late line filed onto a day after its head was built, the find reading the day's lines alone for it"
	foundNotAlone      = "a zone change's line filed beside the day it arrived on, the find reading that day's lines alone for it, its head built"
	foundOtherVersion  = "a day's head of another version of its side, the find reading the day's lines alone for it"
	foundOtherZone     = "a day's head built in another time zone, its bounds not the day's, the find reading the day's lines alone for it"
)

// A session a summary names and its lines don't isn't among them: a side is
// built of the lines, so never names it.
var findMoments = []string{
	foundOnSide, foundDirChanged, foundManyDays, foundYesterdayRaw, foundYesterdaySide, foundLate, foundNotAlone, foundOtherVersion, foundOtherZone,
}

func (w *spread) sameFind(m moment) {
	w.t.Helper()
	sides := m.found
	src := findWalked(sides, m.now)
	w.alike(m.now, "the Log's find", foundTyped(src), foundTyped(findWalked(noSides{w.raw}, m.now)))
	if both := sidesRaw(sides); len(both) > 0 {
		w.t.Errorf("%s at %v: the find read the lines of %v, whose sides stand", w.name, m.now, both)
	}
	if today := Today(m.now).Date; w.headBuilt(today) {
		w.t.Errorf("%s at %v: a head of today, %s, is built, want none till it has ended", w.name, m.now, today)
	}
	w.noteFound(m, sides, src.Read)
}

func (w *spread) noteFound(m moment, sides *sidesRead, read map[string][]DaySession) {
	yesterday := yesterdayOf(Today(m.now))
	days := make(map[string]int)
	for date := range sides.sides {
		w.met[foundOnSide] = true
		w.met[foundDirChanged] = w.met[foundDirChanged] || w.dirChanged(date)
		w.met[foundYesterdaySide] = w.met[foundYesterdaySide] || date == yesterday && m.now.Hour() == 1
		for _, s := range read[date] {
			days[s.ID]++
		}
	}
	w.met[foundManyDays] = w.met[foundManyDays] || slices.ContainsFunc(slices.Collect(maps.Values(days)), func(n int) bool { return n > 1 })
	for date := range sides.raw {
		if why := w.unstood(date); len(why) == 1 {
			w.met[why[0]] = true
		}
		w.met[foundYesterdayRaw] = w.met[foundYesterdayRaw] || date == yesterday && m.now.Hour() == 0 && !w.headBuilt(date)
	}
}

func (w *spread) unstood(date string) []string {
	if !w.headBuilt(date) {
		return nil
	}
	var why []string
	if slices.ContainsFunc(w.filedLate, func(l ledger.Line) bool { return w.filedUnder(l) == date }) {
		why = append(why, foundLate)
	}
	if w.headMade != nil && w.headMade.date == date {
		why = append(why, w.headMade.moment)
	}
	if slices.Contains(w.zoneDays(), date) {
		why = append(why, foundNotAlone)
	}
	slices.Sort(why)
	return slices.Compact(why)
}

func (w *spread) zoneDays() []string {
	return []string{dayfile.DateOf(w.early.At), dayfile.DateOf(w.late.At)}
}

func (w *spread) dirChanged(date string) bool {
	dirs := make(map[string]map[string]bool)
	for _, l := range w.lines {
		if l.Dir == "" || dayfile.DateOf(l.At) != date {
			continue
		}
		if dirs[l.Session] == nil {
			dirs[l.Session] = make(map[string]bool)
		}
		dirs[l.Session][l.Dir] = true
	}
	return slices.ContainsFunc(sessionsIn(w.lines), func(id string) bool { return len(dirs[id]) > 1 })
}

func (w *spread) fileLate(l ledger.Line) {
	w.filedLate = append(w.filedLate, l)
	w.fileLine(l)
	w.plant(w.filedUnder(l))
}

func (c *digestChain) headPath(date string) string {
	return filepath.Join(ledger.Dir(c.state), "logday-"+date+".json.gz")
}

func (c *digestChain) headBuilt(date string) bool {
	_, err := os.Stat(c.headPath(date))
	return err == nil
}

func (c *digestChain) headIn(date string) ([]byte, bool) {
	c.t.Helper()
	data, err := os.ReadFile(c.headPath(date))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		c.t.Fatal(err)
	}
	return gunzipped(c.t, data), true
}

func (c *digestChain) writeHead(date string, plain []byte) {
	c.t.Helper()
	if err := os.WriteFile(c.headPath(date), gzipped(c.t, plain), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (w *spread) plant(date string) {
	w.plantSide(date)
	w.plantRows(date)
}

func (w *spread) plantSide(date string) {
	w.t.Helper()
	plain, ok := w.headIn(date)
	if !ok {
		return
	}
	side := []byte(`"side":[`)
	at := bytes.Index(plain, side)
	if at < 0 {
		w.t.Fatalf("%s: the head at %s holds no side:\n%s", w.name, w.headPath(date), plain)
	}
	at += len(side)
	w.planted++
	session := fmt.Appendf(nil, `{"id":"upset-head-%d","dir":"/upset"}`, w.planted)
	if plain[at] != ']' {
		session = append(session, ',')
	}
	w.writeHead(date, slices.Concat(plain[:at], session, plain[at:]))
}

type headUpset struct {
	date, moment string
}

func headsUpsetAt(now time.Time) bool {
	return now.Hour() == 0 && now.Minute() >= 30
}

var headUpsets = []func(w *spread, now time.Time) (headUpset, bool){
	(*spread).headOtherVersion, (*spread).headOtherZone, (*spread).lateSession, (*spread).zonePlanted,
}

func (w *spread) upsetHead(now time.Time) {
	upset := headUpsets[(w.headUpsets+int(w.seed))%len(headUpsets)]
	w.headUpsets++
	if made, ok := upset(w, now); ok {
		w.headMade = &made
		w.plant(made.date)
	}
}

func twoBack(now time.Time) string {
	return dayfile.DateOf(dayfile.DayStart(now, -2))
}

func (w *spread) headOtherVersion(now time.Time) (headUpset, bool) {
	date := twoBack(now)
	return headUpset{date: date, moment: foundOtherVersion}, w.headOfOtherVersion(date)
}

func (w *spread) headOtherZone(now time.Time) (headUpset, bool) {
	date := twoBack(now)
	return headUpset{date: date, moment: foundOtherZone}, w.headOfOtherZone(date)
}

func (c *digestChain) headOfOtherVersion(date string) bool {
	field := func(v int) []byte { return fmt.Appendf(nil, `"body":%d,`, v) }
	return c.rewriteHead(date, [2][]byte{field(RowsVersion), field(RowsVersion + 1)})
}

func (c *digestChain) headOfOtherZone(date string) bool {
	start, end, _ := dayfile.Day(date)
	field := func(key string, at time.Time) []byte { return fmt.Appendf(nil, `"%s":%d,`, key, at.UnixNano()) }
	return c.rewriteHead(date,
		[2][]byte{field("from", start), field("from", start.Add(time.Hour))},
		[2][]byte{field("to", end), field("to", end.Add(time.Hour))})
}

func (c *digestChain) rewriteHead(date string, replaced ...[2][]byte) bool {
	c.t.Helper()
	plain, ok := c.headIn(date)
	if !ok {
		return false
	}
	c.writeHead(date, c.replacedIn(date, plain, replaced...))
	return true
}

func (c *digestChain) replacedIn(date string, plain []byte, replaced ...[2][]byte) []byte {
	c.t.Helper()
	for _, r := range replaced {
		if !bytes.Contains(plain, r[0]) {
			c.t.Fatalf("%s: the head at %s names no %s:\n%s", c.name, c.headPath(date), r[0], plain)
		}
		plain = bytes.Replace(plain, r[0], r[1], 1)
	}
	return plain
}

func (w *spread) lateSession(now time.Time) (headUpset, bool) {
	date := twoBack(now)
	i := slices.IndexFunc(w.lines, func(l ledger.Line) bool { return w.filedUnder(l) == date && isRequest(&l) })
	if !w.headBuilt(date) || i < 0 {
		return headUpset{}, false
	}
	l := w.lines[i]
	l.Request, l.Session, l.Dir = "upset-late-"+date, "upset-late-"+date, "/upset-late"
	w.fileLate(l)
	return headUpset{}, false
}

func (w *spread) zonePlanted(time.Time) (headUpset, bool) {
	for _, l := range []ledger.Line{w.early, w.late} {
		date := dayfile.DateOf(l.At)
		filed, _, _ := dayfile.Day(w.filedUnder(l))
		if w.headBuilt(date) && w.digestsHeld(filed) {
			return headUpset{date: date, moment: foundNotAlone}, true
		}
	}
	return headUpset{}, false
}
