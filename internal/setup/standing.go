package setup

import (
	"cmp"
	"context"

	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
)

type PartStanding int

const (
	// PartTold is unmarked, its words muted.
	PartTold PartStanding = iota
	PartUp
	PartWarning
	PartDown
)

type Part struct {
	Standing PartStanding
	Words    string
}

// A nil review means the accounts couldn't be read, so the line never says nothing's set up.
func StatusLine(rt RouterStanding, review *Review) []Part {
	if review == nil {
		return []Part{rt.Part(false)}
	}
	parts := []Part{rt.Part(len(review.Accounts) == 0)}
	if len(review.Accounts) > 0 {
		parts = append(parts, review.part())
	}
	return parts
}

type RouterState int

const (
	RouterDown RouterState = iota
	RouterHealthy
	RouterUnhealthy
)

type RouterStanding struct {
	State RouterState
	// Reason is "" unless unhealthy, and safe to show on one line.
	Reason string
}

// Standing fails only with ctx's error. A router silent for launch.AskTimeout is down.
func (s *Setup) Standing(ctx context.Context) (RouterStanding, error) {
	asking, cancel := context.WithTimeout(ctx, cmp.Or(s.routerWait, launch.AskTimeout))
	defer cancel()
	h := s.readPlist(asking).served(s.LaunchAgent).Answering(asking)
	switch {
	case ctx.Err() != nil:
		return RouterStanding{}, ctx.Err()
	case h == nil:
		return RouterStanding{State: RouterDown}, nil
	case !h.OK:
		return RouterStanding{State: RouterUnhealthy, Reason: prose.Clean(h.Reason)}, nil
	}
	return RouterStanding{State: RouterHealthy}, nil
}

func (r RouterStanding) Part(noAccount bool) Part {
	switch {
	case r.State == RouterHealthy:
		return Part{Standing: PartUp, Words: r.up()}
	case r.State == RouterUnhealthy:
		return Part{Standing: PartWarning, Words: r.up()}
	case noAccount:
		return Part{Standing: PartDown, Words: "nothing set up yet"}
	}
	return Part{Standing: PartDown, Words: "router not running yet"}
}

func (r RouterStanding) up() string {
	return "router up, " + service.Healthy(router.Health{OK: r.State == RouterHealthy, Reason: r.Reason})
}

type plistRead struct {
	options service.InstallOptions
	svc     *service.Service
	// unread matches fs.ErrNotExist if there's no plist.
	unread, placeless error
}

func (s *Setup) readPlist(ctx context.Context) plistRead {
	options, err := s.LaunchAgent.Options(ctx)
	if err != nil {
		return plistRead{unread: err}
	}
	svc, err := s.LaunchAgent.For(options)
	if err != nil {
		return plistRead{options: options, placeless: err}
	}
	return plistRead{options: options, svc: svc}
}

func (p plistRead) served(base *service.Service) *service.Service {
	if p.svc == nil {
		return base
	}
	return p.svc
}
