package capture

import (
	"regexp"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
)

// Unlike any id and any word the dashboard says, so an id shown never passes for a label.
var unlikeLabels = map[string]string{
	"work": "a1b2", "personal": "c3d4", "side": "e5f6", "client": "g7h8", "spare": "i9j0",
	"lab": "k1l2", "team": "m3n4", "extra": "o5p6", "ops": "q7r8", "studio": "s9t0", teamID: "u1v2",
}

var idSizes = []watch.Size{{Width: 73, Height: 61}, {Width: 108, Height: 44}, {Width: 173, Height: 53}, wide(37)}

func unlikeLabelled(w accountWorld) accountWorld {
	w.accounts = slices.Clone(w.accounts)
	for i, a := range w.accounts {
		w.accounts[i].Label = unlikeLabel(a.ID)
	}
	w.gone = slices.Clone(w.gone)
	for i, g := range w.gone {
		w.gone[i].Label = unlikeLabel(g.ID)
	}
	return w
}

func unlikeLabel(id string) string {
	if label, ok := unlikeLabels[id]; ok {
		return label
	}
	return "z" + id + "z"
}

// The dashboard's own phrases that read as one of the worlds' ids.
var wordsLikeIDs = regexp.MustCompile(`(?i)extra usage|plenty to spare|side requests|\d% to spare|when you work|←→ side   ↑↓ move   space tick   enter apply   esc cancel`)

func idsShown(rows []string, w accountWorld) []string {
	var ids []string
	for _, a := range w.accounts {
		ids = append(ids, a.ID)
	}
	for _, g := range w.gone {
		ids = append(ids, g.ID)
	}
	var shown []string
	for _, id := range ids {
		said := regexp.MustCompile(`(?i)(^|[^\pL\pN_-])` + regexp.QuoteMeta(id) + `($|[^\pL\pN_-])`)
		for _, row := range rows {
			if said.MatchString(wordsLikeIDs.ReplaceAllString(row, "")) {
				shown = append(shown, id+" in: "+row)
			}
		}
	}
	return shown
}

func TestNoViewShowsAnAccountsID(t *testing.T) {
	for _, p := range pages {
		labelled := p
		labelled.world = func(a accountWorlds) accountWorld { return unlikeLabelled(p.world(a)) }
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			worlds := worldsNow()
			w := labelled.world(worlds)
			f := labelled.fixture(worlds)
			m := f.settle(f.Size)
			for _, size := range idSizes {
				for _, shown := range idsShown(fluidAt(m, size).rows, w) {
					t.Errorf("at %s, an account's id is shown, %s", sizeName(size), shown)
				}
			}
		})
	}
}
