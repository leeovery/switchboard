package ledger

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/readings"
)

// It reads the ledger as it grows, for a caller that looks again and again: each look reads only
// what the files gained, and unchanged summaries are held. It must give exactly what a Reader
// reading whole gives. It's safe for concurrent use.
type Follower struct {
	days    days
	history *dayfile.Files
	now     func() time.Time
	body    int

	mu       sync.Mutex
	listing  heldListing[dayListing]
	readings heldListing[[]string]
	unlisted failing
	followed map[string]*followedDay
	heads    map[string]heldHead
	today    todaysLines
}

// body is the version of the digests' states it rests sessions on.
func NewFollower(stateDir string, now func() time.Time, caps Caps, body int, logger *slog.Logger, opts ...Option) *Follower {
	d, history := daysIn(stateDir, caps, logger)
	d.firstPool = optionsOf(opts).firstPool
	return &Follower{days: d, history: history, now: now, body: body, followed: make(map[string]*followedDay), heads: make(map[string]heldHead)}
}

// dir is how the directory looked before it was listed, nil if nothing is held.
type heldListing[T any] struct {
	dir   fs.FileInfo
	found T
	err   error
}

func (h *heldListing[T]) listed(path string, now time.Time, list func() (T, error)) (T, error) {
	dir, err := os.Stat(path)
	if err == nil && h.dir != nil && dayfile.SameAs(h.dir, dir) {
		return h.found, h.err
	}
	found, listErr := list()
	*h = heldListing[T]{found: found, err: listErr}
	// HFS+ keeps whole seconds, so a directory changed again within the second it was listed looks
	// unchanged: a listing of one changed in the last second isn't held.
	if err == nil && (listErr == nil || errors.Is(listErr, fs.ErrNotExist)) && now.Sub(dir.ModTime()) > time.Second {
		h.dir = dir
	}
	return found, listErr
}

func (f *Follower) listed(now time.Time) (dayListing, error) {
	return f.listing.listed(f.days.files.Dir, now, f.days.listed)
}

func (f *Follower) firstDay(now time.Time) (time.Time, error) {
	held, err := f.listed(now)
	if err != nil {
		return time.Time{}, err
	}
	start, _, _ := dayfile.Day(held.first)
	return start, nil
}

// fs.ErrNotExist if the ledger holds none.
func (f *Follower) FirstDay(now time.Time) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.firstDay(now)
}

var errNoLines = fmt.Errorf("the request ledger holds no day's lines: %w", fs.ErrNotExist)

// fs.ErrNotExist if there are none. A day with only a summary doesn't count.
func (f *Follower) FirstLinesDay(now time.Time) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	held, err := f.listed(now)
	if err == nil && len(held.lines) == 0 {
		err = errNoLines
	}
	if err != nil {
		return time.Time{}, err
	}
	start, _, _ := dayfile.Day(held.lines[0])
	return start, nil
}

func (f *Follower) readingsDates(now time.Time) ([]string, error) {
	return f.readings.listed(f.history.Dir, now, f.days.history.Dates)
}

// The summaries are shared with later calls: never change them.
func (f *Follower) Days(from time.Time) []Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	reachOf := f.days.reaching(func() ([]string, error) { return f.readingsDates(now) }, &f.unlisted)
	dates := f.dates(from, now)
	summaries := make([]Summary, len(dates))
	for i, date := range dates {
		summaries[i] = f.summaryOf(date, now, reachOf)
	}
	return summaries
}

// Only those days' files are looked at. Dates before the ledger's first day, or after today, are
// left out.
func (f *Follower) DaysOn(dates []string) []Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	reachOf := f.days.reaching(func() ([]string, error) { return f.readingsDates(now) }, &f.unlisted)
	var summaries []Summary
	for _, date := range f.datesOn(dates, now) {
		summaries = append(summaries, f.summaryOf(date, now, reachOf))
	}
	return summaries
}

// false if a day has files but no summary that stands, as today's never has: none is summarised
// from its lines. A day with no files needs none.
func (f *Follower) DaysHeldOn(dates []string) ([]Summary, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var held []Summary
	for _, date := range f.datesOn(dates, f.now()) {
		switch d := f.follow(date); {
		case d.stands:
			held = append(held, *d.held)
		case !d.look.none:
			return nil, false
		}
	}
	return held, true
}

// The caller holds f.mu.
func (f *Follower) datesOn(dates []string, now time.Time) []string {
	return datesFrom(dates, func(from time.Time) time.Time { return f.start(from, now) }, now)
}

// Nothing if the earliest isn't a date.
func datesFrom(dates []string, start func(from time.Time) time.Time, now time.Time) []string {
	wanted := slices.Compact(slices.Sorted(slices.Values(dates)))
	if len(wanted) == 0 {
		return nil
	}
	from, _, ok := dayfile.Day(wanted[0])
	if !ok {
		return nil
	}
	first, today := dayfile.DateOf(start(from)), dayfile.DateOf(now)
	return slices.DeleteFunc(wanted, func(date string) bool { return date < first || date > today })
}

func (f *Follower) dates(from, now time.Time) []string {
	return dayfile.Span(f.start(from, now), now)
}

// For today it doesn't look at the ledger.
func (f *Follower) start(from, now time.Time) time.Time {
	if dayfile.DayStart(from.Local(), 0).Equal(dayfile.DayStart(now.Local(), 0)) {
		return now
	}
	first, err := f.firstDay(now)
	return f.days.startFrom(first, err, from, now)
}

func (f *Follower) summaryOf(date string, now time.Time, reachOf func(date string) reach) Summary {
	d := f.follow(date)
	if d.stands {
		return *d.held
	}
	live := d.liveDay(f)
	live.read(f.days.logger)
	return live.summary(f, d.held, now, reachOf(date).reads(d.look.none))
}

func (f *Follower) names(date string, wanted map[string]bool) bool {
	return len(f.naming(date, wanted)) > 0
}

// It never reads the readings history, which names no session.
func (f *Follower) naming(date string, wanted map[string]bool) map[string]bool {
	d := f.follow(date)
	if d.stands {
		return d.held.naming(wanted)
	}
	live := d.liveDay(f)
	live.read(f.days.logger)
	named := live.naming(wanted)
	if d.held != nil {
		maps.Copy(named, d.held.naming(wanted))
	}
	return named
}

func (f *Follower) follow(date string) *followedDay {
	d, ok := f.followed[date]
	if !ok {
		d = &followedDay{date: date}
		f.followed[date] = d
	}
	if l := f.days.lookAt(date); !d.looked || !l.same(d.look) {
		f.standing(d, l)
	}
	return d
}

// held is nil if there's no summary that reads. exact is whether the files hold exactly the lines
// held counts. live is kept while held doesn't stand, or stands only by a count.
type followedDay struct {
	date   string
	look   look
	looked bool
	held   *Summary
	stands bool
	exact  bool
	live   *liveDay
}

func (d *followedDay) liveDay(f *Follower) *liveDay {
	if d.live == nil {
		d.live = &liveDay{date: d.date, lines: tailed[Line]{Tail: dayfile.NewTail(f.days.files, d.date, lineIn), date: d.date}, tally: make(tally)}
	}
	return d.live
}

// If only a count tells, the live lines read for it are kept, to count again as they grow. If the
// files can't be looked at, the summary is taken as it stands.
func (f *Follower) standing(d *followedDay, l look) {
	d.look, d.looked = l, true
	d.held, d.stands, d.exact = nil, false, false
	held, ok := f.days.readable(d.date)
	if !ok {
		return
	}
	d.held = &held.Summary
	stands, told, err := l.tells(held)
	switch {
	case err != nil:
		f.days.logger.Warn("can't read the request ledger", "day", d.date, "error", err)
		d.stands = true
	case told:
		d.stands, d.exact = stands, stands && !l.none
	default:
		d.stands, d.exact = d.liveDay(f).counting(f.days.logger, held.Lines)
		return
	}
	if d.stands {
		d.live = nil
	}
}

// summary is nil if there's none or it can't be looked at. none reports a day with no files. err is
// why they couldn't be looked at.
type look struct {
	summary fs.FileInfo
	files   dayfile.DayStat
	none    bool
	err     error
}

func (d days) lookAt(date string) look {
	var l look
	if info, err := os.Stat(SummaryFile(d.files.Dir, date)); err == nil {
		l.summary = info
	}
	l.files, l.err = d.files.Stat(date)
	if errors.Is(l.err, fs.ErrNotExist) {
		l.none, l.err = true, nil
	}
	return l
}

// held is false if the digest didn't read, so it isn't tried again until its file changes.
type heldHead struct {
	file fs.FileInfo
	head DigestHead
	held bool
}

// The caller holds f.mu.
func (f *Follower) digestHead(date string) (DigestHead, bool) {
	file, err := os.Stat(digestFile(f.days.files.Dir, date))
	if err != nil {
		delete(f.heads, date)
		return DigestHead{}, false
	}
	if held, ok := f.heads[date]; ok && dayfile.SameAs(held.file, file) {
		return held.head, held.held
	}
	head, err := f.days.digestHead(date, f.body)
	f.heads[date] = heldHead{file: file, head: head, held: err == nil}
	return head, err == nil
}

func (l look) same(other look) bool {
	return dayfile.SameAs(l.summary, other.summary) && l.none == other.none && (l.err == nil) == (other.err == nil) &&
		l.files.PlainSize == other.files.PlainSize && l.files.CompressedSize == other.files.CompressedSize &&
		l.files.CompressedModified.Equal(other.files.CompressedModified)
}

// told is false if only a count of the day's lines can tell.
func (l look) tells(held stamped) (stands, told bool, err error) {
	switch {
	case l.err != nil:
		return false, false, l.err
	case l.none || unchanged(held.Day, l.files, held.stamp):
		return true, true, nil
	}
	stands, told = standsUncounted(held.Summary, l.files)
	return stands, told, nil
}

// tallied counts the lines that read. history is nil until it's first wanted.
type liveDay struct {
	date    string
	lines   tailed[Line]
	tally   tally
	tallied int
	history *readings.Day
}

// false if a file couldn't be opened.
func (d *liveDay) read(logger *slog.Logger) bool {
	return d.lines.read(logger, func() { d.tally, d.tallied = make(tally), 0 }, func(l Line) {
		d.tally.line(&l)
		d.tallied++
	})
}

// The last line, still being written, counts too.
func (d *liveDay) naming(wanted map[string]bool) map[string]bool {
	named := make(map[string]bool)
	for _, a := range d.tally {
		for _, w := range a.pools {
			for id := range w.sessions {
				if wanted[id] {
					named[id] = true
				}
			}
		}
	}
	if cut, ok := d.lines.Cut(); ok && wanted[cut.CountedSession()] {
		named[cut.CountedSession()] = true
	}
	return named
}

// If the files can't all be read, it reports no more, but not exactly: the summary is taken as it
// is.
func (d *liveDay) counting(logger *slog.Logger, held int) (noMore, exactly bool) {
	if !d.read(logger) {
		return true, false
	}
	lines, _ := d.lines.Lines()
	return lines <= held, lines == held
}

// The last line, still being written, counts if it reads as one, as a whole read would count it.
// Minutes and resets move on with asOf.
func (d *liveDay) summary(f *Follower, held *Summary, asOf time.Time, reads bool) Summary {
	t, n := d.tally.clone(), d.tallied
	if cut, ok := d.lines.Cut(); ok {
		t.line(&cut)
		n++
	}
	lines, _ := d.lines.Lines()
	read := func() iter.Seq[readings.Reading] {
		if !reads {
			return readNone
		}
		if d.history == nil {
			start, end, _ := dayfile.Day(d.date)
			d.history = readings.NewDay(f.history, start.Add(-readingsBefore), start, end)
		}
		return slices.Values(d.history.Read())
	}
	made := t.day(d.date, n, read, held, f.days.caps, asOf)
	made, held = f.days.fitted(made, held)
	return made.made(lines, held)
}

// warned is how many unread lines were last warned of.
type tailed[T any] struct {
	*dayfile.Tail[T]
	date   string
	warned int
}

func (t *tailed[T]) read(logger *slog.Logger, afresh func(), take func(T)) bool {
	ok := t.Read(afresh, take)
	_, unread := t.Lines()
	if unread > t.warned {
		logger.Warn("request ledger lines unread", "day", t.date, "lines", unread)
	}
	t.warned = unread
	return ok
}

// The zero Mark has read nothing.
type Mark struct {
	gen, read int
}

// It gives today's lines since mark, oldest first. If afresh, they're all of today's, and the
// caller drops what it had: the day turned, or a file was replaced or shrunk. Asking lets go of the
// lines before mark, so an earlier mark is answered afresh too. A line cut short is given once it's
// whole. JSON isn't set.
func (f *Follower) Today(mark Mark) (lines []Held, next Mark, afresh bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &f.today
	t.read(f.days, f.now())
	given, afresh := t.since(f.days, mark)
	slices.SortFunc(given, byArrival)
	lines = make([]Held, len(given))
	for i, a := range given {
		lines[i] = a.Held
	}
	return lines, t.mark(), afresh
}

// It's read whole at each call, with the days either side, as a change of time zone, or a request
// over midnight, files a line under another date. JSON isn't set.
func (f *Follower) Day(date string) []Held {
	var lines []Held
	f.days.day(date, f.now(), func(h filedHeld) bool {
		lines = append(lines, h.Held)
		return true
	}, nil)
	return lines
}

// given are the lines given and still held, base how many before them were let go. pending arrived
// later than now, as by a clock set back. gen counts the times all were given afresh.
type todaysLines struct {
	start   time.Time
	files   map[string]*arrivals
	given   []*placed
	base    int
	pending []*placed
	gen     int
}

// taken counts every line read, kept those that arrived today.
type arrivals struct {
	tailed[Held]
	taken, kept int
}

// place is the line's place in its day's files.
type placed struct {
	Held
	date  string
	place int
}

func byArrival(a, b *placed) int {
	return cmp.Or(a.At.Compare(b.At), strings.Compare(a.date, b.date), cmp.Compare(a.place, b.place))
}

func (t *todaysLines) read(d days, now time.Time) {
	if t.turn(now) {
		t.begin(d, now)
		return
	}
	var gained []*placed
	for _, date := range dayfile.Dates(t.start, now) {
		read, afresh := t.file(d, date).read(d.logger, t.start)
		if afresh {
			t.begin(d, now)
			return
		}
		gained = append(gained, read...)
	}
	t.give(append(gained, t.pending...), now)
}

// A clock set back turns the day too.
func (t *todaysLines) turn(now time.Time) bool {
	start := dayfile.DayStart(now.Local(), 0)
	if start.Equal(t.start) {
		return false
	}
	t.start = start
	return true
}

func (t *todaysLines) file(d days, date string) *arrivals {
	file, ok := t.files[date]
	if !ok {
		file = &arrivals{Tail: dayfile.NewTail(d.files, date, lineHeldIn), date: date}
		t.files[date] = file
	}
	return file
}

func lineHeldIn(data []byte) (Held, bool) {
	line, ok := lineIn(data)
	if !ok {
		return Held{}, false
	}
	return Held{Line: line}, true
}

// afresh is false if the files had given nothing: there's nothing to let go of.
func (a *arrivals) read(logger *slog.Logger, start time.Time) (gained []*placed, afresh bool) {
	a.tailed.read(logger, func() {
		afresh = a.kept > 0
		a.taken, a.kept, gained = 0, 0, nil
	}, a.placing(start, &a.taken, func(line *placed) {
		gained = append(gained, line)
		a.kept++
	}))
	return gained, afresh
}

// A line's place must be the same however it's read, so every line counts.
func (a *arrivals) placing(start time.Time, taken *int, keep func(*placed)) func(Held) {
	return func(h Held) {
		if !h.At.Before(start) {
			keep(&placed{Held: h, date: a.date, place: *taken})
		}
		*taken++
	}
}

// It reads only as far as the files were read, but for the places held reports. If it can't get
// that far, the files are read afresh next time.
func (a *arrivals) readAgain(d days, start time.Time, held func(place int) bool) []*placed {
	if a.kept == 0 {
		return nil
	}
	var lines []*placed
	read := 0
	take := a.placing(start, &read, func(line *placed) {
		if !held(line.place) {
			lines = append(lines, line)
		}
	})
	_, _, err := dayfile.ReadDay(d.files, a.date, lineHeldIn, func(h Held) bool {
		take(h)
		return read < a.taken
	})
	if err != nil {
		d.logger.Warn("can't read the request ledger", "day", a.date, "error", err)
	}
	if err != nil || read < a.taken {
		a.Tail = dayfile.NewTail(d.files, a.date, lineHeldIn)
	}
	return lines
}

// Unread lines already warned of aren't warned of again.
func (t *todaysLines) begin(d days, now time.Time) {
	was := t.files
	t.files = make(map[string]*arrivals)
	var all []*placed
	for _, date := range dayfile.Dates(t.start, now) {
		file := t.file(d, date)
		if before, ok := was[date]; ok {
			file.warned = before.warned
		}
		read, _ := file.read(d.logger, t.start)
		all = append(all, read...)
	}
	t.given, t.base, t.pending, t.gen = nil, 0, nil, t.gen+1
	t.give(all, now)
}

// A line from after now waits until its time comes.
func (t *todaysLines) give(lines []*placed, now time.Time) {
	t.pending = nil
	for _, line := range lines {
		if line.At.After(now) {
			t.pending = append(t.pending, line)
		} else {
			t.given = append(t.given, line)
		}
	}
}

func (t *todaysLines) since(d days, mark Mark) ([]*placed, bool) {
	from, afresh := mark.read, mark.gen != t.gen
	if afresh {
		from = 0
	}
	if !afresh && from >= t.base {
		t.letGo(from)
		return slices.Clone(t.given), false
	}
	var whole []*placed
	if from < t.base {
		whole = t.readAgain(d)
	}
	whole = append(whole, t.given...)
	t.letGo(t.base + len(t.given))
	return whole, true
}

func (t *todaysLines) letGo(read int) {
	if read > t.base {
		// Cloned: the array behind a slice would hold on to every line let go of.
		t.given, t.base = slices.Clone(t.given[read-t.base:]), read
	}
}

func (t *todaysLines) mark() Mark {
	return Mark{gen: t.gen, read: t.base + len(t.given)}
}

// Only as far as the files were read, whatever they gained since: the next read gives that, so each
// line comes once.
func (t *todaysLines) readAgain(d days) []*placed {
	type spot struct {
		date  string
		place int
	}
	held := make(map[spot]bool, len(t.given)+len(t.pending))
	for _, line := range slices.Concat(t.given, t.pending) {
		held[spot{line.date, line.place}] = true
	}
	var gone []*placed
	for date, file := range t.files {
		gone = append(gone, file.readAgain(d, t.start, func(place int) bool { return held[spot{date, place}] })...)
	}
	return gone
}

// Newest first, and read only as far back as the caller goes on. Only days naming the session are
// read, so its quota checks are missed on a day it did nothing else. Days after today are read too:
// no summary tells of them. Within spans, some lines from before may come as well.
func (f *Follower) Session(id string, within ...Span) iter.Seq[Held] {
	return func(yield func(Held) bool) {
		now := f.now()
		lines := newestFirst{take: yield}
		unread := 0
		defer func() {
			if unread > 0 {
				f.days.logger.Warn("request ledger lines unread", "lines", unread)
			}
		}()
		f.mu.Lock()
		dates := f.linesDates(now)
		f.mu.Unlock()
		wanted, stopOf := map[string]bool{id: true}, stopping(within)
		for _, date := range slices.Backward(dates) {
			start, end, _ := dayfile.Day(date)
			if stop, spanned := stopOf(date); spanned && (start.After(now) || f.namesLocked(date, wanted)) {
				unread += f.readSession(date, id, now, stop, &lines)
			}
			// No earlier day's file holds a line of a later day than this one.
			if !lines.handOn(end) {
				return
			}
		}
		lines.handOn(time.Time{})
	}
}

type Span struct {
	From, To time.Time
}

// Every day, if there are no spans.
func Spanning(spans []Span) func(date string) bool {
	stopOf := stopping(spans)
	return func(date string) bool {
		_, spanned := stopOf(date)
		return spanned
	}
}

// stop is the earliest From of the spans that reach the day. No spans: every day, with a zero stop,
// which means read whole.
func stopping(spans []Span) func(date string) (stop time.Time, spanned bool) {
	if len(spans) == 0 {
		return func(string) (time.Time, bool) { return time.Time{}, true }
	}
	type dated struct {
		first, last string
		from        time.Time
	}
	spanned := make([]dated, len(spans))
	for i, s := range spans {
		spanned[i].first, spanned[i].last = dayfile.DatesBounds(s.From, s.To)
		spanned[i].from = s.From
	}
	return func(date string) (stop time.Time, ok bool) {
		for _, d := range spanned {
			if d.first <= date && date <= d.last && (!ok || d.from.Before(stop)) {
				stop, ok = d.from, true
			}
		}
		return stop, ok
	}
}

// If the ledger can't be looked at, only today and the days either side.
func (f *Follower) linesDates(now time.Time) []string {
	first, err := f.firstDay(now)
	start, _, err := Begins(first, err, now)
	if err != nil {
		f.days.logger.Warn("can't read the request ledger", "dir", f.days.files.Dir, "error", err)
		start = now
	}
	return dayfile.Dates(start, now)
}

func (f *Follower) namesLocked(date string, wanted map[string]bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.names(date, wanted)
}

func (s Summary) naming(wanted map[string]bool) map[string]bool {
	ids, unnamed := s.named()
	return namingAmong(wanted, ids, unnamed)
}

// unnamed means the day may be of any session, as it counts some it doesn't name.
func (s Summary) named() (ids []string, unnamed bool) {
	for _, a := range s.Accounts {
		ids = append(ids, a.SessionIDs...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), s.Unnamed() > 0
}

// every: the day may be of any session.
func namingAmong(wanted map[string]bool, ids []string, every bool) map[string]bool {
	if every {
		return maps.Clone(wanted)
	}
	named := make(map[string]bool)
	for _, id := range ids {
		if wanted[id] {
			named[id] = true
		}
	}
	return named
}

// A zero stop reads the whole day forward. A pruned day gives none.
func (f *Follower) readSession(date, id string, now, stop time.Time, lines *newestFirst) (unread int) {
	read, unread, back, err := f.readSessionBack(date, id, now, stop)
	if back {
		lines.hold(date, read...)
	} else {
		_, unread, err = dayfile.ReadDay(f.days.files, date, sessionHeldIn(id), func(h Held) bool {
			if ofSession(&h, id, now) {
				lines.hold(date, h)
			}
			return true
		})
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.days.logger.Warn("can't read the request ledger", "day", date, "error", err)
	}
	return unread
}

// Lines are filed as requests end, so any that arrived after the stop lie after such a run. The run
// is this long because a clock stepped back can file some out of order.
const stopRun = 1000

// read is in the file's order. back is false, with nothing read, if stop is zero or the day can't
// be read back.
func (f *Follower) readSessionBack(date, id string, now, stop time.Time) (read []Held, unread int, back bool, err error) {
	if stop.IsZero() {
		return nil, 0, false, nil
	}
	run := 0
	_, unread, back, err = dayfile.ReadBack(f.days.files, date, sessionPeekedIn(id), func(p peeked) bool {
		if ofSession(&p.Held, id, now) {
			read = append(read, p.Held)
		}
		if p.endedBefore(stop) {
			run++
		} else {
			run = 0
		}
		return run < stopRun
	})
	slices.Reverse(read)
	return read, unread, back, err
}

func ofSession(h *Held, id string, now time.Time) bool {
	return h.Session == id && !h.At.After(now)
}

// Another session's line is read for its session alone, which is far quicker on a busy day. JSON is
// set only on the session's own.
func sessionHeldIn(id string) func(data []byte) (Held, bool) {
	kept := keptLineIn(map[string]bool{id: true})
	return func(data []byte) (Held, bool) {
		line, ok := kept(data)
		if !ok || line.Session != id {
			return Held{Line: line}, ok
		}
		return Held{Line: line, JSON: slices.Clone(data)}, true
	}
}

// timed is whether end could be told.
type peeked struct {
	Held
	end   time.Time
	timed bool
}

// Never, if its end can't be told.
func (p peeked) endedBefore(stop time.Time) bool {
	return p.timed && p.end.Before(stop)
}

// A negative time taken counts as 0, so a request never ends before it arrived.
func sessionPeekedIn(id string) func(data []byte) (peeked, bool) {
	held := sessionHeldIn(id)
	return func(data []byte) (peeked, bool) {
		var of struct {
			At      time.Time `json:"at"`
			TotalMS int64     `json:"total_ms"`
			Session string    `json:"session"`
		}
		if json.Unmarshal(data, &of) != nil {
			// Its time or arrival won't read, so it's read untimed.
			h, ok := held(data)
			return peeked{Held: h}, ok
		}
		p := peeked{end: of.At.Add(time.Duration(max(of.TotalMS, 0)) * time.Millisecond), timed: true}
		if of.Session != id {
			return p, true
		}
		var ok bool
		p.Held, ok = heldIn(data)
		return p, ok
	}
}

// A line is handed on once no later read can come before it. held counts every line, to place each.
type newestFirst struct {
	take  func(Held) bool
	lines []*placed
	held  int
}

func (n *newestFirst) hold(date string, read ...Held) {
	for _, h := range read {
		n.lines = append(n.lines, &placed{Held: h, date: date, place: n.held})
		n.held++
	}
}

func (n *newestFirst) handOn(until time.Time) bool {
	slices.SortFunc(n.lines, func(a, b *placed) int { return byArrival(b, a) })
	ready := slices.IndexFunc(n.lines, func(a *placed) bool { return a.At.Before(until) })
	if ready < 0 {
		ready = len(n.lines)
	}
	for _, a := range n.lines[:ready] {
		if !n.take(a.Held) {
			return false
		}
	}
	n.lines = slices.Delete(n.lines, 0, ready)
	return true
}
