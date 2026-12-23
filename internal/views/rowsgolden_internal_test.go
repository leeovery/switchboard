package views

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// A change to how a day's side, rows or chunk meta is stored or worked out must take a new
// RowsVersion, or heads already written would be misread. -update writes its golden, and the old
// one is removed by hand. The world's times are UTC's, so it encodes alike in every zone.
func TestADaysHeadIsEncodedAsTheGoldenOfItsVersionsHoldsIt(t *testing.T) {
	zone := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = zone })
	keptGolden{
		file: "rows", what: "a day's head", version: RowsVersion, test: "TestADaysHeadIsEncodedAsTheGoldenOfItsVersionsHoldsIt", envelope: headEnvelopeOf,
		bump: "RowsVersion where how a day's side, its rows or a chunk's meta is stored, or the working behind them, changed, or the ledger's logdayVersion where its envelope did",
	}.check(t, goldenHead(t))
}

// Session o's last request arrives to the nanosecond, as only a line edited by hand does, so a side
// kept to the millisecond fails.
func goldenHead(t *testing.T) []byte {
	t.Helper()
	lines, zoned := goldenWorld()
	last := slices.IndexFunc(lines, func(l ledger.Line) bool { return l.Request == "o4" })
	lines[last].At = lines[last].At.Add(123_456 * time.Nanosecond)
	c := goldenChain(t, append(lines, headChecked()...), map[string][]ledger.Line{goldenDay: zoned, "2026-10-07": {headBeside()}})
	data, err := os.ReadFile(filepath.Join(ledger.Dir(c.state), "logday-"+goldenDay+".json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	return indented(t, gunzipped(t, data))
}

func headChecked() []ledger.Line {
	from := time.Date(2026, 10, 8, 0, 5, 0, 987_654_321, time.Local).UTC()
	checks := rowsAChunk - 8
	lines := make([]ledger.Line, 0, checks+1)
	for i := range checks {
		check := ledger.Line{
			At: from.Add(time.Duration(i) * 5 * time.Minute), Request: fmt.Sprintf("q%d", i), Kind: ledger.KindCheck, Session: "o", Model: foldHaiku,
			Account: "work", Reason: "sticky", Status: 200, Attempts: 1, TotalMS: 300, Usage: json.RawMessage(`{"input_tokens":8,"output_tokens":1}`),
		}
		if i == 100 {
			check.Status, check.Usage = 529, nil
		}
		lines = append(lines, check)
	}
	unmetered := ledger.Line{
		At: time.Date(2026, 10, 8, 15, 0, 0, 0, time.Local).UTC(), Request: "g1", Kind: ledger.KindMessage, Session: "o", Model: foldSonnet,
		Account: "side", Reason: "sticky", Status: 200, Attempts: 1, TotalMS: 2000, Class: ledger.ClassMain,
	}
	unmetered.Shape.InferenceGeo = "us"
	return append(lines, unmetered, ledger.Line{
		At: time.Date(2026, 10, 8, 16, 0, 0, 0, time.Local).UTC(), Request: "n1", Kind: ledger.KindCount, Session: "s", Model: foldOpus,
		Account: "side", Reason: "sticky", Status: 200, Attempts: 1, TotalMS: 90, Pool: "q7mt",
	})
}

func headBeside() ledger.Line {
	return ledger.Line{
		At: time.Date(2026, 10, 8, 0, 10, 0, 0, time.Local).UTC(), Request: "z0", Kind: ledger.KindCount, Session: "z", Model: foldSonnet,
		Account: "side", Reason: "sticky", Status: 200, Attempts: 1, TotalMS: 90,
	}
}

func headEnvelopeOf(t *testing.T, kept []byte) int {
	t.Helper()
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(kept, &head); err != nil {
		t.Fatal(err)
	}
	return head.Version
}
