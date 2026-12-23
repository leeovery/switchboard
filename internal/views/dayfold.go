package views

import "time"

// DayFold is a local day's sessions, with what each spent by the hour. The
// hours are known from the ledger's tail, or from a read only while the ledger
// keeps the day's lines.
type DayFold struct {
	date   string
	held   daySessions
	known  bool
	tailed bool
}

func ReadDayFold(l Ledger, date string, keep time.Duration, now time.Time, p PoolRead) DayFold {
	f := DayFold{date: date, held: hourlySessions(), known: linesBegunIn(l, now).Oldest(keep, now).kept(date)}
	if f.known {
		f.held = f.held.with(ReadDay(l, date, LogFilter{}, p).records)
	}
	return f
}

func (d SessionDays) TodayFold() DayFold {
	return DayFold{date: d.today.Date, held: d.held, known: true, tailed: true}
}

func (f DayFold) Tailed() bool {
	return f.tailed
}

// The tail's fold wins for its own day, so a day's hours and sessions come
// from one fold. Just after midnight that's yesterday's, short of the lines
// filed since the tail's last read, and the watch waits for the next one.
func (p Period) HoursFold(now time.Time, starts time.Weekday, read, tail DayFold) DayFold {
	date, gone, ok := p.Day(now, starts)
	switch {
	case !ok:
		return DayFold{}
	case tail.hoursOn() == date:
		return tail
	case gone && read.hoursOn() == date:
		return read
	}
	return DayFold{}
}

func (f DayFold) hoursOn() string {
	if !f.known {
		return ""
	}
	return f.date
}

func hourlySessions() daySessions {
	d := newDaySessions(false)
	d.hourly, d.loose = true, accountHours{}
	return d
}
