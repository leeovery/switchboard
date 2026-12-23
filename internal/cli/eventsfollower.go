package cli

import (
	"context"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
)

// A verb makes a follower through poolfiles.go alone, as it reads every pool's
// events. poolfiles_guard_test.go holds it.

type eventsFollower struct {
	files *dayfile.Files
	now   func() time.Time
	date  string
	tail  *dayfile.Tail[events.Held]
	// handed counts the day's lines handed on, and read those read since its files
	// were last read afresh.
	handed, read int
}

// The listing reads through the follower too, so following starts exactly where
// the listing ended: no line is printed twice or missed.
func newEventsFollower(files *dayfile.Files, today string, now func() time.Time) *eventsFollower {
	f := &eventsFollower{files: files, now: now}
	f.open(today)
	return f
}

func (f *eventsFollower) listing() events.Tailed {
	return events.Tailed{Date: f.date, Read: func(take func(events.Held)) int {
		f.readOn(take)
		_, unread := f.tail.Lines()
		return unread
	}}
}

func (f *eventsFollower) open(date string) {
	f.date, f.tail, f.handed, f.read = date, dayfile.NewTail(f.files, date, events.HeldIn), 0, 0
}

func (f *eventsFollower) run(ctx context.Context, every time.Duration, print func(events.Held) error) error {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			var err error
			f.poll(func(h events.Held) {
				if err == nil {
					err = print(h)
				}
			})
			if err != nil {
				return err
			}
		}
	}
}

func (f *eventsFollower) poll(take func(events.Held)) {
	for {
		next := f.nextDay()
		f.readOn(take)
		if next == "" {
			return
		}
		f.open(next)
	}
}

// Lines are only appended to a day, so when its files are read afresh, as once
// it's compressed, as many as were handed on are passed over.
func (f *eventsFollower) readOn(take func(events.Held)) {
	f.tail.Read(func() { f.read = 0 }, func(h events.Held) {
		if f.read++; f.read <= f.handed {
			return
		}
		f.handed++
		take(h)
	})
}

func (f *eventsFollower) nextDay() string {
	_, end, ok := dayfile.Day(f.date)
	if !ok {
		return ""
	}
	for _, date := range dayfile.Span(end, f.now()) {
		if _, err := f.files.Stat(date); err == nil {
			return date
		}
	}
	return ""
}
