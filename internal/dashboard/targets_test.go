package dashboard

import (
	"slices"
	"strings"
	"testing"
)

func clickable(width, height int, v View) Frame {
	f := frameOf(width, height)
	f.View = v
	f.KeyLine = KeyLine{Groups: [][]Key{
		{{Key: "tab", Does: "views"}}, {{Key: "< >", Does: "window"}}, {{Key: "p", Does: "pin"}}, {{Key: "?", Does: "help"}, {Key: "q", Does: "quit"}},
	}, Lead: 3}
	return f
}

func under(rows []string, t Target) string {
	row := []rune(rows[t.Y] + strings.Repeat(" ", t.X+t.Width))
	return string(row[t.X : t.X+t.Width])
}

func pressedOver(drawn, key string) bool {
	if section, ok := GraphsSectionKeyed(key); ok {
		return strings.HasPrefix(drawn, section.heading()+" ") && strings.HasSuffix(drawn, "─ "+key)
	}
	switch key {
	case "-", "+":
		return drawn == key
	}
	return key == "end" && strings.HasPrefix(drawn, "▼ ") && strings.HasSuffix(drawn, " new")
}

func TestEachTargetSitsOverWhatItsDrawingPutThere(t *testing.T) {
	graphs := clickable(160, 40, Graphs)
	graphs.Graphs.Accounts = configured("work", "personal", "side")
	paused := clickable(160, 24, Log)
	paused.Log = pausedOneNew()
	projects := clickable(160, 50, Projects)
	page := chosenPage(chosenSessions())
	projects.Projects = projectsShownOf(projectRows(12), 0, &page)
	for _, f := range []Frame{clickable(160, 40, Overview), clickable(160, 40, Runway), clickable(52, 33, Sessions), clickable(99, 33, Overview), graphs, paused, projects} {
		rows := textOf(f.Draw(threeRouted(), now))
		var tabs []View
		var keys, presses []string
		for _, tt := range f.Targets(threeRouted(), now) {
			var want string
			switch tt.On {
			case OnTab:
				tabs, want = append(tabs, tt.Tab), " "+tt.Tab.Title()+" "
			case OnSubTab:
				want = " " + f.heading().subTabs[tt.SubTab] + " "
			case OnStep:
				want = map[int]string{-1: "<", 1: ">"}[tt.Step]
			case OnKey:
				if tt.Y < f.Height-1 {
					if drawn := under(rows, tt); pressedOver(drawn, tt.Key) {
						presses, want = append(presses, tt.Key), drawn
					}
					break
				}
				i := slices.IndexFunc(f.keysAt(), func(k keyAt) bool { return k.key.Key == tt.Key })
				keys, want = append(keys, tt.Key), f.keysAt()[i].key.words().plain()
			case OnSection:
				if heading := under(rows, tt); strings.HasPrefix(heading, tt.Section.heading()+" ") && strings.HasSuffix(heading, "─ "+tt.Section.Key()) {
					want = heading
				}
			case OnRow:
				if drawn := under(rows, tt); strings.TrimSpace(drawn) != "" {
					want = drawn
				}
			case OnProject:
				if row := under(rows, tt); strings.Contains(row, " "+strings.TrimPrefix(tt.Project, "/work/Code/")+" ") {
					want = row
				}
			case OnSession:
				if row := under(rows, tt); strings.Contains(row, " "+tt.Session[:4]+" ") {
					want = row
				}
			case OnAccount:
				named := func(y int) bool { return y >= 0 && strings.Contains(rows[y], " "+tt.Account+" ") }
				if row := under(rows, tt); named(tt.Y) || named(tt.Y-1) && strings.HasSuffix(row, "/min") {
					want = row
				}
			}
			if got := under(rows, tt); got != want || want == "" {
				t.Errorf("at %d columns on %s, target %+v is over %q, want %q", f.Width, f.View, tt, got, want)
			}
		}
		if !slices.Equal(tabs, Views()) {
			t.Errorf("at %d columns, the tabs' targets are %v, want every tab's", f.Width, tabs)
		}
		if want := []string{"tab", "< >", "?"}; !slices.Equal(keys, want) {
			t.Errorf("at %d columns, the key line's targets are %q, want %q: never p pin, as no click opens the routing card, nor q quit", f.Width, keys, want)
		}
		if want := map[View][]string{Graphs: {"w"}, Log: {"end"}, Projects: {"-", "+"}}[f.View]; !slices.Equal(presses, want) {
			t.Errorf("at %d columns on %s, the targets a click on which presses a key press %q, want %q", f.Width, f.View, presses, want)
		}
	}
}

func TestAPhonesTabsAreTargetsOnTheRowsTheyreDrawnOn(t *testing.T) {
	tests := []struct {
		width int
		rows  []int
	}{
		{width: 61, rows: []int{2, 2, 2, 2, 2, 2, 2}},
		{width: 60, rows: []int{2, 2, 2, 3, 3, 3, 3}},
		{width: 31, rows: []int{2, 2, 2, 3, 3, 3, 3}},
		{width: 30, rows: []int{2, 2, 3, 3, 4, 4, 4}},
		{width: 21, rows: []int{2, 2, 3, 3, 4, 4, 4}},
		{width: 20, rows: []int{2, 2, 3, 3, 4, 4, 5}},
	}
	for _, tt := range tests {
		f := clickable(tt.width, 33, Overview)
		rows := textOf(f.Draw(threeRouted(), now))
		var on []int
		for _, target := range f.Targets(threeRouted(), now) {
			if target.On != OnTab {
				continue
			}
			on = append(on, target.Y)
			if got, want := under(rows, target), " "+target.Tab.Title()+" "; got != want {
				t.Errorf("at %d columns, %s's target is over %q, want %q", tt.width, target.Tab, got, want)
			}
		}
		if !slices.Equal(on, tt.rows) {
			t.Errorf("at %d columns, the tabs are targets on rows %v, want %v", tt.width, on, tt.rows)
		}
	}
}

func TestTheKeyLinesKeysAreNoTargetsWhereTheyArentDrawn(t *testing.T) {
	noted := clickable(160, 40, Overview)
	noted.KeyLine.Note = "the router isn't answering"
	tests := map[string]Frame{
		"while a note takes the line's place":  noted,
		"where the line has no row of its own": clickable(160, 1, Overview),
	}
	for name, f := range tests {
		if targets := f.Targets(threeRouted(), now); slices.ContainsFunc(targets, func(t Target) bool { return t.On == OnKey }) {
			t.Errorf("%s, the targets are %+v, want no key", name, targets)
		}
	}
}
