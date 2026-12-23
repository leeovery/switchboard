package capture

import (
	"regexp"
	"slices"
	"testing"
)

var laneHead = regexp.MustCompile(`^[^ █▒━│]+( [^ █▒━│]+)*( +[◆▲])*`)

// The fluid sweep can't see a cut beside lanes that fill the row.
func TestRunwaysLabelsReadWholeAtTheOwnersSizes(t *testing.T) {
	frames := []string{"work", "personal    ◆", "side        ▲"}
	tests := []struct {
		name  string
		heads []string
	}{
		{name: "runway-week-160", heads: frames},
		{name: "runway-stepped-back-160", heads: frames},
		{
			name: "runway-ten-accounts-160",
			heads: []string{
				"work", "personal    ◆", "side        ▲", "client", "spare", "lab", "team", "extra", "ops", "studio",
			},
		},
		{name: "long-names-runway", heads: []string{"work-team-plan", "personal-research       ◆", "side-hustle-consulting  ▲"}},
		{name: "runway-collapsed-160", heads: []string{"", "", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := fixtureOrLongNamed(t, tt.name)
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			for _, size := range ownersSizes {
				heads := lanesHeads(fluidAt(m, size).body())
				for _, head := range heads {
					if !slices.Contains(tt.heads, head) {
						t.Errorf("at %s, a lane is headed %q, want one of %q", sizeName(size), head, tt.heads)
					}
				}
				if size.Height >= ownersSizes[0].Height && !slices.Equal(heads, tt.heads) {
					t.Errorf("at %s, the lanes are headed %q, want every one, %q", sizeName(size), heads, tt.heads)
				}
			}
		})
	}
}

func lanesHeads(rows []string) []string {
	var heads []string
	for _, row := range rows {
		if laneShown.MatchString(row) {
			heads = append(heads, laneHead.FindString(row))
		}
	}
	return heads
}

func fixtureOrLongNamed(t *testing.T, name string) Fixture {
	t.Helper()
	if i := slices.IndexFunc(longNamesViews, func(p page) bool { return p.name == name }); i >= 0 {
		p := longNamesViews[i]
		p.size = wide(37)
		return p.fixture(worldsNow())
	}
	return fixture(t, name)
}
