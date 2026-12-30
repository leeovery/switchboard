package router

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/status"
)

const watchEvery = 3 * time.Second

// upkeep looks at what the router was started from. It takes up the token
// files, the pools, the folder to export into, which pools' sessions are told
// of their pace and the accounts record as it runs. The rest of the config, the
// binary and the time zone take a restart.
type upkeep struct {
	every    time.Duration
	tokens   *tokenFiles
	restarts *restarts
	wakes    *wakes
	// heal is nil if the router has no config file or no state directory.
	pools   *membership
	heal    *poolHealer
	exports *exports
	pacing  *pacing
	// Followed until the config file makes another valid config.
	started      config.Accounts
	startedPools config.Pools
	record       *accountsRecord
	looked       chan struct{}
	lookedOnce   sync.Once
}

func newUpkeep(cfg Config, as accounts, state *state, changes *changes, primer *primer, inFlight *inFlight, wakes *wakes, exports *exports, pacing *pacing, record *accountsRecord, emit func(Event)) *upkeep {
	replan := func() {}
	if primer != nil {
		replan = primer.replan
	}
	restarts := restartsFor(cfg, inFlight, emit)
	restarts.exports = exports
	return &upkeep{
		every: cmp.Or(cfg.WatchEvery, watchEvery),
		tokens: &tokenFiles{
			accounts: as,
			read:     cfg.Token,
			taken:    cfg.Taken,
			now:      cfg.Now,
			kept:     changes.note,
			sendable: replan,
			replaced: func(id string) {
				if lifted, ok := state.tokenReplaced(id); ok {
					emit(lifted)
				}
			},
			gained: state.tokenGained,
			lost:   state.tokenLost,
		},
		restarts:     restarts,
		wakes:        wakes,
		pools:        state.pools,
		heal:         newPoolHealer(cfg),
		exports:      exports,
		pacing:       pacing,
		started:      cfg.Accounts,
		startedPools: cfg.Pools,
		record:       record,
		looked:       make(chan struct{}),
	}
}

func (u *upkeep) run(ctx context.Context) {
	tick := time.NewTicker(u.every)
	defer tick.Stop()
	defer u.restarts.discardUpgrade()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			u.look()
		case <-u.restarts.ready():
			if u.restarts.restart(ctx) {
				return
			}
		}
	}
}

func (u *upkeep) look() {
	u.wakes.look()
	u.tokens.look()
	u.restarts.look()
	configured, configuredPools, _ := u.restarts.configuredPools()
	// An account that has left the config has its tokens go to its pool's
	// primary, so this comes before the pools are followed without it, while
	// they still say which pool it was in.
	u.tokens.retire(u.pools.heirs(configured, configuredPools))
	accounts, pools := u.followed()
	u.heal.look(pools)
	u.pools.follow(accounts, pools)
	if e, changed := u.restarts.configuredExport(); changed {
		u.exports.configure(e)
	}
	if p, changed := u.restarts.configuredPace(); changed {
		u.pacing.configure(p)
	}
	u.keepRecord()
	u.lookedOnce.Do(func() { close(u.looked) })
}

func (u *upkeep) followed() (config.Accounts, config.Pools) {
	if accounts, pools, changed := u.restarts.configuredPools(); changed {
		return accounts, pools
	}
	return u.started, u.startedPools
}

func (u *upkeep) keepRecord() {
	accounts, pools, _ := u.restarts.configuredPools()
	u.record.look(accounts, pools)
}

func (u *upkeep) firstLook() <-chan struct{} {
	return u.looked
}

func (u *upkeep) tidy() {
	u.restarts.removeLeftovers()
}

func (u *upkeep) restartComing() bool {
	return u.restarts.coming()
}

func (u *upkeep) restartDue() status.Restart {
	return u.restarts.report()
}

func (u *upkeep) restarted() <-chan struct{} {
	return u.restarts.restarted
}

func (u *upkeep) restartReason() string {
	return u.restarts.reason
}

func (u *upkeep) restartable(ctx context.Context) (*binaryClearance, error) {
	return u.restarts.restartable(ctx)
}

func (u *upkeep) restartNow(cleared *binaryClearance) {
	u.restarts.atOnce(cleared)
}
