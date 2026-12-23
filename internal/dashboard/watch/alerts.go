package watch

import (
	"maps"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/notify"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// Each account's last look that read it, rather than the last look, so an account
// that couldn't be read for a while is compared with how it last stood.
type lastReads struct {
	from  origin
	looks map[string]*status.Moment
}

// The first look calls for none, nor does one that doesn't follow on from the
// last: a limit the router saw and probing can't, say, tells nothing of how a
// probe's reading has changed. pool is "" with one pool or none.
func (r lastReads) alerts(look status.Moment, read origin, settings config.Notifications, pool string) []notify.Notice {
	if !read.follows(r.from) {
		return nil
	}
	warns, then := notify.Warns(settings.Warning), takenTo(look.Now)
	var alerts []notify.Notice
	for _, a := range look.Accounts {
		last, ok := r.looks[a.ID]
		if !ok || !a.Read {
			continue
		}
		if settings.Room && roomAgain(*last, a) {
			alerts = append(alerts, notify.RoomAgain(a.ID, prose.PoolLed(pool, a.Title())))
		}
		if !warns {
			continue
		}
		for _, w := range passed(then(last), a, settings.Warning) {
			alerts = append(alerts, notify.Warning(a.ID, prose.PoolLed(pool, a.Title()), w.Name, w.Used))
		}
	}
	return alerts
}

// Each look is moved on once, as every account it last read shares it.
func takenTo(now time.Time) func(look *status.Moment) status.Moment {
	taken := make(map[*status.Moment]status.Moment)
	return func(look *status.Moment) status.Moment {
		m, ok := taken[look]
		if !ok {
			m = look.At(now)
			taken[look] = m
		}
		return m
	}
}

func (r lastReads) with(look status.Moment, read origin) lastReads {
	updated := lastReads{from: read, looks: make(map[string]*status.Moment)}
	if read.follows(r.from) {
		maps.Copy(updated.looks, r.looks)
	}
	for _, a := range look.Accounts {
		if a.Read {
			updated.looks[a.ID] = &look
		}
	}
	return updated
}

// A refusal isn't quota, so one lifting is no news. Each look is judged at its own
// moment: judged now, a window spent then that has since reset would count as
// having had room, and the account's return would go unannounced.
func roomAgain(last status.Moment, a status.AccountNow) bool {
	was, _ := last.Account(a.ID)
	return was.OutOfQuota && a.CanRise
}

// then is taken to a's moment, so a window that has reset since counts from empty:
// passing the warning after the reset is news, however much of the period before
// it had used.
func passed(then status.Moment, a status.AccountNow, warning float64) []status.WindowNow {
	was, _ := then.Account(a.ID)
	var up []status.WindowNow
	for _, w := range a.Windows {
		if before, ok := was.Window(w.Key); ok && notify.Passed(before.Used, w.Used, warning) {
			up = append(up, w)
		}
	}
	return up
}
