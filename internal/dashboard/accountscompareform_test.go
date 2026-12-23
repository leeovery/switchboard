package dashboard

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func comparedAccounts(n int, long bool) config.Accounts {
	accounts := make(config.Accounts, n)
	for i := range accounts {
		accounts[i] = config.Account{ID: fmt.Sprintf("a%d", i)}
		if long {
			accounts[i].Label = fmt.Sprintf("research-consulting-%04d", i)
		}
	}
	return accounts
}

const compareWidthsFrom, compareWidthsTo = 40, 220

// Labels 24, gap 2, then three columns of 19 or the widest head and a cell: from
// 83 with short names, 101 with names of 24 cells.
func TestCompareIsWideFromWhereItsLeastsFit(t *testing.T) {
	never := compareWidthsTo + 1
	tests := []struct {
		name     string
		accounts config.Accounts
		from     int
	}{
		{name: "none", from: never},
		{name: "one, short", accounts: comparedAccounts(1, false), from: never},
		{name: "one, long", accounts: comparedAccounts(1, true), from: never},
		{name: "two, short", accounts: comparedAccounts(2, false), from: 83},
		{name: "three, short", accounts: comparedAccounts(3, false), from: 83},
		{name: "three, as the frames configure them", accounts: threeFramed, from: 83},
		{name: "ten, as the frames configure them", accounts: tenFramed, from: 83},
		{name: "ten, short", accounts: comparedAccounts(10, false), from: 83},
		{name: "two, long", accounts: comparedAccounts(2, true), from: 101},
		{name: "nine, long", accounts: comparedAccounts(9, true), from: 101},
		{name: "ten, long", accounts: comparedAccounts(10, true), from: 101},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := frameOf(0, 37)
			f.View, f.Accounts = Accounts, AccountsShown{Accounts: tt.accounts}
			for f.Width = compareWidthsFrom; f.Width <= compareWidthsTo; f.Width++ {
				if got, want := f.CompareWide(), f.Width >= tt.from; got != want {
					t.Errorf("at %d columns, wide %v, want %v", f.Width, got, want)
				}
			}
		})
	}
}

func TestComparesHelpTellsOfNoFocusWithNoAccounts(t *testing.T) {
	t.Parallel()
	const focus = "← and → move the focus along the columns"
	for width := compareWidthsFrom; width <= compareWidthsTo; width++ {
		if said := strings.Join(plainLines(accountsHelping(width, AccountsShown{}, Look{}).body), " "); strings.Contains(said, focus) {
			t.Errorf("with no accounts at %d columns, help reads\n%s\nwant no %q", width, said, focus)
		}
	}
}

func TestComparesFormNeverHangsOnTheData(t *testing.T) {
	versions := comparedVersions(t)
	pages := []*views.AccountsPage{nil}
	for _, period := range views.Lengths() {
		pages = append(pages, new(comparedPage(period.Now(), versions, compareWork, comparePersonal, compareSide, compareAll)))
	}
	doc := usageWorld(extraOff)
	f := compareFrame(t, threeFramed, views.AccountsPage{})
	for f.Width = compareWidthsFrom; f.Width <= compareWidthsTo; f.Width++ {
		var forms []bool
		for _, page := range pages {
			f.Accounts.Page = page
			forms = append(forms, f.buildAccountsForm(doc, routedAt).scrolls != nil)
		}
		if slices.Contains(forms, !forms[0]) {
			t.Errorf("at %d columns, drawn wide %v as the page is read and the period changes", f.Width, forms)
		}
	}
}

func TestComparesDrawingHelpAndHeadingAgreeWithItsForm(t *testing.T) {
	const focus = "← and → move the focus along the columns"
	for _, configured := range []config.Accounts{threeFramed, tenFramed, comparedAccounts(10, true)} {
		f := compareFrame(t, configured, views.AccountsPage{})
		f.Accounts.Page, f.Look = nil, Look{}
		doc := usageWorld(extraOff)
		for f.Width = compareWidthsFrom; f.Width <= compareWidthsTo; f.Width++ {
			wide := f.CompareWide()
			rows := accountsDrawn(f, doc)
			drawn := strings.Join(rows, "\n")
			if got := slices.ContainsFunc(rows, func(row string) bool { return strings.HasSuffix(strings.TrimRight(row, " "), "all accounts") }); got != wide {
				t.Errorf("%d accounts at %d columns: wide %v, but its heads drawn %v, in\n%s", len(configured), f.Width, wide, got, drawn)
			}
			if got := strings.Contains(strings.Join(plainLines(f.compareHelp().says), " "), focus); got != wide {
				t.Errorf("%d accounts at %d columns: wide %v, but help tells of its focus %v", len(configured), f.Width, wide, got)
			}
			if got := f.compareState() != nil; got && !wide {
				t.Errorf("%d accounts at %d columns: turned, but the heading says %q", len(configured), f.Width, plainLines(f.compareState()))
			}
		}
	}
}

func TestComparesBoundsSayEveryFigureWhole(t *testing.T) {
	for _, n := range []int{1, 10, 100, 1000} {
		for _, figure := range compareFigures(n) {
			said := plainLines([]line{fitParts(200, figure...)})[0]
			if strings.ContainsAny(said, "-…") || said == "" {
				t.Errorf("of %d accounts, a bound says %q, want it whole and positive", n, said)
			}
		}
	}
}

func TestComparesMovesAreBoundByTheirShortestForm(t *testing.T) {
	for _, configured := range []config.Accounts{threeFramed, tenFramed} {
		f := frameOf(108, 37)
		f.View, f.Accounts = Accounts, AccountsShown{Accounts: configured}
		if got := f.leastCompared(); got != leastColumn {
			t.Errorf("of %d accounts, a column's least is %d cells, want %d", len(configured), got, leastColumn)
		}
	}
	three, doc := threeCompared(t, 108, 37)
	if got := three.At(doc, routedAt).compareShows(); got != 3 {
		t.Errorf("of three accounts at 108 columns, Compare shows %d, want every one", got)
	}
	ten, doc := tenOnCompare(t, 160, 37, 0)
	if got := ten.At(doc, routedAt).compareShows(); got != 6 {
		t.Errorf("of ten accounts at 160 columns, Compare shows %d, want 6", got)
	}
	for _, tt := range []struct {
		width, column int
		want          string
	}{{142, 29, "9,999,999 in · 9,999,999 out"}, {141, 28, "19,999,998"}} {
		f, doc := threeCompared(t, tt.width, 60)
		side := &f.Accounts.Page.Rows[2].Totals
		side.MovedOn, side.MovedOff = requestsMost, requestsMost
		rows := textOf(f.Draw(doc, routedAt))
		x, all := columnOf(rows[6], "side"), columnOf(rows[6], "all accounts")
		if all-x != tt.column {
			t.Fatalf("at %d columns side's column is %d cells, want %d", tt.width, all-x, tt.column)
		}
		if got := strings.TrimSpace(ansi.Cut(rows[rowWith(rows, "sessions moved")], x, all)); got != tt.want {
			t.Errorf("in a column of %d cells side's moves read %q, want %q", tt.column, got, tt.want)
		}
	}
}

func TestAllAccountsAgainstItsPriceKeepsThePlansKnownInEveryForm(t *testing.T) {
	page := comparedPage(views.LengthThisWeek.Now(), comparedVersions(t), compareWork, comparePersonal, compareSide, compareAll)
	page.All.Plan.Plans = views.PlansKnown{Known: 2, Of: 3}
	for _, form := range againstForms(page, page.All) {
		if said := plainLines([]line{fitParts(200, form...)})[0]; !strings.Contains(said, "2 of 3") && !strings.Contains(said, "2/3") {
			t.Errorf("all accounts' against its price says %q, dropping the plans known", said)
		}
	}
}

type comparedWorld struct {
	name       string
	configured config.Accounts
	rows       []compareFramed
	doc        status.Document
}

func comparedWorlds() []comparedWorld {
	ten := tenRows()
	ten[0].limits = map[string]int{"5h": 19, "7d": 2}
	doc := usageWorld(tenCompared, extraOff)
	account("work", func(a *status.Account) { a.Extra = quota.ExtraUsage{Status: quota.StatusAllowed} })(&doc)
	all := ten[len(ten)-1]
	worlds := []comparedWorld{{name: "ten", configured: tenFramed, rows: ten, doc: doc}}
	for _, n := range []int{2, 3, 9} {
		worlds = append(worlds, comparedWorld{
			name: fmt.Sprintf("%d of them", n), configured: tenFramed[:n], rows: append(slices.Clone(ten[:n]), all), doc: doc,
		})
	}
	unknown := compareSide
	unknown.planKnown = false
	return append(worlds, comparedWorld{
		name: "side's plan not known", configured: threeFramed,
		rows: []compareFramed{compareWork, comparePersonal, unknown, compareAll}, doc: usageWorld(extraOff),
	})
}

type formTaken struct{ cells, form int }

func TestComparesValuesCutNoFigureAtAnyWidth(t *testing.T) {
	t.Parallel()
	versions := comparedVersions(t)
	for _, w := range comparedWorlds() {
		t.Run(w.name, func(t *testing.T) {
			doc := w.doc.WorkedOut(claudeLike)
			from := map[views.Length]int{}
			for _, period := range views.Lengths() {
				f := compareFrame(t, w.configured, comparedPage(period.Now(), versions, w.rows...))
				f.Look = Look{}
				taken := map[string][]formTaken{}
				for f.Width = compareWidthsFrom; f.Width <= compareWidthsTo; f.Width++ {
					if !f.CompareWide() {
						if wide, ok := from[period]; ok {
							t.Errorf("%s: turned at %d columns, though wide from %d", period.Name(), f.Width, wide)
						}
						continue
					}
					if _, ok := from[period]; !ok {
						from[period] = f.Width
					}
					cp := f.comparing(doc, routedAt)
					for _, g := range cp.groups() {
						for _, r := range g.rows {
							for _, col := range cp.columns() {
								forms, of := r.said(col), r.label+" of "+cmp.Or(col.id, "all accounts")
								i := slices.IndexFunc(forms, func(form []part) bool { return partsWidth(form) <= col.width })
								if i < 0 {
									t.Errorf("%s at %d columns: %s is cut, its shortest %q in %d cells",
										period.Name(), f.Width, of, plainLines([]line{fitParts(200, forms.shortest()...)}), col.width)
									continue
								}
								taken[of] = append(taken[of], formTaken{cells: col.width, form: i})
							}
						}
					}
				}
				for of, took := range taken {
					slices.SortStableFunc(took, func(a, b formTaken) int { return a.cells - b.cells })
					for j := 1; j < len(took); j++ {
						if took[j].form > took[j-1].form {
							t.Errorf("%s: %s takes form %d in %d cells, shorter than form %d in %d",
								period.Name(), of, took[j].form, took[j].cells, took[j-1].form, took[j-1].cells)
						}
					}
				}
			}
			if widths := slices.Compact(slices.Sorted(maps.Values(from))); len(widths) != 1 {
				t.Errorf("wide from %v as the period changes, want one width", from)
			}
		})
	}
}
