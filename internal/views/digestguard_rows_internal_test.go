package views

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"iter"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// The Log and a turn read from rows must show what their lines show. Rows that
// shouldn't be read hold a row no line has, so reading them shows.

const (
	loggedFromRows      = "the Log reading a past day back from its rows, never its lines"
	loggedYesterdayRaw  = "past midnight, the Log reading the day before back from its lines, its head yet to be built"
	loggedYesterdayRows = "at 01:30, the Log reading the day before back from its rows"
	loggedInFlight      = "a request in flight across midnight from a day the Log reads back from its rows, its row placed there by when it was sent, a line awaited there"
	loggedSettledAfter  = "a move made on a day the Log reads back from its rows, settled by a request after midnight, its row's routing told live"
	loggedIdless        = "a day the Log reads back from its rows holding a line without an id"
	loggedIdlessTwice   = "a day the Log reads back from its rows holding a line without an id given twice"
	loggedIDTwice       = "a day the Log reads back from its rows holding a line with an id given twice"
	loggedLate          = "a late line filed onto a day after its head was built, the Log reading the day back from its lines alone"
	loggedRebuilt       = "a day a late line was filed onto, read back from its lines, read back from its rows once its head is built again"
	loggedOtherVersion  = "a day's head of another version, the Log reading the day back from its lines alone"
	loggedOtherZone     = "a day's head built in another time zone, its bounds not the day's, the Log reading the day back from its lines alone"
	loggedNotAlone      = "a zone change's line filed beside the day it arrived on, the Log reading that day back from its lines alone, its head built"
)

var logMoments = []string{
	loggedFromRows, loggedYesterdayRaw, loggedYesterdayRows, loggedInFlight, loggedSettledAfter, loggedIdless, loggedIdlessTwice, loggedIDTwice,
	loggedLate, loggedRebuilt, loggedOtherVersion, loggedOtherZone, loggedNotAlone,
}

var loggedAs = map[string]string{
	foundLate: loggedLate, foundOtherVersion: loggedOtherVersion, foundOtherZone: loggedOtherZone, foundNotAlone: loggedNotAlone,
}

func loggedPricedEither(prices []pricedAs) []string {
	var moments []string
	for _, p := range prices {
		moments = append(moments, loggedPriced(p.name))
	}
	return moments
}

func loggedPriced(prices string) string {
	return prices + ": a day the Log reads back from its rows holding a request priced otherwise than by the built-in table"
}

// The Log is read back at this moment alone, as each read slows the run.
func (w *spread) sameLog(m moment) {
	w.t.Helper()
	var shown []any
	if m.now.Hour() == 1 {
		from, s, once := twoBack(m.now), logStream(m), readingOnce()
		shown = logBack(once.through(m.logged), wholeDay, from, s, w.prices.read, m.now)
		if want := logBack(once.through(w.based), rawDay, from, s, w.prices.read, m.now); !reflect.DeepEqual(shown, want) {
			w.t.Errorf("%s at %v: the Log read back to %s over rows shows otherwise than read raw\n%s", w.name, m.now, from, unlike(shown, want))
		}
	}
	for _, date := range w.daysBack(m.now) {
		if !m.logged.rows[date] && !m.logged.raw[date] {
			w.sameDayBack(m, date)
		}
	}
	for date := range m.logged.rows {
		if m.logged.raw[date] && !w.stillSpoiled(date) {
			w.t.Errorf("%s at %v: the lines of %s were read back, its rows standing, none of them upset", w.name, m.now, date)
		}
	}
	if today := Today(m.now).Date; m.logged.rows[today] {
		w.t.Errorf("%s at %v: today's rows, %s, were read, want none till it has ended", w.name, m.now, today)
	}
	w.noteLogged(m, shown)
}

type readOnce struct {
	lines  map[string][]ledger.Held
	sums   map[string][]ledger.Summary
	rows   map[rowsAt]givenRows
	chunks map[chunkAt]givenChunk
}

type rowsAt struct {
	date string
	body int
}

type givenRows struct {
	rows ledger.DayRows
	ok   bool
}

type chunkAt struct {
	date   string
	offset int64
}

type givenChunk struct {
	rows []byte
	err  error
}

func readingOnce() *readOnce {
	return &readOnce{
		lines: make(map[string][]ledger.Held), sums: make(map[string][]ledger.Summary), rows: make(map[rowsAt]givenRows), chunks: make(map[chunkAt]givenChunk),
	}
}

func (o *readOnce) through(l Ledger) Ledger {
	return onceRead{Ledger: l, o: o}
}

type onceRead struct {
	Ledger
	o *readOnce
}

func (r onceRead) Day(date string) []ledger.Held {
	return once(r.o.lines, date, func() []ledger.Held { return r.Ledger.Day(date) })
}

func (r onceRead) DaysOn(dates []string) []ledger.Summary {
	return once(r.o.sums, fmt.Sprint(dates), func() []ledger.Summary { return r.Ledger.DaysOn(dates) })
}

func (r onceRead) DayRows(date string, body int) (ledger.DayRows, bool) {
	given := once(r.o.rows, rowsAt{date: date, body: body}, func() givenRows {
		rows, ok := r.Ledger.DayRows(date, body)
		return givenRows{rows: rows, ok: ok}
	})
	return given.rows, given.ok
}

func (r onceRead) RowChunk(date string, chunk ledger.RowsChunk) ([]byte, error) {
	given := once(r.o.chunks, chunkAt{date: date, offset: chunk.Offset}, func() givenChunk {
		rows, err := r.Ledger.RowChunk(date, chunk)
		return givenChunk{rows: rows, err: err}
	})
	return given.rows, given.err
}

func once[K comparable, V any](held map[K]V, key K, read func() V) V {
	v, ok := held[key]
	if !ok {
		v = read()
		held[key] = v
	}
	return v
}

func (w *spread) daysBack(now time.Time) []string {
	dates := slices.Collect(maps.Keys(w.relogged))
	switch {
	case rowsUpsetAt(now):
		dates = append(dates, twoBack(now), yesterdayOf(Today(now)))
	case headsUpsetAt(now):
		dates = append(dates, twoBack(now))
		if w.headMade != nil {
			dates = append(dates, w.headMade.date)
		}
	}
	slices.Sort(dates)
	return slices.Compact(dates)
}

func (w *spread) sameDayBack(m moment, date string) {
	w.t.Helper()
	if got, want := wholeDay(m.logged, date), rawDay(w.based, date); !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s at %v: %s, read from its rows %t, reads back as\n%s", w.name, m.now, date, m.logged.fromRows(date), recordsUnlike(got.records, want.records))
	}
}

func recordsUnlike(got, want []lineRecord) string {
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			return fmt.Sprintf("record %d of %d\n%+v\nwant, as its lines read raw give, of %d\n%+v", i, len(got), got[i], len(want), want[i])
		}
	}
	return fmt.Sprintf("%d records, want %d, as its lines read raw give", len(got), len(want))
}

func logStream(m moment) Stream {
	s := Stream{Live: true, Requests: maps.Clone(m.stream.Requests)}
	for _, pinned := range m.stream.Requests {
		landed := pinned
		landed.Request, landed.Sent, landed.Status = "landed", pinned.Sent.Add(10*time.Minute), 200
		landed.Ended = Today(m.now).Start.Add(30 * time.Second)
		landed.Heard = landed.Ended
		s.Requests[landed.Request] = landed
	}
	return s
}

func (w *spread) noteLogged(m moment, shown []any) {
	yesterday := yesterdayOf(Today(m.now))
	for date := range m.logged.rows {
		if !m.logged.fromRows(date) {
			continue
		}
		w.met[loggedFromRows] = true
		w.met[loggedRebuilt] = w.met[loggedRebuilt] || w.relogged[date]
		delete(w.relogged, date)
		if shown != nil && date >= twoBack(m.now) {
			w.noteShown(m, date, shown)
		}
	}
	for date := range m.logged.raw {
		if m.logged.rows[date] {
			continue
		}
		if why := w.unstood(date); len(why) == 1 && loggedAs[why[0]] != "" && m.found.raw[date] {
			w.met[loggedAs[why[0]]] = true
			w.relogged[date] = w.relogged[date] || why[0] == foundLate
		}
		w.met[loggedYesterdayRaw] = w.met[loggedYesterdayRaw] || date == yesterday && m.now.Hour() == 0 && !w.headBuilt(date)
	}
}

func (w *spread) noteShown(m moment, date string, shown []any) {
	idless, idlessTwice, idTwice := w.givenOn(date, m.now)
	awaited := shown[len(shown)-1].([]string)
	for _, moment := range []struct {
		name string
		met  bool
	}{
		{name: loggedYesterdayRows, met: date == yesterdayOf(Today(m.now))},
		{name: loggedInFlight, met: slices.Contains(awaited, date) && placedAcross(m, shown, date)},
		{name: loggedSettledAfter, met: settledAcross(shown, date)},
		{name: loggedIdless, met: idless},
		{name: loggedIdlessTwice, met: idlessTwice},
		{name: loggedIDTwice, met: idTwice},
		{name: loggedPriced(w.prices.name), met: w.repricedOn(date, m.now)},
	} {
		w.met[moment.name] = w.met[moment.name] || moment.met
	}
}

func placedAcross(m moment, shown []any, date string) bool {
	placed := 0
	for _, t := range m.stream.Requests {
		if Today(t.Sent).Date != date {
			continue
		}
		if !slices.ContainsFunc(rowsShown(shown), func(r RequestRow) bool { return r.Request == t.Request && Today(r.At).Date == date }) {
			return false
		}
		placed++
	}
	return placed > 0
}

func rowsShown(shown []any) []RequestRow {
	var rows []RequestRow
	for _, s := range shown {
		if l, ok := s.(LogLine); ok && l.IsRow() {
			rows = append(rows, l.Row)
		}
	}
	return rows
}

func settledAcross(shown []any, date string) bool {
	rows := rowsShown(shown)
	slices.SortStableFunc(rows, func(a, b RequestRow) int { return a.At.Compare(b.At) })
	for i, moved := range rows {
		if Today(moved.At).Date == date && moved.Routing.From != "" && !moved.Rewrote && settledLater(moved, rows[i+1:]) {
			return true
		}
	}
	return false
}

func settledLater(moved RequestRow, later []RequestRow) bool {
	for _, r := range later {
		switch {
		case r.Session != moved.Session || r.Model != moved.Model:
		case Today(r.At).Date == Today(moved.At).Date:
			return false
		case r.Rewrote || r.Routing.From != "":
			return true
		}
	}
	return false
}

func (w *spread) givenOn(date string, now time.Time) (idless, idlessTwice, idTwice bool) {
	var on []ledger.Line
	for _, l := range w.lines {
		if w.filedUnder(l) == date && !l.At.After(now) {
			on = append(on, l)
		}
	}
	for i, l := range on {
		idless = idless || l.Request == ""
		for _, o := range on[i+1:] {
			idlessTwice = idlessTwice || l.Request == "" && reflect.DeepEqual(l, o)
			idTwice = idTwice || l.Request != "" && l.Request == o.Request
		}
	}
	return idless, idlessTwice, idTwice
}

func (w *spread) repricedOn(date string, now time.Time) bool {
	return slices.ContainsFunc(w.lines, func(l ledger.Line) bool {
		if w.filedUnder(l) != date || l.At.After(now) {
			return false
		}
		r := lineRecordOf(&l)
		return !reflect.DeepEqual(r.worth(w.prices.read, date), r.worth(ledger.Pricing, date))
	})
}

const (
	rowsDamaged = "a chunk of a day's rows damaged, its file as long, the Log reading the whole day back from its lines, the find its side"
	rowsGone    = "a day's rows file gone, its head standing, the Log reading the day back from its lines, the find its side"
	rowsLonger  = "a day's head beside a rows file longer than it records, every chunk it points at whole, the Log reading the day back from its lines, the find its side"
)

var rowsUpsets = []upsetting{
	{moment: rowsDamaged, upset: rowsSpoiled((*spread).spoilChunk, (*rowsNoted).wholeRaw)},
	{moment: rowsGone, upset: rowsSpoiled((*spread).loseRows, (*rowsNoted).rowsAside)},
	{moment: rowsLonger, upset: rowsSpoiled((*spread).lengthenRows, (*rowsNoted).rowsAside)},
}

func rowsUpsetAt(now time.Time) bool {
	return now.Hour() == 0 && now.Minute() < 30
}

func rowsSpoiled(spoil func(w *spread, date string, rows ledger.DayRows), read func(r *rowsNoted, date string) bool) func(w *spread, now time.Time) (upsetJudged, string) {
	return func(w *spread, now time.Time) (upsetJudged, string) {
		date := twoBack(now)
		rows, ok := w.based.DayRows(date, RowsVersion)
		if !ok || len(rows.Chunks) == 0 {
			return nil, ""
		}
		spoil(w, date, rows)
		return func(m moment, _ map[string]openedPage) bool { return m.found.sides[date] && read(m.logged, date) }, ""
	}
}

func (r *rowsNoted) wholeRaw(date string) bool {
	return r.rows[date] && r.raw[date]
}

func (r *rowsNoted) rowsAside(date string) bool {
	return !r.rows[date] && r.raw[date]
}

// The member stays whole and as long, so the day isn't built again, and only
// its CRC is wrong.
func (w *spread) spoilChunk(date string, rows ledger.DayRows) {
	w.t.Helper()
	file := w.rowsFile(date)
	c := rows.Chunks[0].Member
	records := w.chunkRecords(file, c)
	w.planted++
	records[0] = plantedRecord(records[0], w.planted)
	member, ok := memberOfLength(storedRowsOf(w.t, records), int(c.Length))
	if !ok {
		w.t.Fatalf("%s: the first chunk of the rows of %s, planted, won't make a gzip member of its %d bytes", w.name, date, c.Length)
	}
	copy(file[c.Offset:], member)
	w.writeRowsFile(date, file)
	w.spoiled[date] = ledger.Member{Offset: c.Offset, Length: c.Length, CRC: crc32.ChecksumIEEE(member)}
}

func (w *spread) stillSpoiled(date string) bool {
	m, ok := w.spoiled[date]
	if !ok {
		return false
	}
	file, err := os.ReadFile(w.rowsPath(date))
	if err == nil && int64(len(file)) >= m.Offset+m.Length && crc32.ChecksumIEEE(file[m.Offset:m.Offset+m.Length]) == m.CRC {
		return true
	}
	delete(w.spoiled, date)
	return false
}

func (w *spread) loseRows(date string, _ ledger.DayRows) {
	w.removeRows(date)
}

// Every chunk still reads, so only the recorded file size can show the rows
// don't stand.
func (w *spread) lengthenRows(date string, rows ledger.DayRows) {
	file := w.rowsFile(date)
	m := rows.Chunks[0].Member
	w.writeRowsFile(date, slices.Concat(file, file[m.Offset:m.Offset+m.Length]))
}

func (w *spread) plantRows(date string) {
	w.t.Helper()
	plain, ok := w.headIn(date)
	if !ok {
		return
	}
	var head struct {
		Lines    int                `json:"lines"`
		RowsSize int64              `json:"rows_size"`
		Rows     int                `json:"rows"`
		Chunks   []ledger.RowsChunk `json:"chunks"`
	}
	if err := json.Unmarshal(plain, &head); err != nil {
		w.t.Fatalf("%s: the head at %s doesn't read: %v", w.name, w.headPath(date), err)
	}
	if _, err := os.Stat(w.rowsPath(date)); len(head.Chunks) == 0 || errors.Is(err, fs.ErrNotExist) {
		return
	}
	w.planted++
	planted := w.plantedChunk(date, head.Chunks[0].Member)
	at, size := w.rowsAppended(date, planted)
	field := func(key string, n int64) []byte { return fmt.Appendf(nil, `"%s":%d,`, key, n) }
	plain = w.replacedIn(date, plain,
		[2][]byte{field("lines", int64(head.Lines)), field("lines", int64(head.Lines+1))},
		[2][]byte{field("rows_size", head.RowsSize), field("rows_size", size)},
		[2][]byte{field("rows", int64(head.Rows)), field("rows", int64(head.Rows+1))})
	end := bytes.LastIndex(plain, []byte("]}"))
	if end < 0 || len(bytes.TrimSpace(plain[end+2:])) > 0 {
		w.t.Fatalf("%s: the head at %s doesn't end with its chunks:\n%s", w.name, w.headPath(date), plain)
	}
	chunk := fmt.Appendf(nil, `,{"offset":%d,"length":%d,"crc":%d,"count":1,"meta":%s}`, at.Offset, at.Length, at.CRC, planted.Meta)
	w.writeHead(date, slices.Concat(plain[:end], chunk, plain[end:]))
}

func (w *spread) plantedChunk(date string, first ledger.Member) ledger.BuiltChunk {
	w.t.Helper()
	var c rowsChunk
	planted := plantedRecord(w.chunkRecords(w.rowsFile(date), first)[0], w.planted)
	if err := c.take(&planted); err != nil {
		w.t.Fatal(err)
	}
	built, err := c.built()
	if err != nil {
		w.t.Fatal(err)
	}
	return ledger.BuiltChunk{Rows: built.rows, Count: built.count, Meta: built.meta}
}

func plantedRecord(r lineRecord, n int) lineRecord {
	return lineRecord{
		request: fmt.Sprintf("upset-row-%d", n), at: r.at, end: r.end, model: r.model, account: r.account, class: r.class, agentID: r.agentID, prompt: r.prompt,
		kind: r.kind, session: r.session, countedSession: r.countedSession, status: r.status,
	}
}

func storedRowsOf(t *testing.T, records []lineRecord) []byte {
	var c rowsChunk
	for i := range records {
		if err := c.take(&records[i]); err != nil {
			t.Fatal(err)
		}
	}
	return c.rows
}

func (w *spread) chunkRecords(file []byte, m ledger.Member) []lineRecord {
	w.t.Helper()
	records, err := restoredRows(nil, gunzipped(w.t, file[m.Offset:m.Offset+m.Length]))
	if err != nil || len(records) == 0 {
		w.t.Fatalf("%s: the chunk at %d of a rows file restores %d rows: %v", w.name, m.Offset, len(records), err)
	}
	return records
}

func (w *spread) rowsAppended(date string, chunk ledger.BuiltChunk) (ledger.Member, int64) {
	file := w.rowsFile(date)
	member := gzipped(w.t, chunk.Rows)
	at := ledger.Member{Offset: int64(len(file)), Length: int64(len(member)), CRC: crc32.ChecksumIEEE(member)}
	file = append(file, member...)
	w.writeRowsFile(date, file)
	return at, int64(len(file))
}

func (w *spread) rowsFile(date string) []byte {
	w.t.Helper()
	file, err := os.ReadFile(w.rowsPath(date))
	if err != nil {
		w.t.Fatal(err)
	}
	return file
}

func (w *spread) writeRowsFile(date string, file []byte) {
	w.t.Helper()
	if err := os.WriteFile(w.rowsPath(date), file, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func memberOfLength(content []byte, length int) ([]byte, bool) {
	for level := gzip.BestSpeed; level <= gzip.BestCompression; level++ {
		member := memberAt(content, level, nil)
		// The extra field's length takes two bytes too.
		switch pad := length - len(member); {
		case pad == 0:
			return member, true
		case pad >= 2:
			return memberAt(content, level, make([]byte, pad-2)), true
		}
	}
	return nil, false
}

func memberAt(content []byte, level int, extra []byte) []byte {
	var member bytes.Buffer
	w, _ := gzip.NewWriterLevel(&member, level)
	w.Extra = extra
	// A bytes.Buffer never fails a write.
	_, _ = w.Write(content)
	_ = w.Close()
	return member.Bytes()
}

type turnShape struct {
	moment string
	is     func(w *spread, m moment, o openedPage, t *turnTally) bool
	pends  bool
}

var turnShapes = []turnShape{
	{
		moment: "a turn begun on a day before today and ended on the next, a day of its own before today read from its rows",
		is: func(_ *spread, m moment, _ openedPage, t *turnTally) bool {
			first := Today(t.started).Date
			return !t.pending && !t.last.end.IsZero() && first < Today(t.last.end).Date && first < Today(m.now).Date
		},
	},
	{
		moment: "a turn a subagent of was first seen on a day of, running on into a later one, a day of its own before today read from its rows",
		is: func(w *spread, m moment, o openedPage, t *turnTally) bool {
			return Today(t.started).Date < Today(m.now).Date && w.agentOn(o.id, t.prompt, m.now)
		},
	},
	{
		moment: "a turn still pending, begun on a day before today, a day of its own before today read from its rows",
		is: func(_ *spread, m moment, _ openedPage, t *turnTally) bool {
			return !t.pending && Today(t.started).Date < Today(m.now).Date
		},
		pends: true,
	},
	{
		moment: "a turn of days back, a day or more between it and today, its session's lines since its horizon read too, a day of its own read from its rows",
		is: func(w *spread, m moment, o openedPage, t *turnTally) bool {
			return !t.pending && !t.last.end.IsZero() && Today(t.last.end).Date < yesterdayOf(Today(m.now)) && w.sinceHorizon(o.id, m.now)
		},
	},
	{
		moment: "a turn whose requests arrived on two days, its page resting on the later's state or after, so its read reads that day's lines, a day of its own read from its rows",
		is: func(w *spread, m moment, o openedPage, t *turnTally) bool {
			from, rested := o.got.restedPage(o.id)
			last := w.lastArrived(o.id, t.prompt, m.now)
			return !t.pending && rested && Today(t.started).Date < last && last <= from.Base.Date
		},
	},
}

func turnMoments() []string {
	moments := make([]string, len(turnShapes))
	for i, s := range turnShapes {
		moments[i] = s.moment
	}
	return moments
}

func (w *spread) agentOn(id, prompt string, now time.Time) bool {
	first := make(map[string]ledger.Line)
	for _, l := range w.arrivedBy(id, now) {
		if l.AgentID == "" || !isRequest(&l) {
			continue
		}
		f, seen := first[l.AgentID]
		if !seen {
			first[l.AgentID] = l
			continue
		}
		if f.Prompt == prompt && w.filedUnder(l) > w.filedUnder(f) {
			return true
		}
	}
	return false
}

func (w *spread) lastArrived(id, prompt string, now time.Time) string {
	last := ""
	for _, l := range w.arrivedBy(id, now) {
		if l.Prompt == prompt && isRequest(&l) {
			last = max(last, Today(l.At).Date)
		}
	}
	return last
}

func (w *spread) sinceHorizon(id string, now time.Time) bool {
	return slices.ContainsFunc(w.arrivedBy(id, now), func(l ledger.Line) bool { return l.At.After(now.Add(-time.Hour)) })
}

func daysFromRows(r *turnReads) []string {
	var dates []string
	for date := range r.chunks {
		if !r.rawMeets(date) {
			dates = append(dates, date)
		}
	}
	return dates
}

type everyLine struct {
	noRows
	l LedgerSession
}

func (e everyLine) Session(id string, _ ...ledger.Span) iter.Seq[ledger.Held] {
	return e.l.Session(id)
}

func (w *spread) checkTurns(m moment, pages map[string]openedPage) {
	w.t.Helper()
	for _, shape := range turnShapes {
		if w.met[shape.moment] {
			continue
		}
		for _, id := range slices.Sorted(maps.Keys(pages)) {
			if o, n, t, ok := w.turnOf(m, pages[id], shape); ok {
				w.met[shape.moment] = w.sameTurn(m, o, n, t)
				break
			}
		}
	}
}

const turnStoppedShort = "a turn of a page opened, its session's lines since the horizon read of a day's file back from its end, stopping short of its start"

// The Follower's own limit.
const readBackRun = 1000

func (w *spread) checkStopped(m moment) {
	w.t.Helper()
	for _, id := range w.crowdedSessions(m.now) {
		o := w.openPage(m, id)
		noted := readingTurn(w.based)
		based, raw := turnRead(o.based, 1, o.live, noted), turnRead(o.raw, 1, o.live, everyLine{l: w.raw})
		w.alike(m.now, id+"'s page, its first turn open", shownPageOf(based, o.live), shownPageOf(raw, o.live))
		for _, spans := range noted.spans {
			unread := w.unreadWithin(id, spans)
			if left := w.leftBehind(m.now, id, spans); unread != left {
				w.t.Errorf("%s at %v: %s's lines read within %+v left %d unread, want %d, as the stop rule leaves them", w.name, m.now, id, spans, unread, left)
			}
			w.met[turnStoppedShort] = w.met[turnStoppedShort] || unread > 0
		}
	}
}

func (w *spread) crowdedSessions(now time.Time) []string {
	first, last := dayfile.DatesBounds(now.Add(-time.Hour), now)
	filed := make(map[string]int)
	for _, l := range w.lines {
		filed[w.filedUnder(l)]++
	}
	var ids []string
	for _, l := range w.lines {
		if date := w.filedUnder(l); isRequest(&l) && !l.At.After(now) && first <= date && date <= last && filed[date] > readBackRun {
			ids = append(ids, l.Session)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (w *spread) unreadWithin(id string, spans []ledger.Span) int {
	within := make(map[string]int)
	for h := range w.based.Session(id, spans...) {
		within[string(h.JSON)]++
	}
	spanned, unread := ledger.Spanning(spans), 0
	for h := range w.based.Session(id) {
		switch key := string(h.JSON); {
		case within[key] > 0:
			within[key]--
		case spanned(w.filedUnder(h.Line)):
			unread++
		}
	}
	return unread
}

func (w *spread) leftBehind(now time.Time, id string, spans []ledger.Span) int {
	left := 0
	for _, date := range w.filedDates() {
		stop, spanned := stopOn(spans, date)
		if !spanned {
			continue
		}
		lines := w.filedLines(date)
		if !slices.ContainsFunc(lines, func(l ledger.Line) bool { return l.Session == id && isRequest(&l) }) {
			continue
		}
		run := 0
		for i, l := range slices.Backward(lines) {
			run++
			if !endedBy(&l).Before(stop) {
				run = 0
			}
			if run == readBackRun {
				left += len(slices.DeleteFunc(slices.Clone(lines[:i]), func(l ledger.Line) bool { return l.Session != id || l.At.After(now) }))
				break
			}
		}
	}
	return left
}

func endedBy(l *ledger.Line) time.Time {
	return l.At.Add(time.Duration(max(l.TotalMS, 0)) * time.Millisecond)
}

func stopOn(spans []ledger.Span, date string) (stop time.Time, spanned bool) {
	for _, s := range spans {
		if first, last := dayfile.DatesBounds(s.From, s.To); first <= date && date <= last && (!spanned || s.From.Before(stop)) {
			stop, spanned = s.From, true
		}
	}
	return stop, spanned
}

func (w *spread) filedLines(date string) []ledger.Line {
	w.t.Helper()
	data, err := os.ReadFile(w.dayPath(date))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var lines []ledger.Line
	for row := range bytes.Lines(data) {
		var l ledger.Line
		if err := json.Unmarshal(row, &l); err != nil {
			w.t.Fatalf("%s: a line filed on %s won't read: %v", w.name, date, err)
		}
		lines = append(lines, l)
	}
	return lines
}

func (w *spread) turnOf(m moment, o openedPage, shape turnShape) (openedPage, int, *turnTally, bool) {
	turns := o.raw.worked(o.live).tally.turns
	i := len(turns) - 1
	for i >= 0 && !shape.is(w, m, o, turns[i]) {
		i--
	}
	if i < 0 {
		return openedPage{}, 0, nil, false
	}
	if !shape.pends {
		return o, i + 1, turns[i], true
	}
	o = w.pendingOf(m, o, turns[i].prompt)
	tally := o.raw.worked(o.live).tally
	n, ok := tally.prompts[turns[i].prompt]
	return o, n + 1, tally.turns[n], ok && tally.turns[n].pending
}

func (w *spread) pendingOf(m moment, o openedPage, prompt string) openedPage {
	told := Told{
		Request: "pending", Session: o.id, Model: foldOpus, Account: "work", Prompt: prompt, Class: ledger.ClassMain, Sent: m.now.Add(-10 * time.Minute),
	}
	told.Heard = told.Sent
	s := Stream{Live: true, Requests: map[string]Told{told.Request: told}}
	read := readingThrough(w.based)
	return openedPage{
		id: o.id, got: read.got, live: PageLive{Routed: Routed(m.running, o.id), Stream: s.Of(o.id), Now: m.now},
		based: ReadPage(read, o.id, s, w.prices.read, 0, m.now), raw: ReadPage(m.raw, o.id, s, w.prices.read, 0, m.now),
	}
}

func (w *spread) sameTurn(m moment, o openedPage, n int, t *turnTally) bool {
	w.t.Helper()
	noted := readingTurn(w.based)
	based, raw := turnRead(o.based, n, o.live, noted), turnRead(o.raw, n, o.live, everyLine{l: w.raw})
	w.alike(m.now, fmt.Sprintf("%s's page, its turn %d open", o.id, n), shownPageOf(based, o.live), shownPageOf(raw, o.live))
	from, through, today := Today(t.started.Add(-arrivesWithin)).Date, Today(m.now).Date, Today(m.now).Date
	if !t.pending {
		through = Today(t.last.end).Date
	}
	return slices.ContainsFunc(daysFromRows(noted), func(date string) bool { return from <= date && date <= through && date < today })
}
