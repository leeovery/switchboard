package viewstest

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// AccountsMoment is what Accounts is built from at a moment, and the figures
// wanted of it.
type AccountsMoment struct {
	Name       string
	Accounts   config.Accounts
	WeekStarts time.Weekday
	Days       []ledger.Summary
	// Now is when it's all read. A DaysRead other than zero is when Days were
	// read, the page built of them then.
	Doc      status.Document
	Now      time.Time
	DaysRead time.Time
	// Held is the ledger's days at Now, where it has filed since DaysRead; else
	// nil.
	Held     []ledger.Summary
	Period   views.Period
	Sessions []status.Session
	Stream   views.Stream
	// Want is by account id, "" for all accounts together.
	Page Figures
	Want map[string]Figures
}

// Figures maps a Figure name to its value; one not named isn't checked.
type Figures map[string]string

// A value reads as "on 1 off 3" (moved), "5h×2 7d×1" (limits) or "2/6 23%"
// (facts). "—" is unknown or none; "" from FigureRanOut means the week didn't
// run out. FigureWeeks is the first days of the last six weeks.
const (
	FigureRecorded = "recorded"
	FigureWeeks    = "weeks"
	FigureToCome   = "to come"
	FigureRequests = "requests"
	FigureSessions = "sessions"
	FigureMoved    = "moved"
	FigureLimits   = "limits"
	FigureMinutes  = "minutes"
	FigurePartial  = "partial"
	FigureLeft     = "left"
	FigureRanOut   = "ran out"
	FigurePlan     = "plan"
	FigureWorth    = "worth"
	FigureAgainst  = "against"
	FigurePeaks    = "peaks"
	FigureFacts    = "facts"
	FigureWeekUsed = "week used"
	FigureRunning  = "running"
	FigureLately   = "lately"
	FigurePlansOf  = "plans known"
)

func AccountsMoments() []AccountsMoment {
	return slices.Concat(weekResetBeforeTheReread(), []AccountsMoment{
		fewerThanSevenWeeks(), freshInstall(), addedPartWay(), lapsedWeek(), weekOfNoUse(), tenAccounts(),
	}, sixSessions(), atMidnight(), []AccountsMoment{
		movesLimitsAndRunsOut(), plansAndUnpriced(), versionOneAmongTheDays(), probing(),
	})
}

var (
	workUltra     = config.Account{ID: work, Label: work, Plan: "ultra"}
	personalUltra = config.Account{ID: personal, Label: personal, Primary: true, Plan: "ultra"}
	sideUltra     = config.Account{ID: side, Label: side, Plan: "ultra"}
	spareMax      = config.Account{ID: "spare", Label: "spare", Plan: "max"}
)

func in2026(month time.Month, day, hour, minute, second int) time.Time {
	return time.Date(2026, month, day, hour, minute, second, 0, time.Local)
}

// weekResetBeforeTheReread is the v0.1.6 case. work's week, at its limit,
// resets at 21:00 on Monday 5 October. From then, before any reread, that week
// counts in the facts as closed at 100%, under the week of 28 September.
func weekResetBeforeTheReread() []AccountsMoment {
	accounts := config.Accounts{workUltra, sideUltra}
	asRead, reread := in2026(time.October, 5, 20, 59, 30), in2026(time.October, 5, 21, 0, 30)
	before := mondayWeeks(false)
	readBefore := readDoc(asRead,
		withLimit(readAccount(work, asRead, window(fiveHour, 0.2, in2026(time.October, 5, 23, 30, 0)), spent(week, 1, in2026(time.October, 5, 21, 0, 0))),
			[]string{week}, in2026(time.October, 5, 21, 0, 0)),
		readAccount(side, asRead, window(fiveHour, 0.1, in2026(time.October, 6, 1, 0, 0)), window(week, 0.04, in2026(time.October, 12, 10, 0, 0))))
	readAgain := readDoc(reread,
		readAccount(work, reread, window(fiveHour, 0.2, in2026(time.October, 5, 23, 30, 0)), window(week, 0, in2026(time.October, 12, 21, 0, 0))),
		readAccount(side, reread, window(fiveHour, 0.1, in2026(time.October, 6, 1, 0, 0)), window(week, 0.04, in2026(time.October, 12, 10, 0, 0))))
	sixWeeks := Figures{FigureWeeks: "2026-08-31 2026-09-07 2026-09-14 2026-09-21 2026-09-28 2026-10-05"}
	afterTheReset := map[string]Figures{
		work: {FigureWeekUsed: "0%", FigureLeft: "0%", FigureRanOut: "2026-10-02", FigurePeaks: "55 100 66 74 100 0…",
			FigureFacts: "3/7 19%"},
		side: {FigureLeft: "50%", FigurePeaks: "40 35 20 45 50 4…", FigureFacts: "0/7 65%"},
		"":   {FigurePeaks: "48 68 43 60 75 2…", FigureFacts: "3/7 42%"},
	}
	return []AccountsMoment{
		{
			Name: "a week at its limit at 20:59:59, a second before it resets", Accounts: accounts, WeekStarts: time.Monday,
			Days: before, Doc: readBefore, Now: in2026(time.October, 5, 20, 59, 59), Page: sixWeeks,
			Want: map[string]Figures{
				work: {FigureWeekUsed: "100%", FigureLeft: "26%", FigureRanOut: "", FigurePeaks: "55 100 66 74 — 100…",
					FigureFacts: "2/6 22%"},
				side: {FigureLeft: "50%", FigurePeaks: "40 35 20 45 50 4…", FigureFacts: "0/7 65%"},
				"":   {FigurePeaks: "48 68 43 60 50 52…", FigureFacts: "2/6 45%"},
			},
		},
		{
			Name: "a week reset at 21:00, at 21:00:01, before the router reads it again", Accounts: accounts, WeekStarts: time.Monday,
			Days: before, Doc: readBefore, Now: in2026(time.October, 5, 21, 0, 1), Held: mondayWeeks(true), Page: sixWeeks, Want: afterTheReset,
		},
		{
			Name: "a week reset at 21:00, reread at 21:00:30, the reset filed", Accounts: accounts, WeekStarts: time.Monday,
			Days: mondayWeeks(true), Doc: readAgain, Now: in2026(time.October, 5, 21, 0, 31), Page: sixWeeks, Want: afterTheReset,
		},
		{
			Name: "a week reset at 21:00, reread at 21:00:30, the days read before it", Accounts: accounts, WeekStarts: time.Monday,
			Days: before, Doc: readAgain, Now: in2026(time.October, 5, 21, 0, 31), DaysRead: in2026(time.October, 5, 20, 58, 0),
			Held: mondayWeeks(true), Page: sixWeeks, Want: afterTheReset,
		},
	}
}

// filed adds the reset of work's week at 21:00 on 5 October to today's summary.
func mondayWeeks(filed bool) []ledger.Summary {
	f := filing{}
	f.weekly(work, in2026(time.August, 17, 21, 0, 0), 0.6, 1, 0.7, 0.55, 1, 0.66, 0.74)
	f.weekly(side, in2026(time.August, 17, 10, 0, 0), 0.2, 0.3, 0.25, 0.4, 0.35, 0.2, 0.45, 0.5)
	f.ranOut(work, in2026(time.August, 21, 15, 0, 0), in2026(time.September, 11, 12, 0, 0), in2026(time.October, 2, 16, 0, 0))
	for day, use := range map[int]float64{29: 0.3, 30: 0.6} {
		f.on(work, in2026(time.September, day, 12, 0, 0)).Highest[week] = use
	}
	for day := 1; day <= 5; day++ {
		f.on(work, in2026(time.October, day, 12, 0, 0)).Highest[week] = min(1, 0.6+0.2*float64(day))
	}
	today := f.on(work, in2026(time.October, 5, 12, 0, 0))
	today.Rise[week] = 0
	if filed {
		today.Resets = append(today.Resets, ledger.Reset{Window: week, At: in2026(time.October, 5, 21, 0, 0).UTC(), Before: 1})
	}
	sideToday := f.on(side, in2026(time.October, 5, 12, 0, 0))
	f.on(side, in2026(time.October, 4, 12, 0, 0)).Highest[week] = 0.48
	sideToday.Highest[week], sideToday.Rise[week] = 0.5, 0.06
	return f.summaries(in2026(time.August, 10, 0, 0, 0), in2026(time.October, 5, 21, 0, 0))
}

// work's weeks reset on Sundays at 21:00, side's on Wednesdays at 10:00, so
// only two are whole. work's first counts, beginning nearest the ledger's first
// week; side's first doesn't.
func fewerThanSevenWeeks() AccountsMoment {
	f := filing{}
	f.weekly(work, in2026(time.September, 20, 21, 0, 0), 0.4, 0.6)
	f.weekly(side, in2026(time.September, 16, 10, 0, 0), 0.25, 0.3, 0.35)
	for day, use := range map[int]float64{28: 0.2, 29: 0.25, 30: 0.3} {
		f.on(work, in2026(time.September, day, 12, 0, 0)).Highest[week] = use
	}
	f.on(work, in2026(time.October, 1, 12, 0, 0)).Highest[week] = 0.34
	now := At(14, 42, 7)
	return AccountsMoment{
		Name: "fewer than seven weeks recorded", Accounts: config.Accounts{workUltra, sideUltra}, WeekStarts: time.Monday,
		Days: f.summaries(in2026(time.September, 14, 0, 0, 0), now), Doc: readDoc(now), Now: now,
		Want: map[string]Figures{
			work: {FigureLeft: "40%", FigurePeaks: "— — — 40 60 34…", FigureFacts: "0/2 50%"},
			side: {FigureLeft: "65%", FigurePeaks: "— — — 30 35 —", FigureFacts: "0/2 68%"},
			"":   {FigureFacts: "0/2 59%"},
		},
	}
}

// Nothing is filed: readings alone, part-way through a week, give no figure.
func freshInstall() AccountsMoment {
	f := filing{}
	f.on(work, At(9, 0, 0)).Highest[week] = 0.3
	f.on(side, At(9, 0, 0)).Highest[week] = 0.12
	now := At(14, 42, 7)
	nothing := Figures{FigureRequests: "0", FigureWorth: "—", FigureLeft: "—", FigurePeaks: "— — — — — —", FigureFacts: "0 weeks"}
	doc := readDoc(now,
		readAccount(work, now, window(fiveHour, 0.2, At(18, 0, 0)), window(week, 0.3, in2026(time.October, 5, 21, 0, 0))),
		readAccount(side, now, window(fiveHour, 0.1, At(19, 0, 0)), window(week, 0.12, in2026(time.October, 7, 10, 0, 0))))
	return AccountsMoment{
		Name: "a fresh install", Accounts: config.Accounts{workUltra, sideUltra}, WeekStarts: time.Monday,
		Days: f.summaries(At(0, 0, 0), now), Doc: doc, Now: now,
		Page: Figures{FigureRecorded: "no"},
		Want: map[string]Figures{work: nothing, side: nothing, "": {FigureRequests: "0", FigureWorth: "—", FigureFacts: "0 weeks"}},
	}
}

func addedPartWay() AccountsMoment {
	f := filing{}
	for day := 2; day <= 30; day++ {
		f.serve(work, in2026(time.September, day, 11, 0, 0), opus, 1, "w"+dayfile.DateOf(in2026(time.September, day, 0, 0, 0)))
	}
	f.weekly(work, in2026(time.September, 6, 21, 0, 0), 0.5, 0.6, 0.55, 0.7)
	f.on(work, At(11, 0, 0)).Highest[week] = 0.3
	for day, use := range map[int]float64{28: 0.1, 29: 0.2, 30: 0.3} {
		f.serve("spare", in2026(time.September, day, 11, 0, 0), haiku, 1, "s"+dayfile.DateOf(in2026(time.September, day, 0, 0, 0)))
		f.on("spare", in2026(time.September, day, 11, 0, 0)).Highest[week] = use
	}
	f.on("spare", At(11, 0, 0)).Highest[week] = 0.35
	now := At(14, 42, 7)
	doc := readDoc(now,
		readAccount(work, now, window(fiveHour, 0.2, At(18, 0, 0)), window(week, 0.3, in2026(time.October, 4, 21, 0, 0))),
		readAccount("spare", now, window(fiveHour, 0.1, At(19, 0, 0)), window(week, 0.35, in2026(time.October, 3, 10, 0, 0))))
	return AccountsMoment{
		Name: "an account added part-way through the period", Accounts: config.Accounts{workUltra, spareMax}, WeekStarts: time.Monday,
		Days: f.summaries(in2026(time.September, 2, 0, 0, 0), now), Doc: doc, Now: now, Period: views.LengthThirtyDays.Now(),
		Want: map[string]Figures{
			work:    {FigureRequests: "29", FigureWorth: "$116", FigurePlan: "Ultra $200/mo", FigureAgainst: "0.6× of $200", FigureLeft: "30%"},
			"spare": {FigureRequests: "3", FigureWorth: "$3", FigurePlan: "Max $100/mo", FigureAgainst: "0.0× of $100", FigureLeft: "—"},
			"":      {FigureRequests: "32", FigureSessions: "32", FigurePlan: "$300/mo", FigurePlansOf: "2 of 2", FigureAgainst: "0.4× of $300"},
		},
	}
}

// The ledger files no reset for a lapsed week, so the week the router reads has
// ended nothing since work's last reset.
func lapsedWeek() AccountsMoment {
	f := filing{}
	f.weekly(work, in2026(time.September, 7, 21, 0, 0), 0.5, 0.4, 0.6)
	for day, use := range map[int]float64{27: 0.1, 28: 0.15, 29: 0.2, 30: 0.25} {
		f.on(work, in2026(time.September, day, 15, 0, 0)).Highest[week] = use
	}
	f.on(work, At(11, 0, 0)).Highest[week] = 0.3
	now := At(14, 42, 7)
	doc := readDoc(now, readAccount(work, now, window(fiveHour, 0.2, At(18, 0, 0)), window(week, 0.3, in2026(time.October, 4, 15, 0, 0))))
	return AccountsMoment{
		Name: "a week lapsed before the one the router reads", Accounts: config.Accounts{workUltra}, WeekStarts: time.Monday,
		Days: f.summaries(in2026(time.September, 1, 0, 0, 0), now), Doc: doc, Now: now,
		Want: map[string]Figures{work: {FigureLeft: "40%"}},
	}
}

// work went unread the week after 21 September, so no reset of it was filed.
func weekOfNoUse() AccountsMoment {
	f := filing{}
	f.weekly(work, in2026(time.September, 7, 21, 0, 0), 0.5, 0.4, 0.6)
	for day := 22; day <= 28; day++ {
		f.on(work, in2026(time.September, day, 12, 0, 0)).Highest[week] = 0
	}
	for day, use := range map[int]float64{29: 0.1, 30: 0.2} {
		f.on(work, in2026(time.September, day, 12, 0, 0)).Highest[week] = use
	}
	f.on(work, At(11, 0, 0)).Highest[week] = 0.3
	now := At(14, 42, 7)
	doc := readDoc(now, readAccount(work, now, window(fiveHour, 0.2, At(18, 0, 0)), window(week, 0.3, in2026(time.October, 6, 10, 0, 0))))
	return AccountsMoment{
		Name: "a week of no use before the one the router reads", Accounts: config.Accounts{workUltra}, WeekStarts: time.Monday,
		Days: f.summaries(in2026(time.September, 1, 0, 0, 0), now), Doc: doc, Now: now,
		Want: map[string]Figures{work: {FigureLeft: "40%"}},
	}
}

func tenAccounts() AccountsMoment {
	ids := []string{work, personal, side, "client", "spare", "lab", "team", "extra", "ops", "studio"}
	var accounts config.Accounts
	var read []status.Account
	f := filing{}
	now := At(14, 42, 7)
	for _, id := range ids {
		a := config.Account{ID: id, Label: id, Plan: "ultra"}
		if id == "spare" {
			a.Plan = "max"
		}
		accounts = append(accounts, a)
		for day := 28; day <= 30; day++ {
			f.serve(id, in2026(time.September, day, 10, 0, 0), sonnet, 1, id+"-session")
		}
		account := readAccount(id, now, window(fiveHour, 0.1, At(18, 0, 0)), window(week, 0.3, in2026(time.October, 4, 21, 0, 0)))
		if id == "spare" {
			account.Extra = quota.ExtraUsage{Status: quota.StatusAllowed}
		}
		read = append(read, account)
	}
	return AccountsMoment{
		Name: "ten accounts, extra usage on for one", Accounts: accounts, WeekStarts: time.Monday,
		Days: f.summaries(in2026(time.September, 28, 0, 0, 0), now), Doc: readDoc(now, read...), Now: now,
		Want: map[string]Figures{
			"spare": {FigureRequests: "3", FigurePlan: "Max $100/mo"},
			"":      {FigureRequests: "30", FigureSessions: "10", FigurePlan: "$1,900/mo", FigurePlansOf: "10 of 10"},
		},
	}
}

// d28c is the one selected, and has ended by the second moment.
func sixSessions() []AccountsMoment {
	ids := []string{D28C, C61B, "7f3a1c9e", "db8a71e3", "9c2e4b10", "41e0aa57"}
	listed := func(now time.Time, ended string) []status.Session {
		sessions := []status.Session{session("5b19c0de", seat(Opus, work, now.Add(-2*time.Minute), ""))}
		for i, id := range ids {
			if id != ended {
				sessions = append(sessions, session(id, seat(Opus, side, now.Add(-time.Duration(i)*time.Minute), "")))
			}
		}
		return sessions
	}
	accounts := config.Accounts{workUltra, sideUltra}
	doc := func(at time.Time) status.Document {
		return readDoc(at, readAccount(side, at, window(fiveHour, 0.13, At(18, 50, 0))), readAccount(work, at, window(fiveHour, 0.5, At(17, 10, 0))))
	}
	later := At(14, 43, 7)
	return []AccountsMoment{
		{
			Name: "six sessions on the account shown", Accounts: accounts, WeekStarts: time.Monday,
			Days: filing{}.summaries(At(0, 0, 0), now), Doc: doc(now), Now: now, Sessions: listed(now, ""),
			Want: map[string]Figures{side: {FigureRunning: "d28c c61b 7f3a db8a 9c2e 41e0"}, work: {FigureRunning: "5b19"}},
		},
		{
			Name: "the session selected ended", Accounts: accounts, WeekStarts: time.Monday,
			Days: filing{}.summaries(At(0, 0, 0), later), Doc: doc(later), Now: later, Sessions: listed(later, D28C),
			Want: map[string]Figures{side: {FigureRunning: "c61b 7f3a db8a 9c2e 41e0"}},
		},
	}
}

// A period just begun is priced whole, though it records nothing yet.
func atMidnight() []AccountsMoment {
	accounts := config.Accounts{workUltra}
	moment := func(name string, now time.Time, period views.Period, recorded string, want Figures) AccountsMoment {
		f := filing{}
		for at := in2026(time.September, 28, 10, 0, 0); at.Before(now); at = at.AddDate(0, 0, 1) {
			f.serve(work, at, opus, 1, "w-session")
		}
		return AccountsMoment{
			Name: name, Accounts: accounts, WeekStarts: time.Monday, Days: f.summaries(in2026(time.September, 28, 0, 0, 0), now),
			Doc: readDoc(now), Now: now, Period: period, Page: Figures{FigureRecorded: recorded}, Want: map[string]Figures{work: want},
		}
	}
	return []AccountsMoment{
		moment("today at a second to midnight", in2026(time.September, 30, 23, 59, 59), views.LengthToday.Now(), "yes",
			Figures{FigureRequests: "1", FigureAgainst: "0.6× of $7"}),
		moment("today at a second after midnight", in2026(time.October, 1, 0, 0, 1), views.LengthToday.Now(), "no",
			Figures{FigureRequests: "0", FigureAgainst: "0.0× of $7"}),
		moment("this week at a second to midnight on its last day", in2026(time.October, 4, 23, 59, 59), views.LengthThisWeek.Now(), "yes",
			Figures{FigureRequests: "7", FigureAgainst: "0.6× of $46"}),
		moment("this week on its first day, a second after midnight", in2026(time.October, 5, 0, 0, 1), views.LengthThisWeek.Now(), "no",
			Figures{FigureRequests: "0", FigureAgainst: "0.0× of $46"}),
	}
}

func movesLimitsAndRunsOut() AccountsMoment {
	f := filing{}
	f.weekly(work, in2026(time.September, 27, 21, 0, 0), 1)
	f.weekly(personal, in2026(time.September, 27, 21, 0, 0), 1)
	f.weekly(side, in2026(time.September, 28, 10, 0, 0), 0.6)
	f.ranOut(work, in2026(time.September, 25, 11, 0, 0))
	f.serve(work, in2026(time.September, 28, 9, 0, 0), opus, 2, "w1", "w2")
	f.serve(personal, in2026(time.September, 28, 9, 0, 0), sonnet, 2, "p1", "p2")
	f.serve(side, in2026(time.September, 28, 9, 0, 0), haiku, 1, "s1")
	f.moved(work, side, in2026(time.September, 29, 14, 0, 0), 3)
	f.moved(personal, work, in2026(time.September, 30, 14, 0, 0), 1)
	f.moved(personal, side, At(11, 0, 0), 1)
	f.limited(work, fiveHour, in2026(time.September, 28, 15, 0, 0), in2026(time.September, 29, 16, 0, 0))
	f.limited(work, week, in2026(time.September, 30, 18, 0, 0))
	now := At(14, 42, 7)
	doc := readDoc(now,
		readAccount(work, now, window(fiveHour, 0.5, At(17, 10, 0)), window(week, 0.34, in2026(time.October, 4, 21, 0, 0))),
		readAccount(personal, now, window(fiveHour, 0.4, At(16, 30, 0)), window(week, 0.66, in2026(time.October, 4, 21, 0, 0))),
		readAccount(side, now, window(fiveHour, 0.13, At(18, 50, 0)), window(week, 0.78, in2026(time.October, 5, 10, 0, 0))))
	doc.Best = side
	doc.Events = numbered(
		status.Event{At: At(14, 41, 11), Kind: status.EventStarted, Account: side, Session: C61B, Reason: status.ReasonNew},
		status.Event{At: At(14, 40, 0), Kind: status.EventRestart, Reason: "the config changed"},
		status.Event{At: At(14, 38, 0), Kind: status.EventPressure, Account: personal, Windows: []string{fiveHour}, Until: At(16, 5, 0)},
		status.Event{At: At(14, 31, 40), Kind: status.EventMoved, Session: "db8a71e3", From: work, To: side, Reason: "moved: work is at its reserve", ForcedBy: 3},
		status.Event{At: At(14, 31, 20), Kind: status.EventMoved, Session: "7f3a1c9e", From: work, To: side, Reason: "moved: work is at its reserve", ForcedBy: 3},
		status.Event{At: At(14, 31, 3), Kind: status.EventCap, Account: work, Windows: []string{fiveHour}, Reserve: 0.05, Count: 2, To: side},
		status.Event{At: At(13, 40, 0), Kind: status.EventPin, Account: personal, Accounts: []string{personal, side}},
		status.Event{At: At(12, 10, 0), Kind: status.EventPrimed, Account: work, Windows: []string{fiveHour}, Until: At(17, 10, 0)},
	)
	return AccountsMoment{
		Name: "moves both ways, limits in two windows, a week run out and one used up", Accounts: config.Accounts{workUltra, personalUltra, sideUltra},
		WeekStarts: time.Monday, Days: f.summaries(in2026(time.September, 21, 0, 0, 0), now), Doc: doc, Now: now,
		Want: map[string]Figures{
			work: {FigureMoved: "on 1 off 3", FigureLimits: "5h×2 7d×1", FigureLeft: "0%", FigureRanOut: "2026-09-25",
				FigureLately: "reached its cap: 2 sessions moved to side | primed: its 5-hour window started"},
			personal: {FigureMoved: "on 0 off 2", FigureLimits: "", FigureLeft: "0%", FigureRanOut: "",
				FigureLately: "came under pressure: out ~16:05 at this pace | pinned with side, by hand"},
			side: {FigureMoved: "on 4 off 0", FigureLeft: "40%", FigureRanOut: "",
				FigureLately: "c61b started here, the best | 2 sessions came from work: work reached its cap | pinned with personal, by hand"},
			"": {FigureMoved: "on 5 off 5", FigureLimits: "5h×2 7d×1", FigureLeft: "—",
				FigureLately: "c61b started on side, the best | personal came under pressure: its 5-hour runs out ~16:05 | work reached its cap: 2 sessions moved to side"},
		},
	}
}

func plansAndUnpriced() AccountsMoment {
	f := filing{}
	f.serve(work, in2026(time.September, 29, 10, 0, 0), opus, 2, "w1")
	f.serve(side, in2026(time.September, 29, 10, 0, 0), opus, 1, "s1")
	f.serve(side, in2026(time.September, 29, 11, 0, 0), unknownModel, 1, "s1")
	f.serve("spare", in2026(time.September, 30, 10, 0, 0), unknownModel, 2, "x1")
	now := At(14, 42, 7)
	return AccountsMoment{
		Name:     "no plan, two of three plans, worth part and wholly unpriced",
		Accounts: config.Accounts{workUltra, {ID: side, Label: side, Plan: "pro"}, {ID: "spare", Label: "spare"}}, WeekStarts: time.Monday,
		Days: f.summaries(in2026(time.September, 28, 0, 0, 0), now), Doc: readDoc(now), Now: now,
		Want: map[string]Figures{
			work:    {FigureWorth: "$8", FigurePlan: "Ultra $200/mo", FigureAgainst: "0.2× of $46"},
			side:    {FigureWorth: "$4+", FigurePlan: "Pro $20/mo", FigureAgainst: "0.9× of $5"},
			"spare": {FigureWorth: "unpriced", FigurePlan: "—", FigureAgainst: "—"},
			"":      {FigureWorth: "$12+", FigurePlan: "$220/mo", FigurePlansOf: "2 of 3", FigureAgainst: "0.2× of $51"},
		},
	}
}

// A version 1 summary read no minutes, so work's are partly known.
func versionOneAmongTheDays() AccountsMoment {
	f := filing{}
	f.serve(work, in2026(time.September, 29, 10, 0, 0), opus, 1, "w1")
	f.on(work, in2026(time.September, 29, 10, 0, 0)).MinutesAtCap = new(40)
	f.on(work, in2026(time.September, 30, 10, 0, 0)).MinutesAtLimit = new(15)
	now := At(14, 42, 7)
	days := f.summaries(in2026(time.September, 28, 0, 0, 0), now)
	days[0] = ledger.Summary{Version: 1, Day: days[0].Day, Accounts: []ledger.AccountDay{
		{Account: work, Models: []ledger.ModelDay{modelDay(opus, 2)}, Sessions: 2},
	}}
	return AccountsMoment{
		Name: "a summary of version 1 among the days", Accounts: config.Accounts{workUltra}, WeekStarts: time.Monday,
		Days: days, Doc: readDoc(now), Now: now,
		Want: map[string]Figures{
			work: {FigureRequests: "3", FigureSessions: "3", FigureMinutes: "55", FigurePartial: "partial"},
			"":   {FigureMinutes: "55", FigurePartial: "partial"},
		},
	}
}

// Only the router measures demand, so probing has none.
func probing() AccountsMoment {
	now := At(14, 42, 7)
	doc := readDoc(now, readAccount(work, now, window(fiveHour, 0.5, At(17, 10, 0))), readAccount(side, now, window(fiveHour, 0.13, At(18, 50, 0))))
	doc.Source, doc.Router, doc.Demand = status.SourceProbe, status.Health{}, nil
	return AccountsMoment{
		Name: "probing, no sessions and no events", Accounts: config.Accounts{workUltra, sideUltra}, WeekStarts: time.Monday,
		Days: filing{}.summaries(At(0, 0, 0), now), Doc: doc, Now: now,
		Want: map[string]Figures{work: {FigureRunning: "", FigureLately: ""}, side: {FigureRunning: "", FigureLately: ""}, "": {FigureLately: ""}},
	}
}

const unknownModel = "claude-opus-9"

// filing is keyed by local date, then account id.
type filing map[string]map[string]*ledger.AccountDay

// on files the account's day if it isn't yet. MinutesAtCap and MinutesAtLimit
// start at 0, read: nil would mean unread.
func (f filing) on(id string, t time.Time) *ledger.AccountDay {
	date := dayfile.DateOf(t)
	if f[date] == nil {
		f[date] = make(map[string]*ledger.AccountDay)
	}
	if f[date][id] == nil {
		f[date][id] = &ledger.AccountDay{Account: id, SessionIDs: []string{}, Highest: map[string]float64{}, Rise: map[string]float64{},
			Resets: []ledger.Reset{}, MinutesAtCap: new(0), MinutesAtLimit: new(0)}
	}
	return f[date][id]
}

func (f filing) serve(id string, t time.Time, model string, n int, sessions ...string) {
	d := f.on(id, t)
	d.Models = append(d.Models, modelDay(model, n))
	for _, s := range sessions {
		if !slices.Contains(d.SessionIDs, s) {
			d.SessionIDs = append(d.SessionIDs, s)
		}
	}
	d.Sessions = len(d.SessionIDs)
}

// Each request is a million input tokens.
func modelDay(model string, n int) ledger.ModelDay {
	usage, _ := json.Marshal(map[string]int{"input_tokens": n * 1_000_000})
	return ledger.ModelDay{Model: model, Upstream: n, Usage: usage}
}

// weekly files one week reset a week from first; befores are each week's use
// just before it, oldest first.
func (f filing) weekly(id string, first time.Time, befores ...float64) {
	for i, before := range befores {
		at := first.AddDate(0, 0, 7*i)
		d := f.on(id, at)
		d.Resets = append(d.Resets, ledger.Reset{Window: week, At: at.UTC(), Before: before})
		d.Highest[week] = max(d.Highest[week], before)
	}
}

func (f filing) ranOut(id string, at ...time.Time) {
	f.limited(id, week, at...)
}

func (f filing) limited(id, key string, at ...time.Time) {
	for _, t := range at {
		d := f.on(id, t)
		d.Limits = append(d.Limits, ledger.Limit{Window: key, At: t.UTC()})
	}
}

func (f filing) moved(from, to string, t time.Time, n int) {
	f.on(from, t).MovedOff += n
	f.on(to, t).MovedOn += n
}

// Version 2 is the first to name sessions and read minutes.
func (f filing) summaries(first, last time.Time) []ledger.Summary {
	var days []ledger.Summary
	for _, date := range dayfile.Span(first, last) {
		s := ledger.Summary{Version: 2, Day: date}
		for _, id := range slices.Sorted(maps.Keys(f[date])) {
			s.Accounts = append(s.Accounts, *f[date][id])
		}
		days = append(days, s)
	}
	return days
}

func readDoc(at time.Time, accounts ...status.Account) status.Document {
	doc := status.Document{Source: status.SourceRouter, GeneratedAt: at, Router: status.Health{Healthy: true}}
	for _, a := range accounts {
		doc.Accounts = append(doc.Accounts, a.AsOf(claude.Policy(), at))
	}
	if len(accounts) > 0 {
		doc.Best = accounts[0].ID
	}
	doc.Demand = DemandOf(doc.Accounts)
	return doc
}

// DemandOf takes each account to go on as fast as now for a day, with all its
// sessions staying on it. The rates are in Pro weeks, sized by plan.
func DemandOf(accounts []status.Account) *status.Demand {
	plans := make([]string, len(accounts))
	for i, a := range accounts {
		plans[i] = a.Plan
	}
	var day float64
	sizes, _ := ledger.Pricing.Sizes(plans)
	for i, size := range sizes {
		for _, r := range accounts[i].Rates {
			if r.Window == claude.Policy().Perishable {
				day += r.Fast * float64(size)
			}
		}
	}
	return &status.Demand{Day: day, Hours: 24, Hold: heldOn}
}

var heldOn = []status.HoldPoint{{Hours: 1, Share: 1}, {Hours: 3, Share: 1}, {Hours: 6, Share: 1}, {Hours: 12, Share: 1}, {Hours: 24, Share: 1}, {Hours: 48, Share: 1}}

func readAccount(id string, at time.Time, windows ...quota.Window) status.Account {
	return status.Account{ID: id, Label: id, TokenSet: true, FetchedAt: at, Windows: windows}
}

func withLimit(a status.Account, windows []string, until time.Time) status.Account {
	a.Limit = status.Limit{ID: 1, Windows: windows, Until: until}
	return a
}

func window(key string, used float64, resets time.Time) quota.Window {
	return quota.Window{Key: key, Label: claude.WindowLabel(key), Utilization: used, ResetsAt: resets}
}

func spent(key string, used float64, resets time.Time) quota.Window {
	w := window(key, used, resets)
	w.Status = quota.StatusRejected
	return w
}

// numbered takes the events newest first, as the router's document lists them.
func numbered(events ...status.Event) []status.Event {
	for i := range events {
		events[i].ID = len(events) - i
	}
	return events
}
