package capture

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/router"
)

const (
	chars1200 = 1200 * 4
	chars860  = 860 * 4
)

type request struct {
	id, session, model, account string
}

func (r request) told(kind string, at time.Time) router.StreamEvent {
	return router.StreamEvent{At: at.UTC(), Kind: kind, Request: r.id, Attempt: 1, Session: r.session, Model: r.model, Account: r.account}
}

// How long before the frames' moment each request in flight was sent, which the
// router lists as when it last saw its session.
const (
	sent41E0 = 9 * time.Second
	sentC61B = 6 * time.Second
	sentD28C = 400 * time.Millisecond
)

var (
	inFlight41E0 = request{id: "00000401", session: id41E0, model: sonnet, account: "personal"}
	inFlightC61B = request{id: "00000402", session: idC61B, model: opus, account: "side"}
	inFlightD28C = request{id: "00000403", session: idD28C, model: opus, account: "side"}
)

// The progress is told after d28c's ask, so the stream saw c61b last on side,
// as the frames order side's sessions.
func inFlight(now time.Time) []router.StreamEvent {
	answering := func(r request, sent, first time.Duration, chars int) []router.StreamEvent {
		progress := r.told(router.StreamProgress, ago(now, 250*time.Millisecond))
		progress.Chars = chars
		return []router.StreamEvent{r.told(router.StreamSent, ago(now, sent)), r.told(router.StreamFirst, ago(now, first)), progress}
	}
	told := slices.Concat(
		answering(inFlight41E0, sent41E0, 8100*time.Millisecond, chars860),
		answering(inFlightC61B, sentC61B, 5520*time.Millisecond, chars1200),
		[]router.StreamEvent{inFlightD28C.told(router.StreamSent, ago(now, sentD28C))},
	)
	slices.SortStableFunc(told, func(a, b router.StreamEvent) int { return a.At.Compare(b.At) })
	return told
}
