package graphemes

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestABoxCharacterIsPlainOnlyWhereItTakesACell(t *testing.T) {
	for r := boxFirst; r <= boxLast; r++ {
		_, width := ansi.FirstGraphemeCluster(string(r), ansi.GraphemeWidth)
		if got, want := plain(r), width == 1; got != want {
			t.Errorf("plain(%q) is %v, but the cluster rules give it %d cells", r, got, width)
		}
	}
}
