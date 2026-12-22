package capture

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/ledger"
)

func TestTheFramesPricesAreASampleEveryModelAlike(t *testing.T) {
	if drawnPrices.AsOf != "2026-10-01" {
		t.Errorf("the frames' table is as of %s, want 2026-10-01, as the frames were drawn", drawnPrices.AsOf)
	}
	// Work's week as Accounts' Tokens draws it: 1.2M input, 0.8M output, 11.0M
	// written to the cache for five minutes and 178M read from it, $184.
	week := json.RawMessage(`{"input_tokens":1200000,"output_tokens":800000,"cache_creation_input_tokens":11000000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":11000000},"cache_read_input_tokens":178000000}`)
	// And a request of a session's, written to the cache for an hour.
	hour := json.RawMessage(`{"input_tokens":3,"output_tokens":900,"cache_creation_input_tokens":3000,` +
		`"cache_creation":{"ephemeral_1h_input_tokens":3000},"cache_read_input_tokens":40000}`)
	for _, m := range drawnPrices.Models {
		for _, id := range m.IDs {
			date := m.Prices[0].From
			if got, ok := drawnPrices.Worth(id, "", week, date); !ok || got.Cost != 183_750_000_000_000 {
				t.Errorf("%s's worth of work's week is %v (%t), want $183.75", id, got, ok)
			}
			if got, ok := drawnPrices.Worth(id, "", hour, date); !ok || got.Cost != 72_515_000_000 {
				t.Errorf("%s's worth of a session's request is %v (%t), want $0.072515", id, got, ok)
			}
		}
	}
}

// Every page, drawn at the built-in table with its newest versions in the
// place of those the fixtures' worlds ask for, so a model just added is drawn
// before any world asks for it: no row runs past the terminal, and no
// version's name is cut.
func TestNoPageBreaksOnTheModelsPricedToday(t *testing.T) {
	today := standingIn(ledger.Pricing)
	for _, name := range Names() {
		f := fixture(t, name)
		if !f.watched() {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f.prices = &today
			rows := plainRows(f.settle(f.Size), f.Size.Width, f.Size.Height)
			for y, row := range rows {
				if cells := ansi.StringWidth(row); cells > f.Size.Width {
					t.Errorf("row %d is %d cells wide on a terminal of %d:\n%q", y+1, cells, f.Size.Width, row)
				}
				if cut := cutVersion(row, today.Versions); cut != "" {
					t.Errorf("row %d cuts a version's name, %q:\n%q", y+1, cut, row)
				}
			}
		})
	}
}

// cutVersion is the first of the versions' names the row cuts short, as it's
// cut, as "Sonnet 5…", or "" where it cuts none.
func cutVersion(row string, versions []ledger.Version) string {
	for _, v := range versions {
		for end := len(v.Name) - 1; end > 1; end-- {
			if cut := v.Name[:end] + "…"; strings.Contains(row, cut) {
				return cut
			}
		}
	}
	return ""
}

// standingIn is the table given with each family's newest versions, and their
// prices, given the ids of those the fixtures' worlds ask for, newest for
// newest.
func standingIn(table ledger.Table) ledger.Table {
	asked := make(map[string][][]string)
	for _, v := range drawnVersions {
		if slices.ContainsFunc(v.IDs, func(id string) bool { return slices.Contains(versionOrder, id) }) {
			asked[v.Family] = append(asked[v.Family], v.IDs)
		}
	}
	stood := ledger.Table{AsOf: table.AsOf, Plans: table.Plans}
	for _, v := range table.Versions {
		ids := asked[v.Family]
		if len(ids) == 0 {
			continue
		}
		asked[v.Family] = ids[1:]
		m := table.Models[slices.IndexFunc(table.Models, func(m ledger.Model) bool { return slices.Contains(m.IDs, v.IDs[0]) })]
		v.IDs, m.IDs = ids[0], ids[0]
		stood.Versions, stood.Models = append(stood.Versions, v), append(stood.Models, m)
	}
	return stood
}
