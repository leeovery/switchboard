package ledger_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// Nine days of sixty sessions, each state some 10 KB.
func BenchmarkTodaysSessionsAtHalfPastOne(b *testing.B) {
	w := newNearWorld(b)
	w.filler = 10 << 10
	for days := -8; days <= 1; days++ {
		at := func(s int) time.Time { return on(days, 9, s) }
		if days == 1 {
			at = func(s int) time.Time { return on(days, 0, s) }
		}
		lines := make([]ledger.Line, 60)
		for s := range lines {
			lines[s] = askedBy(fmt.Sprintf("%d-%d", days, s), fmt.Sprintf("s%d", s), at(s))
		}
		w.file(days, lines...)
	}
	w.by(on(1, 1, 30))
	follower := w.follower()
	b.Run("read whole", func(b *testing.B) {
		for b.Loop() {
			follower.Sessions(nil, nil, eachWhole, nil)
		}
	})
	b.Run("on yesterday's digest", func(b *testing.B) {
		for b.Loop() {
			follower.Sessions(nil, nil, nil, nil)
		}
	})
}
