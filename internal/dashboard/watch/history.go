package watch

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// The router refuses to give more than mostPoints of a window, so a step is never
// too short for its whole length to fit.
const (
	shortStep  = 5 * time.Minute
	longStep   = 30 * time.Minute
	shortUpTo  = 24 * time.Hour
	mostPoints = 1000
)

// The oldest go first, as the router's history, if there is one, holds them
// anyway.
const mostSeen = 1000

type history struct {
	// Counts the times the router or the files were asked. An answer that a later
	// asking overtook is dropped.
	asked int
	// By window key.
	router map[string]router.History
	// filed is what the files held when last read, and seen what the watch has
	// read itself. Both are oldest first.
	filed map[dashboard.Ref][]score.Reading
	// Set once the files have been read since probing began. What the watch sees
	// itself carries them on, so they're read again only once probing begins
	// again.
	filedSince bool
	// The router is from before GET /history.
	outdated bool
	seen     map[dashboard.Ref][]score.Reading
}

type historyMsg struct {
	asked int
	got   map[string]router.History
	// Of the last window that couldn't be had. got may still hold the others.
	err error
}

type filedMsg struct {
	asked int
	got   map[dashboard.Ref][]score.Reading
}

func stepFor(key string) (time.Duration, bool) {
	length, ok := quota.Length(key)
	if !ok {
		return 0, false
	}
	step := longStep
	if length <= shortUpTo {
		step = shortStep
	}
	least := (length + mostPoints - 1) / mostPoints
	return max(step, least.Truncate(time.Minute)+time.Minute), true
}

func keysOf(moment status.Moment) []string {
	var keys []string
	for _, a := range moment.Accounts {
		for _, w := range a.Windows {
			if _, ok := stepFor(w.Key); ok && !slices.Contains(keys, w.Key) {
				keys = append(keys, w.Key)
			}
		}
	}
	return keys
}

func (m Model) askHistory(moment status.Moment) (Model, tea.Cmd) {
	m.history.asked++
	asked, ctx, source, keys := m.history.asked, m.ctx, m.cfg.Source, keysOf(moment)
	return m, func() tea.Msg {
		return histories(ctx, source, keys, asked)
	}
}

func histories(ctx context.Context, source Source, keys []string, asked int) historyMsg {
	msg := historyMsg{asked: asked, got: make(map[string]router.History)}
	for _, key := range keys {
		step, _ := stepFor(key)
		got, err := source.History(ctx, key, step)
		if err != nil {
			msg.err = err
			if errors.Is(err, router.ErrNoHistory) {
				return msg
			}
			continue
		}
		msg.got[key] = got
	}
	return msg
}

func (m Model) readFiled(moment status.Moment) (Model, tea.Cmd) {
	if m.cfg.Readings == nil {
		return m, nil
	}
	m.history.asked++
	m.history.filedSince = true
	asked, files := m.history.asked, m.cfg.Readings
	return m, func() tea.Msg {
		return filedMsg{asked: asked, got: filedOf(files, moment)}
	}
}

func filedOf(files views.Readings, moment status.Moment) map[dashboard.Ref][]score.Reading {
	from := moment.Now
	for _, a := range moment.Accounts {
		for _, w := range a.Windows {
			if start, _, ok := dashboard.ChartSpan(w); ok {
				from = score.Earlier(from, start)
			}
		}
	}
	got := make(map[dashboard.Ref][]score.Reading)
	for _, w := range views.NewWindows(files, nil, from, moment.Now).Windows {
		ref := dashboard.Ref{Account: w.Account, Window: w.Window}
		for _, r := range w.Readings {
			got[ref] = append(got[ref], score.Reading{At: r.At, Utilization: r.Utilization})
		}
	}
	return got
}

func (h history) filedAs(msg filedMsg) history {
	if msg.asked == h.asked {
		h.filed = msg.got
	}
	return h
}

// A window the router couldn't give this time keeps what it gave before.
func (h history) answered(msg historyMsg) history {
	if msg.asked != h.asked {
		return h
	}
	outdated := errors.Is(msg.err, router.ErrNoHistory)
	switch {
	case outdated && !h.outdated:
		logger.Info("the router is from before GET /history: the charts draw from what the watch reads itself, and it tells of no events")
	case msg.err != nil && !outdated:
		logger.Warn("couldn't read the router's history", "error", msg.err)
	}
	h.outdated = outdated
	h.router = maps.Clone(h.router)
	if h.router == nil {
		h.router = make(map[string]router.History)
	}
	maps.Copy(h.router, msg.got)
	return h
}

// Leaves out a reading from before its window's span starts, as the window has
// reset since, and a window with no span, as it hasn't started.
func (h history) saw(moment status.Moment) history {
	seen := maps.Clone(h.seen)
	if seen == nil {
		seen = make(map[dashboard.Ref][]score.Reading)
	}
	for _, a := range moment.Accounts {
		if !a.Read {
			continue
		}
		for _, w := range a.Windows {
			start, _, ok := dashboard.ChartSpan(w)
			if !ok || w.Read.At.Before(start) {
				continue
			}
			ref := dashboard.Ref{Account: a.ID, Window: w.Key}
			seen[ref] = record(since(seen[ref], start), score.Reading{At: w.Read.At, Utilization: w.Read.Used})
		}
	}
	h.seen = seen
	return h
}

// Returns a copy, as earlier models share the slice.
func record(readings []score.Reading, r score.Reading) []score.Reading {
	n := len(readings)
	switch {
	case n > 0 && !r.At.After(lastRead(readings[n-1])):
		return readings
	case n > 0 && readings[n-1].Utilization == r.Utilization:
		readings = slices.Clone(readings)
		readings[n-1].Last = r.At
		return readings
	default:
		readings = append(slices.Clone(readings), r)
		return readings[max(len(readings)-mostSeen, 0):]
	}
}

// The router's readings, or the files' if it gave none, then what the watch has
// seen since the last of them.
func (h history) drawn(moment status.Moment) dashboard.Trails {
	drawn := make(dashboard.Trails)
	for _, a := range moment.Accounts {
		for _, w := range a.Windows {
			start, _, ok := dashboard.ChartSpan(w)
			if !ok {
				continue
			}
			ref := dashboard.Ref{Account: a.ID, Window: w.Key}
			readings, seen := h.routers(ref, start), since(h.seen[ref], start)
			if len(readings) == 0 {
				readings = slices.Clone(since(h.filed[ref], start))
			}
			if n := len(readings); n > 0 {
				seen = beyond(seen, readings[n-1].At)
			}
			if readings = append(readings, seen...); len(readings) > 0 {
				drawn[ref] = dashboard.Trail{Readings: readings}
			}
		}
	}
	return drawn
}

func (h history) routers(ref dashboard.Ref, start time.Time) []score.Reading {
	var readings []score.Reading
	for _, a := range h.router[ref.Window].Accounts {
		if a.ID != ref.Account {
			continue
		}
		for _, p := range a.Points {
			if !p.At.Before(start) {
				readings = append(readings, score.Reading{At: p.At, Utilization: p.Utilization})
			}
		}
	}
	return readings
}

func since(readings []score.Reading, t time.Time) []score.Reading {
	return readings[firstIndex(readings, func(r score.Reading) bool { return !r.At.Before(t) }):]
}

func beyond(readings []score.Reading, t time.Time) []score.Reading {
	return readings[firstIndex(readings, func(r score.Reading) bool { return r.At.After(t) }):]
}

// Their length, not -1, if there is none.
func firstIndex(readings []score.Reading, is func(score.Reading) bool) int {
	if i := slices.IndexFunc(readings, is); i >= 0 {
		return i
	}
	return len(readings)
}

func lastRead(r score.Reading) time.Time {
	if r.Last.After(r.At) {
		return r.Last
	}
	return r.At
}
