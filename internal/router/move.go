package router

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
)

const moveRetry = time.Minute

// Always wrapped in the words of the move an import waits on.
var errHistoryMoving = errors.New("import once it's done")

// Mover's Settle runs before the router takes its files up, and RunBeside while
// it runs. RunBeside fails with idmove.ErrUnanswered, having changed nothing,
// if the API doesn't answer. AskAgain then gives the next wait from the last,
// zero the first time.
type Mover interface {
	Settle() error
	RunBeside(ctx context.Context, history idmove.History) error
	AskAgain(wait time.Duration) time.Duration
}

// PoolMover's RunBeside runs after the move onto the ids. takeUp has the router
// take up its config's pools, and reports whether it routes in them. While it
// doesn't, RunBeside fails with idmove.ErrAwaitingPools, having touched no
// history.
type PoolMover interface {
	RunBeside(ctx context.Context, history idmove.History, takeUp func() bool) error
}

type moving struct {
	mover Mover
	pools PoolMover
	retry time.Duration
	// Nil if no move is owed.
	stands atomic.Pointer[status.Moving]
	// Called once the history's rounds are no longer held, so those skipped are
	// made at once. May be nil.
	released func()
}

func newMoving(mover Mover, pools PoolMover) *moving {
	m := &moving{mover: mover, pools: pools, retry: moveRetry}
	switch {
	case mover != nil:
		m.standing(status.Moving{Stage: status.MoveRunning, Move: status.MovingIDs})
	case pools != nil:
		m.standing(status.Moving{Stage: status.MoveRunning, Move: status.MovingPools})
	}
	return m
}

func (m *moving) owed() bool {
	return m.stands.Load() != nil
}

// The move is owed until it's marked done, whatever ids the router is already
// on.
func (m *moving) idsOwed() bool {
	s := m.stands.Load()
	return s != nil && s.Move == status.MovingIDs
}

func (m *moving) report() status.Moving {
	if s := m.stands.Load(); s != nil {
		return *s
	}
	return status.Moving{}
}

func (m *moving) standing(s status.Moving) {
	m.stands.Store(&s)
}

// The move renames the history a day at a time, lines before summary, so a
// round in between would summarise a day under both ids. Readers all wait for
// the move, so none sees one.
func (m *moving) holds() bool {
	return m.idsOwed()
}

func (m *moving) historyMoving() error {
	return fmt.Errorf("%s: %w", m.report().Waits(), errHistoryMoving)
}

// If it can't, the router starts all the same, without what those files kept of
// the accounts moved.
func (m *moving) settle() {
	if !m.idsOwed() {
		return
	}
	if err := m.mover.Settle(); err != nil {
		logger.Warn("couldn't move the state file and the newest readings onto the accounts' ids, so what they kept of the accounts moved is let go of", "error", err)
	}
}

// It returns with the move still owed if ctx ends, or if the move onto the ids
// needs the router to restart.
func (m *moving) run(ctx context.Context, history func() idmove.History, takeUp func() bool) {
	if m.idsOwed() {
		if !m.until(ctx, status.MovingIDs, func() error { return m.mover.RunBeside(ctx, history()) }) {
			return
		}
		m.idsDone()
	}
	if m.pools != nil && !m.until(ctx, status.MovingPools, func() error { return m.pools.RunBeside(ctx, history(), takeUp) }) {
		return
	}
	m.stands.Store(nil)
}

func (m *moving) idsDone() {
	if m.pools != nil {
		m.standing(status.Moving{Stage: status.MoveRunning, Move: status.MovingPools})
	} else {
		m.stands.Store(nil)
	}
	if m.released != nil {
		m.released()
	}
}

// It reports whether the move is done. It stops if the move needs the router to
// restart, and tries any other failure again after a wait.
func (m *moving) until(ctx context.Context, move string, attempt func() error) bool {
	var asked time.Duration
	told := false
	for {
		m.standing(status.Moving{Stage: status.MoveRunning, Move: move})
		err := attempt()
		wait := m.retry
		switch {
		case err == nil:
			return true
		case ctx.Err() != nil:
			return false
		case errors.Is(err, idmove.ErrAwaitingRestart):
			m.standing(status.Moving{Stage: status.MoveAwaitingRestart, Move: move})
			logger.Info("the move onto the accounts' ids waits for the router to restart onto them")
			return false
		case errors.Is(err, idmove.ErrAwaitingPools):
			m.standing(status.Moving{Stage: status.MoveAwaitingRestart, Move: move})
			if !told {
				logger.Info("the move to pools waits for the router to take up the first pool, which its config now holds")
				told = true
			}
		case errors.Is(err, idmove.ErrUnanswered):
			asked = m.mover.AskAgain(asked)
			wait = asked
			m.standing(awaitingAPI(err))
			logger.Info("the move onto the accounts' ids waits to ask the API again for the organizations of their tokens", "in", wait, "why", err)
		default:
			m.standing(status.Moving{Stage: status.MoveFailed, Move: move, Why: redact.Text(err.Error())})
			logger.Warn("couldn't make a move of the history, so it's run again", "move", move, "error", err, "in", wait)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func awaitingAPI(err error) status.Moving {
	waiting := status.Moving{Stage: status.MoveAwaitingAPI, Move: status.MovingIDs}
	if u, ok := errors.AsType[*idmove.Unanswered](err); ok {
		waiting.Account, waiting.Why = u.Account, redact.Text(u.Why)
	}
	return waiting
}

func (r *Router) historyFiles() idmove.History {
	return idmove.History{Ledger: r.ledger.opened.Load(), Readings: r.history.files, Events: r.eventFiles.Files()}
}

// It reports false if the config can't be read or names no pools, which upkeep
// heals. The events kept from before pools are given the first pool, as the
// move gives the filed ones.
func (r *Router) takeUpPools() bool {
	if r.cfg.ConfigFile.path == "" {
		return false
	}
	cfg, err := config.Load(r.cfg.ConfigFile.path, r.cfg.HomeDir)
	if err != nil {
		logger.Debug("can't read the config to take up its pools", "error", err)
		return false
	}
	r.state.pools.follow(cfg.Accounts, cfg.Pools)
	if pools := r.state.pools.current(); pools.pooled() {
		r.recent.pooled(pools.of(""))
	}
	return len(cfg.Pools) > 0
}
