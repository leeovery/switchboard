package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

func (a *app) mover(path, stateDir string, files tokens.Store, cfg router.Config) router.Mover {
	if idmove.Moved(stateDir) {
		return nil
	}
	return &idmove.Mover{
		ConfigPath:    path,
		StateDir:      stateDir,
		Tokens:        files,
		HomeDir:       a.HomeDir,
		Organizations: organizations{a.prober(cfg.Upstream)},
		Routing:       cfg.Accounts.IDs(),
		Now:           a.Now,
	}
}

func (a *app) poolMover(path, stateDir string) router.PoolMover {
	if idmove.PoolsMoved(stateDir) {
		return nil
	}
	return &idmove.PoolMover{ConfigPath: path, StateDir: stateDir, HomeDir: a.HomeDir, Now: a.Now}
}

// An answer naming an organization counts, even if the probe read no usage.
type organizations struct {
	prober accounts.Prober
}

func (o organizations) Organization(ctx context.Context, token tokens.Token) (string, error) {
	probed, err := o.prober.Probe(ctx, token.Reveal())
	if probed.Organization != "" {
		return probed.Organization, nil
	}
	return "", err
}

const moveAskFor = 2 * time.Second

func historyMoved(stateDir string) error {
	move := idmove.Owed(stateDir)
	if move == "" {
		return nil
	}
	said := moveSaid(context.Background(), stateDir, move)
	// The move may be done by the time the router's said how it stands.
	if idmove.Owed(stateDir) == "" {
		return nil
	}
	return expected{fmt.Errorf("%s; try again once it's done", said)}
}

func moveSaid(ctx context.Context, stateDir, move string) string {
	ctx, cancel := context.WithTimeout(ctx, moveAskFor)
	defer cancel()
	moving, err := router.NewClient(router.SocketPath(stateDir)).Moving(ctx)
	return status.MovingAsked(move, moving, err, errors.Is(err, router.ErrNotRunning)).Said()
}

// The dashboard holds the days it reads as long as it runs, so it opens once
// they're moved.
func (a *app) awaitMove(ctx context.Context, out io.Writer, stateDir string) error {
	every := logs.PollEvery(a.FollowEvery)
	for told, move := "", idmove.Owed(stateDir); move != ""; move = idmove.Owed(stateDir) {
		if said := moveSaid(ctx, stateDir, move); said != told {
			if _, err := fmt.Fprintln(out, said+"; the dashboard opens once it's done"); err != nil {
				return err
			}
			told = said
		}
		timer := time.NewTimer(every)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

// heal runs before the router reads its config, so it starts on the ids the
// token files are named by. The router starts even if heal fails.
func heal(path, stateDir string, homeDir func() (string, error)) error {
	ids, pools, err := idmove.HealConfig(path, stateDir, homeDir)
	if ids {
		logger.Info("wrote the accounts' new ids back in the config, which named them by those they had before", "path", path)
	}
	if pools {
		logger.Info("wrote the pools back in the config, which named none, each account in the pool it was in", "path", path)
	}
	return err
}

func formerly(stateDir string) func(id string) (string, bool) {
	record, err := identity.NewFile(stateDir).Read()
	if err != nil {
		logger.Warn("can't read the accounts record, so a session pinned to an account by the id it had before ids were made isn't", "error", err)
	}
	return func(id string) (string, bool) {
		e, ok := record.MovedFrom(id)
		return e.ID, ok
	}
}
