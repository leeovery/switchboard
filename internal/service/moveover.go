package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/routercopy"
)

// ErrPutOff is wrapped by what MoveOver fails with when the router is to carry on
// as it is this time.
var ErrPutOff = errors.New("moving over put off")

type MovingOver struct {
	// Binary is the path the router was started as, and Running that file as found
	// then: the copy is made only of that very file.
	Binary  string
	Running router.Watched
	// Restart returns only if it couldn't restart.
	Restart func(own routercopy.Copy) error
}

// MoveOver leaves launchd alone, as it reads the plist only when it loads the
// service. A failed Restart puts the plist back, so launchd never starts a copy
// the router couldn't become. It holds the copy's lock, as Install does.
func (s *Service) MoveOver(ctx context.Context, m MovingOver) error {
	if !m.Running.There() {
		return fmt.Errorf("%w: the binary it runs as, %s, couldn't be found as it started", ErrPutOff, m.Binary)
	}
	own, err := s.routerCopy()
	if err != nil {
		return fmt.Errorf("find the router's copy of switchboard: %w", err)
	}
	unlock, ok, err := own.TryLock()
	switch {
	case err != nil:
		return err
	case !ok:
		return fmt.Errorf("%w: service install is setting the service right", ErrPutOff)
	}
	defer unlock()
	was, err := os.ReadFile(s.Plist())
	if err != nil {
		return fmt.Errorf("read the service's plist: %w", err)
	}
	a, err := s.afresh(ctx, was)
	if err != nil {
		return err
	}
	if err := m.suits(a, own); err != nil {
		return err
	}
	if err := m.copyInto(own); err != nil {
		return err
	}
	if err := s.write(a); err != nil {
		return err
	}
	logger.Info("wrote the service's plist afresh, to run the router's copy", "plist", s.Plist(), "program", strings.Join(a.Program, " "))
	if err := m.Restart(own); err != nil {
		err = fmt.Errorf("restart into the router's copy, %s: %w", own.Path(), err)
		if back := s.writePlist(was); back != nil {
			return errors.Join(err, fmt.Errorf("put the service's plist back as it was: %w", back))
		}
		return err
	}
	return nil
}

func (s *Service) afresh(ctx context.Context, was []byte) (agent, error) {
	installed, err := s.entriesOf(ctx, was)
	if err != nil {
		return agent{}, err
	}
	opts, err := s.optionsIn(installed)
	if err != nil {
		return agent{}, err
	}
	seen, err := s.For(opts)
	if err != nil {
		return agent{}, err
	}
	return seen.describe(opts)
}

// A plist edited by hand can run another binary, which --from would then name as
// the one to upgrade from.
func (m MovingOver) suits(a agent, own routercopy.Copy) error {
	if a.own.Path() != own.Path() {
		return fmt.Errorf("%w: the service's plist keeps the router's copy at %s, not %s, as one installed since the router started", ErrPutOff, a.own.Path(), own.Path())
	}
	if !SameFile(a.from, m.Binary) {
		return fmt.Errorf("%w: the service's plist runs %s, not %s, the binary the router runs as, as for a plist edited by hand", ErrPutOff, a.from, m.Binary)
	}
	return nil
}

func (m MovingOver) copyInto(own routercopy.Copy) error {
	if err := own.RemoveLeftovers(); err != nil {
		return err
	}
	staged, err := own.Stage(m.Binary)
	if err != nil {
		return err
	}
	if !m.Running.Is(staged.From()) {
		putOff := fmt.Errorf("%w: %s leads to another switchboard than the one running, as after another upgrade", ErrPutOff, m.Binary)
		if err := staged.Discard(); err != nil {
			return errors.Join(putOff, err)
		}
		return putOff
	}
	return staged.Commit()
}
