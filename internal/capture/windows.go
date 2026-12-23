package capture

import (
	"time"

	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

const (
	sessionKey = fiveHourKey
	accountKey = weekKey
	modelKey   = fableKey
)

// A session's use rises to use over ran. A limited one rises to capped, where
// set, and limited instead, and reads spent till it resets.
type session struct {
	start   time.Time
	primed  bool
	use     float64
	ran     time.Duration
	capped  time.Time
	limited time.Time
	// A zero step is 0.01. Days long past are coarser, as only their summaries
	// draw from them.
	step float64
}

func (s session) resets() time.Time {
	return s.start.Add(sessionLength)
}

func (s session) read(r *readingsOf, account string) {
	w := window{account: account, key: sessionKey, resets: s.resets()}
	source := readings.FromAnswer
	if s.primed {
		source = readings.FromPrime
	}
	r.from(w, s.start, 0, source)
	step := s.step
	if step == 0 {
		step = 0.01
	}
	switch {
	case !s.limited.IsZero() && !s.capped.IsZero():
		r.rise(w, s.start, s.capped, 0, 0.95, step)
		r.at(w, s.limited, 1)
	case !s.limited.IsZero():
		r.rise(w, s.start, s.limited, 0, 1, step)
	default:
		r.rise(w, s.start, s.start.Add(s.ran), 0, s.use, step)
	}
}

// None before March 2026.
var fableShares = map[string]float64{
	"work": .35, "side": .05, "client": .17, "lab": .36, "team": .36, "ops": .07, "studio": .24,
}

// 1 March 2026.
const fableFrom = 153

func (y year) readings() *readingsOf {
	r := &readingsOf{}
	for _, a := range tenAccounts {
		for _, w := range y.weeksOf(a.ID) {
			y.readWeek(r, a.ID, w)
		}
		for d := firstDay(a.ID); d < today; d++ {
			for _, s := range y.days[a.ID][d].windows {
				s.read(r, a.ID)
			}
		}
	}
	return r
}

func (y year) readWeek(r *readingsOf, id string, w ownWeek) {
	week, fable := window{account: id, key: accountKey, resets: w.end}, window{account: id, key: modelKey, resets: w.end}
	if opened := w.start.Add(5 * time.Minute); !opened.Before(dayStart(y.now, firstDay(id))) {
		r.from(week, opened, 0, readings.FromProbe)
		r.from(fable, opened, 0, readings.FromProbe)
	}
	used, fabled := 0.0, 0.0
	for _, d := range w.days {
		if d < firstDay(id) || d >= today {
			continue
		}
		rise := y.days[id][d].rise
		from, to := score.Later(dayAt(y.now, d, 9, 0, 0), w.start.Add(10*time.Minute)), score.Earlier(dayAt(y.now, d, 19, 0, 0), w.end.Add(-time.Minute))
		r.rise(week, from, to, hundredths(used), hundredths(used+rise), 0.01)
		used += rise
		if d >= fableFrom {
			if next := fabled + rise*fableShares[id]; hundredths(next) > hundredths(fabled) {
				r.at(fable, to, hundredths(next))
			}
			fabled += rise * fableShares[id]
		}
	}
}

func (y year) soFar(id string) (week, fable window, used, fabled float64) {
	weeks := y.weeksOf(id)
	w := weeks[len(weeks)-1]
	for _, d := range w.days {
		if d < today {
			used += y.days[id][d].rise
			if d >= fableFrom {
				fabled += y.days[id][d].rise * fableShares[id]
			}
		}
	}
	return window{account: id, key: accountKey, resets: w.end}, window{account: id, key: modelKey, resets: w.end}, used, fabled
}
