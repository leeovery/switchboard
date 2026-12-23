package views

import (
	"cmp"
	"iter"
	"slices"
	"sort"
	"strings"
	"time"
)

type LogSources struct {
	From   time.Time
	Oldest OldestDay
	Read   LogRead
	Stream Stream
	Totals []DayTotals
	Filter LogFilter
	Now    time.Time
}

// The stream's rows lie over the read's lines, which are never copied.
type LogTable struct {
	lines    LogLines
	sections []tableSection
	oldest   *OldestDay
	n        int
	counts   map[string]LogCount
	awaited  []LedgerDay
	told     []LineKey
}

// start counts from after the oldest day's line.
type tableSection struct {
	start int
	day   LedgerDay
	rule  *DayRule
	rows  chunked[*loggedLine]
	told  []toldPlaced
	n     int
}

type toldPlaced struct {
	placedRow
	// The stream's row comes before the line at this place among the day's.
	before int
}

type LogLine struct {
	Row    RequestRow
	Rule   *DayRule
	Oldest *OldestDay
	logged *loggedLine
	record *lineRecord
	day    LedgerDay
	place  time.Time
}

type DayRule struct {
	Ended, Began LedgerDay
	Totals       DayTotals
}

type dayRules map[string]DayTotals

func dayRulesOf(totals []DayTotals) dayRules {
	rules := make(dayRules, len(totals))
	for _, t := range totals {
		rules[t.Date] = t
	}
	return rules
}

func (r dayRules) between(ended, began LedgerDay) *DayRule {
	totals := r[ended.Date]
	totals.Date = ended.Date
	return &DayRule{Ended: ended, Began: began, Totals: totals}
}

func (t LogTable) Len() int {
	return t.n
}

func (t LogTable) Line(i int) LogLine {
	if t.oldest != nil {
		if i == 0 {
			return LogLine{Oldest: t.oldest}
		}
		i--
	}
	k := sort.Search(len(t.sections), func(k int) bool { return t.sections[k].start > i }) - 1
	return t.sections[k].line(i - t.sections[k].start)
}

func (t LogTable) All() iter.Seq2[int, LogLine] {
	return func(yield func(int, LogLine) bool) {
		at := 0
		if t.oldest != nil {
			if !yield(0, LogLine{Oldest: t.oldest}) {
				return
			}
			at = 1
		}
		for _, s := range t.sections {
			for o := range s.n {
				if !yield(at+s.start+o, s.line(o)) {
					return
				}
			}
		}
	}
}

func (s tableSection) line(o int) LogLine {
	if s.rule != nil {
		if o == 0 {
			return LogLine{Rule: s.rule}
		}
		o--
	}
	before := 0
	for k, p := range s.told {
		switch at := p.before + k; {
		case at == o:
			return LogLine{Row: p.row, day: p.day, place: p.place}
		case at > o:
			return s.lined(o - before)
		}
		before++
	}
	return s.lined(o - before)
}

func (s tableSection) lined(i int) LogLine {
	l := s.rows.at(i)
	return LogLine{Row: l.row, logged: l, day: s.day, place: l.place}
}

func (s tableSection) placeOf(i int) int {
	o := i
	if s.rule != nil {
		o++
	}
	for _, p := range s.told {
		if p.before > i {
			break
		}
		o++
	}
	return o
}

func (t LogTable) Filter() LogFilter {
	return t.lines.Filter()
}

// A line is filed under the day its request arrived, so a later day's lines
// never hold one for a request across midnight.
func (t LogTable) Awaited(before LedgerDay) []string {
	var dates []string
	for _, d := range t.awaited {
		if d.Start.Before(before.Start) {
			dates = append(dates, d.Date)
		}
	}
	return dates
}

func (t LogTable) Count(date string) LogCount {
	if c, ok := t.counts[date]; ok {
		return c
	}
	if i, ok := t.lines.dayAt(date); ok {
		return t.lines.days[i].count
	}
	return LogCount{}
}

type placedRow struct {
	row        RequestRow
	day, filed LedgerDay
	place      time.Time
}

// A row sits on the day its request arrived, as the ledger files it, or before
// its line comes, the day it was sent. Within the day it stays where it was
// sent, though its line's arrival is a moment earlier. A request the router
// answers itself is never on the stream.
func LogRows(src LogSources) LogTable {
	return LogLinesOf(LogLines{}, src).Rows(src)
}

// LogLines tables the read's lines alone, so what the stream tells rebuilds
// nothing of them. Days hold rows in chunks, so tabling a line copies a chunk,
// never the table.
type LogLines struct {
	read   LogRead
	filter LogFilter
	first  LedgerDay
	days   []tableDay
	copied int
}

type tableDay struct {
	day   LedgerDay
	rows  chunked[*loggedLine]
	count LogCount
}

// Catching up must give exactly what tabling the read afresh would.
func LogLinesOf(was LogLines, src LogSources) LogLines {
	first := Today(src.From)
	if !was.followedBy(src.Read, src.Filter, first) {
		return linesOf(src.Read, src.Filter, first)
	}
	return was.caughtUp(src.Read, first)
}

func (l LogLines) Filter() LogFilter {
	return l.filter
}

// Copied counts the chunks copied, for tests to hold the cost.
func (l LogLines) Copied() int {
	return l.copied
}

// Else they're tabled afresh: another read, as Refiltered makes, another
// filter, an earlier first day, or changes older than the read keeps.
func (l LogLines) followedBy(r LogRead, filter LogFilter, first LedgerDay) bool {
	switch {
	case l.read.grew == nil || l.read.grew != r.grew || !l.filter.Equal(filter) || first.Date < l.first.Date:
		return false
	case l.read.gen == r.gen:
		return true
	}
	return len(r.changes) > 0 && r.changes[0].gen <= l.read.gen+1
}

func linesOf(r LogRead, filter LogFilter, first LedgerDay) LogLines {
	l := LogLines{read: r, filter: filter, first: first}
	for _, d := range r.days {
		if d.day.Date < first.Date {
			continue
		}
		day := tableDay{day: d.day}
		var shown []*loggedLine
		for _, line := range d.lines.all() {
			hid := filter.hiding(&line.row)
			day.count.add(&line.row, hid)
			if hid == notHidden {
				shown = append(shown, line)
			}
		}
		slices.SortFunc(shown, placedOrder)
		day.rows = chunkedOf(shown)
		l.days = append(l.days, day)
	}
	return l
}

// New lines go in by placedOrder, as a fresh tabling would sort them. A retold
// line that is also new was tabled as retold, so it's passed over.
func (l LogLines) caughtUp(r LogRead, first LedgerDay) LogLines {
	was := l.read
	l.read, l.first = r, first
	l.days = slices.DeleteFunc(slices.Clone(l.days), func(d tableDay) bool {
		_, held := r.dayAt(d.day.Date)
		return !held || d.day.Date < first.Date
	})
	counted := make(map[string]bool)
	for _, d := range r.days {
		if d.day.Date < first.Date {
			continue
		}
		at := d.lines.search(func(line *loggedLine) bool { return line.seq > was.seq })
		for _, line := range d.lines.from(at) {
			l.tabled(d.day, line, counted)
		}
	}
	for _, c := range r.changes {
		if c.gen <= was.gen {
			continue
		}
		for _, line := range c.retold {
			if line.seq <= was.seq {
				l.retold(line)
			}
		}
	}
	return l
}

// l.days must be l's own. counted marks the days whose count has been cloned.
func (l *LogLines) tabled(day LedgerDay, line *loggedLine, counted map[string]bool) {
	i, held := l.dayAt(day.Date)
	if !held {
		l.days = slices.Insert(l.days, i, tableDay{day: day})
	}
	d := &l.days[i]
	if !counted[day.Date] {
		d.count, counted[day.Date] = d.count.cloned(), true
	}
	hid := l.filter.hiding(&line.row)
	d.count.add(&line.row, hid)
	if hid != notHidden {
		return
	}
	copied := d.rows.copied
	d.rows = d.rows.inserted(d.rows.search(placedAfter(line)), line)
	l.copied += d.rows.copied - copied
}

func (l *LogLines) retold(line *loggedLine) {
	i, held := l.dayAt(Today(line.row.At).Date)
	if !held || l.filter.hiding(&line.row) != notHidden {
		return
	}
	d := &l.days[i]
	// Retelling moves no row, so it's found where it sat, and known by its seq.
	at := d.rows.search(placedFrom(line))
	if at == d.rows.len() || d.rows.at(at).seq != line.seq {
		return
	}
	copied := d.rows.copied
	d.rows = d.rows.set(at, line)
	l.copied += d.rows.copied - copied
}

// Rows placed alike keep the order their lines were taken in, so catching up
// and tabling afresh agree.
func placedOrder(a, b *loggedLine) int {
	return cmp.Or(a.place.Compare(b.place), cmp.Compare(a.seq, b.seq))
}

func placedAfter(line *loggedLine) func(*loggedLine) bool {
	return func(o *loggedLine) bool { return placedOrder(o, line) > 0 }
}

func placedFrom(line *loggedLine) func(*loggedLine) bool {
	return func(o *loggedLine) bool { return placedOrder(o, line) >= 0 }
}

func (l LogLines) dayAt(date string) (int, bool) {
	return slices.BinarySearchFunc(l.days, date, func(d tableDay, date string) int { return strings.Compare(d.day.Date, date) })
}

func (l LogLines) Rows(src LogSources) LogTable {
	t := LogTable{lines: l, counts: make(map[string]LogCount)}
	if oldest := src.Oldest; oldest.reached(l.first) {
		t.oldest, t.n = &oldest, 1
	}
	told := t.toldOn(src)
	rules := dayRulesOf(src.Totals)
	var last *LedgerDay
	at := 0
	for _, date := range l.datesWith(told) {
		s := tableSection{day: dayOf(date), start: at}
		if i, held := l.dayAt(date); held {
			s.day, s.rows = l.days[i].day, l.days[i].rows
		}
		for _, p := range told[date] {
			s.told = append(s.told, toldPlaced{placedRow: p, before: s.rows.search(func(o *loggedLine) bool { return o.place.After(p.place) })})
		}
		s.n = s.rows.len() + len(s.told)
		if s.n == 0 {
			continue
		}
		if last != nil {
			s.rule, s.n = rules.between(*last, s.day), s.n+1
		}
		t.sections, at, last = append(t.sections, s), at+s.n, &s.day
	}
	t.n += at
	return t
}

// The stream's rows count on their days whether the filter shows them or not.
func (t *LogTable) toldOn(src LogSources) map[string][]placedRow {
	shown := make(map[string][]placedRow)
	for _, told := range toldAlone(src.Stream, src.Read, t.lines.first) {
		filed, _ := told.FiledOn()
		p := placedRow{row: toldRow(told, src.Now), day: toldOn(told), filed: filed, place: told.Sent}
		t.hold(p)
		// Cloned before the stream's rows are added: the lines' own count is reused.
		c, counted := t.counts[p.day.Date]
		if !counted {
			c = t.Count(p.day.Date).cloned()
		}
		hid := t.lines.filter.hiding(&p.row)
		c.add(&p.row, hid)
		t.counts[p.day.Date] = c
		if hid == notHidden {
			shown[p.day.Date] = append(shown[p.day.Date], p)
		}
	}
	return shown
}

func (l LogLines) datesWith(told map[string][]placedRow) []string {
	dates := make([]string, 0, len(l.days)+len(told))
	for _, d := range l.days {
		dates = append(dates, d.day.Date)
	}
	for date := range told {
		dates = append(dates, date)
	}
	slices.Sort(dates)
	return slices.Compact(dates)
}

func (t *LogTable) hold(p placedRow) {
	t.told = append(t.told, LineKey{id: p.row.Request, ran: runSpanOf(p.row), place: p.place})
	if p.row.Stage == RowEnded && !slices.ContainsFunc(t.awaited, func(d LedgerDay) bool { return d.Date == p.filed.Date }) {
		t.awaited = append(t.awaited, p.filed)
	}
}

// The stream's row stands only till the line is held, on any day it may be
// filed on, so a request never shows twice.
func (r LogRead) ShowsTold(t Told, first LedgerDay) bool {
	return !t.Sent.IsZero() && !r.holdsLineOf(t) && !toldOn(t).Start.Before(first.Start)
}

func toldOn(t Told) LedgerDay {
	return Today(t.Sent)
}

func toldAlone(s Stream, read LogRead, first LedgerDay) []Told {
	var alone []Told
	for t := range s.known() {
		if read.ShowsTold(t, first) {
			alone = append(alone, t)
		}
	}
	slices.SortFunc(alone, func(a, b Told) int { return cmp.Or(a.Sent.Compare(b.Sent), strings.Compare(a.Request, b.Request)) })
	return alone
}
