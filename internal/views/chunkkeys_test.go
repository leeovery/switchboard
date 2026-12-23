package views_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
	"github.com/leeovery/switchboard/internal/views"
)

func TestTheChunksGoldenHoldsEveryKeyOfItsStoredForms(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("rows-chunk-v%d.json", views.RowsVersion)))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Rows any `json:"rows"`
		Meta any `json:"meta"`
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	root := sourcecheck.ModuleRoot(t)
	k := newStoredKeys(t, root, sourcecheck.ModulePath(t, root))
	k.each(k.named("views.storedRow"), golden.Rows)
	k.walk(k.named("views.storedChunkMeta"), golden.Meta)
	k.everyHeld(nil)
}
