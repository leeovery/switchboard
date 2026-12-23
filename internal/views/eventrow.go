package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/status"
)

type EventRow struct {
	At      time.Time
	Session string
	EventLine
}

func (t *Telling) Row(h events.Held, now time.Time) EventRow {
	line, _ := t.tell(filedEvent(h.Line), now)
	return EventRow{At: h.At.In(now.Location()), Session: h.Session, EventLine: line}
}

func (t *Telling) Pairing(held []events.Held) *Telling {
	read := make([]Event, len(held))
	for i, h := range held {
		read[i] = filedEvent(h.Line)
	}
	return t.pairing(read)
}

func (r EventRow) Named(n status.Namer) EventRow {
	r.Account, r.What = r.Account.Named(n), r.What.Named(n)
	return r
}
