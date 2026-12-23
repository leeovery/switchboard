package router

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/notify"
)

const (
	// A limit moves each session as its next request comes, so its notification
	// waits to tell of them together.
	gatherFor = 5 * time.Second
	// Without this, a limit lifting or a window resetting while there's no
	// traffic would go unnoticed.
	lookEvery = 15 * time.Second
	// How long other news of an account is dropped after a notification about
	// it. A limit's never is.
	quietFor = time.Minute
	// Past this, an event is dropped rather than hold the router up.
	queueSize = 256
	// How long everything still to post has between it once the router stops,
	// so a post that hangs can't hold the stop up.
	finishWait = 3 * time.Second
)

type Notifier interface {
	// Notify must return once ctx ends, having ended anything it ran.
	Notify(ctx context.Context, message string) error
	Prepare(ctx context.Context)
}

type notifications struct {
	settings config.Notifications
	notifier Notifier
	state    *state
	years    *yearsTold
	// The router's clock, which the accounts are judged by. The notifications'
	// own waits run on the system's.
	now    func() time.Time
	events chan Event

	// Only run's goroutine touches what follows.
	limits  *limitNotices
	lookout *lookout
	posted  map[string]time.Time
	// The last notification wasn't allowed. It's warned of once until one
	// posts.
	refused bool
	ended   bool
	postFor time.Duration
}

func newNotifications(settings config.Notifications, notifier Notifier, state *state, years *yearsTold, now func() time.Time) *notifications {
	return &notifications{
		settings: settings,
		notifier: notifier,
		state:    state,
		years:    years,
		now:      now,
		events:   make(chan Event, queueSize),
		limits:   newLimitNotices(),
		lookout:  newLookout(settings.Room, settings.Warning),
		posted:   make(map[string]time.Time),
		postFor:  finishWait,
	}
}

func (n *notifications) hear(e Event) {
	switch e.(type) {
	case LimitReached, ReadHeld, Moved:
	default:
		return
	}
	select {
	case n.events <- e:
	default:
		logger.Warn("notifications fell behind; event dropped", "event", fmt.Sprintf("%T", e))
	}
}

func (n *notifications) prepare(ctx context.Context) {
	n.notifier.Prepare(ctx)
}

// The first look has nothing to compare with, so it can only tell of the
// tokens' years. Every post shares one context, which ends postFor after ctx
// does.
func (n *notifications) run(ctx context.Context) {
	posting, end := postingFor(ctx, n.postFor)
	defer end()
	ticker := time.NewTicker(lookEvery)
	defer ticker.Stop()
	n.lookAfresh(posting)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case e := <-n.events:
			// Like finish, it doesn't look at the accounts once the router is
			// stopping.
			stopped := ctx.Err() != nil
			accounts, now := n.standings()
			n.take(posting, e, accounts)
			if !stopped {
				n.look(posting, accounts, now)
			}
		case <-ticker.C:
			if ctx.Err() == nil {
				n.lookAfresh(posting)
			}
		case <-n.wake():
			if ctx.Err() == nil {
				n.tell(posting, n.limits.due(time.Now()))
			}
		}
	}
	n.finish(posting)
}

func postingFor(ctx context.Context, wait time.Duration) (context.Context, context.CancelFunc) {
	posting, cancel := context.WithCancel(context.WithoutCancel(ctx))
	startClock := context.AfterFunc(ctx, func() {
		deadline := time.AfterFunc(wait, cancel)
		context.AfterFunc(posting, func() { deadline.Stop() })
	})
	return posting, func() {
		startClock()
		cancel()
	}
}

// A limit's notification always goes out, even one still gathering.
func (n *notifications) finish(posting context.Context) {
	n.takeQueued(posting)
	n.tell(posting, n.limits.all())
}

func (n *notifications) takeQueued(ctx context.Context) {
	for {
		select {
		case e := <-n.events:
			accounts, _ := n.standings()
			n.take(ctx, e, accounts)
		default:
			return
		}
	}
}

func (n *notifications) standings() (standings, time.Time) {
	now := n.now()
	return n.state.standings(now), now
}

func (n *notifications) take(ctx context.Context, e Event, accounts standings) {
	switch e := e.(type) {
	case LimitReached:
		if n.settings.Limits {
			n.limits.reached(e, time.Now())
		}
	case ReadHeld:
		if n.settings.Limits && !e.Late {
			n.send(ctx, heldNotice(e, accounts))
		}
	case Moved:
		if n.settings.Limits && n.limits.moved(e, time.Now()) {
			return
		}
		if n.settings.Moves {
			n.post(ctx, moveNotice(e, accounts))
		}
	}
}

// The years go last and are sent whatever went out just before, so they don't
// quiet anything due at the same look.
func (n *notifications) look(ctx context.Context, accounts standings, now time.Time) {
	for _, notice := range n.lookout.look(accounts) {
		n.post(ctx, notice)
	}
	for _, notice := range n.years.due(accounts, now) {
		n.send(ctx, notice)
	}
}

func (n *notifications) lookAfresh(ctx context.Context) {
	accounts, now := n.standings()
	n.look(ctx, accounts, now)
}

func (n *notifications) wake() <-chan time.Time {
	due, ok := n.limits.next()
	if !ok {
		return nil
	}
	return time.After(time.Until(due))
}

// These are sent whatever went out just before, as a limit is the most pressing
// news.
func (n *notifications) tell(ctx context.Context, done []*gathering) {
	now := n.now()
	accounts := n.state.standings(now)
	for _, g := range done {
		n.send(ctx, g.notice(accounts, n.state.policy.IsShared, now))
	}
}

func (n *notifications) post(ctx context.Context, notice notify.Notice) {
	if last, ok := n.posted[notice.Account]; ok && time.Since(last) < quietFor {
		logger.Debug("notification dropped: too soon after the last about the account",
			"account", notice.Account, "news", notice.News)
		return
	}
	n.send(ctx, notice)
}

func (n *notifications) send(ctx context.Context, notice notify.Notice) {
	err := n.notifier.Notify(ctx, notice.Message)
	switch {
	case err == nil:
		n.refused = false
		n.posted[notice.Account] = time.Now()
		logger.Info("notification", "account", notice.Account, "news", notice.News)
	case ctx.Err() != nil:
		n.endedByStop(notice)
	case !errors.Is(err, notify.ErrNotAllowed):
		logger.Warn("notification failed", "account", notice.Account, "news", notice.News, "error", err)
	case n.refused:
		logger.Debug("notification not allowed", "account", notice.Account, "news", notice.News)
	default:
		n.refused = true
		logger.Warn("macOS won't let Switchboard post notifications: turn them on in System Settings → Notifications → Switchboard, or, where they're on, switchboard service restart registers its app again",
			"account", notice.Account, "news", notice.News)
	}
}

func (n *notifications) endedByStop(notice notify.Notice) {
	if n.ended {
		logger.Debug("notification ended as the router stopped", "account", notice.Account, "news", notice.News)
		return
	}
	n.ended = true
	logger.Warn("ended the notifications still posting as the router stopped", "after", n.postFor, "account", notice.Account, "news", notice.News)
}
