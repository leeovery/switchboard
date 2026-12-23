package views

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// In each choice, none ticked keeps every one, so the zero LogFilter shows
// every line.
type LogFilter struct {
	// By whole id, a line's session being the one it counts toward. A line with
	// none, as a quota check has no session, is kept by no tick.
	Accounts, Models, Sessions []string
	Kinds                      []RowKind
	Failed                     bool
}

func LogOpening() LogFilter {
	return LogFilter{Kinds: []RowKind{RowRequest}}
}

var rowKinds = [...]RowKind{RowRequest, RowCheck, RowCount}

func (f LogFilter) Equal(o LogFilter) bool {
	return slices.Equal(f.Accounts, o.Accounts) && slices.Equal(f.Models, o.Models) && slices.Equal(f.Sessions, o.Sessions) &&
		slices.Equal(f.Kinds, o.Kinds) && f.Failed == o.Failed
}

// No summary counts a day's failures, so the failed of no session can't bound
// how far back to read.
func (f LogFilter) Reach() (LogFilter, bool) {
	return f, !f.Failed || len(f.Sessions) > 0
}

// "" where no day may hold one.
func (f LogFilter) KeptFrom(summaries []ledger.Summary) string {
	from := ""
	for _, s := range summaries {
		if f.mayKeep(s) && (from == "" || s.Day < from) {
			from = s.Day
		}
	}
	return from
}

// A summary that doesn't name every session it counts may hold any session's.
func (f LogFilter) mayKeep(s ledger.Summary) bool {
	for _, a := range s.Accounts {
		if !ticked(f.Accounts, a.Account) {
			continue
		}
		for _, m := range a.Models {
			if ticked(f.Models, m.Model) && f.keepsKindOf(m) && (tickedAny(f.Sessions, m.SessionIDs) || m.Unnamed() > 0) {
				return true
			}
		}
	}
	return false
}

func (f LogFilter) keepsKindOf(m ledger.ModelDay) bool {
	return m.Requests() > 0 && ticked(f.Kinds, RowRequest) || m.Checks > 0 && ticked(f.Kinds, RowCheck) || m.Counts > 0 && ticked(f.Kinds, RowCount)
}

// A day the stream tells of a request on is read whole, so its line is read
// whatever f keeps.
func (f LogFilter) ThroughOn(s Stream, date string) LogFilter {
	if tellsOfLineOn(s, date) {
		return LogFilter{}
	}
	return f.through()
}

func tellsOfLineOn(s Stream, date string) bool {
	for _, t := range s.Requests {
		if slices.ContainsFunc(t.linedOn(), func(day LedgerDay) bool { return day.Date == date }) {
			return true
		}
	}
	return false
}

// Kinds are dropped: they choose little, and changing one then never asks a
// read.
func (f LogFilter) through() LogFilter {
	if f.whole() {
		return LogFilter{}
	}
	f.Kinds = nil
	return f
}

func (f LogFilter) whole() bool {
	return len(f.Accounts) == 0 && len(f.Models) == 0 && len(f.Sessions) == 0 && !f.Failed
}

// A day held through f answers for o only if o keeps nothing f dropped.
func (f LogFilter) serves(o LogFilter) bool {
	return choiceWithin(o.Accounts, f.Accounts) && choiceWithin(o.Models, f.Models) && choiceWithin(o.Sessions, f.Sessions) && (!f.Failed || o.Failed)
}

func choiceWithin[T comparable](choice, other []T) bool {
	return len(other) == 0 || len(choice) > 0 && !slices.ContainsFunc(choice, func(one T) bool { return !slices.Contains(other, one) })
}

func (f LogFilter) joined(o LogFilter) LogFilter {
	return LogFilter{
		Accounts: choicesJoined(f.Accounts, o.Accounts), Models: choicesJoined(f.Models, o.Models), Sessions: choicesJoined(f.Sessions, o.Sessions),
		Failed: f.Failed && o.Failed,
	}.through()
}

func choicesJoined[T comparable](choice, other []T) []T {
	if len(choice) == 0 || len(other) == 0 {
		return nil
	}
	joined := slices.Clone(choice)
	for _, one := range other {
		if !slices.Contains(joined, one) {
			joined = append(joined, one)
		}
	}
	return joined
}

// A day's lines may sit in the files either side of it, so their summaries are
// asked too.
func (f LogFilter) mayKeepOn(l LedgerDates, date string) bool {
	if f.whole() {
		return true
	}
	day, ok := dayfile.DayBounds(date)
	return ok && slices.ContainsFunc(l.DaysOn(day.FileDates()), f.through().mayKeep)
}

func (f LogFilter) hiding(r *RequestRow) hidden {
	switch {
	case !f.chose(r):
		return hiddenChosen
	case !ticked(f.Kinds, r.Kind):
		return hiddenKind
	}
	return notHidden
}

func (f LogFilter) chose(r *RequestRow) bool {
	return f.chosen(rowChoice{account: r.Account, model: r.Model, session: r.CountedSession, failed: r.Failed})
}

func (f LogFilter) keeps(rec *lineRecord) bool {
	return f.whole() || f.chosen(rec.choice())
}

func (f LogFilter) chosen(c rowChoice) bool {
	return ticked(f.Accounts, c.account) && ticked(f.Models, c.model) && ticked(f.Sessions, c.session) && (!f.Failed || c.failed)
}

type rowChoice struct {
	account, model, session string
	failed                  bool
}

func (r *rowRecord) choice() rowChoice {
	return rowChoice{account: r.account, model: r.model, session: r.countedSession, failed: r.ending().Failed()}
}

func (r *rowRecord) ending() ledger.Ending {
	return ledger.Ending{Status: r.status, Canceled: r.canceled, CutOff: r.cutOff, Broken: r.broken}
}

type hidden int

const (
	notHidden hidden = iota
	hiddenKind
	hiddenChosen
)

// Every count but Shown is the day's whatever the filter.
type LogCount struct {
	Requests, Checks, Counts int
	// Failed is 400 and over, no answer, broken off, cut off or lost, never
	// canceled.
	Failed                     int
	Models, Accounts, Sessions map[string]int
	Shown                      int
	byKind                     [len(rowKinds)]int
	chosen                     int
}

func (c LogCount) Lines() int {
	return c.Requests + c.Checks + c.Counts
}

func (c LogCount) ModelsListed(ticked []string) []string {
	asked := slices.SortedFunc(maps.Keys(c.Models), func(a, b string) int {
		return cmp.Or(c.Models[b]-c.Models[a], strings.Compare(a, b))
	})
	return append(asked, notAmong(ticked, asked)...)
}

func RowKinds() []RowKind {
	return slices.Clone(rowKinds[:])
}

func (c LogCount) Hidden() int {
	return c.Lines() - c.Shown
}

// None where a choice other than a kind hides any line.
func (c LogCount) HiddenBy() []RowKind {
	if c.chosen > 0 {
		return nil
	}
	var by []RowKind
	for _, k := range rowKinds {
		if c.byKind[k] > 0 {
			by = append(by, k)
		}
	}
	return by
}

func (c *LogCount) add(r *RequestRow, hid hidden) {
	c.count(r)
	switch hid {
	case notHidden:
		c.Shown++
	case hiddenKind:
		c.byKind[r.Kind]++
	case hiddenChosen:
		c.chosen++
	}
}

func (c *LogCount) count(r *RequestRow) {
	switch r.Kind {
	case RowCheck:
		c.Checks++
	case RowCount:
		c.Counts++
	default:
		c.Requests++
	}
	if r.Failed {
		c.Failed++
	}
	c.Models, c.Accounts, c.Sessions = tally(c.Models, r.Model), tally(c.Accounts, r.Account), tally(c.Sessions, r.CountedSession)
}

func (c LogCount) cloned() LogCount {
	c.Models, c.Accounts, c.Sessions = maps.Clone(c.Models), maps.Clone(c.Accounts), maps.Clone(c.Sessions)
	return c
}

func tally(counted map[string]int, id string) map[string]int {
	if id == "" {
		return counted
	}
	if counted == nil {
		counted = make(map[string]int)
	}
	counted[id]++
	return counted
}
