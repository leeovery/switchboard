package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func cardPage(n int) LogPage {
	lines := make([]ledger.Line, n)
	for i := range lines {
		lines[i] = asked(fmt.Sprintf("0a0000%02d", i+1), logDay.Add(time.Duration(i)*time.Minute))
	}
	return requestsOf(views.LogSources{From: logDay, Now: logDayNoon}, lines)
}

func chosenOn(p LogPage, ups, width, height int) Frame {
	f := logFrameOf(p, width, height)
	for range ups {
		f.Log = f.Log.Chose(-1, f.LogRows())
	}
	return f
}

func opened(f Frame) Frame {
	chosen, _ := f.Log.ChosenRequest()
	d, _ := chosen.Details()
	f.Log, f.Card = f.LogFitted(LogCard{Request: &d})
	return f
}

func cardPlaced(f Frame, rows []string) (top, foot, of int) {
	chosen, _ := f.Log.ChosenRequest()
	at := prose.ToTheSecond(logDayNoon, chosen.Row.At)
	top, foot, of = -1, -1, -1
	for y, row := range textOf(rows) {
		switch {
		case strings.Contains(row, "╭─ REQUEST"):
			top = y
		case strings.Contains(row, "╰─"):
			foot = y
		case strings.HasPrefix(strings.TrimLeft(row, " ▸"), at):
			of = y
		}
	}
	return top, foot, of
}

func TestALogCardSitsUnderItsLineElseOverIt(t *testing.T) {
	tests := []struct {
		name        string
		ups, height int
		want        string
	}{
		{name: "a line on the table's first row", ups: 27, height: 37, want: "under"},
		{name: "a line on the lowest row it fits under", ups: 22, height: 37, want: "under"},
		{name: "a line a row lower", ups: 21, height: 37, want: "lifted"},
		{name: "a line a row higher than the highest it fits over", ups: 7, height: 37, want: "lifted"},
		{name: "a line on the highest row it fits over", ups: 6, height: 37, want: "over"},
		{name: "a line on the table's last row", ups: 1, height: 37, want: "over"},
		{name: "a table without the rows for it", ups: 1, height: 24, want: "centred"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := chosenOn(cardPage(40), tt.ups, 160, tt.height)
			stood, _ := f.logLitRow()
			f = opened(f)
			rows := f.Draw(routerDoc("side", 0), logDayNoon)
			top, foot, of := cardPlaced(f, rows)
			_, last := f.logTableRows()
			var ok bool
			switch tt.want {
			case "under":
				ok = of == stood && top == of+2
			case "over":
				ok = of == stood && foot == of-2
			case "lifted":
				ok = of < stood && top == of+2 && foot == last
			case "centred":
				ok = top == (tt.height-(foot-top+1))/2
			}
			if !ok {
				t.Errorf("the line stood on row %d, and is drawn on row %d, the card from row %d to %d; want the card %s it, the table's last row %d\n%s",
					stood+1, of+1, top+1, foot+1, tt.want, last+1, strings.Join(textOf(rows), "\n"))
			}
		})
	}
}

func grown(c LogCard) LogCard {
	d := *c.Request
	cost := ledger.Picodollars(1_820_000_000_000)
	d.Left = status.Words{{Text: "work", Kind: status.PartAccount}, {Text: ", at its cap"}}
	d.Row.Routing = views.RoutingSaid{Cost: &cost}
	d.Windows = []views.WindowThen{{Key: "5h", Name: "5-hour", Use: 0.09}, {Key: "7d", Name: "week", Use: 0.77}}
	c.Request = &d
	return c
}

func TestALogCardKeepsItsPlaceAsItGrows(t *testing.T) {
	tests := []struct {
		name      string
		ups       int
		top, foot int
		scrolls   bool
	}{
		{name: "under its line on row 13, its foot on the table's last row", ups: 22, top: 14, foot: 33, scrolls: true},
		{name: "under its line on the table's first row", ups: 27, top: 9, foot: 29},
		{name: "over its line on the table's last row", ups: 1, top: 11, foot: 31},
		{name: "over its line on row 29, its top on the table's first row", ups: 6, top: 7, foot: 26, scrolls: true},
	}
	doc := routerDoc("side", 0)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := opened(chosenOn(cardPage(40), tt.ups, 160, 37))
			_, _, was := cardPlaced(f, f.Draw(doc, logDayNoon))
			f.Card = grown(f.Card.(LogCard))
			rows := f.Draw(doc, logDayNoon)
			top, foot, of := cardPlaced(f, rows)
			scrolls := strings.Contains(textOf(rows)[foot-1], "j k scroll")
			if of != was || top != tt.top || foot != tt.foot || scrolls != tt.scrolls {
				t.Errorf("grown, the card is drawn from row %d to %d, scrolling %v, its line on row %d; want from %d to %d, scrolling %v, its line still on row %d\n%s",
					top+1, foot+1, scrolls, of+1, tt.top+1, tt.foot+1, tt.scrolls, was+1, strings.Join(textOf(rows), "\n"))
			}
		})
	}
}

func TestALiftedTableComesBackDownAsItsCardCloses(t *testing.T) {
	tests := []struct {
		name        string
		f           Frame
		first, last int
	}{
		{name: "lifted, the card under the 29th line", f: opened(chosenOn(cardPage(40), 12, 160, 37)), first: 13, last: 39},
		{name: "scrolled up to the 10th line", f: chosenOn(cardPage(40), 31, 160, 37), first: 9, last: 35},
		{name: "following", f: logFrameOf(cardPage(40), 160, 37), first: 13, last: 39},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := tt.f.LogRows()
			p := tt.f.Log.Unlifted(rows)
			lines, s := p.lines(), p.stand()
			first, last := p.window(lines, s, rows)
			at, chosen := p.lit(lines, s)
			if first != tt.first || last != tt.last || chosen && (at < first || at > last) {
				t.Errorf("the view runs from line %d to %d, the line chosen %d; want from %d to %d, the line chosen in it", first+1, last+1, at+1, tt.first+1, tt.last+1)
			}
		})
	}
}

func TestALogCardLeavesItsLineLit(t *testing.T) {
	f := chosenOn(cardPage(40), 22, 160, 37)
	f.Look = Screen(builtin(t, "nord"))
	y, _ := f.logLitRow()
	page := screenOf(t, f.Draw(routerDoc("side", 0), logDayNoon))
	behind := screenOf(t, opened(f).Draw(routerDoc("side", 0), logDayNoon))

	if !slices.Equal(behind[y], page[y]) {
		t.Errorf("the line's row is drawn\n%v\nwant it as the page draws it without the card\n%v", behind[y], page[y])
	}
	if slices.Equal(behind[y-1], page[y-1]) {
		t.Errorf("the row over the line is drawn as the page draws it, want it faded behind the card")
	}
}

func movedRequest() views.RequestDetails {
	first, took, stream := 2900*time.Millisecond, 14600*time.Millisecond, true
	cost := ledger.Picodollars(1_820_000_000_000)
	return views.RequestDetails{
		Row: views.RequestRow{
			Stage: views.RowLined, At: time.Date(2026, 10, 1, 14, 31, 13, 0, now.Location()), Request: "3f2a91c4",
			Session: "d28c5e17-0000-4000-8000-000000000001", Dir: "~/Code/switchboard", Model: "claude-opus-5-5", Account: "side",
			Status: 200, Attempts: 1, First: &first, Took: &took, Metered: true, Input: 3, Written: 182_004, Out: 1_214, Rewrote: true,
			Routing: views.RoutingSaid{Cost: &cost},
		},
		Answer: "req_011CQx4n7RkV2bW9pT3sYd6M", Served: "claude-opus-5-5", Betas: []string{"context-1m"},
		Left:    status.Words{{Text: "work", Kind: status.PartAccount}, {Text: ", at its cap"}},
		Windows: []views.WindowThen{{Key: "5h", Name: "5-hour", Use: 0.09}, {Key: "7d", Name: "week", Use: 0.77}},
		Stream:  &stream,
	}
}

func headingsOf(body []line, headings ...string) (rows, columns []int) {
	for _, h := range headings {
		row, column := -1, -1
		for y, l := range body {
			if x := strings.Index(l.plain(), h); x >= 0 {
				row, column = y, len([]rune(l.plain()[:x]))
				break
			}
		}
		rows, columns = append(rows, row), append(columns, column)
	}
	return rows, columns
}

func TestALogCardStacksItsSectionsWhereItHasntRoomForItsColumns(t *testing.T) {
	d := movedRequest()
	headings := []string{"REQUEST", "ROUTED", "SIDE'S WINDOWS AFTER IT", "ASKED", "ANSWERED", "TOKENS"}
	for _, width := range []int{52, 80, 100, 120, 129, 130, 160, 200} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			form := logFrameOf(LogPage{}, width, 37).logCardForm()
			body := LogCard{Request: &d}.body(form, status.Moment{})
			if wide := width >= 130; form.wide != wide || form.width != min(logCardWidth, width-2) {
				t.Fatalf("the card is %d wide, its columns standing %v; want %d, %v", form.width, form.wide, min(logCardWidth, width-2), wide)
			}
			for y, l := range body {
				if l.width() > form.content {
					t.Errorf("row %d is %d cells, past the card's %d of content: %q", y+1, l.width(), form.content, l.plain())
				}
			}
			rows, columns := headingsOf(body, headings...)
			if form.wide {
				if got := []int{rows[0], columns[0], rows[3], columns[3], rows[4], columns[4]}; !slices.Equal(got, []int{0, 0, 0, 50, 0, 75}) {
					t.Errorf("REQUEST, ASKED and ANSWERED start on rows and columns %v, want each on the first row, at 0, 50 and 75", got)
				}
				return
			}
			if !slices.IsSorted(rows) || slices.Contains(rows, -1) || slices.ContainsFunc(columns, func(x int) bool { return x != 0 }) {
				t.Errorf("the sections start on rows %v, at columns %v; want each under the one before, from the content's first column", rows, columns)
			}
		})
	}
}

func itemsOf(tree [3][]cardSection) map[string]string {
	items := make(map[string]string)
	for _, column := range tree {
		for _, s := range column {
			for _, it := range s.items {
				items[s.heading.plain()+" "+it.name] = it.value.plain()
			}
		}
	}
	return items
}

func TestARequestsCardLeavesBlankWhatItsLineIsYetToGive(t *testing.T) {
	asking := views.RequestDetails{Row: views.RequestRow{Stage: views.RowAsking, Request: "3f2a91c4", Model: "claude-opus-5-5", Account: "side"}}
	lined := asking
	lined.Row.Stage, lined.Row.Status = views.RowLined, 200
	tests := []struct {
		name string
		d    views.RequestDetails
		want map[string]string
	}{
		{name: "in flight", d: asking, want: map[string]string{
			"REQUEST id": "3f2a91c4", "REQUEST Anthropic's": "", "ROUTED to": "side", "ROUTED upstream": "",
			"SIDE'S WINDOWS AFTER IT status": "", "ASKED model": "opus-5-5", "ASKED size": "", "ASKED stream": "",
			"ANSWERED status": "", "ANSWERED first byte": "", "ANSWERED ended": "", "TOKENS in": "", "TOKENS worth": "",
		}},
		{name: "its line come", d: lined, want: map[string]string{
			"REQUEST id": "3f2a91c4", "REQUEST Anthropic's": "—", "ROUTED to": "side", "ROUTED upstream": "—",
			"SIDE'S WINDOWS AFTER IT status": "—", "ASKED model": "opus-5-5", "ASKED size": "—", "ASKED stream": "—",
			"ANSWERED status": "200", "ANSWERED first byte": "—", "ANSWERED ended": "—", "TOKENS in": "—", "TOKENS worth": "$0.00 at API prices",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := itemsOf(requestTree(tt.d, status.Moment{}))
			for item, want := range tt.want {
				if got[item] != want {
					t.Errorf("%s reads %q, want %q", item, got[item], want)
				}
			}
		})
	}
}

func TestARequestsCardInFlightCountsItsCharactersAsItsDrawn(t *testing.T) {
	told := views.Told{
		Request: "3f2a91c4", Session: "d28c5e17-0000-4000-8000-000000000001", Model: "claude-opus-5-5", Account: "side",
		Sent: logDay, First: logDay.Add(time.Second), Chars: 1000,
	}
	stream := views.Stream{Live: true, Requests: map[string]views.Told{told.Request: told}}
	d := views.RequestDetails{Row: views.LogRows(views.LogSources{From: logDay, Now: logDay.Add(2 * time.Second), Stream: stream}).Line(0).Row}
	f := logFrameOf(cardPage(1), 160, 37)
	f.Log.Stream = stream
	for _, chars := range []int{1000, 5100} {
		streamed := told
		streamed.Chars = chars
		body := plainLines(LogCard{Request: &d, Stream: views.Stream{Live: true, Requests: map[string]views.Told{told.Request: streamed}}}.card(f).body)
		want := "answering · " + prose.Characters(chars) + " characters"
		if !slices.ContainsFunc(body, func(l string) bool { return strings.Contains(l, want) }) {
			t.Errorf("%d characters streamed, the card doesn't say %q:\n%s", chars, want, strings.Join(body, "\n"))
		}
	}
}

func TestARequestsCardSaysItFailedAsItsRowDoes(t *testing.T) {
	tests := []struct {
		name string
		row  views.RequestRow
		want line
	}{
		{name: "failed", row: views.RequestRow{Status: 500, Failed: true}, want: line{{"500", exhaustedInk}}},
		{name: "failed, answered 200", row: views.RequestRow{Status: 200, Failed: true}, want: line{{"200", exhaustedInk}}},
		{name: "broken off as it was answered", row: views.RequestRow{Status: 200, Broken: true, Failed: true}, want: line{{"200 broken off", exhaustedInk}}},
		{name: "cut off as it was answered", row: views.RequestRow{Status: 200, CutOff: true, Failed: true}, want: line{{"200 cut off", exhaustedInk}}},
		{name: "given up as it was answered", row: views.RequestRow{Status: 200, Canceled: true}, want: line{{"200 canceled", secondaryInk}}},
		{name: "answered 200", row: views.RequestRow{Status: 200}, want: line{{"200", secondaryInk}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statusSaid(tt.row); !slices.Equal(got, tt.want) {
				t.Errorf("its status is drawn %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestARequestsCardSaysTheMoveItMade(t *testing.T) {
	moved := movedRequest()
	unpriced := moved
	unpriced.Row.Routing = views.RoutingSaid{Rewrote: true}
	stayed := moved
	stayed.Left = nil
	for _, tt := range []struct {
		name string
		d    views.RequestDetails
		want map[string]string
	}{
		{name: "moved", d: moved, want: map[string]string{"ROUTED from": "work, at its cap", "TOKENS the move": "$1.82 of it"}},
		{name: "moved, on a model the price table can't price", d: unpriced,
			want: map[string]string{"ROUTED from": "work, at its cap", "TOKENS the move": "unpriced"}},
		{name: "stayed", d: stayed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := itemsOf(requestTree(tt.d, status.Moment{}))
			for _, item := range []string{"ROUTED from", "TOKENS the move"} {
				if said, ok := got[item]; said != tt.want[item] || ok != (tt.want[item] != "") {
					t.Errorf("%s reads %q, there %v; want %q", item, said, ok, tt.want[item])
				}
			}
		})
	}
}

var eventAt = time.Date(2026, 10, 1, 14, 31, 3, 0, now.Location())

func cents(n int64) *ledger.Picodollars {
	p := ledger.Picodollars(n * 10_000_000_000)
	return &p
}

func treeRows(tree [3][]cardSection, column int) []string {
	var rows []string
	for _, l := range treeColumn(tree[column], logCardWidth-2*cardInset-logCardColumns[2]) {
		rows = append(rows, strings.TrimRight(l.plain(), " "))
	}
	return rows
}

func TestAnEventsCardSaysWhatFollowed(t *testing.T) {
	d28c, f7a3 := "d28c5e17-0000-4000-8000-000000000001", "7f3a0b2c-0000-4000-8000-000000000002"
	tests := []struct {
		name     string
		followed *views.Followed
		want     []string
	}{
		{name: "a cap's moves", followed: &views.Followed{
			Moves: []views.FollowedMove{
				{Session: d28c, To: "side", Move: &views.EventMove{Cost: cents(182)}},
				{Session: f7a3, To: "side"},
			},
			Till: "till 17:10", InAll: cents(182),
		}, want: []string{
			"WHAT FOLLOWED",
			"├ d28c         moved to side   $1.82",
			"├ 7f3a         moved to side",
			"├ new sessions go elsewhere till 17:10",
			"└ in all       $1.82 to cache them again",
		}},
		{name: "a limit's moves, one written again on a model the price table can't price", followed: &views.Followed{
			Moves: []views.FollowedMove{
				{Session: d28c, To: "side", Move: &views.EventMove{Cost: cents(182), Rewrote: true}},
				{Session: f7a3, To: "side", Move: &views.EventMove{Rewrote: true}},
			},
			InAll: cents(182), Unpriced: 1,
		}, want: []string{
			"WHAT FOLLOWED",
			"├ d28c         moved to side   $1.82",
			"├ 7f3a         moved to side   unpriced",
			"└ in all       $1.82+ to cache them again",
		}},
		{name: "a limit's moves, each unpriced", followed: &views.Followed{
			Moves: []views.FollowedMove{{Session: d28c, To: "side", Move: &views.EventMove{Rewrote: true}}}, Unpriced: 1,
		}, want: []string{"WHAT FOLLOWED", "├ d28c         moved to side   unpriced", "└ in all       unpriced to cache them again"}},
		{name: "a family's refusal, till the next day", followed: &views.Followed{
			Till: "till Fri 01:15", Family: "opus",
		}, want: []string{"WHAT FOLLOWED", "└ opus         go elsewhere till Fri 01:15"}},
		{name: "a move", followed: &views.Followed{
			Move: &views.EventMove{Request: "3f2a91c4", Written: 182_004, Cost: cents(182)},
		}, want: []string{"WHAT FOLLOWED", "├ request      3f2a91c4", "├ cached again 182,004", "└ the move     $1.82"}},
		{name: "a move written again on a model the price table can't price", followed: &views.Followed{
			Move: &views.EventMove{Request: "3f2a91c4", Written: 182_004, Rewrote: true},
		}, want: []string{"WHAT FOLLOWED", "├ request      3f2a91c4", "├ cached again 182,004", "└ the move     unpriced"}},
		{name: "nothing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := views.EventDetails{Row: views.LogEvent{At: eventAt}, Followed: tt.followed}
			if got := treeRows(eventTree(d, status.Moment{Now: eventAt}), 2); !slices.Equal(got, tt.want) {
				t.Errorf("WHAT FOLLOWED reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestAnEventsCardSaysHowItsAccountStoodThen(t *testing.T) {
	tests := []struct {
		name string
		then views.AccountThen
		want []string
	}{
		{name: "work at its cap", then: views.AccountThen{
			Account: "work", Windows: []views.WindowThen{{Key: "5h", Name: "5-hour", Use: 0.95}, {Key: "7d", Name: "week", Use: 0.34}},
			Resets: eventAt.Add(2*time.Hour + 39*time.Minute), Sessions: 3,
		}, want: []string{"WORK THEN", "├ 5-hour       95%", "├ week         34%", "├ resets       17:10", "└ sessions     3 on it"}},
		{name: "an account no answer read, and none on it", then: views.AccountThen{Account: "personal"},
			want: []string{"PERSONAL THEN", "└ sessions     0 on it"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := views.EventDetails{Row: views.LogEvent{At: eventAt}, Then: &tt.then}
			if got := treeRows(eventTree(d, status.Moment{Now: eventAt}), 1); !slices.Equal(got, tt.want) {
				t.Errorf("the account then reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestALogCardsKeysFitItsContent(t *testing.T) {
	session := "d28c5e17-0000-4000-8000-000000000001"
	request := LogCard{Request: &views.RequestDetails{Row: views.RequestRow{Session: session, CountedSession: session}}}
	unshown := "\x1b\x07"
	tests := []struct {
		name    string
		card    LogCard
		content int
		scrolls bool
		paged   bool
		want    string
	}{
		{name: "a request of a session", card: request, content: 122, want: "↑↓ previous/next request   s its session   esc close"},
		{name: "a request over its session's page", card: request, content: 122, paged: true, want: "↑↓ previous/next request   esc close"},
		{name: "a request of none", card: LogCard{Request: &views.RequestDetails{}}, content: 122, want: "↑↓ previous/next request   esc close"},
		{name: "a quota check, of no session", card: LogCard{Request: &views.RequestDetails{Row: views.RequestRow{Session: session, Kind: views.RowCheck}}}, content: 122,
			want: "↑↓ previous/next request   esc close"},
		{name: "a session whose id shows as nothing, as the title has it", card: LogCard{Request: &views.RequestDetails{Row: views.RequestRow{Session: unshown, CountedSession: unshown}}},
			content: 122, want: "↑↓ previous/next request   esc close"},
		{name: "an event of none", card: LogCard{Event: &views.EventDetails{}}, content: 122, want: "↑↓ previous/next event   g in Requests   esc close"},
		{name: "an event of a session", card: LogCard{Event: &views.EventDetails{Row: views.LogEvent{Session: session}}}, content: 122,
			want: "↑↓ previous/next event   g in Requests   s its session   esc close"},
		{name: "scrolling", card: request, content: 122, scrolls: true, want: "↑↓ previous/next request   s its session   j k scroll   esc close"},
		{name: "short of room", card: request, content: 44, want: "↑↓ request   s its session   esc close"},
		{name: "shorter", card: request, content: 30, want: "s its session   esc close"},
		{name: "room for esc alone", card: request, content: 10, want: "esc close"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := keyRow(tt.card.keys(tt.content, tt.scrolls, !tt.paged)).plain(); got != tt.want {
				t.Errorf("the keys read %q, want %q", got, tt.want)
			}
		})
	}
}

func TestACentredLogCardScrollsItsBody(t *testing.T) {
	f := chosenOn(cardPage(40), 1, 160, 20)
	chosen, _ := f.Log.ChosenRequest()
	d, _ := chosen.Details()
	for _, scroll := range []int{0, 3, 99} {
		t.Run(fmt.Sprint(scroll), func(t *testing.T) {
			c := LogCard{Request: &d, Scroll: scroll}
			whole, k := c.body(f.logCardForm(), status.Moment{}), c.card(f)
			from := min(scroll, len(whole)-len(k.body))
			if k.of.placed || k.scroll != (cardScroll{above: from, below: len(whole) - from - len(k.body)}) || k.body[0].plain() != whole[from].plain() {
				t.Errorf("scrolled %d, the card shows %d of %d rows from %q, scrolled %+v; want it centred, from row %d", scroll, len(k.body), len(whole), k.body[0].plain(), k.scroll, from+1)
			}
			if !slices.ContainsFunc(k.keys, func(key Key) bool { return key.Key == "j k" }) {
				t.Errorf("the keys are %v, want j k scroll among them", k.keys)
			}
		})
	}
}

func TestAnEventsCardNamesItsAccountsAsTheDocumentDoes(t *testing.T) {
	m := routerDoc("side", 0, status.Account{ID: "work", Label: "Studio"}, status.Account{ID: "side", Label: "Lab"}).At(eventAt, claudeLike)
	d := views.EventDetails{
		Row:      views.LogEvent{At: eventAt},
		Headline: status.Words{{Text: "work", Kind: status.PartAccount}, {Text: " reached its cap"}},
		Happened: []views.DetailItem{{Name: "from", Value: views.DetailWords{{Text: "work", Kind: views.DetailAccount}}}},
		Then:     &views.AccountThen{Account: "work"},
		Followed: &views.Followed{Moves: []views.FollowedMove{{Session: "d28c5e17-0000-4000-8000-000000000001", To: "side"}}},
	}
	tree := eventTree(d, m)
	items := itemsOf(tree)
	got := []string{LogCard{Event: &d}.title(m).plain(), items["WHAT HAPPENED from"], tree[1][0].heading.plain(), items["WHAT FOLLOWED d28c"]}
	if want := []string{"EVENT · 14:31:03 · Studio reached its cap", "Studio", "STUDIO THEN", "moved to Lab"}; !slices.Equal(got, want) {
		t.Errorf("the card says %q, want %q", got, want)
	}
}
