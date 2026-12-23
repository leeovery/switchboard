// Package setuptoken makes an account's setup token by running claude setup-token
// on a pseudo-terminal of its own and reading the token off what it draws.
package setuptoken

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/tokens"
)

var logger = logs.For("setuptoken")

// Wide enough that the token is drawn whole, on one row.
const (
	columns = 1000
	rows    = 50
)

const (
	// From its last drawing, once it says the token's made. It exits by itself half a
	// second later.
	exitGrace = 5 * time.Second
	// setup-token shows the token in the same frame as it says it's made.
	showWithin = 30 * time.Second
	// setup-token hands the address over as it starts, which can take seconds on a
	// busy machine.
	handOverWithin = 30 * time.Second
)

// drain is the wait on its exit once stopped, and on the rest of its drawing once
// it has exited.
type waits struct {
	grace, show, handOver, drain time.Duration
}

func (w waits) orDefaults() waits {
	return waits{
		grace:    cmp.Or(w.grace, exitGrace),
		show:     cmp.Or(w.show, showWithin),
		handOver: cmp.Or(w.handOver, handOverWithin),
		drain:    cmp.Or(w.drain, drainFor),
	}
}

var (
	errNoExecutable = errors.New("make a setup token: the Maker has no Executable")
	errNoOpener     = errors.New("make a setup token: the Signing has no Opener")
)

type Maker struct {
	Environ      []string
	InstallPaths []string
	// A claude that leads to it is switchboard's own link.
	Executable func() (string, error)
	// 0 for any is its default.
	waits waits
}

type Signing struct {
	Opener Opener
	// Report, nil for none, runs on a goroutine of its own and hears everything before
	// Make returns, so it mustn't wait on that return. A panic in it isn't recovered.
	Report func(Event)
}

// Make returns the token claude setup-token makes, or a *ScreenError where it can
// read none. A made token lasts a year on the account, so a cancel after that
// still lets Make read it. setup-token is gone however Make returns.
func (m Maker) Make(ctx context.Context, s Signing) (tokens.Token, error) {
	switch {
	case ctx.Err() != nil:
		return tokens.Token{}, cancelled(ctx)
	case m.Executable == nil:
		return tokens.Token{}, errNoExecutable
	case s.Opener == nil:
		return tokens.Token{}, errNoOpener
	}
	env := ownEnviron(m.Environ)
	path, err := claude.Find(env.get("PATH"), m.InstallPaths, m.Executable)
	if err != nil {
		return tokens.Token{}, err
	}
	r, err := begin(ctx, path, env, s)
	if err != nil {
		return tokens.Token{}, err
	}
	defer r.close()
	logger.Info("making a setup token", "claude", path)
	return r.wait(ctx, m.waits.orDefaults())
}
