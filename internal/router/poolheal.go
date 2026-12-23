package router

import (
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/idmove"
)

const healRetry = time.Minute

// poolHealer writes the pools back to a config file that names none though the
// move to pools is done, as one put back by hand or from a repository does.
// It's a convenience for the owner: meanwhile the router routes within the
// pools the accounts record keeps.
type poolHealer struct {
	path, stateDir string
	homeDir        func() (string, error)
	now            func() time.Time
	// When a heal was last tried without writing the pools. Zero once one has,
	// or the config has pools.
	triedAt time.Time
	failing bool
}

func newPoolHealer(cfg Config) *poolHealer {
	if cfg.ConfigFile.path == "" || cfg.StateDir == "" {
		return nil
	}
	h := &poolHealer{path: cfg.ConfigFile.path, stateDir: cfg.StateDir, homeDir: cfg.HomeDir, now: cfg.Now}
	switch {
	case cfg.Unhealed == nil:
	case len(cfg.Pools) == 0 && idmove.PoolsMoved(cfg.StateDir):
		h.failed(cfg.Unhealed)
	default:
		logger.Warn("couldn't heal the config", "path", h.path, "error", cfg.Unhealed)
	}
	return h
}

// The heal takes the accounts record's lock, so never call this holding it.
func (h *poolHealer) look(pools config.Pools) {
	if h == nil {
		return
	}
	if len(pools) > 0 || !idmove.PoolsMoved(h.stateDir) {
		h.triedAt, h.failing = time.Time{}, false
		return
	}
	if !h.triedAt.IsZero() && h.now().Sub(h.triedAt) < healRetry {
		return
	}
	ids, healed, err := idmove.HealConfig(h.path, h.stateDir, h.homeDir)
	if ids {
		logger.Info("wrote the accounts' new ids back in the config, which named them by those they had before", "path", h.path)
	}
	switch {
	case err != nil:
		h.failed(err)
	case healed:
		h.triedAt, h.failing = time.Time{}, false
		logger.Info("wrote the pools back in the config, which named none, each account in the pool it was in", "path", h.path)
	default:
		h.triedAt = h.now()
	}
}

func (h *poolHealer) failed(err error) {
	h.triedAt = h.now()
	if h.failing {
		return
	}
	h.failing = true
	logger.Warn("couldn't heal the config; while it names no pools, it's tried again each minute", "path", h.path, "error", err)
}
