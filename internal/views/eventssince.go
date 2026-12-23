package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

// EventKey identifies an event: when its router started, and its ID, which
// starts again from 1 with each router.
type EventKey struct {
	Run time.Time
	ID  int
}

func (k EventKey) After(o EventKey) bool {
	if c := k.Run.Compare(o.Run); c != 0 {
		return c > 0
	}
	return k.ID > o.ID
}

// The run is held in nanoseconds, as one start read in two time zones is one
// run.
func (k EventKey) same() eventKey {
	return eventKey{run: k.Run.UnixNano(), id: k.ID}
}

type eventKey struct {
	run int64
	id  int
}

type Event struct {
	Key   EventKey
	Event status.Event
}

// EventsSince merges the document's events with those the files hold since
// then, the document's winning. A nil filed reads no files.
func EventsSince(since time.Time, m status.Moment, run time.Time, filed Events) []Event {
	return ReadEventsFrom(filed, since, m.Now).Look(m, run).Events()
}
