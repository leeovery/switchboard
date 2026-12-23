package views_test

import (
	"encoding/json"
	"io/fs"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func october(day, hour, minute int) time.Time {
	return time.Date(2026, 10, day, hour, minute, 0, 0, time.Local)
}

var now = october(7, 13, 12)

const (
	older    = "0a1b2c3d-1111-4000-8000-000000000001"
	mover    = "0a1b2c3d-2222-4000-8000-000000000002"
	quiet    = "0a1b2c3d-3333-4000-8000-000000000003"
	early    = "0a1b2c3d-4444-4000-8000-000000000004"
	rescored = "0a1b2c3d-5555-4000-8000-000000000005"
)

const (
	opus  = "claude-opus-5-5"
	haiku = "claude-haiku-4-5"
)

// hourUsage writes 1,000 for an hour and reads 100,000, plus 10 input: a prompt of 101,010, worth
// $0.03804 at Opus 5.5's prices. fiveMinuteUsage is the same for five minutes, $0.03504.
const (
	hourUsage = `{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":100000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":1000},"output_tokens":500}`
	fiveMinuteUsage = `{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":100000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":1000,"ephemeral_1h_input_tokens":0},"output_tokens":500}`
	smallUsage = `{"input_tokens":100,"output_tokens":10}`
)

func micro(n int64) ledger.Picodollars {
	return ledger.Picodollars(n * 1_000_000)
}

func priced(n int64, unpriced ...string) views.Worth {
	amount := micro(n)
	return views.Worth{Amount: &amount, Unpriced: unpriced}
}

func cost(n int64) *ledger.Picodollars {
	c := micro(n)
	return &c
}

// In millionths of a dollar.
const (
	hourWorth         = 38040
	smallWorth        = 150
	hourRewrite       = 101010 * 8
	fiveMinuteRewrite = 101010 * 5
	hourWrite         = 1000 * 8
)

func line(session, model, account, reason string, at time.Time, usage string) ledger.Line {
	l := ledger.Line{At: at, Kind: ledger.KindMessage, Session: session, Model: model, Account: account, Reason: reason, Status: 200, Attempts: 1}
	if usage != "" {
		l.Usage = json.RawMessage(usage)
	}
	return l
}

func in(dir string, l ledger.Line) ledger.Line {
	l.Dir = dir
	return l
}

func movedFrom(from string, l ledger.Line) ledger.Line {
	l.From = from
	return l
}

type fakeLedger struct {
	lines     []ledger.Line
	summaries []ledger.Summary
	now       time.Time
}

func (f fakeLedger) Days(time.Time) []ledger.Summary {
	return f.summaries
}

func (f fakeLedger) DaysOn(dates []string) []ledger.Summary {
	return slices.DeleteFunc(slices.Clone(f.summaries), func(s ledger.Summary) bool { return !slices.Contains(dates, s.Day) })
}

func (f fakeLedger) DaysHeldOn(dates []string) ([]ledger.Summary, bool) {
	if slices.Contains(dates, dayfile.DateOf(f.now)) {
		return nil, false
	}
	return f.DaysOn(dates), true
}

func (f fakeLedger) Today(ledger.Mark) ([]ledger.Held, ledger.Mark, bool) {
	start := dayfile.DayStart(f.now, 0)
	var today []ledger.Held
	for _, l := range f.lines {
		if !l.At.Before(start) {
			today = append(today, ledger.Held{Line: l})
		}
	}
	return today, ledger.Mark{}, true
}

func (f fakeLedger) Day(date string) []ledger.Held {
	var day []ledger.Held
	for _, l := range f.lines {
		if dayfile.DateOf(l.At) == date && !l.At.After(f.now) {
			day = append(day, ledger.Held{Line: l})
		}
	}
	return day
}

func (f fakeLedger) DaySide(string, int) (json.RawMessage, bool) {
	return nil, false
}

func (f fakeLedger) DayRows(string, int) (ledger.DayRows, bool) {
	return ledger.DayRows{}, false
}

func (f fakeLedger) RowChunk(string, ledger.RowsChunk) ([]byte, error) {
	return nil, fs.ErrNotExist
}

func (f fakeLedger) FirstLinesDay(time.Time) (time.Time, error) {
	if len(f.lines) == 0 {
		return time.Time{}, fs.ErrNotExist
	}
	return dayfile.DayStart(f.lines[0].At, 0), nil
}

func (f fakeLedger) Session(id string, within ...ledger.Span) iter.Seq[ledger.Held] {
	return func(yield func(ledger.Held) bool) {
		spanned := ledger.Spanning(within)
		for _, l := range slices.Backward(f.lines) {
			if l.Session == id && spanned(dayfile.DateOf(l.At)) && !yield(ledger.Held{Line: l}) {
				return
			}
		}
	}
}

func (f fakeLedger) Sessions(_ ledger.RoutedIn, ids []string, _ func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return ledger.SessionsWhole(f.sessions(ids, true, take))
}

func (f fakeLedger) SessionsOf(_ ledger.RoutedIn, ids []string, _ func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return ledger.SessionsWhole(f.sessions(ids, false, take))
}

func (f fakeLedger) sessions(ids []string, todays bool, take func(string, ledger.Line)) map[string][]ledger.Line {
	start := dayfile.DayStart(f.now, 0)
	wanted := make(map[string]bool)
	for _, id := range ids {
		wanted[id] = true
	}
	for _, l := range f.lines {
		if todays && l.Kind == ledger.KindMessage && l.Session != "" && !l.At.Before(start) && !l.At.After(f.now) {
			wanted[l.Session] = true
		}
	}
	read := make(map[string]bool)
	for _, date := range dayfile.Dates(f.now, f.now) {
		read[date] = true
	}
	for _, s := range f.summaries {
		read[s.Day] = read[s.Day] || slices.ContainsFunc(s.Accounts, func(a ledger.AccountDay) bool {
			return slices.ContainsFunc(a.SessionIDs, func(id string) bool { return wanted[id] })
		})
	}
	sessions := make(map[string][]ledger.Line)
	for _, l := range f.lines {
		date := l.At.Local().Format(time.DateOnly)
		if !read[date] || l.At.After(f.now) {
			continue
		}
		if take != nil {
			take(date, l)
		}
		if wanted[l.Session] {
			sessions[l.Session] = append(sessions[l.Session], l)
		}
	}
	return sessions
}

func naming(date string, ids ...string) ledger.Summary {
	return ledger.Summary{Version: 2, Day: date, Accounts: []ledger.AccountDay{{Account: "work", Sessions: len(ids), SessionIDs: ids}}}
}

func world() fakeLedger {
	noSession := line("", opus, "work", "new", october(7, 8, 30), hourUsage)
	check := line(early, haiku, "work", "new", october(7, 8, 0), smallUsage)
	check.Kind = ledger.KindCheck
	count := line(early, opus, "work", "sticky", october(7, 12, 5), "")
	count.Kind = ledger.KindCount
	cutOff := line(early, opus, "work", "sticky", october(7, 11, 0), "")
	cutOff.CutOff = true
	return fakeLedger{now: now, summaries: []ledger.Summary{naming("2026-10-06", older)}, lines: []ledger.Line{
		in("~/Code/api", line(older, opus, "work", "new", october(6, 22, 0), hourUsage)),
		in("~/Code/web", line(early, opus, "work", "new", october(7, 8, 0), hourUsage)),
		check,
		noSession,
		in("~/Code/api", line(older, opus, "work", "sticky", october(7, 9, 0), hourUsage)),
		line(rescored, opus, "work", "new", october(7, 9, 0), hourUsage),
		in("~/Code/cli", line(mover, opus, "work", "new", october(7, 10, 0), hourUsage)),
		line(early, "claude-opus-9", "work", "sticky", october(7, 10, 30), smallUsage),
		cutOff,
		line(mover, haiku, "work", "new", october(7, 11, 30), smallUsage),
		line(mover, opus, "work", "sticky", october(7, 11, 40), hourUsage),
		movedFrom("work", line(mover, opus, "side", "moved: work hit its limit", october(7, 12, 0), hourUsage)),
		movedFrom("work", line(rescored, opus, "side", "rescored after 3h idle", october(7, 12, 0), hourUsage)),
		count,
	}}
}

var routed = []status.Session{
	{ID: mover, Assignments: []status.Assignment{
		{Model: opus, Account: "side", Dir: "~/Code/cli", InFlight: status.Answering, Reason: "moved: work hit its limit", LastSeen: october(7, 13, 11)},
		{Model: haiku, Account: "work", InFlight: status.Asking, Reason: "sticky", LastSeen: october(7, 13, 5)},
	}},
	{ID: older, Assignments: []status.Assignment{{Model: opus, Account: "work", Reason: "sticky", LastSeen: october(7, 13, 10)}}},
	{ID: quiet, Assignments: []status.Assignment{{Model: "claude-sonnet-5-5", Account: "side", Reason: "new", LastSeen: october(7, 12, 40)}}},
}

func routingSaid(reason, from, to string, c *ledger.Picodollars) views.RoutingSaid {
	facts := status.Facts{From: from, To: to}
	return views.RoutingSaid{Words: status.RoutingWords(reason, facts), Brief: status.BriefWords(reason, facts), From: from, Cost: c, Rewrote: c != nil}
}

func utc(t time.Time) time.Time {
	return t.UTC()
}

func TestTheListHoldsTodaysSessionsRunningThenEnded(t *testing.T) {
	got := views.ListSessions(views.SessionSources{Running: routed, Ledger: world(), Prices: ledger.Pricing, Now: now})
	want := views.SessionList{GeneratedAt: utc(now), PricesAsOf: "2026-12-22", Sessions: []views.ListedSession{
		{
			Session: older, Dir: "~/Code/api", Project: "~/Code/api", Account: "work", Model: opus, Running: true, LastSeen: utc(october(7, 13, 10)),
			// Its cache went cold after its last request, however lately the router saw it.
			Models:  []views.SessionModel{{Model: opus, Account: "work", Reason: "sticky"}},
			Started: utc(october(6, 22, 0)), Requests: 1, Worth: priced(hourWorth),
			Activity: views.Activity{Since: utc(october(7, 13, 10)), LastSeen: utc(october(7, 13, 10))},
		},
		{
			Session: mover, Dir: "~/Code/cli", Project: "~/Code/cli", Account: "side", Model: opus, Running: true, LastSeen: utc(october(7, 13, 11)),
			Models: []views.SessionModel{
				{Model: opus, Account: "side", Reason: "moved: work hit its limit"},
				{Model: haiku, Account: "work", Reason: "sticky"},
			},
			State: status.Answering, MoveCost: cost(hourRewrite), Started: utc(october(7, 10, 0)), Requests: 4, Worth: priced(3*hourWorth + smallWorth),
			Moved:    &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work hit its limit", Cost: cost(hourWrite)},
			Activity: views.Activity{Doing: views.Answering, Since: utc(october(7, 13, 11)), LastSeen: utc(october(7, 13, 11))},
			Mark:     views.MarkAnswering,
			Routing:  routingSaid("moved: work hit its limit", "work", "side", cost(hourWrite)),
		},
		{
			Session: quiet, Account: "side", Model: "claude-sonnet-5-5", Running: true, LastSeen: utc(october(7, 12, 40)),
			Models:   []views.SessionModel{{Model: "claude-sonnet-5-5", Account: "side", Reason: "new"}},
			Activity: views.Activity{Since: utc(october(7, 12, 40)), LastSeen: utc(october(7, 12, 40))},
		},
		{
			Session: rescored, Account: "side", Model: opus, Ended: utc(october(7, 12, 0)), Started: utc(october(7, 9, 0)), Requests: 2, Worth: priced(2 * hourWorth),
			Moved:    &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "rescored after 3h idle"},
			Activity: views.Activity{Doing: views.Ended, Since: utc(october(7, 12, 0)), LastSeen: utc(october(7, 12, 0))},
			Mark:     views.MarkMoved, Routing: routingSaid("rescored after 3h idle", "work", "side", nil),
		},
		{
			Session: early, Dir: "~/Code/web", Project: "~/Code/web", Account: "work", Model: opus, Ended: utc(october(7, 11, 0)), Started: utc(october(7, 8, 0)),
			Requests: 3, Worth: priced(hourWorth, "claude-opus-9", "no_usage"),
			Activity: views.Activity{Doing: views.Ended, Since: utc(october(7, 11, 0)), LastSeen: utc(october(7, 11, 0))},
		},
	}, Today: views.SessionsToday{Sessions: 5, Requests: 10, Worth: priced(5*hourWorth+smallWorth+2*hourWorth, "claude-opus-9", "no_usage")}}
	assertList(t, got, want)
}

func TestWithoutTheRouterTheListHoldsTodaysSessionsAsEnded(t *testing.T) {
	got := views.ListSessions(views.SessionSources{Ledger: world(), Prices: ledger.Pricing, Now: now})
	var sessions []string
	for _, s := range got.Sessions {
		if s.Running || !s.LastSeen.IsZero() || s.Models != nil || s.State != "" || s.MoveCost != nil || s.Ended.IsZero() {
			t.Errorf("without the router, session %s is %+v, want it ended, with nothing the router says", s.Session, s)
		}
		sessions = append(sessions, s.Session)
	}
	// mover and rescored ended at noon alike, so ids order them.
	if want := []string{mover, rescored, early, older}; !slices.Equal(sessions, want) {
		t.Errorf("without the router, the List holds %q, want %q, the latest ended first", sessions, want)
	}
	if mover := got.Sessions[0]; mover.Account != "side" || mover.Dir != "~/Code/cli" || mover.Moved == nil || !mover.Ended.Equal(october(7, 12, 0)) {
		t.Errorf("without the router, mover is %+v, want it on side, in ~/Code/cli, moved there, ended at noon, as its lines say", mover)
	}
	if older := got.Sessions[3]; !older.Started.Equal(october(6, 22, 0)) || older.Requests != 1 {
		t.Errorf("without the router, older is %+v, want it started yesterday, with today's one request", older)
	}
	want := views.SessionsToday{Sessions: 4, Requests: 10, Worth: priced(7*hourWorth+smallWorth, "claude-opus-9", "no_usage")}
	if !reflect.DeepEqual(got.Today, want) {
		t.Errorf("without the router, today sums to %+v, want %+v", got.Today, want)
	}
}

func TestTheListIsEmptyWithoutSessions(t *testing.T) {
	got := views.ListSessions(views.SessionSources{Ledger: fakeLedger{now: now}, Prices: ledger.Pricing, Now: now})
	want := views.SessionList{GeneratedAt: utc(now), PricesAsOf: "2026-12-22", Sessions: []views.ListedSession{}}
	assertList(t, got, want)
}

func TestAMovesCostIsLeftOutWhereTheSessionsCacheWouldHaveRunOut(t *testing.T) {
	tests := []struct {
		name     string
		usage    string
		lastSeen time.Duration
		inFlight string
		want     *ledger.Picodollars
	}{
		{name: "idle within an hour, its writes an hour's", usage: hourUsage, lastSeen: 59 * time.Minute, want: cost(hourRewrite)},
		{name: "idle an hour, its writes an hour's", usage: hourUsage, lastSeen: time.Hour, want: cost(hourRewrite)},
		{name: "idle over an hour, its writes an hour's", usage: hourUsage, lastSeen: 61 * time.Minute},
		{name: "idle within five minutes, its writes five minutes'", usage: fiveMinuteUsage, lastSeen: 4 * time.Minute, want: cost(fiveMinuteRewrite)},
		{name: "idle over five minutes, its writes five minutes'", usage: fiveMinuteUsage, lastSeen: 6 * time.Minute},
		{name: "asking, however long since it was seen", usage: fiveMinuteUsage, lastSeen: 6 * time.Minute, inFlight: status.Asking, want: cost(fiveMinuteRewrite)},
		{name: "its last answer without usage, its prompt not known", lastSeen: time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seen := now.Add(-tt.lastSeen)
			l := fakeLedger{now: now, lines: []ledger.Line{line(mover, opus, "work", "new", seen, tt.usage)}}
			running := []status.Session{{ID: mover, Assignments: []status.Assignment{
				{Model: opus, Account: "work", Reason: "new", InFlight: tt.inFlight, LastSeen: seen},
			}}}
			got := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || !reflect.DeepEqual(got.Sessions[0].MoveCost, tt.want) {
				t.Errorf("the List holds %+v, want one session, its move cost %v", got.Sessions, amount(tt.want))
			}
		})
	}
}

func TestAMovesCostIsIdleFromTheEndOfTheRequestItPrices(t *testing.T) {
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	tests := []struct {
		name string
		// class is of a request five minutes ago whose answer gave no usage, "" for none; flying is
		// the model of a request in flight, "" for none.
		took         time.Duration
		then, flying string
		want         *ledger.Picodollars
	}{
		{name: "over its cache's hour since it ended, a side request of another model since keeping nothing warm"},
		{name: "within its cache's hour since it ended, though it arrived longer ago", took: 15 * time.Minute, want: cost(hourRewrite)},
		{name: "over its cache's hour since it ended, another model's request in flight", flying: haiku},
		{name: "a request of its model in flight", flying: opus, want: cost(hourRewrite)},
		{name: "within its cache's hour since its conversation's last request, its answer giving no usage", then: "main", want: cost(hourRewrite)},
		{name: "within its cache's hour since its conversation's compaction", then: "compaction", want: cost(hourRewrite)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			turn := of("main", line(mover, opus, "work", "new", ago(70*time.Minute), hourUsage))
			turn.TotalMS = tt.took.Milliseconds()
			l := fakeLedger{now: now, lines: []ledger.Line{turn, of("auxiliary", line(mover, haiku, "work", "new", ago(2*time.Minute), smallUsage))}}
			if tt.then != "" {
				l.lines = []ledger.Line{turn, of(tt.then, line(mover, opus, "work", "sticky", ago(5*time.Minute), ""))}
			}
			assignment := func(model string, seen time.Time) status.Assignment {
				a := status.Assignment{Model: model, Account: "work", Reason: "sticky", LastSeen: seen}
				if model == tt.flying {
					a.InFlight = status.Asking
				}
				return a
			}
			running := []status.Session{{ID: mover, Assignments: []status.Assignment{assignment(haiku, ago(2*time.Minute)), assignment(opus, ago(70*time.Minute))}}}
			got := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || !reflect.DeepEqual(got.Sessions[0].MoveCost, tt.want) {
				t.Errorf("the List holds %+v, want one session, its move cost %v", got.Sessions, amount(tt.want))
			}
		})
	}
}

func of(class string, l ledger.Line) ledger.Line {
	l.Class = class
	return l
}

func TestAMovesCostIsOfTheSessionsOwnConversation(t *testing.T) {
	// 100 tokens written again for an hour.
	const titleRewrite = 100 * 2
	tests := []struct {
		name  string
		lines []ledger.Line
		want  *ledger.Picodollars
	}{
		{
			name: "its last turn's, a side request after it",
			lines: []ledger.Line{of("main", line(mover, opus, "work", "new", october(7, 13, 0), hourUsage)),
				of("auxiliary", line(mover, haiku, "work", "new", october(7, 13, 10), smallUsage))},
			want: cost(hourRewrite),
		},
		{
			name: "its last turn whose answer gave usage",
			lines: []ledger.Line{of("main", line(mover, opus, "work", "new", october(7, 12, 50), hourUsage)),
				of("auxiliary", line(mover, haiku, "work", "new", october(7, 13, 0), smallUsage)),
				of("main", line(mover, opus, "work", "sticky", october(7, 13, 5), ""))},
			want: cost(hourRewrite),
		},
		{
			name: "none, where no turn of its own gave usage",
			lines: []ledger.Line{of("subagent", line(mover, opus, "work", "new", october(7, 13, 0), hourUsage)),
				line(mover, haiku, "work", "new", october(7, 13, 10), smallUsage)},
		},
		{
			name: "its last request's, where none says its class",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 13, 0), hourUsage),
				line(mover, haiku, "work", "new", october(7, 13, 10), smallUsage)},
			want: cost(titleRewrite),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			running := []status.Session{{ID: mover, Assignments: []status.Assignment{{Model: opus, Account: "work", Reason: "sticky", LastSeen: now}}}}
			l := fakeLedger{now: now, lines: tt.lines}
			got := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || !reflect.DeepEqual(got.Sessions[0].MoveCost, tt.want) {
				t.Errorf("the List holds %+v, want one session, its move cost %v", got.Sessions, amount(tt.want))
			}
		})
	}
}

func TestAMoveIsTheOneThatBroughtTheSessionToItsAccountToday(t *testing.T) {
	moving := movedFrom("work", line(mover, opus, "side", "moved: work is at its reserve", october(7, 12, 0), hourUsage))
	tests := []struct {
		name  string
		lines []ledger.Line
		// on is "" where the router doesn't list the session.
		on   string
		want *views.Move
	}{
		{
			name:  "within its cache's hour of its model's last request",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 11, 0), hourUsage), moving},
			want:  &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work is at its reserve", Cost: cost(hourWrite)},
		},
		{
			name:  "over its cache's hour after its model's last request",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 10, 59), hourUsage), moving},
			want:  &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work is at its reserve"},
		},
		{
			name:  "over five minutes after its model's last request, whose writes were five minutes'",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 11, 54), fiveMinuteUsage), moving},
			want:  &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work is at its reserve"},
		},
		{
			name: "however long after another model's last request",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 9, 0), hourUsage),
				line(mover, haiku, "work", "new", october(7, 11, 59), fiveMinuteUsage), moving},
			want: &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work is at its reserve"},
		},
		{
			name:  "its request without usage, its cost not known",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 11, 0), hourUsage), movedFrom("work", line(mover, opus, "side", "moved: work is at its reserve", october(7, 12, 0), ""))},
			want:  &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work is at its reserve"},
		},
		{
			name:  "none, where the router has it on another account since",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 11, 0), hourUsage), moving},
			on:    "work",
		},
		{
			name: "the later, where another moved it on since",
			lines: []ledger.Line{line(mover, opus, "work", "new", october(7, 11, 0), hourUsage), moving,
				movedFrom("side", line(mover, haiku, "personal", "moved: side has no room", october(7, 12, 30), smallUsage))},
			want: &views.Move{At: utc(october(7, 12, 30)), From: "side", Reason: "moved: side has no room", Cost: cost(0)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var running []status.Session
			if tt.on != "" {
				running = []status.Session{{ID: mover, Assignments: []status.Assignment{{Model: opus, Account: tt.on, Reason: "sticky", LastSeen: now}}}}
			}
			l := fakeLedger{now: now, lines: tt.lines}
			got := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || !reflect.DeepEqual(got.Sessions[0].Moved, tt.want) {
				t.Errorf("the List holds %+v, want one session, moved %+v", got.Sessions, tt.want)
			}
		})
	}
}

func TestTheListsAccountModelAndMoveAreItsConversations(t *testing.T) {
	unsent := of("main", line(mover, opus, "", "no account has room", october(7, 12, 40), ""))
	unsent.Status, unsent.Attempts = 429, 0
	l := fakeLedger{now: now, lines: []ledger.Line{
		of("main", line(mover, opus, "work", "new", october(7, 11, 0), hourUsage)),
		of("auxiliary", line(mover, haiku, "work", "new", october(7, 11, 1), smallUsage)),
		of("main", movedFrom("work", line(mover, opus, "side", "moved: work hit its limit", october(7, 12, 0), hourUsage))),
		of("auxiliary", movedFrom("work", line(mover, haiku, "personal", "rescored after 1h 29m idle", october(7, 12, 30), smallUsage))),
		unsent,
	}}
	moved := &views.Move{At: utc(october(7, 12, 0)), From: "work", Reason: "moved: work hit its limit", Cost: cost(hourWrite)}
	tests := []struct {
		name    string
		running []status.Session
	}{
		{name: "ended, as its last request of its conversation left it"},
		{name: "running, as the router routes its conversation, its titles routed since", running: []status.Session{{ID: mover, Assignments: []status.Assignment{
			{Model: haiku, Account: "personal", Reason: "rescored after 1h 29m idle", LastSeen: october(7, 12, 30)},
			{Model: opus, Account: "side", Reason: "moved: work hit its limit", LastSeen: october(7, 12, 0)},
		}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := views.ListSessions(views.SessionSources{Running: tt.running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || got.Sessions[0].Account != "side" || got.Sessions[0].Model != opus || !reflect.DeepEqual(got.Sessions[0].Moved, moved) {
				t.Errorf("the List holds %+v, want one session, on side, of Claude Opus 5.5, moved there %+v", got.Sessions, moved)
			}
		})
	}
}

func TestAMovesCostLastsAsTheSessionsLastWriteToTheCache(t *testing.T) {
	// A last turn that wrote nothing to the cache says nothing of how long its writes last.
	const readOnly = `{"input_tokens":10,"cache_read_input_tokens":100000,"output_tokens":500}`
	tests := []struct {
		name string
		idle time.Duration
		want *ledger.Picodollars
	}{
		{name: "within its five minutes, at a five-minute write's price", idle: 4 * time.Minute, want: cost(100010 * 5)},
		{name: "past its five minutes", idle: 6 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := fakeLedger{now: now, lines: []ledger.Line{
				of("main", line(mover, opus, "work", "new", now.Add(-tt.idle-time.Minute), fiveMinuteUsage)),
				of("main", line(mover, opus, "work", "sticky", now.Add(-tt.idle), readOnly)),
			}}
			running := []status.Session{{ID: mover, Assignments: []status.Assignment{{Model: opus, Account: "work", Reason: "sticky", LastSeen: now.Add(-tt.idle)}}}}
			got := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || !reflect.DeepEqual(got.Sessions[0].MoveCost, tt.want) {
				t.Errorf("the List holds %+v, want one session, its move cost %v", got.Sessions, amount(tt.want))
			}
		})
	}
}

func TestAMoveOnAnEarlierDayIsntToday(t *testing.T) {
	l := fakeLedger{now: now, summaries: []ledger.Summary{naming("2026-10-06", mover)}, lines: []ledger.Line{
		line(mover, opus, "work", "new", october(6, 23, 0), hourUsage),
		movedFrom("work", line(mover, opus, "side", "moved: work hit its limit", october(6, 23, 30), hourUsage)),
		line(mover, opus, "side", "sticky", october(7, 0, 10), hourUsage),
	}}
	got := views.ListSessions(views.SessionSources{Ledger: l, Prices: ledger.Pricing, Now: now})
	if len(got.Sessions) != 1 || got.Sessions[0].Moved != nil || !got.Sessions[0].Started.Equal(october(6, 23, 0)) || got.Sessions[0].Requests != 1 {
		t.Errorf("the List holds %+v, want one session, started yesterday, with today's request alone, and no move today", got.Sessions)
	}
}

type readCounts struct {
	sessionsRead, session, today, days int
}

type countedLedger struct {
	fakeLedger
	counts *readCounts
}

func (c countedLedger) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	c.counts.sessionsRead++
	return c.fakeLedger.Sessions(in, ids, rest, take)
}

func (c countedLedger) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	c.counts.sessionsRead++
	return c.fakeLedger.SessionsOf(in, ids, rest, take)
}

func (c countedLedger) Session(id string, within ...ledger.Span) iter.Seq[ledger.Held] {
	c.counts.session++
	return c.fakeLedger.Session(id, within...)
}

func (c countedLedger) Today(mark ledger.Mark) ([]ledger.Held, ledger.Mark, bool) {
	c.counts.today++
	return c.fakeLedger.Today(mark)
}

func (c countedLedger) Days(from time.Time) []ledger.Summary {
	c.counts.days++
	return c.fakeLedger.Days(from)
}

func TestTheListReadsItsSessionsDaysInOneRead(t *testing.T) {
	counts := &readCounts{}
	l := countedLedger{counts: counts, now: now,
		summaries: []ledger.Summary{naming("2026-10-04", older), naming("2026-10-05", rescored), naming("2026-10-06", mover)},
		lines: []ledger.Line{
			line(older, opus, "work", "new", october(4, 22, 0), hourUsage),
			line(rescored, opus, "work", "new", october(5, 9, 0), hourUsage),
			line(mover, opus, "work", "new", october(6, 23, 0), hourUsage),
			line(older, opus, "work", "sticky", october(7, 9, 0), hourUsage),
			line(mover, opus, "work", "sticky", october(7, 9, 30), hourUsage),
		}}
	got := views.ListSessions(views.SessionSources{Ledger: l, Prices: ledger.Pricing, Now: now})
	started := make(map[string]time.Time)
	for _, s := range got.Sessions {
		started[s.Session] = s.Started
	}
	if want := map[string]time.Time{older: utc(october(4, 22, 0)), mover: utc(october(6, 23, 0))}; !maps.Equal(started, want) {
		t.Errorf("the List's sessions started %v, want %v, those with requests today alone, of whatever day they started", started, want)
	}
	if want := (readCounts{sessionsRead: 1}); *counts != want {
		t.Errorf("the List read the ledger %+v, want its sessions' days in one read, and nothing else", *counts)
	}
}

func TestASessionsDirectoryIsTheRoutersElseItsLines(t *testing.T) {
	tests := []struct {
		name        string
		assignments []status.Assignment
		want        string
	}{
		{name: "the router's, of the model used last that names one", assignments: []status.Assignment{
			{Model: opus, Account: "work", LastSeen: now}, {Model: haiku, Account: "work", Dir: "~/Code/new", LastSeen: now},
		}, want: "~/Code/new"},
		{name: "the router's, of the model seen most lately that names one, whatever its order", assignments: []status.Assignment{
			{Model: opus, Account: "work", Dir: "~/Code/first", LastSeen: october(7, 12, 0)},
			{Model: haiku, Account: "work", Dir: "~/Code/new", LastSeen: october(7, 13, 0)},
		}, want: "~/Code/new"},
		{name: "its lines', where the router names none", assignments: []status.Assignment{{Model: opus, Account: "work"}}, want: "~/Code/old"},
		{name: "its lines', without the router", want: "~/Code/old"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := fakeLedger{now: now, lines: []ledger.Line{
				in("~/Code/first", line(mover, opus, "work", "new", october(7, 9, 0), hourUsage)),
				in("~/Code/old", line(mover, opus, "work", "sticky", october(7, 10, 0), hourUsage)),
				line(mover, opus, "work", "sticky", october(7, 11, 0), hourUsage),
			}}
			var running []status.Session
			if tt.assignments != nil {
				running = []status.Session{{ID: mover, Assignments: tt.assignments}}
			}
			got := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
			if len(got.Sessions) != 1 || got.Sessions[0].Dir != tt.want {
				t.Errorf("the List holds %+v, want one session in %s", got.Sessions, tt.want)
			}
		})
	}
}

func TestASessionsStateIsItsBusiestModels(t *testing.T) {
	tests := []struct {
		inFlight []string
		want     string
	}{
		{inFlight: []string{"", ""}},
		{inFlight: []string{"", status.Asking}, want: status.Asking},
		{inFlight: []string{status.Asking, status.Answering}, want: status.Answering},
		{inFlight: []string{status.Answering, status.Asking}, want: status.Answering},
	}
	for _, tt := range tests {
		running := []status.Session{{ID: mover, Assignments: []status.Assignment{
			{Model: opus, Account: "work", InFlight: tt.inFlight[0], LastSeen: now},
			{Model: haiku, Account: "side", InFlight: tt.inFlight[1], LastSeen: now},
		}}}
		got := views.ListSessions(views.SessionSources{Running: running, Ledger: fakeLedger{now: now}, Prices: ledger.Pricing, Now: now})
		if len(got.Sessions) != 1 || got.Sessions[0].State != tt.want {
			t.Errorf("with its models' in flight %q, the List holds %+v, want one session, %q", tt.inFlight, got.Sessions, tt.want)
		}
	}
}

func assertList(t *testing.T, got, want views.SessionList) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("the List is\n%s\ndoing\n%s\nwant\n%s\ndoing\n%s", gotJSON, doingOf(got), wantJSON, doingOf(want))
	}
}

func doingOf(list views.SessionList) string {
	var says []string
	for _, s := range list.Sessions {
		says = append(says, status.ShortID(s.Session)+": "+said(s.Activity))
	}
	return strings.Join(says, "\n")
}

func amount(c *ledger.Picodollars) string {
	if c == nil {
		return "none"
	}
	return c.Cents()
}

func TestAListsSourceIsTheRoutersOnlyWhereItListedTheSessions(t *testing.T) {
	tests := []struct {
		name            string
		asked, unlisted bool
		want            string
	}{
		{name: "asked and listed", asked: true, want: views.SessionsFromRouter},
		{name: "asked, unlisted", asked: true, unlisted: true, want: views.SessionsFromLedger},
		{name: "not asked", want: views.SessionsFromLedger},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := views.SessionsSource(tt.asked, tt.unlisted); got != tt.want {
				t.Errorf("SessionsSource(%t, %t) = %q, want %q", tt.asked, tt.unlisted, got, tt.want)
			}
		})
	}
}
