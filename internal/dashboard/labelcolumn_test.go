package dashboard

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func TestAColumnOfNamesTakesItsBoundsFromItsNames(t *testing.T) {
	tests := []struct {
		label                 int
		least, natural, most  int
		marked, markedNatural int
		markedMost            int
	}{
		{label: 2, least: 2, natural: 2, most: 24, marked: 8, markedNatural: 8, markedMost: 30},
		{label: 8, least: 8, natural: 8, most: 24, marked: 14, markedNatural: 14, markedMost: 30},
		{label: 11, least: 8, natural: 11, most: 24, marked: 14, markedNatural: 17, markedMost: 30},
		{label: 24, least: 8, natural: 24, most: 24, marked: 14, markedNatural: 30, markedMost: 30},
		{label: 30, least: 8, natural: 24, most: 24, marked: 14, markedNatural: 30, markedMost: 30},
	}
	for _, tt := range tests {
		label := strings.Repeat("x", tt.label)
		plain := flex.Part{Least: tt.least, Natural: tt.natural, Most: tt.most}
		if got := namesColumn(0, columnName{label: tt.label}); got != plain {
			t.Errorf("a name of %d cells, unmarked, takes %+v, want %+v", tt.label, got, plain)
		}
		if got := labelColumn(labelColumnCells(label)); got != plain {
			t.Errorf("labelColumn of a name of %d cells is %+v, want %+v", tt.label, got, plain)
		}
		if got := labelsLeast(labelColumnCells(label)); got != tt.least {
			t.Errorf("labelsLeast of a name of %d cells is %d, want %d", tt.label, got, tt.least)
		}
		// ▲ ◆, 4 cells, then the gap's 2.
		marked := []accountName{{label: label, primary: true}}
		want := flex.Part{Least: tt.marked, Natural: tt.markedNatural, Most: tt.markedMost}
		if got := accountsColumn(nameGap, marked); got != want {
			t.Errorf("a name of %d cells, marked, takes %+v, want %+v", tt.label, got, want)
		}
	}
}

func TestEachNameKeepsItsOwnMarksBesideIt(t *testing.T) {
	names := []accountName{{label: "ab", primary: true}, {label: "personal"}}
	// "ab ▲ ◆" is 6 cells, "personal ▲" 10; ab's marks at a long name's 24, 28.
	want := flex.Part{Least: 10, Natural: 10, Most: 28}
	if got := accountsColumn(0, names); got != want {
		t.Errorf("the column of ab ◆ and personal takes %+v, want %+v", got, want)
	}
}

func TestAColumnARecordMayHoldNeverNarrowsPastALabelsLeast(t *testing.T) {
	for _, tt := range []struct{ natural, want int }{{0, 8}, {2, 8}, {8, 8}, {15, 15}, {49, 49}} {
		if got, want := recordedNames(tt.natural), (flex.Part{Least: 8, Natural: tt.want}); got != want {
			t.Errorf("names of %d cells a record may hold take %+v, want %+v", tt.natural, got, want)
		}
	}
}

func TestARecordedNameNoLongerConfiguredReadsItsFirstCells(t *testing.T) {
	ab, ops := status.Account{ID: "ab", TokenSet: true}, status.Account{ID: "ops", TokenSet: true}
	gone := "consultancy"
	line := asked("1", logDayNoon.Add(-time.Hour))
	line.Account = gone
	src := views.LogSources{From: theDayBefore, Now: logDayNoon}
	tests := []struct {
		name string
		page LogPage
	}{
		{name: "requests", page: requestsOf(src, []ledger.Line{line})},
		{name: "events", page: eventsShown(status.Event{ID: 1, At: logDayNoon.Add(-time.Hour), Kind: status.EventPin, Accounts: []string{gone}})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, doc := range []status.Document{routerDoc("ops", 0, ops), routerDoc("ab", 0, ab, ops)} {
				f := logFrameOf(tt.page, 160, 24)
				row := textOf(f.Draw(doc, logDayNoon))[f.top()+1]
				if want := "consult…"; !strings.Contains(row, " "+want+" ") {
					t.Errorf("of %d accounts, the row reads %q, want it naming %q", len(doc.Accounts), row, want)
				}
			}
		})
	}
}

func TestASentencesNamesAreCutToTheMostThatFits(t *testing.T) {
	for _, room := range []int{30, 24, 15, 8, 3} {
		want := min(max(room, 8), 24)
		if got := labelCut(func(cut int) bool { return cut <= room }); got != want {
			t.Errorf("with room for %d, the names are cut to %d, want %d", room, got, want)
		}
	}
}

func TestASessionsPageNamesAnAccountNoLongerConfigured(t *testing.T) {
	doc := status.Document{
		GeneratedAt: sessionNow.UTC(), Source: status.SourceRouter, Best: "ops", Router: status.Health{Healthy: true}, Sessions: 6,
		Accounts: []status.Account{pageAccount("ab", 0.95, 0.34, 0.12), pageAccount("ops", 0.13, 0.78, 0.04)},
	}.WorkedOut(claudeLike)
	for _, gone := range []string{"old-side", "old-side-1"} {
		t.Run(gone, func(t *testing.T) {
			shown := moved()
			shown.Page.Accounts[0].Account = gone
			shown.Page.Turns[0].Accounts = []string{gone}
			d := pageLaid(pageFrame(t, shown, 160, 60), doc)
			rows := drawnRows(d)
			stay, turns := rows[d.l.accountsAt], strings.Join(rows[d.l.heads:], "\n")
			if !strings.HasPrefix(stay, gone+" ") {
				t.Errorf("the stay row reads %q, want it to start %q whole", stay, gone)
			}
			if !strings.Contains(turns, " "+gone+" ") {
				t.Errorf("the turns read\n%s\nwant a turn naming %q whole", turns, gone)
			}
		})
	}
}

func TestTheStaysNameColumnKeepsALabelsLeast(t *testing.T) {
	tests := []struct {
		name  string
		names []accountName
		want  partCells
	}{
		{name: "short names", names: []accountName{{label: "ab"}, {label: "ops"}}, want: partCells{least: 10, natural: 10}},
		{name: "the primary's ◆", names: []accountName{{label: "ab", primary: true}}, want: partCells{least: 12, natural: 12}},
		{name: "a label of 22", names: []accountName{{label: "side-hustle-consulting"}}, want: partCells{least: 10, natural: 24}},
		{name: "a label past 24", names: []accountName{{label: strings.Repeat("x", 30)}}, want: partCells{least: 10, natural: 26}},
	}
	for _, tt := range tests {
		if got := stayNameCells(tt.names); got != tt.want {
			t.Errorf("%s: the stays' names take %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestEventsCutALoneNameAtALabelsMost(t *testing.T) {
	label := "an-account-labelled-at-length"
	long := status.Account{ID: "long", Label: label, TokenSet: true}
	doc := routerDoc("ab", 0, status.Account{ID: "ab", TokenSet: true}, long)
	page := eventsShown(status.Event{ID: 1, At: logDayNoon.Add(-time.Hour), Kind: status.EventPin, Accounts: []string{"long"}})
	f := logFrameOf(page, 160, 24)
	row := textOf(f.Draw(doc, logDayNoon))[f.top()+1]
	if cut := prose.Cut(label, 24); !strings.Contains(row, " "+cut+" ") || strings.Contains(row, label[:24]) {
		t.Errorf("the row reads %q, want it naming %q", row, cut)
	}
}

func TestTheLogPanelsSessionsNameAnAccountNoLongerConfigured(t *testing.T) {
	p := framesPanel(LogRequests, 0)
	p.Moment.Accounts = []status.AccountNow{{ID: "ab"}, {ID: "ops"}}
	p.Sessions[5].Account = "old-account"
	at := p.sessionColumns(78)
	if got, want := p.sessionWords(p.Sessions[5], at.account).plain(), "old-acc… "; !strings.Contains(got, " "+want) {
		t.Errorf("the row reads %q, want it naming %q", got, want)
	}
}

func TestTheLogPanelsSessionsNameTheirAccountsAsTheMomentDoes(t *testing.T) {
	removed := status.RemovedAccounts{{ID: "h7c2", Label: "team", Removed: panelNow.AddDate(0, 0, -3)}}
	p := framesPanel(LogRequests, 0)
	p.Moment = status.Document{GeneratedAt: panelNow, Accounts: []status.Account{{ID: "c4rf", Label: "work"}}}.WithRemoved(removed).At(panelNow, claudeLike)
	for id, want := range map[string]string{"c4rf": "work", "h7c2": "team"} {
		s := p.Sessions[5]
		s.Account = id
		got := p.sessionWords(s, p.sessionColumns(120).account).plain()
		if !strings.Contains(got, " "+want+" ") || strings.Contains(got, id) {
			t.Errorf("the row of a session on %s reads %q, want it naming %s", id, got, want)
		}
	}
}
