package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type stepFiveBoard struct {
	name  string
	doc   status.Document
	calls []views.Call
}

// In the scene personal's calls start above its line; side's twenty are more than
// a short view holds.
func stepFiveBoards() []stepFiveBoard {
	crowd := make([]views.Call, 20)
	for i := range crowd {
		crowd[i] = boardCall(fmt.Sprintf("%04x0000-0000-4000-8000-000000000000", i), "side", "~/Code/crowd", idleSince(routedAt.Add(-time.Minute)), "")
	}
	return []stepFiveBoard{
		{name: "the scene", doc: usageWorld(), calls: sceneCalls()},
		{name: "ten accounts", doc: boardOfTen(), calls: tenCalls()},
		{name: "twenty calls on side", doc: usageWorld(), calls: crowd},
	}
}

func eachAtStep5(t *testing.T, each func(t *testing.T, b stepFiveBoard, f Frame, laid boardLayout)) {
	t.Helper()
	for _, b := range stepFiveBoards() {
		for height := 10; height <= 30; height++ {
			f := boardFrame(160, height, Look{}, boardOf(boardLook{calls: b.calls}), Traffic{})
			if laid := f.switchboardLaid(b.doc, routedAt); laid.step == compactedStep && !laid.lanes && !f.cramped() {
				t.Run(fmt.Sprintf("%s at %d rows", b.name, height), func(t *testing.T) { each(t, b, f, laid) })
			}
		}
	}
}

func TestAtStep5EachAccountsRowsStartBelowTheAccountAbovesLast(t *testing.T) {
	eachAtStep5(t, func(t *testing.T, _ stepFiveBoard, _ Frame, laid boardLayout) {
		for i, ln := range laid.lines {
			if i > 0 && ln.first < laid.lines[i-1].end() {
				t.Errorf("%s's rows start on %d, want below %s's last, %d", ln.account, ln.first, laid.lines[i-1].account, laid.lines[i-1].end()-1)
			}
			if want := min(ln.top, ln.groupStart); len(ln.patched.Calls) > 0 && ln.first != want {
				t.Errorf("%s's first row is %d, want its group's or its line's, whichever is higher, %d", ln.account, ln.first, want)
			}
		}
		for _, c := range laid.calls {
			if ln, _ := laid.line(c.account); c.cord.from < ln.first || c.cord.from >= ln.end() {
				t.Errorf("%s's call is on row %d, want it among %s's rows, %d to %d", c.session, c.cord.from, ln.account, ln.first, ln.end()-1)
			}
		}
	})
}

func TestAtStep5EveryCallShowsAtSomeScrollAndWhatsOutOfViewIsCounted(t *testing.T) {
	eachAtStep5(t, func(t *testing.T, b stepFiveBoard, f Frame, laid boardLayout) {
		byRows := f.sessionsForm(b.doc, routedAt).byRows
		reached := make(map[Plug]bool)
		most := f.Scrolling(b.doc, routedAt).Most
		for offset := range most + 1 {
			f.Scroll = offset
			rows := textOf(f.Draw(b.doc, routedAt))
			targeted := targetedCalls(t, f, b.doc, rows)
			for plug := range targeted {
				reached[plug] = true
			}
			if byRows {
				rowsCounted(t, offset, most, rows[f.Height-underView])
				continue
			}
			accountsCounted(t, f, b.doc, laid, rows, targeted)
		}
		for _, c := range laid.calls {
			if !reached[Plug{Session: c.session, Account: c.account}] {
				t.Errorf("%s's call shows at no scroll", status.ShownID(c.session))
			}
		}
	})
}

func targetedCalls(t *testing.T, f Frame, doc status.Document, rows []string) map[Plug]bool {
	t.Helper()
	targeted := make(map[Plug]bool)
	for _, target := range f.Targets(doc, routedAt) {
		if target.On != OnSession {
			continue
		}
		targeted[Plug{Session: target.Session, Account: target.Account}] = true
		if !strings.HasPrefix(rows[target.Y], status.ShownID(target.Session)) {
			t.Errorf("scrolled %d, %s's target is on row %d, which reads %q", f.Scroll, status.ShownID(target.Session), target.Y+1, rows[target.Y])
		}
	}
	return targeted
}

func rowsCounted(t *testing.T, offset, most int, under string) {
	t.Helper()
	if said := fmt.Sprintf("▲ %d more above", offset); offset > 0 && !strings.Contains(under, said) {
		t.Errorf("scrolled %d rows, the row over the key line reads %q, want it to say %q", offset, under, said)
	}
	if offset < most && !strings.Contains(under, "more below") {
		t.Errorf("scrolled %d rows of %d, the row over the key line reads %q, want it to say how many are below", offset, most, under)
	}
}

func accountsCounted(t *testing.T, f Frame, doc status.Document, laid boardLayout, rows []string, targeted map[Plug]bool) {
	t.Helper()
	var shown []int
	for i, ln := range laid.lines {
		if !namedWhole(rows[f.top():f.Height-underView], laid.columns.lines, ln.account) {
			continue
		}
		shown = append(shown, i)
		for _, p := range ln.patched.Calls {
			if !targeted[Plug{Session: p.Session, Account: ln.account}] {
				t.Errorf("scrolled %d, %s shows, but not its call %s", f.Scroll, ln.account, status.ShownID(p.Session))
			}
		}
	}
	offset, page := f.Scroll, f.Scrolling(doc, routedAt).Page
	var want []int
	for i := offset; i < offset+page; i++ {
		want = append(want, i)
	}
	if !slices.Equal(shown, want) {
		t.Errorf("scrolled %d, the accounts shown are %v, want the page from it, %v", offset, shown, want)
	}
	if over, said := rows[f.top()], "▲ "+moreAccounts(offset); offset > 0 && !strings.HasSuffix(over, said) || offset == 0 && strings.Contains(over, "▲") {
		t.Errorf("scrolled %d, the view's first row reads %q, want it to say %d above", offset, over, offset)
	}
	below := len(laid.lines) - offset - page
	if under, said := rows[f.Height-underView], "▼ "+moreAccounts(below); below > 0 && !strings.HasSuffix(under, said) || below == 0 && strings.Contains(under, "▼") {
		t.Errorf("scrolled %d, the row over the key line reads %q, want it to say %d below", offset, under, below)
	}
}
