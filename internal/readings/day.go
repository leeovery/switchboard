package readings

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// Day is a local day's readings, with what's carried in from before it, each
// Read reading only what the files gained. It isn't safe for concurrent use.
type Day struct {
	span  span
	carry func() carry
	files []*dayReadings
}

type span struct {
	from, start, end time.Time
}

type part int

const (
	outside part = iota
	before
	during
)

func (s span) of(r Reading) part {
	switch {
	case r.At.Before(s.from) || !r.At.Before(s.end):
		return outside
	case r.At.Before(s.start):
		return before
	}
	return during
}

type dayReadings struct {
	tail   *dayfile.Tail[Reading]
	before carry
	day    []Reading
}

// carry is what's carried in of the readings before a day. held are what's kept
// again after an earlier file's, to join them, and can be more than carried.
type carry interface {
	keep(r Reading)
	held() []Reading
	carried() []Reading
}

type lastRead map[window]Reading

func newLastRead() carry {
	return make(lastRead)
}

type window struct {
	account, key string
}

func (l lastRead) keep(r Reading) {
	w := window{account: r.Account, key: r.Key}
	if last, ok := l[w]; !ok || !r.At.Before(last.At) {
		l[w] = r
	}
}

func (l lastRead) held() []Reading {
	return slices.Collect(maps.Values(l))
}

func (l lastRead) carried() []Reading {
	return l.held()
}

// NewDay reads the day from start to end, carrying in the last reading of each
// window from from up to start.
func NewDay(files *dayfile.Files, from, start, end time.Time) *Day {
	return newDay(files, span{from: from, start: start, end: end}, newLastRead)
}

func newDay(files *dayfile.Files, s span, carry func() carry) *Day {
	d := &Day{span: s, carry: carry}
	for _, date := range dayfile.Dates(s.from, s.end) {
		d.files = append(d.files, &dayReadings{tail: dayfile.NewTail(files, date, In), before: carry()})
	}
	return d
}

// Read returns what's carried in from before the day, then the day's, each part
// oldest first. A file that can't be read is warned of and left out.
func (d *Day) Read() []Reading {
	kept, ofDay := d.carry(), 0
	for _, file := range d.files {
		file.read(d.span, d.carry)
		for _, r := range file.before.held() {
			kept.keep(r)
		}
		if cut, ok := file.tail.Cut(); ok && d.span.of(cut) == before {
			kept.keep(cut)
		}
		ofDay += len(file.day) + 1
	}
	day := make([]Reading, 0, ofDay)
	for _, file := range d.files {
		day = append(day, file.day...)
		if cut, ok := file.tail.Cut(); ok && d.span.of(cut) == during {
			day = append(day, cut)
		}
	}
	return then(kept.carried(), day)
}

// Carried returns what Day.Read would of the readings given, oldest first, for
// a reader that holds them itself.
func Carried(read iter.Seq[Reading], from, start, end time.Time) []Reading {
	return carriedBy(read, span{from: from, start: start, end: end}, newLastRead)
}

func carriedBy(read iter.Seq[Reading], s span, carry func() carry) []Reading {
	kept := carry()
	var day []Reading
	for r := range read {
		switch s.of(r) {
		case before:
			kept.keep(r)
		case during:
			day = append(day, r)
		}
	}
	return then(kept.carried(), day)
}

func then(carried, day []Reading) []Reading {
	read := append(slices.Grow(carried, len(day)), day...)
	slices.SortStableFunc(read[:len(carried)], byWindowRead)
	slices.SortStableFunc(read[len(carried):], func(a, b Reading) int { return a.At.Compare(b.At) })
	return read
}

func (f *dayReadings) read(s span, carry func() carry) {
	f.tail.Read(func() { f.before, f.day = carry(), nil }, func(r Reading) {
		switch s.of(r) {
		case before:
			f.before.keep(r)
		case during:
			f.day = append(f.day, r)
		}
	})
}

func byWindowRead(a, b Reading) int {
	return cmp.Or(a.At.Compare(b.At), strings.Compare(a.Account, b.Account), strings.Compare(a.Key, b.Key))
}
