package watch

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

func runwayKeysHarness(t *testing.T, doc status.Document, width int, keys string) *harness {
	t.Helper()
	h := routedHarness(t, doc)
	h.model.cfg.Readings, h.model.view = &filedReadings{}, dashboard.Runway
	h.deliver(h.update(tea.WindowSizeMsg{Width: cmp.Or(width, 160), Height: 37})...)
	h.start()
	h.keyed(keys)
	return h
}

// Short enough that the legend and COMING UP have given way, and twelve lanes still
// don't all fit.
var scrolledSize = tea.WindowSizeMsg{Width: 160, Height: 30}

// Their weeks alone, with no 5-hour window.
func verifiedUltra() []status.Account {
	accounts := three()
	for i := range accounts {
		accounts[i].Windows = slices.DeleteFunc(accounts[i].Windows, func(w quota.Window) bool { return w.Key == "5h" })
	}
	return accounts
}

func TestRunwaysKeyLinesAreTheDesigns(t *testing.T) {
	const (
		week  = "tab views   ←→ week    a collapse    p pin    ? help  q quit"
		phone = "tab views   ←→ week   ? keys   q quit"
	)
	ultra := routerDocument(verifiedUltra()...)
	tests := []struct {
		name  string
		doc   status.Document
		width int
		keys  string
		want  string
	}{
		{name: "the live view, which Runway opens on", want: week},
		{name: "this week", keys: "left", want: week},
		{name: "a week stepped back to", keys: "left left", want: week},
		{name: "after < and >, which do nothing", keys: "> <", want: week},
		{name: "collapsed", keys: "a", want: week},
		{name: "one account, with nowhere else to pin", doc: routerDocument(three()[0]), want: "tab views   ←→ week    a collapse    ? help  q quit"},
		{name: "at 100, the narrowest wider than a phone's", width: 100, want: week},
		{name: "a phone", width: 52, want: phone},
		{name: "a phone, collapsed", width: 52, keys: "a", want: phone},
		{name: "every account verified Ultra", doc: ultra, want: week},
		{name: "a phone, every account verified Ultra", doc: ultra, width: 52, want: phone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := tt.doc
			if doc.Accounts == nil {
				doc = routerDocument(three()...)
			}
			h := runwayKeysHarness(t, doc, tt.width, tt.keys)
			rows := strings.Split(h.view(), "\n")
			if got := strings.TrimRight(rows[len(rows)-1], " "); got != tt.want {
				t.Errorf("after %q, the key line reads\n%q\nwant\n%q", tt.keys, got, tt.want)
			}
			a := slices.IndexFunc(helpOver(h.model), func(k dashboard.Key) bool { return k.Key == "a" })
			if collapsed := h.model.runwayTab.shown.Collapsed; a < 0 || helpOver(h.model)[a].Hidden != collapsed {
				t.Errorf("after %q, help lists a as %+v, want its word faint: %t", tt.keys, helpOver(h.model), collapsed)
			}
		})
	}
}

func TestRunwaysCollapseKeyIsFaintWhileCollapsed(t *testing.T) {
	for _, tt := range []struct {
		keys      string
		collapsed bool
	}{
		{keys: "", collapsed: false},
		{keys: "a", collapsed: true},
		{keys: "a a", collapsed: false},
	} {
		h := runwayKeysHarness(t, routerDocument(three()...), 0, tt.keys)
		want := dashboard.Key{Key: "a", Does: "collapse", Hidden: tt.collapsed}
		groups := h.model.live(h.clock.now).KeyLine.Groups
		if !slices.ContainsFunc(groups, func(g []dashboard.Key) bool { return slices.Contains(g, want) }) {
			t.Errorf("after %q, the key line's groups are\n%+v\nwant %+v among them", tt.keys, groups, want)
		}
	}
}

func TestRunwaysHelpListsItsKeys(t *testing.T) {
	want := []string{"tab views", "←→ week", "a collapse", "p pin", "t themes", "R refresh", "? help", "q quit"}
	for _, tt := range []struct {
		name, keys string
		accounts   []status.Account
		want       []string
	}{
		{name: "the live view, which Runway opens on", want: want},
		{name: "every account verified Ultra", accounts: verifiedUltra(), want: want},
	} {
		t.Run(tt.name, func(t *testing.T) {
			accounts := tt.accounts
			if accounts == nil {
				accounts = three()
			}
			h := routedHarness(t, routerDocument(accounts...))
			h.model.cfg.Themes = &fakeThemes{}
			h.model.cfg.Readings, h.model.view = &filedReadings{}, dashboard.Runway
			h.deliver(h.update(tea.WindowSizeMsg{Width: 160, Height: 37})...)
			h.start()
			h.keyed(tt.keys)
			var got []string
			for _, k := range helpOver(h.model) {
				got = append(got, k.Key+" "+k.Does)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("help lists %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunwaysHelpListsTheKeysThatScrollItsLanes(t *testing.T) {
	h := runwayKeysHarness(t, twelve(), 160, "")
	h.deliver(h.update(scrolledSize)...)
	if f, doc, at := h.model.screen(h.clock.now); f.Scrolling(doc, at).Most == 0 {
		t.Fatal("Runway's twelve lanes don't scroll at 160x30, want them to")
	}
	scrolling := []string{"j k", "PgUp PgDn", "wheel"}
	if got := listedKeys(helpOver(h.model)); !containsInOrder(got, scrolling) {
		t.Errorf("help lists %q, want %q among them", got, scrolling)
	}
	if got := h.listed(); slices.ContainsFunc(scrolling, func(k string) bool { return slices.Contains(got, k) }) {
		t.Errorf("the key line lists %q, want the scrolling keys left to help", got)
	}
}
