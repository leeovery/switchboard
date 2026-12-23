package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/interrupts"
)

// swap does nothing if it's stopped before the plist is written. From then to the
// bootstrap's end it holds interrupts, so it can't stop half swapped.
func (s *Service) swap(ctx context.Context, a agent, written func()) (got Swap, err error) {
	h := interrupts.Hold(s.cfg.Hold)
	defer func() {
		if interrupted := h.End(); interrupted && err == nil {
			err = fmt.Errorf("the service is installed, but %w before its router answered", accounts.ErrInterrupted)
		}
	}()
	loaded, err := s.beforeSwap(ctx, h)
	if err != nil {
		return NotSwapped, err
	}
	h.Watch(s.cfg.Finishing)
	if err := s.swapThrough(context.WithoutCancel(ctx), a, loaded, written); err != nil {
		return SwapFailed, err
	}
	return Swapped, nil
}

func (s *Service) beforeSwap(ctx context.Context, h *interrupts.Held) (bool, error) {
	if err := stopped(ctx, h); err != nil {
		return false, err
	}
	loaded, err := s.loaded(ctx)
	if stop := stopped(ctx, h); stop != nil {
		return false, stop
	}
	return loaded, err
}

// Once the old service is booted out nothing starts a router, so a failed bootout
// is still followed by the bootstrap. written runs before launchd is asked
// anything, so what it lets go of isn't held while the router stops.
func (s *Service) swapThrough(ctx context.Context, a agent, loaded bool, written func()) error {
	err := s.write(a)
	written()
	if err != nil {
		return err
	}
	var until time.Time
	var unloaded error
	if loaded {
		until, unloaded = s.bootOut(ctx)
	}
	if err := s.bootstrap(ctx, until); err != nil {
		return errors.Join(unloaded, err)
	}
	if unloaded != nil {
		logger.Warn("launchd loaded the service, though letting the one before go failed", "error", unloaded)
	}
	logger.Info("installed the service", "plist", s.Plist(), "program", strings.Join(a.Program, " "))
	return nil
}

// bootout can return at once, as on macOS 26, while launchd keeps the service
// until its router's requests finish. A failed bootOut returns when launchd must
// have let go, having killed the router by then. The zero time is nothing to wait
// out.
func (s *Service) bootOut(ctx context.Context) (time.Time, error) {
	until := s.clock().Now().Add(bootoutTimeout)
	if err := s.launchctlWithin(ctx, bootoutTimeout, "bootout", s.target()); err != nil {
		return until, err
	}
	for {
		loaded, err := s.loaded(ctx)
		switch {
		case err == nil && !loaded:
			return time.Time{}, nil
		case ctx.Err() != nil:
			return until, context.Cause(ctx)
		case !s.clock().Now().Before(until):
			return until, cmp.Or(err, fmt.Errorf("launchd didn't let the service go within %v of booting it out", bootoutTimeout))
		}
		s.clock().Sleep(unloadPoll)
	}
}

func (s *Service) clock() Clock {
	if s.cfg.Clock != nil {
		return s.cfg.Clock
	}
	return systemClock{}
}

func stopped(ctx context.Context, h *interrupts.Held) error {
	if h.Caught() {
		return fmt.Errorf("the service wasn't installed: %w", accounts.ErrInterrupted)
	}
	return context.Cause(ctx)
}
