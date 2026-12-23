package views_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

type sidedLedger struct {
	ledger.Empty
	sides map[string]json.RawMessage
}

func (l sidedLedger) DaySide(date string, _ int) (json.RawMessage, bool) {
	side, ok := l.sides[date]
	return side, ok
}

func (l sidedLedger) FirstLinesDay(time.Time) (time.Time, error) {
	if len(l.sides) == 0 {
		return time.Time{}, fmt.Errorf("no day's lines: %w", fs.ErrNotExist)
	}
	start, _, _ := dayfile.Day(slices.Min(slices.Collect(maps.Keys(l.sides))))
	return start, nil
}

// Twice the sessions of the busiest year the frames draw.
func yearOfSides(b *testing.B, now time.Time) sidedLedger {
	b.Helper()
	l := sidedLedger{sides: make(map[string]json.RawMessage)}
	models := []string{opus, haiku, "claude-sonnet-5-5"}
	for day := now.AddDate(-1, 0, 0); day.Before(now); day = day.AddDate(0, 0, 1) {
		build := views.Digests{}.Day()
		for s := range 10 {
			id := fmt.Sprintf("%s-%02d", day.Format(time.DateOnly), s)
			for i, model := range models {
				build.Take(ledger.Line{
					At: day.Add(time.Duration(s*30+i) * time.Minute).UTC(), Request: fmt.Sprintf("%s-%d", id, i), Kind: ledger.KindMessage, Session: id,
					Dir: fmt.Sprintf("/code/project-%d", s%8), Model: model, Account: []string{"work", "side"}[i%2], Status: 200, Class: ledger.ClassMain,
					Usage: json.RawMessage(hourUsage),
				})
			}
		}
		built, err := build.Built()
		if err != nil {
			b.Fatal(err)
		}
		l.sides[dayfile.DateOf(day)] = built.Side
	}
	return l
}

func BenchmarkReadingAYearOfSessionDays(b *testing.B) {
	now := october(7, 13, 12)
	l := yearOfSides(b, now)
	for b.Loop() {
		views.ReadSessionDays(l, now.AddDate(-1, 0, 0), now, views.PoolRead{})
	}
}

func BenchmarkProjectsOverTwelveMonths(b *testing.B) {
	now := october(7, 13, 12)
	days := views.ReadSessionDays(yearOfSides(b, now), now.AddDate(-1, 0, 0), now, views.PoolRead{})
	in := projectsIn(views.LengthTwelveMonths.Now(), now)
	for b.Loop() {
		page := days.Projects(in)
		page.Project(page.Rows[0].Path)
	}
}

func BenchmarkSessionLogOverTwelveMonths(b *testing.B) {
	now := october(7, 13, 12)
	days := views.ReadSessionDays(yearOfSides(b, now), now.AddDate(-1, 0, 0), now, views.PoolRead{})
	in := projectsIn(views.LengthTwelveMonths.Now(), now)
	for b.Loop() {
		days.SessionLog(in)
	}
}

func busyLists(now time.Time) [2]views.SessionList {
	var listed []views.ListedSession
	for s := range 10 {
		listed = append(listed, listedRunning(fmt.Sprintf("%s-%02d", now.Format(time.DateOnly), s), fmt.Sprintf("/code/project-%d", s%8), ""))
	}
	asking := relisted(listed, listed[0].Session, views.Activity{Doing: views.Asking, Since: now, LastSeen: now})
	return [2]views.SessionList{{Sessions: listed}, {Sessions: asking}}
}

func BenchmarkProjectsLiveOverTwelveMonths(b *testing.B) {
	now := october(7, 13, 12)
	days := views.ReadSessionDays(yearOfSides(b, now), now.AddDate(-1, 0, 0), now, views.PoolRead{})
	lists := busyLists(now)
	page := days.Projects(projectsIn(views.LengthTwelveMonths.Now(), now, lists[0].Sessions...))
	project, _ := page.Project(page.Rows[0].Path)
	i := 0
	for b.Loop() {
		i++
		page, _ = page.Live(lists[i%2])
		project = page.ProjectLive(project)
	}
}

func BenchmarkSessionLogLiveOverTwelveMonths(b *testing.B) {
	now := october(7, 13, 12)
	days := views.ReadSessionDays(yearOfSides(b, now), now.AddDate(-1, 0, 0), now, views.PoolRead{})
	lists := busyLists(now)
	log := days.SessionLog(projectsIn(views.LengthTwelveMonths.Now(), now, lists[0].Sessions...))
	i := 0
	for b.Loop() {
		i++
		log, _ = log.Live(lists[i%2])
	}
}
