package viewstest

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// RunwayMoment is what Runway is built from at a moment, the view it's shown
// in, and the figures wanted of its lanes.
type RunwayMoment struct {
	Name string
	// Doc is as the dashboard is given it, worked out.
	Doc status.Document
	Now time.Time
	// Readings are oldest first, with each window's run before the timeline and
	// those the dashboard read itself. Days are oldest first, with any before
	// the view that it carries in. A zero Kept means the history holds every
	// day shown; a zero Seen, that the dashboard read none itself.
	Readings []readings.Reading
	Days     []ledger.Summary
	Kept     time.Time
	Seen     time.Time
	// Key "" judges the week's window. A zero Day is live, not stepped back.
	Key        string
	Day        time.Time
	WeekStarts time.Weekday
	Columns    int
	// Want is by account id; "" is the pool's lane and the view as a whole.
	Want map[string]Figures
}

const fiveHourSpan = 22*time.Hour + 40*time.Minute

func (rm RunwayMoment) Timeline() views.Timeline {
	if rm.Key != fiveHour {
		return views.Stepped(rm.Day, rm.Now, rm.WeekStarts, rm.Columns)
	}
	return FiveHourTimeline(rm.Now, rm.Columns)
}

// FiveHourTimeline starts an hour before now, on its ten minutes in UTC.
func FiveHourTimeline(now time.Time, columns int) views.Timeline {
	start := now.Add(-time.Hour).Truncate(10 * time.Minute)
	return views.Timeline{Start: start, End: start.Add(fiveHourSpan), Columns: columns, Now: now}
}

func (rm RunwayMoment) From() views.LanesFrom {
	return views.LanesFrom{
		Moment: rm.Doc.At(rm.Now, claude.Policy()), Readings: rm.Readings, Days: rm.Days, Kept: rm.Kept, Seen: rm.Seen,
		Timeline: rm.Timeline(), Key: rm.Key,
	}
}

// Times read "15:04", with seconds only if not zero, a weekday if not Now's
// day ("Sun 21:00"), and "—" if zero; "" means the account has no lane. Cells
// and pool columns are runs, as "room 0-29" or "room 7". In a stretch, "~" is
// projected and "@5 5-20" is its column, then its columns.
const (
	FigureNow       = "now"
	FigureOf        = "of"
	FigurePool      = "pool"
	FigureDrawn     = "drawn"
	FigureComing    = "coming"
	FigureCells     = "cells"
	FigureStretches = "stretches"
	FigureResets    = "resets"
	FigureRoom      = "room"
	FigureUse       = "use"
)

func RunwayMoments() []RunwayMoment {
	return slices.Concat(
		weekResetBeforeRunwayRereads(), justAfterAFiveHourReset(), failedReads(), refusals(), holdsNoEventTells(), holdsEventsTell(), holdsTakenOver(), holdsChanging(), holdsAhead(),
		holdsOutlasted(), holdsCarriedIn(), routerSilent(), pools(), steppedBack(), liftedByHand(),
		[]RunwayMoment{liftedAsTheWeekResets()},
		[]RunwayMoment{tokenless(), restartedByHand(), capTurningToALimit(), twoLimitsClose(), runOutReachingTheCap(), modelsOwnLimit()},
		reservesRecorded(), framesMoments(),
	)
}

// Most moments judge the 5-hour at 14:42:07 on Thursday 1 October 2026, over
// 136 columns of 10 minutes from 13:40: column c's moment is 13:45 and 10c
// minutes, and now's is 6. A week's column is about 74 minutes.
const lanes = 136

func onThu(hour, minute, second int) time.Time {
	return time.Date(2026, 10, 1, hour, minute, second, 0, time.UTC)
}

func onWed(hour, minute, second int) time.Time {
	return time.Date(2026, 9, 30, hour, minute, second, 0, time.UTC)
}

var thursday = onThu(14, 42, 7)

func readEach(id string, at time.Time, windows ...quota.Window) []readings.Reading {
	return readings.Of(id, windows, at, readings.FromAnswer)
}

func routed(at time.Time, events []status.Event, accounts ...status.Account) status.Document {
	doc := readDoc(at, accounts...)
	doc.Events = numbered(events...)
	return doc.WorkedOut(claude.Policy())
}

func pinned(doc status.Document, at time.Time, ids ...string) status.Document {
	doc.Pin = status.Pin{Accounts: ids, Since: at}
	return doc.WorkedOut(claude.Policy())
}

func reserving(a status.Account, reserve float64) status.Account {
	a.Reserve = reserve
	return a
}

// rated sets the recent and fast rate alike, a share of the window an hour.
func rated(a status.Account, key string, rate float64, at time.Time) status.Account {
	a.Rates = append(slices.Clip(a.Rates), status.Rate{Window: key, Rate: rate, Since: at.Add(-30 * time.Minute), Fast: rate})
	return a
}

func sideOn(at time.Time) status.Account {
	return readAccount(side, at, window(fiveHour, 0.2, onThu(16, 50, 0)), window(week, 0.3, mondayTen))
}

var mondayTen = time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)

func sideRead() []readings.Reading {
	return slices.Concat(
		readEach(side, onThu(13, 0, 0), window(fiveHour, 0.1, onThu(16, 50, 0)), window(week, 0.3, mondayTen)),
		readEach(side, onThu(14, 41, 0), sideOn(onThu(14, 41, 0)).Windows...),
	)
}

func fiveHourAt(name string, doc status.Document, read []readings.Reading, want map[string]Figures) RunwayMoment {
	return RunwayMoment{Key: fiveHour, Name: name, Doc: doc, Now: thursday, Readings: read, Columns: lanes, Want: want}
}

func sorted(read ...[]readings.Reading) []readings.Reading {
	all := slices.Concat(read...)
	slices.SortStableFunc(all, func(a, b readings.Reading) int { return a.At.Compare(b.At) })
	return all
}

func weekResetBeforeRunwayRereads() []RunwayMoment {
	thuNine := onThu(21, 0, 0)
	nextWeek := thuNine.AddDate(0, 0, 7)
	reread := onThu(21, 0, 30)
	workAt := readAccount(work, reread, window(fiveHour, 0.1, time.Date(2026, 10, 2, 1, 0, 0, 0, time.UTC)), window(week, 0, nextWeek))
	read := sorted(
		readEach(work, onWed(9, 0, 0), window(week, 0.9, thuNine)),
		readEach(work, onWed(10, 0, 0), spent(week, 1, thuNine)),
		readEach(work, reread, workAt.Windows...),
		readEach(side, onWed(9, 0, 0), window(week, 0.2, mondayTen)),
	)
	at := func(now time.Time) status.Document {
		return routed(now.Add(-30*time.Second), nil, workAt, readAccount(side, now.Add(-30*time.Second), window(week, 0.2, mondayTen)))
	}
	return []RunwayMoment{
		{
			Name: "the v0.1.6 case, the week view at 22:50", Doc: at(onThu(22, 50, 0)), Now: onThu(22, 50, 0), Readings: read,
			Columns: lanes,
			Want: map[string]Figures{
				"": {FigureNow: "19", FigureOf: "2", FigurePool: "1 0-17, 2 18-135"},
				work: {
					FigureCells: "limited 0-17, room 18-135", FigureStretches: "limited Wed 10:00 – 21:00, as it resets @0 0-17, over",
					FigureResets: "", FigureRoom: "yes", FigureUse: "7d 0%",
				},
			},
		},
		{Key: fiveHour,
			Name: "the v0.1.6 case, judging the 5-hour at 21:30", Doc: at(onThu(21, 30, 0)), Now: onThu(21, 30, 0), Readings: read, Columns: lanes,
			Want: map[string]Figures{
				"": {FigureNow: "6"},
				work: {
					FigureCells: "limited 0-2, room 3-135", FigureStretches: "limited Wed 10:00 – 21:00 @0 0-2, over",
					FigureResets: "27 Fri 01:00", FigureRoom: "yes", FigureUse: "5h 10%",
				},
			},
		},
	}
}

func justAfterAFiveHourReset() []RunwayMoment {
	reset := onThu(17, 10, 0)
	workAt := readAccount(work, onThu(16, 50, 0), spent(fiveHour, 1, reset), window(week, 0.5, mondayTen.Add(11*time.Hour)))
	sideAt := readAccount(side, onThu(16, 50, 0), window(fiveHour, 0.2, onThu(19, 0, 0)), window(week, 0.3, mondayTen))
	read := sorted(
		readEach(work, onThu(15, 0, 0), window(fiveHour, 0.6, reset), window(week, 0.5, mondayTen.Add(11*time.Hour))),
		readEach(work, onThu(16, 50, 0), workAt.Windows...),
		readEach(side, onThu(15, 0, 0), sideAt.Windows...),
	)
	doc := routed(onThu(17, 9, 30), nil, workAt, sideAt)
	return []RunwayMoment{
		{Key: fiveHour,
			Name: "just before a 5-hour reset", Doc: doc, Now: onThu(17, 9, 59), Readings: read, Columns: lanes,
			Want: map[string]Figures{
				"": {
					FigureNow: "6", FigurePool: "2 0-4, 1 5-6, 2 7-135",
					FigureComing: "17:10 work back; 19:00 side reset 5h; Mon 10:00 side reset 7d; Mon 21:00 work reset 7d",
				},
				work: {
					FigureCells: "room 0-4, limited 5-6, room 7-135", FigureStretches: "limited 16:50 – 17:10, as it resets @5 5-6",
					FigureResets: "7 17:10 back", FigureRoom: "no", FigureUse: "5h 100%",
				},
			},
		},
		{Key: fiveHour,
			Name: "just after a 5-hour reset, before the reread", Doc: doc, Now: onThu(17, 10, 1), Readings: read, Columns: lanes,
			Days: []ledger.Summary{{Version: 2, Day: "2026-10-01", Accounts: []ledger.AccountDay{{Account: work, Resets: []ledger.Reset{{Window: fiveHour, At: reset, Before: 1}}}}}},
			Want: map[string]Figures{
				"": {
					FigureNow: "6", FigurePool: "2 0-3, 1 4-5, 2 6-135",
					FigureComing: "19:00 side reset 5h; Mon 10:00 side reset 7d; Mon 21:00 work reset 7d",
				},
				work: {
					FigureCells: "room 0-3, limited 4-5, room 6-135", FigureStretches: "limited 16:50 – 17:10, as it resets @4 4-5, over",
					FigureResets: "", FigureRoom: "yes", FigureUse: "5h 0%",
				},
			},
		},
	}
}

// A week-only read, as of a verified Ultra account, lacks a 5-hour window and
// so has no lane. An ended subscription counts as without room from now, as the
// router sends it nothing.
func failedReads() []RunwayMoment {
	unread := status.Account{ID: work, Label: work, TokenSet: true, Error: "HTTP 529 · Overloaded"}
	stale := readAccount(work, onThu(14, 20, 0), window(fiveHour, 0.4, onThu(16, 30, 0)), window(week, 0.3, mondayTen))
	stale.Error = "HTTP 529 · Overloaded"
	lapsed := stale
	lapsed.Error, lapsed.RefusedRead = "HTTP 403 · OAuth authentication is currently not allowed for this organ", quota.SubscriptionEnded
	weekOnly := readAccount(work, onThu(14, 41, 0), window(week, 0.3, mondayTen))
	listed := readAccount(work, time.Time{}, window(fiveHour, 0, onThu(16, 30, 0)), window(week, 0, mondayTen))
	sideAt := sideOn(onThu(14, 41, 0))
	return []RunwayMoment{
		fiveHourAt("its first read failed", routed(onThu(14, 41, 0), nil, unread, sideAt), sideRead(), map[string]Figures{
			"":   {FigurePool: "1 0-135"},
			work: {FigureCells: "blank 0-135", FigureStretches: "", FigureResets: "", FigureRoom: "no", FigureUse: "not read yet"},
		}),
		fiveHourAt("a failed read after an earlier one", routed(onThu(14, 41, 0), nil, stale, sideAt), sorted(
			readEach(work, onThu(13, 0, 0), window(fiveHour, 0.3, onThu(16, 30, 0)), window(week, 0.3, mondayTen)),
			readEach(work, onThu(14, 20, 0), stale.Windows...),
			sideRead(),
		), map[string]Figures{
			"":   {FigurePool: "2 0-135"},
			work: {FigureCells: "room 0-135", FigureResets: "17 16:30", FigureRoom: "yes", FigureUse: "5h 40% stale (failed), read 14:20"},
		}),
		fiveHourAt("its subscription ended after an earlier read", routed(onThu(14, 41, 0), nil, lapsed, sideAt), sorted(
			readEach(work, onThu(13, 0, 0), window(fiveHour, 0.3, onThu(16, 30, 0)), window(week, 0.3, mondayTen)),
			readEach(work, onThu(14, 20, 0), lapsed.Windows...),
			sideRead(),
		), map[string]Figures{
			"":   {FigureNow: "6", FigurePool: "2 0-5, 1 6-135"},
			work: {FigureCells: "room 0-135", FigureResets: "17 16:30", FigureRoom: "yes", FigureUse: "5h 40% stale (lapsed), read 14:20"},
		}),
		fiveHourAt("a 5-hour window its account lacks", routed(onThu(14, 41, 0), nil, weekOnly, sideAt), sorted(
			readEach(work, onThu(13, 0, 0), weekOnly.Windows...),
			sideRead(),
		), map[string]Figures{
			"":   {FigureOf: "0", FigurePool: ""},
			work: {FigureCells: "", FigureUse: ""},
			side: {FigureCells: "room 0-135", FigureUse: "5h 20%"},
		}),
		fiveHourAt("its windows listed, nothing read of them yet", routed(onThu(14, 41, 0), nil, listed, sideAt), sideRead(), map[string]Figures{
			work: {FigureCells: "blank 0-135", FigureRoom: "no", FigureUse: "not read yet"},
		}),
	}
}

// A family's refusal isn't drawn, as a model's own window isn't.
func refusals() []RunwayMoment {
	refusedAt, refusal := onThu(14, 12, 0), status.Refusal{Until: onThu(15, 0, 0), Status: 401}
	read := sorted(readEach(work, onThu(13, 0, 0), window(fiveHour, 0.3, onThu(16, 30, 0)), window(week, 0.5, mondayTen)), sideRead())
	workAt := func(r status.Refusal) status.Account {
		a := readAccount(work, refusedAt, window(fiveHour, 0.3, onThu(16, 30, 0)), window(week, 0.5, mondayTen))
		a.Refused = r
		return a
	}
	refused := status.Event{At: refusedAt, Kind: status.EventRefused, Account: work, Until: refusal.Until, Status: 401}
	lifted := refused
	lifted.Until = onThu(14, 30, 0)
	family := status.Refusal{Until: refusal.Until, Status: 404, Family: "opus"}
	familyEvent := status.Event{At: refusedAt, Kind: status.EventRefused, Account: work, Until: refusal.Until, Status: 404, Family: "opus"}
	sideAt := sideOn(onThu(14, 41, 0))
	tuesday := func(hour int) time.Time { return time.Date(2026, time.September, 29, hour, 0, 0, 0, time.UTC) }
	liftedTuesday := status.Event{At: tuesday(10), Kind: status.EventRefused, Account: work, Until: tuesday(13), Status: 401}
	liftedBack := RunwayMoment{
		Name: "its token's refusal lifted early, this week stepped back to", Now: thursday,
		Doc:      routed(onThu(14, 41, 0), []status.Event{liftedTuesday}, workAt(status.Refusal{}), sideAt),
		Readings: sorted(readEach(work, tuesday(0), window(fiveHour, 0.1, tuesday(3)), window(week, 0.5, mondayTen)), read),
		Day:      civilDay(2026, time.October, 1), WeekStarts: time.Monday, Columns: lanes,
		Want: map[string]Figures{work: {FigureStretches: "refused Tue 10:00 – Tue 13:00 @27 28-29"}},
	}
	return []RunwayMoment{
		fiveHourAt("its token refused", routed(onThu(14, 41, 0), []status.Event{refused}, workAt(refusal), sideAt), read, map[string]Figures{
			"": {FigurePool: "2 0-2, 1 3-7, 2 8-135", FigureDrawn: "room, refused, │"},
			work: {
				FigureCells: "room 0-2, refused 3-7, room 8-135", FigureStretches: "refused 14:12 – 15:00 @3 3-7",
				FigureRoom: "no", FigureUse: "5h 30% stale (refused), read 14:12",
			},
		}),
		fiveHourAt("its token's refusal lifted early", routed(onThu(14, 41, 0), []status.Event{lifted}, workAt(status.Refusal{}), sideAt), read, map[string]Figures{
			work: {
				FigureCells: "room 0-2, refused 3-4, room 5-135", FigureStretches: "refused 14:12 – 14:30 @3 3-4, over",
				FigureRoom: "yes", FigureUse: "5h 30%",
			},
		}),
		liftedBack,
		fiveHourAt("its Opus requests refused alone", routed(onThu(14, 41, 0), []status.Event{familyEvent}, workAt(family), sideAt), read, map[string]Figures{
			"":   {FigureDrawn: "room, │"},
			work: {FigureCells: "room 0-135", FigureStretches: "", FigureRoom: "yes"},
		}),
	}
}

// The reading is drawn from the column whose moment it's read at, team's words
// from the column before its first drawn. A hold nothing dates is known only to
// hold now, so it's not on the week before.
func holdsNoEventTells() []RunwayMoment {
	back := onThu(15, 30, 0)
	probe := status.Document{GeneratedAt: onThu(14, 41, 0), Source: status.SourceProbe, Fallback: status.Fallback{Router: status.RouterNotRunning}}
	probed := readAccount(work, onThu(14, 41, 0), spent(fiveHour, 1, back), window(week, 0.5, mondayTen))
	probe.Accounts = []status.Account{probed.AsOf(claude.Policy(), probe.GeneratedAt), sideOn(onThu(14, 41, 0)).AsOf(claude.Policy(), probe.GeneratedAt)}
	probe.Best = side
	team := readAccount("team", onThu(14, 41, 0), spent(fiveHour, 1, back), window(week, 0.4, mondayTen))
	unnamed := readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.5, onThu(16, 30, 0)), window(week, 0.5, mondayTen))
	unnamed.Limit = status.Limit{ID: 3, Until: back}
	weekOn := thursday.AddDate(0, 0, 7)
	unnamedWeekOn := readAccount(work, weekOn.Add(-time.Minute), window(fiveHour, 0.5, weekOn.Add(time.Hour)), window(week, 0.5, weekOn.Add(72*time.Hour)))
	unnamedWeekOn.Limit = status.Limit{ID: 3, Until: weekOn.Add(20 * time.Minute)}
	firstSeen := fiveHourAt("a hold the dashboard first read itself, probed, nothing read before it since its window began", probedAt(onThu(14, 41, 0), probed), sorted(
		readEach(work, onWed(20, 0, 0), window(fiveHour, 0.3, onWed(23, 0, 0)), window(week, 0.5, mondayTen)),
		readEach(work, onThu(14, 41, 0), probed.Windows...),
		sideRead(),
	), map[string]Figures{
		work: {FigureCells: "room 0-5, limited 6-10, runs out 11-135", FigureStretches: "limited — – 15:30, as it resets @6 6-10"},
	})
	firstSeen.Seen = onThu(14, 41, 0)
	var weekBefore []readings.Reading
	for at := time.Date(2026, 9, 27, 23, 0, 0, 0, time.UTC); at.Before(mondayTen.Add(-10 * time.Hour)); at = at.Add(30 * time.Minute) {
		weekBefore = append(weekBefore, readEach(work, at, window(fiveHour, 0.2, at.Add(3*time.Hour)), window(week, 0.2, mondayTen))...)
	}
	return []RunwayMoment{
		fiveHourAt("a hold no event tells of, probed", probe.WorkedOut(claude.Policy()), sorted(
			readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, back), window(week, 0.5, mondayTen)),
			readEach(work, onThu(14, 5, 0), spent(fiveHour, 1, back)),
			readEach(work, onThu(14, 41, 0), probed.Windows...),
			sideRead(),
		), map[string]Figures{
			work: {FigureCells: "room 0-1, limited 2-10, runs out 11-135", FigureStretches: "limited 14:05 – 15:30, as it resets @2 2-10"},
		}),
		fiveHourAt("a hold no event tells of, the router's", routed(onThu(14, 41, 0), nil, team, sideOn(onThu(14, 41, 0))), sorted(
			readEach(team.ID, onThu(13, 30, 0), window(fiveHour, 0.9, back), window(week, 0.4, mondayTen)),
			readEach(team.ID, onThu(13, 58, 0), spent(fiveHour, 1, back)),
			sideRead(),
		), map[string]Figures{
			team.ID: {FigureCells: "room 0-1, limited 2-10, room 11-135", FigureStretches: "limited 13:58 – 15:30, as it resets @1 2-10"},
		}),
		fiveHourAt("a hold neither an event nor a reading tells the start of", routed(onThu(14, 41, 0), nil, unnamed, sideOn(onThu(14, 41, 0))), sorted(
			readEach(work, onThu(13, 0, 0), unnamed.Windows...),
			sideRead(),
		), map[string]Figures{
			work: {FigureCells: "limited 0-10, room 11-135", FigureStretches: "limited — – 15:30 @0 0-10"},
		}),
		{
			Name: "a hold neither an event nor a reading tells the start of, the week before stepped back to",
			Doc:  routed(weekOn.Add(-time.Minute), nil, unnamedWeekOn, sideOn(weekOn.Add(-time.Minute))), Now: weekOn, Readings: weekBefore,
			Day: civilDay(2026, time.October, 1), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{work: {FigureCells: "room 0-135", FigureStretches: "", FigureRoom: "yes"}},
		},
		fiveHourAt("a hold begun in now's column, no event telling", probedAt(onThu(14, 41, 0), probed), sorted(
			readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, back), window(week, 0.5, mondayTen)),
			readEach(work, onThu(14, 41, 0), probed.Windows...),
			sideRead(),
		), map[string]Figures{
			work: {FigureCells: "room 0-5, limited 6-10, runs out 11-135", FigureStretches: "limited 14:41 – 15:30, as it resets @6 6-10"},
		}),
		firstSeen,
	}
}

// An event dates a hold before the first reading that shows it.
func holdsEventsTell() []RunwayMoment {
	back, capBack := onThu(15, 30, 0), onThu(17, 10, 0)
	capped := reserving(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.96, capBack), window(week, 0.4, mondayTen)), 0.05)
	capEvent := status.Event{At: onThu(14, 31, 3), Kind: status.EventCap, Account: work, Windows: []string{fiveHour}, Until: capBack, Reserve: 0.05}
	limited := withLimit(readAccount(work, onThu(14, 41, 0), spent(fiveHour, 1, back), window(week, 0.4, mondayTen)), []string{fiveHour}, back)
	limitEvent := status.Event{At: onThu(14, 3, 30), Kind: status.EventLimit, Account: work, Windows: []string{fiveHour}, Until: back, Limit: 1}
	untold := limitEvent
	untold.Limit = 0
	spentRead := sorted(
		readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, back), window(week, 0.4, mondayTen)),
		readEach(work, onThu(14, 4, 0), spent(fiveHour, 1, back)),
		sideRead(),
	)
	limitWant := map[string]Figures{work: {FigureCells: "room 0-1, limited 2-10, room 11-135", FigureStretches: "limited 14:03:30 – 15:30, as it resets @2 2-10"}}
	lifted := func(name string, at time.Time, events []status.Event, read []readings.Reading, want map[string]Figures) RunwayMoment {
		fresh := reserving(readAccount(work, at, window(fiveHour, 0.02, at.Add(5*time.Hour)), window(week, 0.4, mondayTen)), 0.05)
		return RunwayMoment{
			Name: name, Doc: routed(at, events, fresh, sideOn(at)), Now: at.Add(time.Minute + 7*time.Second),
			Readings: sorted(read, readEach(work, at, fresh.Windows...)), Day: civilDay(2026, time.October, 1), WeekStarts: time.Monday, Columns: lanes, Want: want,
		}
	}
	return []RunwayMoment{
		lifted("a cap its event tells the start of, read later, this week stepped back to once it's lifted", onThu(17, 29, 0), []status.Event{capEvent}, sorted(
			readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, capBack), window(week, 0.4, mondayTen)),
			readEach(work, onThu(14, 31, 30), window(fiveHour, 0.95, capBack)),
			readEach(work, onThu(14, 41, 0), capped.Windows...),
			sideRead(),
		), map[string]Figures{
			work: {FigureStretches: "capped 14:31:03 – 17:10 @70 70-71"},
		}),
		lifted("a limit its event tells the start of, read later, this week stepped back to once it's lifted", onThu(15, 59, 0), []status.Event{limitEvent}, spentRead, map[string]Figures{
			work: {FigureStretches: "limited 14:03:30 – 15:30 @69 70"},
		}),
		fiveHourAt("a cap its event tells the start of, read later", routed(onThu(14, 41, 0), []status.Event{capEvent}, capped, sideOn(onThu(14, 41, 0))), sorted(
			readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, capBack), window(week, 0.4, mondayTen)),
			readEach(work, onThu(14, 31, 30), window(fiveHour, 0.95, capBack)),
			readEach(work, onThu(14, 41, 0), capped.Windows...),
			sideRead(),
		), map[string]Figures{
			work: {FigureCells: "room 0-4, capped 5-20, room 21-135", FigureStretches: "capped 14:31:03 – 17:10, as it resets @5 5-20"},
		}),
		fiveHourAt("a cap its event tells the start of, the readings history holding none of it", routed(onThu(14, 41, 0), []status.Event{capEvent}, capped, sideOn(onThu(14, 41, 0))), sideRead(), map[string]Figures{
			work: {FigureCells: "blank 0-5, capped 6-20, room 21-135", FigureStretches: "capped 14:31:03 – 17:10, as it resets @5 6-20"},
		}),
		fiveHourAt("a limit its event tells the start of, read later", routed(onThu(14, 41, 0), []status.Event{limitEvent}, limited, sideOn(onThu(14, 41, 0))), spentRead, limitWant),
		fiveHourAt("a limit an event naming its window tells the start of", routed(onThu(14, 41, 0), []status.Event{untold}, readAccount(work, onThu(14, 41, 0), limited.Windows...), sideOn(onThu(14, 41, 0))), spentRead, limitWant),
	}
}

// It's one cap, unbroken since 10:00, though the 5-hour that began it reset at
// 12:00 and has been below the reserve since.
func holdsTakenOver() []RunwayMoment {
	at := onThu(14, 41, 0)
	capped := reserving(readAccount(work, at, window(fiveHour, 0.5, onThu(17, 0, 0)), window(week, 0.96, mondayTen)), 0.05)
	capEvent := status.Event{
		At: onThu(10, 0, 0), Kind: status.EventCap, Account: work, Windows: []string{fiveHour, week},
		Joined: map[string]time.Time{week: onThu(11, 0, 0)}, Until: mondayTen, Reserve: 0.05,
	}
	read := sorted(
		readEach(work, onThu(9, 0, 0), window(fiveHour, 0.9, onThu(12, 0, 0)), window(week, 0.9, mondayTen)),
		readEach(work, onThu(10, 0, 0), window(fiveHour, 0.96, onThu(12, 0, 0))),
		readEach(work, onThu(11, 0, 0), window(fiveHour, 0.97, onThu(12, 0, 0)), window(week, 0.96, mondayTen)),
		readEach(work, onThu(13, 0, 0), window(fiveHour, 0.3, onThu(17, 0, 0))),
		readEach(work, at, capped.Windows...),
		sideRead(),
	)
	weekView := fiveHourAt("a cap the 5-hour began and the week took over, the week view", routed(at, []status.Event{capEvent}, capped, sideOn(at)), read, map[string]Figures{
		work: {FigureCells: "blank 0-14, room 15, capped 16-92, room 93-135", FigureStretches: "capped 10:00 – Mon 10:00, as it resets @15 16-92"},
	})
	weekView.Key, weekView.WeekStarts = "", time.Monday
	return []RunwayMoment{
		fiveHourAt("a cap the 5-hour began and the week took over", routed(at, []status.Event{capEvent}, capped, sideOn(at)), read, map[string]Figures{
			work: {FigureCells: "capped 0-135", FigureStretches: "capped 10:00 – Mon 10:00 @0 0-135"},
		}),
		weekView,
		fiveHourAt("a cap the 5-hour began and the week took over, no event telling of it", routed(at, nil, capped, sideOn(at)), read, map[string]Figures{
			work: {FigureCells: "capped 0-135", FigureStretches: "capped 10:00 – Mon 10:00 @0 0-135"},
		}),
	}
}

// At 14:30 no event dates the cap and the readings show it spent only from
// 14:41, so now's column has the document's cap, with no start.
func holdsChanging() []RunwayMoment {
	back := onThu(17, 10, 0)
	limited := reserving(readAccount(work, onThu(14, 41, 0), spent(fiveHour, 1, back), window(week, 0.4, mondayTen)), 0.05)
	capped := reserving(readAccount(work, onThu(14, 30, 0), window(fiveHour, 0.96, back), window(week, 0.4, mondayTen)), 0.05)
	return []RunwayMoment{
		fiveHourAt("a cap turning to a limit, a column at each", routed(onThu(14, 41, 0), nil, limited, sideOn(onThu(14, 41, 0))), sorted(
			readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, back), window(week, 0.4, mondayTen)),
			readEach(work, onThu(14, 20, 0), window(fiveHour, 0.95, back)),
			readEach(work, onThu(14, 33, 0), spent(fiveHour, 1, back)),
			sideRead(),
		), map[string]Figures{work: {
			FigureCells:     "room 0-3, capped 4, limited 5-20, room 21-135",
			FigureStretches: "capped 14:20 – 17:10, lifts 17:10, as it resets @4 4, over; limited 14:33 – 17:10, as it resets @5 5-20",
		}}),
		fiveHourAt("a hold at now the readings tell otherwise", routed(onThu(14, 30, 0), nil, capped, sideOn(onThu(14, 30, 0))), sorted(
			readEach(work, onThu(13, 30, 0), window(fiveHour, 0.8, back), window(week, 0.4, mondayTen)),
			readEach(work, onThu(14, 41, 0), spent(fiveHour, 1, back)),
			sideRead(),
		), map[string]Figures{work: {
			FigureCells:     "room 0-5, capped 6-20, room 21-135",
			FigureStretches: "capped — – 17:10, as it resets @6 6-20",
		}}),
	}
}

func probedAt(at time.Time, accounts ...status.Account) status.Document {
	doc := status.Document{GeneratedAt: at, Source: status.SourceProbe, Fallback: status.Fallback{Router: status.RouterNotRunning}, Best: side}
	for _, a := range append(accounts, sideOn(at)) {
		doc.Accounts = append(doc.Accounts, a.AsOf(claude.Policy(), at))
	}
	return doc.WorkedOut(claude.Policy())
}

func tokenless() RunwayMoment {
	noToken := status.Account{ID: work, Label: work, FetchedAt: onThu(14, 41, 0), Windows: []quota.Window{window(fiveHour, 0.3, onThu(16, 30, 0))}}
	never := status.Account{ID: spare, Label: spare}
	return fiveHourAt("no usable token", routed(onThu(14, 41, 0), nil, noToken, sideOn(onThu(14, 41, 0)), never), sorted(
		readEach(work, onThu(13, 0, 0), noToken.Windows...),
		sideRead(),
	), map[string]Figures{
		"":    {FigurePool: "1 0-135", FigureDrawn: "room, no token, │"},
		work:  {FigureCells: "no token 0-135", FigureStretches: "no token — – — @0 0-135", FigureResets: "", FigureRoom: "no", FigureUse: "no token"},
		spare: {FigureCells: "no token 0-135", FigureUse: "no token"},
	})
}

const spare = "spare"

// side's Fable week running out holds back Fable's requests alone, so isn't
// drawn.
func holdsAhead() []RunwayMoment {
	at, back, weekBack := onThu(14, 41, 0), onThu(16, 30, 0), mondayTen.Add(11*time.Hour)
	workAt := readAccount(work, at, window(fiveHour, 0.2, onThu(17, 10, 0)), window(week, 0.4, mondayTen))
	read := func(more ...[]readings.Reading) []readings.Reading {
		return sorted(slices.Concat(more...), readEach(work, onThu(13, 0, 0), workAt.Windows...))
	}
	weekOut := rated(readAccount(side, at, spent(fiveHour, 1, back), window(week, 0.9, weekBack)), week, 0.1/(79*time.Minute).Hours(), at)
	weekCapped := rated(reserving(readAccount(side, at, spent(fiveHour, 1, back), window(week, 0.9, weekBack)), 0.05), week, 0.05/(79*time.Minute).Hours(), at)
	spentRead := slices.Concat(
		readEach(side, onThu(13, 0, 0), window(fiveHour, 0.8, back), window(week, 0.85, weekBack)),
		readEach(side, onThu(14, 0, 0), spent(fiveHour, 1, back)),
	)
	noBack := readAccount(side, at, spent(fiveHour, 1, time.Time{}), window(week, 0.4, mondayTen))
	unnamed := readAccount(side, at, window(fiveHour, 0.7, onThu(17, 0, 0)), window(week, 0.4, mondayTen))
	unnamed.Limit = status.Limit{ID: 3, Until: onThu(15, 0, 0)}
	unnamedEvent := status.Event{At: onThu(14, 12, 0), Kind: status.EventLimit, Account: side, Until: onThu(15, 0, 0), Limit: 3}
	fableOut := rated(readAccount(side, at, window(fiveHour, 0.2, onThu(16, 50, 0)), window(week, 0.3, mondayTen), window(fable, 0.9, mondayTen)), fable, 0.1/(79*time.Minute).Hours(), at)
	return []RunwayMoment{
		fiveHourAt("a limit holding as its week runs out to its limit", routed(at, nil, workAt, weekOut), read(spentRead, readEach(side, at, weekOut.Windows...)), map[string]Figures{
			side: {FigureCells: "room 0-1, limited 2-135", FigureStretches: "limited 14:00 – Mon 21:00 @2 2-135"},
		}),
		fiveHourAt("a limit holding as its week runs out to its cap", routed(at, nil, workAt, weekCapped), read(spentRead, readEach(side, at, weekCapped.Windows...)), map[string]Figures{
			side: {FigureCells: "room 0-1, limited 2-16, capped 17-135", FigureStretches: "limited 14:00 – Mon 21:00, lifts 16:30, as it resets @2 2-16; capped ~16:00 – Mon 21:00 @14 17-135"},
		}),
		fiveHourAt("a limit with no known back", routed(at, nil, workAt, noBack), read(
			readEach(side, onThu(13, 30, 0), window(fiveHour, 0.8, back), window(week, 0.4, mondayTen)),
			readEach(side, onThu(14, 3, 0), spent(fiveHour, 1, time.Time{})),
		), map[string]Figures{
			side: {FigureCells: "room 0-1, limited 2-135", FigureStretches: "limited 14:03 – — @2 2-135", FigureRoom: "no"},
		}),
		fiveHourAt("a limit naming no window, its 5-hour running out once it lifts", routed(at, []status.Event{unnamedEvent}, workAt, unnamed), read(
			readEach(side, onThu(13, 0, 0), unnamed.Windows...),
		), map[string]Figures{
			side: {
				FigureCells:     "room 0-2, limited 3-7, runs out 8-12, limited 13-19, room 20-135",
				FigureStretches: "limited 14:12 – 15:00 @3 3-7; limited ~15:50 – 17:00, as it resets @13 13-19",
			},
		}),
		fiveHourAt("a model's own window running out", routed(at, nil, workAt, fableOut), read(readEach(side, onThu(13, 0, 0), fableOut.Windows...)), map[string]Figures{
			side: {FigureCells: "room 0-135", FigureStretches: "", FigureRoom: "yes"},
		}),
	}
}

// Each stretch starts as it began, the cap at 14:00 as the readings show it,
// and is back when work next has room, on Monday at 21:00.
func holdsOutlasted() []RunwayMoment {
	weekBack := mondayTen.Add(11 * time.Hour)
	limited := reserving(readAccount(work, onThu(14, 0, 0), spent(fiveHour, 1, onThu(15, 30, 0)), window(week, 0.96, weekBack)), 0.05)
	limitedRead := sorted(
		readEach(work, onThu(12, 0, 0), window(fiveHour, 0.5, onThu(15, 30, 0)), window(week, 0.9, weekBack)),
		readEach(work, onThu(14, 0, 0), limited.Windows...),
		sideRead(),
	)
	refused := reserving(readAccount(work, onThu(14, 0, 0), window(fiveHour, 0.3, onThu(17, 0, 0)), window(week, 0.96, weekBack)), 0.05)
	refused.Refused = status.Refusal{Until: onThu(14, 52, 0), Status: 401}
	limitOver := fiveHourAt("a cap outlasting a limit, the limit over", routed(onThu(14, 41, 0), nil, limited, sideOn(onThu(14, 41, 0))), limitedRead, map[string]Figures{
		work: {
			FigureCells:     "limited 0-2, capped 3-135",
			FigureStretches: "limited 14:00 – Mon 21:00, lifts 15:30, as it resets @0 0-2, over; capped 14:00 – Mon 21:00 @0 3-135",
		},
	})
	limitOver.Now = onThu(16, 0, 7)
	return []RunwayMoment{
		limitOver,
		fiveHourAt("a cap outlasting a limit", routed(onThu(14, 41, 0), nil, limited, sideOn(onThu(14, 41, 0))), limitedRead, map[string]Figures{
			"": {FigurePool: "2 0-1, 1 2-135"},
			work: {
				FigureCells:     "room 0-1, limited 2-10, capped 11-135",
				FigureStretches: "limited 14:00 – Mon 21:00, lifts 15:30, as it resets @2 2-10; capped 14:00 – Mon 21:00 @2 11-135",
				FigureResets:    "11 15:30 back", FigureRoom: "no",
			},
		}),
		fiveHourAt("a cap outlasting a refusal", routed(onThu(14, 41, 0), nil, refused, sideOn(onThu(14, 41, 0))), sorted(
			readEach(work, onThu(14, 0, 0), refused.Windows...),
			sideRead(),
		), map[string]Figures{
			"": {FigurePool: "1 0-135"},
			work: {
				FigureCells:     "refused 0-6, capped 7-135",
				FigureStretches: "refused — – Mon 21:00, lifts 14:52 @0 0-6; capped 14:00 – Mon 21:00 @2 7-135",
				FigureResets:    "20 17:00", FigureRoom: "no",
			},
		}),
	}
}

// Probed, so no event dates a limit begun before Monday 28 September, where the
// readings history the live tail reads starts.
func holdsCarriedIn() []RunwayMoment {
	saturday := time.Date(2026, 9, 26, 15, 0, 0, 0, time.UTC)
	sunday := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	tuesday := time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC)
	limited := readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.3, onThu(17, 0, 0)), spent(week, 1, mondayTen))
	doc := probedAt(onThu(14, 41, 0), limited)
	var halfHourly []readings.Reading
	for at := saturday.Add(-time.Hour); at.Before(onThu(14, 41, 0)); at = at.Add(30 * time.Minute) {
		weekRead := spent(week, 1, mondayTen)
		if at.Before(saturday) {
			weekRead = window(week, 0.97, mondayTen)
		}
		halfHourly = append(halfHourly, readEach(work, at, window(fiveHour, 0.3, at.Add(3*time.Hour)), weekRead)...)
	}
	halfHourly = sorted(halfHourly, readEach(work, onThu(14, 41, 0), limited.Windows...), sideRead())
	restarted := sorted(
		readEach(work, saturday.Add(-time.Hour), window(week, 0.97, mondayTen)),
		readEach(work, saturday, spent(week, 1, mondayTen)),
		readEach(work, sunday, spent(week, 1, mondayTen)),
		readEach(work, onThu(14, 41, 0), limited.Windows...),
		sideRead(),
	)
	fromTuesday := sorted(
		readEach(work, tuesday.Add(5*time.Minute), spent(week, 1, mondayTen)),
		readEach(work, onThu(14, 41, 0), limited.Windows...),
		sideRead(),
	)
	limitedDay := func(day string, limits ...ledger.Limit) ledger.Summary {
		return ledger.Summary{Version: 2, Day: day, Accounts: []ledger.AccountDay{{Account: work, Highest: map[string]float64{week: 1}, Limits: limits}}}
	}
	saturdays := []ledger.Summary{
		limitedDay("2026-09-26", ledger.Limit{Window: week, At: saturday, ResetsAt: mondayTen}), limitedDay("2026-09-27"), limitedDay("2026-09-28"),
	}
	sinceSaturday := map[string]Figures{
		work: {FigureCells: "limited 0-135", FigureStretches: "limited Sat 15:00 – Mon 10:00 @0 0-135"},
	}
	weekView := fiveHourAt("a week at its limit since before the live tail, read every half hour, the week view", doc, halfHourly, map[string]Figures{
		work: {FigureStretches: "limited Sat 15:00 – Mon 10:00, as it resets @0 0-92"},
	})
	weekView.Key, weekView.WeekStarts = "", time.Monday
	keptWith := fiveHourAt("a week at its limit since before the readings history's keep, a summary telling when", doc, fromTuesday, sinceSaturday)
	keptWith.Days, keptWith.Kept = saturdays, tuesday
	keptWithout := fiveHourAt("a week at its limit since before the readings history's keep", doc, fromTuesday, map[string]Figures{
		work: {FigureStretches: "limited — – Mon 10:00 @0 0-135"},
	})
	keptWithout.Kept = tuesday
	return []RunwayMoment{
		fiveHourAt("a week at its limit since before the live tail, read every half hour", doc, halfHourly, sinceSaturday),
		weekView,
		{
			Name: "a week at its limit since before the live tail, read every half hour, this week stepped back to", Doc: doc, Now: thursday,
			Readings: halfHourly, Day: civilDay(2026, time.September, 29), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{work: {FigureStretches: "limited Sat 15:00 – Mon 10:00, as it resets @0 0-135"}},
		},
		fiveHourAt("a week at its limit since before the live tail, read again by a restarted router", doc, restarted, sinceSaturday),
		keptWith,
		keptWithout,
	}
}

func routerSilent() []RunwayMoment {
	built := onThu(14, 32, 7)
	sideAt := readAccount(side, built, window(fiveHour, 0.85, onThu(16, 30, 0)), window(week, 0.3, mondayTen))
	workAt := readAccount(work, built, window(fiveHour, 0.3, onThu(17, 10, 0)), window(week, 0.4, mondayTen))
	doc := routed(built, nil, workAt, sideAt)
	read := sorted(
		readEach(side, onThu(13, 0, 0), window(fiveHour, 0.5, onThu(16, 30, 0)), window(week, 0.3, mondayTen)),
		readEach(side, built, sideAt.Windows...),
		readEach(work, onThu(13, 0, 0), workAt.Windows...),
		readEach(work, built, workAt.Windows...),
	)
	return []RunwayMoment{
		{Key: fiveHour,
			Name: "the router's document as it's read", Doc: doc, Now: built, Readings: read, Columns: lanes,
			Want: map[string]Figures{
				side: {FigureCells: "room 0-5, runs out 6-8, limited 9-17, room 18-135", FigureStretches: "limited ~15:04:15 – 16:30, as it resets @9 9-17"},
			},
		},
		{Key: fiveHour,
			Name: "the router not answering for 10 minutes", Doc: doc, Now: built.Add(10 * time.Minute), Readings: read, Columns: lanes,
			Want: map[string]Figures{
				"":   {FigureNow: "6"},
				side: {FigureCells: "room 0-5, runs out 6-7, limited 8-16, room 17-135", FigureStretches: "limited ~15:04:15 – 16:30, as it resets @8 8-16"},
			},
		},
	}
}

// The column whose moment is 15:05 has room again.
func pools() []RunwayMoment {
	open := sorted(readEach(work, onThu(13, 0, 0), window(fiveHour, 0.4, onThu(17, 10, 0)), window(week, 0.4, mondayTen)), sideRead())
	workOpen := readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.4, onThu(17, 10, 0)), window(week, 0.4, mondayTen))
	back := onThu(15, 5, 0)
	limited := withLimit(readAccount(work, onThu(14, 41, 0), spent(fiveHour, 1, back), window(week, 0.4, mondayTen)), []string{fiveHour}, back)
	limitedEvent := status.Event{At: onThu(14, 20, 0), Kind: status.EventLimit, Account: work, Windows: []string{fiveHour}, Until: back, Limit: 1}
	return []RunwayMoment{
		fiveHourAt("the global pin naming one account, a pool of one",
			pinned(routed(onThu(14, 41, 0), nil, workOpen, sideOn(onThu(14, 41, 0))), onThu(14, 0, 0), side), open,
			map[string]Figures{"": {FigureOf: "1", FigurePool: "1 0-135"}}),
		fiveHourAt("the global pin naming an account at its limit",
			pinned(routed(onThu(14, 41, 0), []status.Event{limitedEvent}, limited, sideOn(onThu(14, 41, 0))), onThu(14, 30, 0), work), sorted(
				readEach(work, onThu(13, 0, 0), window(fiveHour, 0.7, back), window(week, 0.4, mondayTen)),
				readEach(work, onThu(14, 20, 0), spent(fiveHour, 1, back)),
				sideRead(),
			),
			map[string]Figures{
				"":   {FigureOf: "1", FigurePool: "1 0-3, 0 4-7, 1 8-135"},
				work: {FigureCells: "room 0-3, limited 4-7, room 8-135", FigureStretches: "limited 14:20 – 15:05, as it resets @4 4-7"},
			}),
		fiveHourAt("one account", routed(onThu(14, 41, 0), nil, workOpen), readEach(work, onThu(13, 0, 0), workOpen.Windows...),
			map[string]Figures{"": {FigureOf: "0", FigurePool: ""}}),
	}
}

// London's clocks go forward at 01:00 on 29 March 2026 and back at 02:00 on 25
// October.
var london = zone("Europe/London")

func steppedBack() []RunwayMoment {
	weekRead := routed(onThu(14, 41, 0), nil, readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.3, onThu(17, 10, 0)), window(week, 0.2, mondayTen)), sideOn(onThu(14, 41, 0)))
	fromWednesday := sorted(
		readEach(work, onWed(9, 0, 0), window(fiveHour, 0.1, onWed(13, 0, 0)), window(week, 0.2, mondayTen)),
		readEach(side, onWed(9, 0, 0), window(fiveHour, 0.1, onWed(13, 0, 0)), window(week, 0.2, mondayTen)),
	)
	wednesday := func(hour, minute int) time.Time { return time.Date(2026, 9, 23, hour, minute, 0, 0, time.UTC) }
	monday := func(hour, minute int) time.Time { return time.Date(2026, 9, 21, hour, minute, 0, 0, time.UTC) }
	keptFrom := []ledger.Summary{
		{Version: 2, Day: "2026-09-20", Accounts: []ledger.AccountDay{{
			Account: work, Highest: map[string]float64{fiveHour: 1, week: 0.4},
			Resets: []ledger.Reset{{Window: fiveHour, At: monday(-8, 0), Before: 0.3}},
			Limits: []ledger.Limit{{Window: fiveHour, At: monday(-1, 0), ResetsAt: monday(1, 0)}},
		}}},
		{Version: 2, Day: "2026-09-21", Accounts: []ledger.AccountDay{{
			Account: work, Highest: map[string]float64{fiveHour: 1, week: 0.5},
			Resets: []ledger.Reset{
				{Window: week, At: monday(9, 0), Before: 0.6}, {Window: fiveHour, At: monday(1, 0), Before: 1}, {Window: fiveHour, At: monday(12, 0), Before: 1}, {Window: fiveHour, At: monday(17, 0), Before: 0.4},
			},
			Limits: []ledger.Limit{{Window: fiveHour, At: monday(10, 15), ResetsAt: monday(12, 0)}},
		}}},
	}
	return slices.Concat([]RunwayMoment{
		{
			Name: "stepped back to a week with nothing read", Doc: weekRead, Now: thursday, Readings: fromWednesday,
			Days: []ledger.Summary{{Version: 2, Day: "2026-09-22"}}, Day: civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{
				"":   {FigureNow: "none", FigurePool: "blank 0-135", FigureDrawn: ""},
				work: {FigureCells: "blank 0-135", FigureStretches: "", FigureResets: "", FigureRoom: "no", FigureUse: "7d highest —"},
			},
		},
		{
			Name: "stepped back to a week older than the readings history's keep", Doc: weekRead, Now: thursday, Readings: fromWednesday,
			Days: keptFrom, Kept: onWed(0, 0, 0), Day: civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{
				"": {FigureNow: "none"},
				work: {
					FigureCells:     "limited 0, room 1-7, limited 8-9, room 10-135",
					FigureStretches: "limited Sun 23:00 – Mon 01:00 @0 0; limited Mon 10:15 – Mon 12:00 @8 8-9",
					FigureResets:    "7 Mon 09:00", FigureRoom: "no", FigureUse: "7d highest 50%",
				},
			},
		},
		{
			Name: "stepped back to a week its account's week reset in", Doc: weekRead, Now: thursday, Days: weekHighs(work, week, 0.9, 0.93, 0.96, 0.98, 0.2, 0.4, 0.6),
			Day: civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{work: {FigureUse: "7d highest 98%"}},
		},
		{
			Name: "stepped back to a week older than the readings history's keep, a limit lifted early by hand", Doc: weekRead, Now: thursday,
			Readings: fromWednesday, Kept: onWed(0, 0, 0), Day: civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
			Days: []ledger.Summary{{Version: 2, Day: "2026-09-23", Accounts: []ledger.AccountDay{{
				Account: work, Highest: map[string]float64{week: 1},
				Resets: []ledger.Reset{{Window: week, At: wednesday(11, 30), Before: 1}},
				Limits: []ledger.Limit{{Window: week, At: wednesday(10, 15), ResetsAt: time.Date(2026, 9, 28, 10, 0, 0, 0, time.UTC)}},
			}}}},
			Want: map[string]Figures{work: {FigureStretches: "limited Wed 10:15 – Wed 11:30 @47 47"}},
		},
	}, clocksChanging())
}

// The week from 19 October has 169 hours: the clocks go back on its Sunday.
func clocksChanging() []RunwayMoment {
	in := func(month time.Month, day, hour int) time.Time {
		return time.Date(2026, month, day, hour, 0, 0, 0, london)
	}
	now := in(time.November, 2, 12)
	doc := routed(now, nil, readAccount(work, now, window(fiveHour, 0.1, in(time.November, 2, 16)), window(week, 0.2, in(time.November, 9, 10))))
	weekBack := in(time.October, 26, 10)
	return []RunwayMoment{{
		Name: "stepped back to a week the clocks go back in", Doc: doc, Now: now, Readings: sorted(
			readEach(work, in(time.October, 18, 12), window(week, 0.5, weekBack)),
			readEach(work, in(time.October, 25, 12), spent(week, 1, weekBack)),
		),
		Day: civilDay(2026, time.October, 25), WeekStarts: time.Monday, Columns: lanes,
		Want: map[string]Figures{work: {FigureCells: "room 0-125, limited 126-135", FigureStretches: "limited Sun 12:00 – Mon 10:00, as it resets @126 126-135"}},
	}}
}

func weekHighs(id, key string, highs ...float64) []ledger.Summary {
	days := make([]ledger.Summary, len(highs))
	for i, high := range highs {
		days[i] = ledger.Summary{Version: 2, Day: civilDay(2026, time.September, 21+i).Format(time.DateOnly), Accounts: []ledger.AccountDay{
			{Account: id, Highest: map[string]float64{key: high}},
		}}
	}
	return days
}

func civilDay(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func restartedByHand() RunwayMoment {
	restarted := quota.Window{Key: fiveHour, Label: claude.WindowLabel(fiveHour), Utilization: 0.05, ResetsAt: onThu(19, 40, 0), RestartedAt: onThu(14, 40, 0)}
	workAt := readAccount(work, onThu(14, 41, 0), restarted, window(week, 0.4, mondayTen))
	return fiveHourAt("a 5-hour window restarted by hand", routed(onThu(14, 41, 0), nil, workAt, sideOn(onThu(14, 41, 0))), sorted(
		readEach(work, onThu(13, 0, 0), window(fiveHour, 0.6, onThu(16, 30, 0)), window(week, 0.4, mondayTen)),
		readEach(work, onThu(14, 41, 0), workAt.Windows...),
		sideRead(),
	), map[string]Figures{work: {FigureCells: "room 0-135", FigureResets: "36 19:40", FigureRoom: "yes", FigureUse: "5h 5%"}})
}

// No column's moment falls in the cap, so it's neither drawn, said nor counted.
func capTurningToALimit() RunwayMoment {
	wednesday := func(hour, minute int) time.Time {
		return time.Date(2026, time.September, 23, hour, minute, 0, 0, time.UTC)
	}
	reset, weekReset := wednesday(17, 10), time.Date(2026, time.September, 28, 10, 0, 0, 0, time.UTC)
	workAt := reserving(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.6, onThu(17, 10, 0)), window(week, 0.34, mondayTen)), 0.05)
	return RunwayMoment{
		Name: "stepped back to a cap turning to a limit", Doc: routed(onThu(14, 41, 0), nil, workAt, sideOn(onThu(14, 41, 0))), Now: thursday,
		Readings: sorted(
			readEach(work, wednesday(-1, 0), window(fiveHour, 0, wednesday(3, 0)), window(week, 0.2, weekReset)),
			readEach(work, wednesday(12, 10), window(fiveHour, 0, reset)),
			readEach(work, wednesday(14, 58), window(fiveHour, 0.95, reset)),
			readEach(work, wednesday(15, 2), spent(fiveHour, 1, reset)),
			readEach(side, wednesday(-1, 0), window(fiveHour, 0.1, wednesday(3, 0)), window(week, 0.2, weekReset)),
		),
		Days: []ledger.Summary{{Version: 2, Day: "2026-09-23", Accounts: []ledger.AccountDay{
			{Account: side, Highest: map[string]float64{fiveHour: 0.1, week: 0.2}, Resets: []ledger.Reset{{Window: fiveHour, At: wednesday(3, 0), Before: 0.1}}},
			{
				Account: work, Highest: map[string]float64{fiveHour: 1, week: 0.2},
				Resets: []ledger.Reset{{Window: fiveHour, At: wednesday(3, 0)}, {Window: fiveHour, At: reset, Before: 1}},
				Limits: []ledger.Limit{{Window: fiveHour, At: wednesday(15, 2), ResetsAt: reset}},
			},
		}}},
		Day: civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
		Want: map[string]Figures{
			"": {FigurePool: "blank 0-37, 2 38-50, 1 51-52, 2 53-135", FigureDrawn: "room, limited"},
			work: {
				FigureCells: "blank 0-37, room 38-50, limited 51-52, room 53-135", FigureStretches: "limited Wed 15:02 – Wed 17:10 @51 51-52",
				FigureResets: "", FigureUse: "7d highest 20%",
			},
		},
	}
}

// The cap's stretch lifts as the week resets, which its │ already marks, so the
// reset isn't said again. The limit's stretch is back as its own hold lifts.
func liftedAsTheWeekResets() RunwayMoment {
	in := func(day, hour, minute int) time.Time {
		return time.Date(2026, time.September, day, hour, minute, 0, 0, time.UTC)
	}
	weekReset := in(26, 21, 0)
	workAt := reserving(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.6, onThu(17, 10, 0)), window(week, 0.34, mondayTen)), 0.05)
	return RunwayMoment{
		Name: "stepped back to a cap lifting as its week resets, a limit holding it on", Now: thursday,
		Doc: routed(onThu(14, 41, 0), nil, workAt, sideOn(onThu(14, 41, 0))),
		Readings: sorted(
			readEach(work, in(24, 12, 0), window(fiveHour, 0.1, in(24, 17, 0)), window(week, 0.5, weekReset)),
			readEach(work, in(25, 12, 0), window(fiveHour, 0.3, in(25, 17, 0)), window(week, 0.96, weekReset)),
			readEach(work, in(26, 20, 0), spent(fiveHour, 1, in(27, 1, 0)), window(week, 0.97, weekReset)),
			readEach(work, in(26, 21, 30), window(week, 0.01, weekReset.AddDate(0, 0, 7))),
			readEach(work, in(27, 1, 30), window(fiveHour, 0.05, in(27, 6, 30))),
		),
		Days: []ledger.Summary{{Version: 2, Day: "2026-09-26", Accounts: []ledger.AccountDay{{
			Account: work, Highest: map[string]float64{fiveHour: 1, week: 0.97},
			Resets: []ledger.Reset{{Window: week, At: weekReset, Before: 0.97}},
		}}}},
		Day: civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
		Want: map[string]Figures{work: {
			FigureStretches: "capped Fri 12:00 – Sun 01:00, lifts Sat 21:00, as it resets @87 87-112; limited Sat 20:00 – Sun 01:00 @113 113-116",
			FigureResets:    "114 Sat 21:00 back",
		}},
	}
}

// A reset made by hand, as claude.ai's banked reset is, lifts the hold at the
// reading that shows it, not at Monday's reset.
func liftedByHand() []RunwayMoment {
	tuesday := func(hour, minute int) time.Time {
		return time.Date(2026, time.September, 29, hour, minute, 0, 0, time.UTC)
	}
	again := tuesday(15, 30).AddDate(0, 0, 7)
	workAt := reserving(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.05, onThu(17, 10, 0)), window(week, 0.06, again)), 0.05)
	moment := func(name string, held quota.Window, cell string) RunwayMoment {
		return RunwayMoment{
			Name: name, Doc: routed(onThu(14, 41, 0), nil, workAt, sideOn(onThu(14, 41, 0))), Now: thursday,
			Readings: sorted(
				readEach(work, time.Date(2026, time.September, 28, 0, 0, 0, 0, time.UTC), window(fiveHour, 0, tuesday(3, 0)), window(week, 0.5, mondayTen)),
				readEach(work, tuesday(14, 0), held),
				readEach(work, tuesday(15, 30), window(week, 0.05, again)),
				sideRead(),
			),
			Days: []ledger.Summary{{Version: 2, Day: "2026-09-29", Accounts: []ledger.AccountDay{{
				Account: work, Highest: map[string]float64{fiveHour: 0.2, week: held.Utilization},
				Resets: []ledger.Reset{{Window: week, At: tuesday(15, 30), Before: held.Utilization}},
			}}}},
			Day: civilDay(2026, time.September, 30), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{work: {
				FigureStretches: cell + " Tue 14:00 – Tue 15:30, as it resets @30 31",
				FigureResets:    "31 Tue 15:30 back",
			}},
		}
	}
	return []RunwayMoment{
		moment("this week stepped back to, a cap lifted early by a reset made by hand", window(week, 0.96, mondayTen), "capped"),
		moment("this week stepped back to, a limit lifted early by a reset made by hand", spent(week, 1, mondayTen), "limited"),
	}
}

func twoLimitsClose() RunwayMoment {
	weekBack := mondayTen.Add(11 * time.Hour)
	workAt := withLimit(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.06, onThu(19, 12, 0)), spent(week, 1, weekBack)), []string{week}, weekBack)
	limit := status.Event{At: onThu(14, 12, 0), Kind: status.EventLimit, Account: work, Windows: []string{week}, Until: weekBack, Limit: 1}
	return fiveHourAt("two limits a column apart", routed(onThu(14, 41, 0), []status.Event{limit}, workAt, sideOn(onThu(14, 41, 0))), sorted(
		readEach(work, onThu(13, 0, 0), window(fiveHour, 0.8, onThu(14, 10, 0)), window(week, 0.9, weekBack)),
		readEach(work, onThu(13, 52, 0), spent(fiveHour, 1, onThu(14, 10, 0))),
		readEach(work, onThu(14, 12, 0), window(fiveHour, 0.05, onThu(19, 12, 0)), spent(week, 1, weekBack)),
		sideRead(),
	), map[string]Figures{work: {
		FigureCells:     "room 0, limited 1-135",
		FigureStretches: "limited 13:52 – 14:10, as it resets @1 1-2, over; limited 14:12 – Mon 21:00 @3 3-135",
		FigureResets:    "33 19:12",
	}})
}

// At 80% at 14:41, it reaches the cap about 15:17, before the 16:30 reset.
func runOutReachingTheCap() RunwayMoment {
	workAt := reserving(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.8, onThu(16, 30, 0)), window(week, 0.4, mondayTen)), 0.05)
	return fiveHourAt("a run-out reaching the cap first", routed(onThu(14, 41, 0), nil, workAt, sideOn(onThu(14, 41, 0))), sorted(
		readEach(work, onThu(13, 0, 0), window(fiveHour, 0.5, onThu(16, 30, 0)), window(week, 0.4, mondayTen)),
		readEach(work, onThu(14, 41, 0), workAt.Windows...),
		sideRead(),
	), map[string]Figures{
		"": {FigureDrawn: "room, runs out, capped, │"},
		work: {
			FigureCells: "room 0-5, runs out 6-9, capped 10-16, room 17-135", FigureStretches: "capped ~15:16:49 – 16:30, as it resets @9 10-16",
			FigureResets: "17 16:30 back", FigureRoom: "no",
		},
	})
}

func modelsOwnLimit() RunwayMoment {
	fableBack := time.Date(2026, 10, 3, 10, 0, 0, 0, time.UTC)
	workAt := withLimit(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.3, onThu(16, 30, 0)), window(week, 0.4, mondayTen), spent(fable, 1, fableBack)), []string{fable}, fableBack)
	limit := status.Event{At: onThu(13, 20, 0), Kind: status.EventLimit, Account: work, Windows: []string{fable}, Until: fableBack, Limit: 1}
	return fiveHourAt("a model's own window at its limit", routed(onThu(14, 41, 0), []status.Event{limit}, workAt, sideOn(onThu(14, 41, 0))), sorted(
		readEach(work, onThu(13, 0, 0), window(fiveHour, 0.2, onThu(16, 30, 0)), window(week, 0.4, mondayTen), window(fable, 0.9, fableBack)),
		readEach(work, onThu(14, 41, 0), workAt.Windows...),
		sideRead(),
	), map[string]Figures{
		"":   {FigurePool: "2 0-135", FigureDrawn: "room, │", FigureComing: "16:30 work reset 5h; 16:50 side reset 5h; Mon 10:00 work reset 7d; Mon 10:00 side reset 7d"},
		work: {FigureCells: "room 0-135", FigureStretches: "", FigureRoom: "yes"},
	})
}

const fable = "7d_oi"

// Each stretch is judged by the reserve its reading recorded, holding till the
// window's next line, and by today's 5% only where a line recorded none.
func reservesRecorded() []RunwayMoment {
	in := func(day, hour int) time.Time {
		return time.Date(2026, time.September, day, hour, 0, 0, 0, time.UTC)
	}
	weekReset := in(28, 10)
	workAt := reserving(readAccount(work, onThu(14, 41, 0), window(fiveHour, 0.3, onThu(17, 10, 0)), window(week, 0.34, mondayTen)), 0.05)
	used := func(at time.Time, use float64) []readings.Reading {
		return readEach(work, at, window(week, use, weekReset))
	}
	under := func(reserve float64, read []readings.Reading) []readings.Reading {
		return readings.Under(read, reserve)
	}
	restated := func(at time.Time, use, reserve float64) []readings.Reading {
		return readings.Under(readings.Of(work, []quota.Window{window(week, use, weekReset)}, at, readings.FromReserve), reserve)
	}
	moment := func(name string, read []readings.Reading, stretches string) RunwayMoment {
		return RunwayMoment{
			Name: name, Doc: routed(onThu(14, 41, 0), nil, workAt, sideOn(onThu(14, 41, 0))), Now: thursday,
			Readings: sorted(used(in(22, 9), 0.5), read),
			Day:      civilDay(2026, time.September, 24), WeekStarts: time.Monday, Columns: lanes,
			Want: map[string]Figures{work: {FigureStretches: stretches}},
		}
	}
	return []RunwayMoment{
		moment("stepped back to a cap under a reserve since lowered",
			sorted(under(0.1, used(in(23, 14), 0.92)), restated(in(23, 18), 0.92, 0.05)), "capped Wed 14:00 – Wed 18:00 @50 50-52"),
		moment("stepped back to a cap a line recorded, then one that recorded none",
			sorted(under(0.1, used(in(23, 14), 0.92)), used(in(23, 16), 0.93)), "capped Wed 14:00 – Wed 16:00 @50 50-51"),
		moment("stepped back to a pin that spent a reserve, since lifted",
			sorted(under(0, used(in(23, 14), 0.97)), restated(in(23, 18), 0.97, 0.05)), "capped Wed 18:00 – Mon 10:00, as it resets @53 53-135"),
		moment("stepped back to a cap no line recorded, by today's reserve",
			used(in(23, 14), 0.97), "capped Wed 14:00 – Mon 10:00, as it resets @50 50-135"),
	}
}

// framesMoments are the auto and ten worlds, built by hand from what the frames
// read.
func framesMoments() []RunwayMoment {
	auto, ten := autoWorld(), tenWorld()
	return []RunwayMoment{
		{Key: fiveHour,
			Name: "the auto world, judging the 5-hour", Doc: auto.doc(), Now: thursday, Readings: auto.read, Columns: lanes,
			Want: map[string]Figures{
				"": {
					FigureOf: "3", FigurePool: "3 0-4, 2 5-20, 3 21-135", FigureDrawn: "room, runs out, capped, │",
					FigureComing: "16:30 personal reset 5h; 17:10 work back cap; 18:50 side reset 5h; Sat 06:00 personal runs_out 7d; Sun 02:00 personal reset 7d; Sun 21:00 work reset 7d; Mon 10:00 side reset 7d",
				},
				work: {
					FigureCells: "room 0-4, capped 5-20, room 21-135", FigureStretches: "capped 14:31:03 – 17:10, as it resets @5 5-20",
					FigureResets: "21 17:10 back", FigureRoom: "no", FigureUse: "5h 95%",
				},
				personal: {FigureCells: "room 0-5, runs out 6-135", FigureResets: "17 16:30", FigureRoom: "yes", FigureUse: "5h 39%"},
				side:     {FigureCells: "room 0-135", FigureResets: "31 18:50", FigureRoom: "yes", FigureUse: "5h 13%"},
			},
		},
		{
			Name: "the auto world's week view", Doc: auto.doc(), Now: thursday, Readings: auto.read, Columns: lanes,
			Want: map[string]Figures{
				"": {FigureNow: "19"},
				work: {
					FigureCells:     "limited 0-1, room 2-18, capped 19-20, room 21-135",
					FigureStretches: "limited Wed 15:02 – Wed 17:10 @0 0-1, over; capped 14:31:03 – 17:10 @19 19-20",
					FigureResets:    "82 Sun 21:00", FigureUse: "7d 34%",
				},
				personal: {
					FigureCells:     "room 0-3, limited 4-7, room 8-18, runs out 19-50, limited 51-66, room 67-135",
					FigureStretches: "limited Wed 19:12:40 – Wed 23:58 @3 4-7, over; limited ~Sat 06:00 – Sun 02:00, as it resets @51 51-66",
					FigureResets:    "67 Sun 02:00 back", FigureUse: "7d 66%",
				},
			},
		},
		{Key: fiveHour,
			Name: "the ten world, judging the 5-hour", Doc: ten.doc(), Now: thursday, Readings: ten.read, Columns: lanes,
			Want: map[string]Figures{
				"": {
					FigureOf: "10", FigurePool: "10 0-1, 9 2-4, 8 5-10, 9 11-13, 8 14-18, 9 19-20, 10 21-135",
				},
				"team": {FigureCells: "room 0-1, limited 2-10, room 11-135", FigureStretches: "limited 13:58 – 15:30, as it resets @1 2-10"},
				"lab":  {FigureCells: "room 0-5, runs out 6-13, limited 14-18, room 19-135", FigureStretches: "limited ~16:04 – 16:55, as it resets @14 14-18"},
			},
		},
	}
}

type world struct {
	accounts []status.Account
	events   []status.Event
	read     []readings.Reading
}

func (w world) doc() status.Document {
	return routed(onThu(14, 41, 0), w.events, w.accounts...)
}

var (
	sunTwo  = time.Date(2026, 10, 4, 2, 0, 0, 0, time.UTC)
	sunNine = time.Date(2026, 10, 4, 21, 0, 0, 0, time.UTC)
)

// pressed makes the 5-hour the pressure window, projected at rate, a share of
// it an hour.
func pressed(a status.Account, rate float64, at time.Time) status.Account {
	since := at.Add(-30 * time.Minute)
	a.Rates = append(slices.Clip(a.Rates), status.Rate{Window: fiveHour, Rate: rate, Since: since})
	a.Pressure = status.Pressure{Window: fiveHour, Rate: rate, Recent: true, Since: since}
	return a
}

// personal's week, 34% left at 14:41, runs out 39h19m later, on Saturday at
// 06:00. work has a 5% reserve, and reaches its cap at 14:31:03.
func autoWorld() world {
	at := onThu(14, 41, 0)
	workAt := pressed(reserving(readAccount(work, at, window(fiveHour, 0.95, onThu(17, 10, 0)), window(week, 0.34, sunNine)), 0.05), 0.02, at)
	personalAt := rated(pressed(readAccount(personal, at, window(fiveHour, 0.39, onThu(16, 30, 0)), window(week, 0.66, sunTwo)), 0.05, at),
		week, 0.34/(39*time.Hour+19*time.Minute).Hours(), at)
	personalAt.Primary = true
	sideAt := pressed(readAccount(side, at, window(fiveHour, 0.13, onThu(18, 50, 0)), window(week, 0.78, mondayTen)), 0.05, at)
	return world{
		accounts: []status.Account{workAt, personalAt, sideAt},
		events:   []status.Event{{At: onThu(14, 31, 3), Kind: status.EventCap, Account: work, Windows: []string{fiveHour}, Until: onThu(17, 10, 0), Reserve: 0.05}},
		read: sorted(
			readEach(work, onWed(-1, 0, 0), window(fiveHour, 0, onWed(3, 0, 0)), window(week, 0.2, sunNine)),
			readEach(work, onWed(12, 10, 0), window(fiveHour, 0, onWed(17, 10, 0))),
			readEach(work, onWed(14, 58, 0), window(fiveHour, 0.95, onWed(17, 10, 0))),
			readEach(work, onWed(15, 2, 0), spent(fiveHour, 1, onWed(17, 10, 0))),
			readEach(work, onThu(12, 10, 0), window(fiveHour, 0, onThu(17, 10, 0))),
			readEach(work, onThu(14, 20, 0), window(fiveHour, 0.9, onThu(17, 10, 0))),
			readEach(work, onThu(14, 31, 3), window(fiveHour, 0.95, onThu(17, 10, 0)), window(week, 0.34, sunNine)),
			readEach(personal, onWed(-1, 0, 0), window(fiveHour, 0, onWed(3, 0, 0)), window(week, 0.5, sunTwo)),
			readEach(personal, onWed(18, 58, 0), window(fiveHour, 0, onWed(23, 58, 0))),
			readEach(personal, onWed(19, 12, 40), spent(fiveHour, 1, onWed(23, 58, 0))),
			readEach(personal, onThu(11, 30, 0), window(fiveHour, 0, onThu(16, 30, 0))),
			readEach(personal, onThu(14, 20, 0), window(week, 0.66, sunTwo)),
			readEach(personal, onThu(14, 40, 0), window(fiveHour, 0.39, onThu(16, 30, 0))),
			readEach(side, onWed(-1, 0, 0), window(fiveHour, 0, onWed(3, 0, 0)), window(week, 0.7, mondayTen)),
			readEach(side, onWed(19, 30, 0), window(fiveHour, 0, onThu(0, 30, 0))),
			readEach(side, onWed(23, 0, 0), window(fiveHour, 0.62, onThu(0, 30, 0))),
			readEach(side, onThu(13, 50, 0), window(fiveHour, 0, onThu(18, 50, 0))),
			readEach(side, onThu(14, 40, 0), window(fiveHour, 0.13, onThu(18, 50, 0)), window(week, 0.78, mondayTen)),
		),
	}
}

// lab's 5-hour, 29% left and 83 minutes to go, runs out about 16:04. No event
// tells of team's limit, only the readings.
func tenWorld() world {
	at, fridayTen, teamBack := onThu(14, 41, 0), time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC), onThu(15, 30, 0)
	steady := func(id string, used float64, resets time.Time, weekUsed float64) status.Account {
		return pressed(readAccount(id, at, window(fiveHour, used, resets), window(week, weekUsed, fridayTen)), 0.05, at)
	}
	team := readAccount("team", at, spent(fiveHour, 1, teamBack), window(week, 0.83, fridayTen))
	team.Limit = status.Limit{ID: 9, Windows: []string{fiveHour}, Until: teamBack}
	w := autoWorld()
	w.accounts = append(w.accounts,
		steady("client", 0.52, onThu(17, 40, 0), 0.47),
		steady("spare", 0.04, onThu(19, 35, 0), 0.05),
		pressed(readAccount("lab", at, window(fiveHour, 0.71, onThu(16, 55, 0)), window(week, 0.58, fridayTen)), 0.29/(83*time.Minute).Hours(), at),
		team,
		steady("extra", 0.22, onThu(17, 55, 0), 0.12),
		steady("ops", 0.06, onThu(19, 10, 0), 0.29),
		steady("studio", 0.33, onThu(16, 20, 0), 0.41),
	)
	read := slices.Concat(
		readEach(team.ID, onThu(13, 30, 0), window(fiveHour, 0.9, teamBack), window(week, 0.83, fridayTen)),
		readEach(team.ID, onThu(13, 58, 0), spent(fiveHour, 1, teamBack)),
	)
	for _, a := range w.accounts[3:] {
		if a.ID != team.ID {
			read = append(read, readEach(a.ID, onThu(13, 0, 0), a.Windows...)...)
		}
	}
	w.read = sorted(w.read, read)
	return w
}
