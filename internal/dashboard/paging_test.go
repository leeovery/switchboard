package dashboard

import (
	"fmt"
	"slices"
	"testing"
)

func windowsPaged(accounts, windows, apart, rows int) rowsPaged {
	p := rowsPaged{rows: rows, says: true}
	y := 0
	for w := range windows {
		if w > 0 {
			y++
		}
		heading, first := y, y+apart
		rule := first + (accounts-1)*apart + 1
		p.heads = append(p.heads, headed{at: heading, first: first}, headed{at: rule, first: rule + 1})
		p.kept = append(p.kept, keptHeading{at: heading, end: rule + 2})
		y = rule + 2
	}
	p.content = y + 3
	return p
}

func sectionsPaged(sections, lines, rows int) rowsPaged {
	p := rowsPaged{rows: rows, says: true}
	y := 0
	for range sections {
		p.heads = append(p.heads, headed{at: y, first: y + 2})
		y += 2 + lines + 1
	}
	p.content = y
	return p
}

type pageSeen struct {
	kept int
	rows []int
}

func pageShows(p rowsPaged, offset int) pageSeen {
	from, to := p.shown(offset)
	seen := pageSeen{kept: -1}
	if at, ok := p.keeps(from, to); ok {
		seen.kept = at
	}
	for r := p.top(from, to); r < to; r++ {
		seen.rows = append(seen.rows, r)
	}
	return seen
}

func pagedThrough(p rowsPaged, offset, pages int) []pageSeen {
	seen := []pageSeen{pageShows(p, offset)}
	for range p.content + 1 {
		next := p.scrolling(offset).Paged(offset, pages)
		if next == offset {
			break
		}
		offset = next
		seen = append(seen, pageShows(p, offset))
	}
	return seen
}

func TestPagingDownAndUpShowsEveryRowAndRepeatsNoneItNeedNot(t *testing.T) {
	var views []rowsPaged
	for rows := 3; rows <= 21; rows++ {
		for accounts := 1; accounts <= 10; accounts++ {
			for windows := 1; windows <= 3; windows++ {
				for _, apart := range []int{1, 2} {
					views = append(views, windowsPaged(accounts, windows, apart, rows))
				}
			}
		}
		for sections := 1; sections <= 4; sections++ {
			for _, lines := range []int{1, 3, 7, 12} {
				views = append(views, sectionsPaged(sections, lines, rows))
			}
		}
	}
	for _, p := range views {
		if p.content <= p.page() {
			continue
		}
		name := fmt.Sprintf("%d rows of %d heads, %d kept, in %d", p.content, len(p.heads), len(p.kept), p.rows)
		most := p.scrolling(0).Most
		for _, way := range []struct {
			name          string
			offset, pages int
		}{{"down", 0, 1}, {"up", most, -1}} {
			pages := pagedThrough(p, way.offset, way.pages)
			reached := make([]bool, p.content)
			for i, page := range pages {
				for _, r := range page.rows {
					reached[r] = true
				}
				if page.kept >= 0 {
					reached[page.kept] = true
				}
				if i == 0 || i == len(pages)-1 {
					continue
				}
				if again := repeated(pages[i-1].rows, page.rows); again > repeatsAtMost(p) {
					t.Errorf("%s, a page %s shows again %d rows of the page before: %v then %v", name, way.name, again, pages[i-1], page)
				}
			}
			for r, ok := range reached {
				if !ok {
					t.Errorf("%s, paged %s, row %d never shows: %v", name, way.name, r, pages)
					break
				}
			}
		}
	}
}

func repeated(before, after []int) int {
	n := 0
	for _, r := range after {
		if slices.Contains(before, r) {
			n++
		}
	}
	return n
}

// A page down steps back a row so as not to cover one, and a page cut short over a heading leaves
// the rows between it and its first.
func repeatsAtMost(p rowsPaged) int {
	most := 1
	for _, h := range p.heads {
		most = max(most, 1+h.first-h.at-1)
	}
	return most
}

func fittingFrom(things []int, rows, at int) int {
	if at > 0 {
		rows--
	}
	n, used := 1, things[at]
	for _, h := range things[at+1:] {
		if used += h; used > rows {
			break
		}
		n++
	}
	return n
}

func TestPagingWholeThingsDownAndUpShowsEveryThing(t *testing.T) {
	for _, things := range [][]int{{2, 5, 3, 2, 6, 4, 2}, {1, 1, 1, 1, 1, 1}, {6, 1, 1, 1, 6, 2, 2, 5}, {3, 7, 2, 2, 2, 7, 3}} {
		for rows := 7; rows <= 16; rows++ {
			shown := func(at int) int { return fittingFrom(things, rows, at) }
			most := 0
			for most < len(things)-1 && shown(most) < len(things)-most {
				most++
			}
			for _, way := range []struct {
				name          string
				offset, pages int
			}{{"down", 0, 1}, {"up", most, -1}} {
				reached := make([]bool, len(things))
				for at, n := way.offset, 0; n <= len(things); n++ {
					for i := range shown(at) {
						reached[at+i] = true
					}
					next := thingsPaged(most, at, shown).Paged(at, way.pages)
					if next == at {
						break
					}
					at = next
				}
				if i := slices.Index(reached, false); i >= 0 {
					t.Errorf("things %v in %d rows, paged %s, thing %d never shows", things, rows, way.name, i)
				}
			}
		}
	}
}

func TestPagingWholeThingsNeverShowsFewerRowsAsTheViewGrows(t *testing.T) {
	for _, things := range [][]int{{1, 2, 4}, {2, 5, 3, 2, 6, 4, 2}, {1, 1, 1, 1, 1, 1}, {6, 1, 1, 1, 6, 2, 2, 5}, {3, 7, 2, 2, 2, 7, 3}} {
		content := 0
		for _, h := range things {
			content += h
		}
		fits := func(rows int) bool {
			for i, h := range things {
				if h+min(i, 1) > rows {
					return false
				}
			}
			return true
		}
		whole := func(rows int) int {
			n := fittingFrom(things, rows, 0)
			taken := 0
			for _, h := range things[:n] {
				taken += h
			}
			return taken
		}
		paged := func(rows int) rowsPaged { return rowsPaged{rows: rows, content: content} }
		was := 0
		for rows := 1; rows <= content; rows++ {
			shown := whole(rows)
			byRows := pagesByRows(rows, fits, whole, paged)
			if byRows {
				_, shown = paged(rows).shown(0)
			}
			if !fits(rows) && !byRows {
				t.Errorf("things %v in %d rows, one not fitting, page a thing at a time", things, rows)
			}
			if shown < was {
				t.Errorf("things %v in %d rows show %d rows, fewer than the %d a row shorter", things, rows, shown, was)
			}
			was = shown
		}
	}
}
