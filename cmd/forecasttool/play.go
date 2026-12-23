package main

import (
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// readings are the whole history, in the order read, and never empty.
type history struct {
	readings []readings.Reading
	lines    iter.Seq[ledger.Held]
}

func historyIn(stateDir string, configured config.Accounts, policy score.Policy, now func() time.Time) (history, error) {
	r := readings.NewReader(stateDir, logger)
	first, err := r.FirstDay()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return history{}, fmt.Errorf("%s holds no readings history", stateDir)
	case err != nil:
		return history{}, err
	}
	read := slices.Collect(r.Between(first, now()))
	if len(read) == 0 {
		return history{}, fmt.Errorf("%s's readings history holds no reading", stateDir)
	}
	lines := ledger.NewReader(stateDir, now, ledger.CapsOf(configured, policy.Shared), logger).Lines(time.Time{})
	return history{readings: read, lines: lines}, nil
}

// The two days of readings a restarted router seeds its state from, so no
// forecast is scored off a colder start than the router's own.
const warmUp = 48 * time.Hour

// allRead is the first hour every account's week had been read. An account idle
// since before the history began goes unread till it moves, though the router
// knew its week. Zero if one is never read, and then nothing is scored.
type played struct {
	forecasts, baseline []forecast
	from, to            time.Time
	twoDaysIn, allRead  time.Time
	unread              []string
}

func playBack(configured config.Accounts, policy score.Policy, h history) played {
	p := router.NewPlayback(configured, policy)
	next, stop := iter.Pull(h.lines)
	defer stop()
	line, more := next()
	read := h.readings
	first, last := read[0].At, read[len(read)-1].At
	pl := played{from: first.Truncate(time.Hour).Add(time.Hour), to: last.Truncate(time.Hour), twoDaysIn: hourFrom(first.Add(warmUp))}
	pl.allRead, pl.unread = readFrom(configured, policy.Perishable, read)
	for hour := pl.from; !hour.After(pl.to); hour = hour.Add(time.Hour) {
		for ; len(read) > 0 && !read[0].At.After(hour); read = read[1:] {
			p.Read(read[0])
		}
		for ; more && !line.At.After(hour); line, more = next() {
			p.Line(line.Line)
		}
		pl.take(p.Document(hour), policy, hour)
	}
	return pl
}

func (pl *played) take(doc status.Document, policy score.Policy, hour time.Time) {
	if from, ok := pl.scoredFrom(); !ok || hour.Before(from) {
		return
	}
	pl.forecasts = append(pl.forecasts, forecastsIn(doc, policy, hour)...)
	// Without the router's demand a week goes at the pace of its use so far,
	// which is the baseline.
	doc.Demand = nil
	pl.baseline = append(pl.baseline, forecastsIn(doc.WorkedOut(policy), policy, hour)...)
}

func (pl played) scoredFrom() (time.Time, bool) {
	if pl.allRead.IsZero() {
		return time.Time{}, false
	}
	if pl.allRead.After(pl.twoDaysIn) {
		return pl.allRead, true
	}
	return pl.twoDaysIn, true
}

func readFrom(configured config.Accounts, key string, read []readings.Reading) (time.Time, []string) {
	first := make(map[string]time.Time, len(configured))
	for _, r := range read {
		if _, seen := first[r.Account]; !seen && r.Key == key {
			first[r.Account] = r.At
		}
	}
	var last time.Time
	var unread []string
	for _, a := range configured {
		at, ok := first[a.ID]
		switch {
		case !ok:
			unread = append(unread, a.ID)
		case at.After(last):
			last = at
		}
	}
	if len(unread) > 0 {
		return time.Time{}, unread
	}
	return hourFrom(last), nil
}

func hourFrom(t time.Time) time.Time {
	hour := t.Truncate(time.Hour)
	if hour.Before(t) {
		return hour.Add(time.Hour)
	}
	return hour
}

func forecastsIn(doc status.Document, policy score.Policy, at time.Time) []forecast {
	var forecasts []forecast
	for _, a := range doc.At(at, policy).Accounts {
		w, _ := a.Window(policy.Perishable)
		if f, ok := forecastOf(a.ID, w, at); ok {
			forecasts = append(forecasts, f)
		}
	}
	return forecasts
}

func forecastOf(id string, w status.WindowNow, at time.Time) (forecast, bool) {
	f := forecast{week: weekOf(id, w.Read.ResetsAt), at: at, used: w.Used}
	switch {
	case w.Read.ResetsAt.IsZero() || w.ResetSinceRead:
		return forecast{}, false
	case w.Kind == status.WindowRunsOut:
		f.ends = w.Out.At
	case w.Kind == status.WindowOpen && w.Out.Kind == score.OnPace:
		f.ends = f.resets
	default:
		return forecast{}, false
	}
	return f, true
}
