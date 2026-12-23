package watch

import (
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/router"
)

func BenchmarkTheTrafficOfABusyHour(b *testing.B) {
	now := past(2 * time.Hour)
	tr := busyHour(3600, now)
	b.Run("an answer streaming on", func(b *testing.B) {
		streamed := []router.StreamEvent{alter(told(router.StreamProgress, "00000e0f", "work", now.Sub(start)), func(e *router.StreamEvent) { e.Chars = 10 })}
		b.ReportAllocs()
		for b.Loop() {
			tr.took(streamed, heldNowhere, now)
		}
	})
	b.Run("a tick", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			tr.tidied(now.Add(pulseFor / 2))
		}
	})
	b.Run("a tick with one due", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			tr.tidied(now.Add(time.Second))
		}
	})
	b.Run("the Log's Requests' basis", func(b *testing.B) {
		basis := requestsBasis{told: streamTold{answering: true, live: tr.live, rowChanges: tr.rowChanges}}
		b.ReportAllocs()
		for b.Loop() {
			basis.same(basis)
		}
	})
}
