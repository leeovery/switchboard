package capture

import (
	_ "embed"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// testdata/README.md says how the lines were made.
//
//go:embed testdata/notlive.jsonl
var madeNotLive []byte

// The router stopped answering at 14:40:55.
const notLiveGone = 72 * time.Second

func (a accountWorlds) notLive() accountWorld {
	return a.kept("not live", func() accountWorld {
		w := a.auto()
		w.lines = notLiveLines
		return w
	})
}

// notLiveLines keeps the 1,171 of today's requests that arrived before 14:36:18,
// then adds the frame's newest 27 and a quota check ending at 14:40:52: 1,198
// requests and 35 checks and counts, as the frame says.
func notLiveLines(now time.Time) []ledger.Line {
	cut := clockAt(now, 0, 14, 36, 18)
	route := newRouting()
	var lines []ledger.Line
	for _, l := range sessionsLines(now) {
		if l.At.Before(cut) {
			route.saw(l)
			lines = append(lines, l)
		}
	}
	return route.made(madeNotLive, now, lines)
}
