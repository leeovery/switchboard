package viewstest

import (
	"encoding/json"
	"fmt"
	"iter"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

// DayMoment's Want has each local day from From's to Now's, oldest first.
type DayMoment struct {
	Name      string
	Lines     []ledger.Line
	Summaries []ledger.Summary
	From, Now time.Time
	Want      []DayFigures
}

// DayFigures' Worth is nil where no request was priced.
type DayFigures struct {
	Date                       string
	Requests, Sessions, Limits int
	Worth                      *ledger.Picodollars
}

// Caps have no reserves, and both windows count for every model.
var Caps = ledger.Caps{Shared: []string{fiveHour, week}}

// Each request is a million input tokens: $4 on Opus 5.5, $2 on Sonnet 5.5, $1
// on Haiku 4.5.
const (
	opus, sonnet, haiku = "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-4-5"
	aMillionIn          = `{"input_tokens":1000000}`
)

// DayMoments are dated around 7 October 2026, and London's clocks going back on
// 25 October.
func DayMoments() []DayMoment {
	on := func(day, hour, minute int) time.Time { return time.Date(2026, 10, day, hour, minute, 0, 0, time.Local) }
	return []DayMoment{
		summarisedDay(on),
		unsummarisedToday(on),
		linelessDay(on),
		checksAloneDay(on),
		outdatedSummary(on),
		acrossMidnightDay(on),
		fallingBackDay(),
	}
}

// The lines are pruned, so the summary alone tells of the day. A quota check
// isn't a request and is worth nothing; a request the router answered itself is
// one.
func summarisedDay(on func(day, hour, minute int) time.Time) DayMoment {
	pruned := []ledger.Line{
		request("r1", "s1", work, opus, on(6, 10, 0)),
		request("r2", "s2", work, sonnet, on(6, 11, 0)),
		request("r3", "s2", side, sonnet, on(6, 12, 0)),
		checked("r4", "s1", work, on(6, 12, 30)),
		unsent("r5", "s3", on(6, 13, 0)),
	}
	summary := summarised(pruned, on(7, 2, 0),
		limited(work, fiveHour, on(6, 14, 0)), limited(side, fiveHour, on(6, 15, 0)), limited(side, week, on(6, 16, 0)))
	return DayMoment{
		Name: "a summarised day, its lines pruned", Summaries: []ledger.Summary{summary},
		From: on(6, 0, 0), Now: on(7, 3, 0),
		Want: []DayFigures{
			{Date: "2026-10-06", Requests: 4, Sessions: 3, Limits: 3, Worth: worth(8)},
			{Date: "2026-10-07"},
		},
	}
}

func unsummarisedToday(on func(day, hour, minute int) time.Time) DayMoment {
	return DayMoment{
		Name: "today, unsummarised",
		Lines: []ledger.Line{
			request("t1", "s4", work, opus, on(7, 9, 0)),
			request("t2", "s4", work, opus, on(7, 9, 30)),
			request("t3", "s5", side, haiku, on(7, 10, 0)),
		},
		From: on(7, 0, 0), Now: on(7, 15, 0),
		Want: []DayFigures{{Date: "2026-10-07", Requests: 3, Sessions: 2, Worth: worth(9)}},
	}
}

func linelessDay(on func(day, hour, minute int) time.Time) DayMoment {
	return DayMoment{
		Name:  "a day with no lines",
		Lines: []ledger.Line{request("a1", "s1", work, opus, on(5, 18, 0)), request("a2", "s2", side, haiku, on(7, 8, 0))},
		From:  on(5, 0, 0), Now: on(7, 9, 0),
		Want: []DayFigures{
			{Date: "2026-10-05", Requests: 1, Sessions: 1, Worth: worth(4)},
			{Date: "2026-10-06"},
			{Date: "2026-10-07", Requests: 1, Sessions: 1, Worth: worth(1)},
		},
	}
}

func checksAloneDay(on func(day, hour, minute int) time.Time) DayMoment {
	return DayMoment{
		Name:  "a day of quota checks alone",
		Lines: []ledger.Line{checked("k1", "s1", work, on(7, 9, 0)), checked("k2", "s2", side, on(7, 9, 5))},
		From:  on(7, 0, 0), Now: on(7, 10, 0),
		Want: []DayFigures{{Date: "2026-10-07", Worth: worth(0)}},
	}
}

// b3 arrives before midnight and ends after the summary was written, so the day
// is summarised again, knowing no less than before.
func outdatedSummary(on func(day, hour, minute int) time.Time) DayMoment {
	lines := []ledger.Line{
		request("b1", "s1", work, opus, on(6, 10, 0)),
		request("b2", "s2", side, sonnet, on(6, 20, 0)),
	}
	late := request("b3", "s3", work, haiku, on(6, 23, 55))
	late.TotalMS = (90 * time.Minute).Milliseconds()
	return DayMoment{
		Name:      "a day whose summary is older than its last line",
		Lines:     append(slices.Clone(lines), late),
		Summaries: []ledger.Summary{summarised(lines, on(7, 1, 0), limited(work, fiveHour, on(6, 15, 0)))},
		From:      on(6, 0, 0), Now: on(7, 2, 0),
		Want: []DayFigures{
			{Date: "2026-10-06", Requests: 3, Sessions: 3, Limits: 1, Worth: worth(7)},
			{Date: "2026-10-07"},
		},
	}
}

func acrossMidnightDay(on func(day, hour, minute int) time.Time) DayMoment {
	late := request("c1", "s1", work, opus, on(6, 23, 59).Add(50*time.Second))
	late.TotalMS = (22 * time.Second).Milliseconds()
	return DayMoment{
		Name:  "a request across midnight",
		Lines: []ledger.Line{late, request("c2", "s2", side, sonnet, on(7, 9, 0))},
		From:  on(6, 0, 0), Now: on(7, 10, 0),
		Want: []DayFigures{
			{Date: "2026-10-06", Requests: 1, Sessions: 1, Worth: worth(4)},
			{Date: "2026-10-07", Requests: 1, Sessions: 1, Worth: worth(2)},
		},
	}
}

// time.Local puts both on one day in London, and in any zone with no midnight
// between them.
func fallingBackDay() DayMoment {
	first := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).Local()
	second := first.Add(time.Hour)
	return DayMoment{
		Name:  "two requests at 01:30 as the clocks go back",
		Lines: []ledger.Line{request("d1", "s1", work, opus, first), request("d2", "s2", side, sonnet, second)},
		From:  dayfile.DayStart(first, 0), Now: second.Add(time.Hour),
		Want: []DayFigures{{Date: dayfile.DateOf(first), Requests: 2, Sessions: 2, Worth: worth(6)}},
	}
}

func request(id, session, account, model string, at time.Time) ledger.Line {
	return ledger.Line{At: at, Request: id, Kind: ledger.KindMessage, Session: session, Model: model, Account: account,
		Reason: "new", Status: 200, Attempts: 1, TotalMS: 4000, Usage: json.RawMessage(aMillionIn)}
}

// checked spends a million tokens, as no real check does, so that pricing one
// would show in a day's worth.
func checked(id, session, account string, at time.Time) ledger.Line {
	return ledger.Line{At: at, Request: id, Kind: ledger.KindCheck, Session: session, Model: haiku, Account: account,
		Reason: "new", Status: 200, Attempts: 1, TotalMS: 300, Usage: json.RawMessage(aMillionIn)}
}

// unsent is a request the router answered itself: no account had room.
func unsent(id, session string, at time.Time) ledger.Line {
	return ledger.Line{At: at, Request: id, Kind: ledger.KindMessage, Session: session, Model: opus, Reason: "no account has room", Status: 429, TotalMS: 2}
}

type limit struct {
	account string
	limit   ledger.Limit
}

func limited(account, key string, at time.Time) limit {
	return limit{account: account, limit: ledger.Limit{Window: key, At: at.UTC()}}
}

func summarised(lines []ledger.Line, asOf time.Time, limits ...limit) ledger.Summary {
	date := dayfile.DateOf(lines[0].At)
	summary, err := ledger.Summarise(date, slices.Values(lines), noReadings, nil, Caps, asOf)
	if err != nil {
		panic(fmt.Sprintf("viewstest: %v", err))
	}
	for _, l := range limits {
		i := slices.IndexFunc(summary.Accounts, func(a ledger.AccountDay) bool { return a.Account == l.account })
		summary.Accounts[i].Limits = append(summary.Accounts[i].Limits, l.limit)
	}
	return summary
}

func noReadings(time.Time, time.Time) iter.Seq[readings.Reading] {
	return func(func(readings.Reading) bool) {}
}

func worth(n int) *ledger.Picodollars {
	w := ledger.Picodollars(n) * ledger.Dollar
	return &w
}
