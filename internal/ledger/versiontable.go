package ledger

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/prose"
)

type Version struct {
	IDs    []string
	Name   string
	Family string
	// 1 to 6, for the theme's viz.version.1 to viz.version.6, 0 for none.
	Shade int
	// The table holds a newer version of its family.
	Older bool
}

// The router reads a model's family by this list.
var families = []string{"opus", "sonnet", "fable", "haiku"}

func Families() []string {
	return slices.Clone(families)
}

// The model's own id if it names no family. The family may be any hyphenated part, as in
// claude-opus-5-5 and claude-3-5-haiku-20241022. A family's models count against the same windows.
func FamilyOf(model string) string {
	for part := range strings.SplitSeq(model, "-") {
		if slices.Contains(families, part) {
			return part
		}
	}
	return model
}

// Newest version first.
var familyShades = map[string][]int{"opus": {1, 2}, "sonnet": {3, 4}, "fable": {5}, "haiku": {6}}

// rows are newest first within each family.
func shaded(rows []Version) []Version {
	seen := make(map[string]int)
	for i, v := range rows {
		nth := seen[v.Family]
		seen[v.Family]++
		rows[i].Older = nth > 0
		if shades := familyShades[v.Family]; nth < len(shades) {
			rows[i].Shade = shades[nth]
		}
	}
	return rows
}

func (t Table) Version(id string) (Version, bool) {
	i := slices.IndexFunc(t.Versions, func(v Version) bool { return slices.Contains(v.IDs, id) })
	if i < 0 {
		return Version{}, false
	}
	return t.Versions[i], true
}

// As Opus 5.5, or as opus-6 for one the table doesn't name.
func (t Table) VersionName(id string) string {
	if v, ok := t.Version(id); ok {
		return v.Name
	}
	return ShortModelID(id)
}

// The one rule for a model's short name, which the CLI, views and dashboard share. A recorded id
// may hold stray spaces or control characters.
func ShortModelID(id string) string {
	return strings.TrimPrefix(prose.Clean(id), "claude-")
}
