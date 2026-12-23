package testguard_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Any argument would leave the race detector off or packages out.
func TestTheGateRunsEveryTestUnderTheRaceDetector(t *testing.T) {
	script, err := os.ReadFile(filepath.Join(moduleRoot(t), "scripts", "gate"))
	if err != nil {
		t.Fatal(err)
	}
	var runs []string
	for line := range strings.Lines(string(script)) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#") && strings.Contains(line, "test-isolated") {
			runs = append(runs, line)
		}
	}
	if want := []string{"run scripts/test-isolated"}; !slices.Equal(runs, want) {
		t.Errorf("scripts/gate runs the tests as %q, want %q", runs, want)
	}
}
