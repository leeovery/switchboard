package views_test

import (
	"io/fs"
	"iter"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/views"
)

type historyOf []readings.Reading

func (h historyOf) Tail(from, start, end time.Time) func() []readings.Reading {
	return func() []readings.Reading { return readings.CarriedRuns(slices.Values(h), from, start, end) }
}

func (historyOf) FirstDay() (time.Time, error) {
	return time.Time{}, fs.ErrNotExist
}

func (h historyOf) Between(from, to time.Time) iter.Seq[readings.Reading] {
	return func(yield func(readings.Reading) bool) {
		for _, r := range h {
			if !r.At.Before(from) && r.At.Before(to) && !yield(r) {
				return
			}
		}
	}
}

func reading(id, key, date, clock string, use float64) readings.Reading {
	return readings.Reading{At: onAt(date, clock).UTC(), Account: id, Key: key, Utilization: use, Status: quota.StatusAllowed, Source: readings.FromAnswer}
}

func TestWindowsAreEachAccountsWindowsReadingsOverTheDaysAskedFor(t *testing.T) {
	limit := reading("work", "5h", "2026-10-06", "22:14", 1)
	limit.Status, limit.ResetsAt = quota.StatusRejected, onAt("2026-10-06", "23:10").UTC()
	probed := reading("side", "7d_oi", "2026-10-07", "08:00", 0.2)
	probed.Source, probed.Status = readings.FromProbe, ""
	reserved := readings.Under([]readings.Reading{reading("work", "7d", "2026-10-07", "09:00", 0.41)}, 0.1)[0]
	history := historyOf{
		reading("work", "5h", "2026-10-05", "23:59", 0.1),
		reading("former", "5h", "2026-10-06", "09:00", 0.5),
		reading("side", "5h", "2026-10-06", "10:00", 0.3),
		reading("work", "5h", "2026-10-06", "21:00", 0.9),
		limit,
		probed,
		reserved,
		reading("side", "7d", "2026-10-07", "12:00", 0.6),
		reading("work", "5h", "2026-10-08", "00:00", 0.2),
	}

	got := views.NewWindows(history, accounts, onAt("2026-10-06", "14:00"), now)
	want := `{"windows":[` +
		`{"account":"work","window":"5h","readings":[{"at":"` + heldAt("2026-10-06", "21:00") + `","utilization":0.9,"status":"allowed","source":"answer"},` +
		`{"at":"` + heldAt("2026-10-06", "22:14") + `","utilization":1,"resets_at":"` + heldAt("2026-10-06", "23:10") + `","status":"rejected","source":"answer"}]},` +
		`{"account":"work","window":"7d","readings":[{"at":"` + heldAt("2026-10-07", "09:00") + `","utilization":0.41,"status":"allowed","source":"answer","reserve":0.1}]},` +
		`{"account":"side","window":"5h","readings":[{"at":"` + heldAt("2026-10-06", "10:00") + `","utilization":0.3,"status":"allowed","source":"answer"}]},` +
		`{"account":"side","window":"7d","readings":[{"at":"` + heldAt("2026-10-07", "12:00") + `","utilization":0.6,"status":"allowed","source":"answer"}]},` +
		`{"account":"side","window":"7d_oi","readings":[{"at":"` + heldAt("2026-10-07", "08:00") + `","utilization":0.2,"source":"probe"}]},` +
		`{"account":"former","window":"5h","readings":[{"at":"` + heldAt("2026-10-06", "09:00") + `","utilization":0.5,"status":"allowed","source":"answer"}]}]}`
	if got := jsonOf(t, got); got != want {
		t.Errorf("the windows are\n%s\nwant\n%s", got, want)
	}
}

func TestWindowsOfAnEmptyHistoryAreNone(t *testing.T) {
	if got, want := jsonOf(t, views.NewWindows(historyOf{}, accounts, now, now)), `{"windows":[]}`; got != want {
		t.Errorf("the windows of an empty history are %s, want %s", got, want)
	}
}

func heldAt(date, clock string) string {
	return onAt(date, clock).UTC().Format(time.RFC3339)
}
