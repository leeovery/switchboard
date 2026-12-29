package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

func readOnce(refresh bool) status.Read {
	if refresh {
		return status.Fresh()
	}
	return status.Read{Probe: true}
}

type usageSource struct {
	probe probeSource
	ask   bool
	// nil when there's no socket to find it at.
	router *router.Client
	// "" for the one the verbs act on.
	pool     string
	patience launch.Patience
}

func (s usageSource) inPool(pool string) usageSource {
	if s.router != nil {
		s.router = s.router.InPool(pool)
	}
	s.pool = pool
	return s
}

// A router refusing for want of a pool isn't probed past, and its health comes
// back with the error.
func (s usageSource) Read(ctx context.Context, r status.Read) (status.Document, router.Health, error) {
	read, err := s.fromRouter(ctx, r)
	switch {
	case err != nil:
		return status.Document{}, read.health, err
	case read.ok:
		return read.doc, read.health, nil
	case !r.Probe:
		return status.Document{}, router.Health{}, status.ErrNoRouter
	}
	probe, err := s.probe.inPool(s.pool)
	if err != nil {
		return status.Document{}, router.Health{}, err
	}
	logger.Debug("probing directly", "router", read.fallback.Router, "reason", read.fallback.Reason)
	doc, err := probe.Fetch(ctx)
	doc.Fallback = read.fallback
	return doc, router.Health{}, err
}

// The router leaves the margin out, as working it out for every document it
// builds would cost too much.
func (a *app) toPrint(doc status.Document) status.Document {
	return doc.WithMargin(a.Now(), claude.Policy())
}

type routerRead struct {
	doc      status.Document
	health   router.Health
	fallback status.Fallback
	ok       bool
}

// The document is worked out here because a router from before it did so, still
// running between an upgrade and its restart, sends none of it.
func (s usageSource) fromRouter(ctx context.Context, r status.Read) (routerRead, error) {
	switch {
	case !s.ask:
		return routerRead{}, nil
	case s.router == nil:
		return routerRead{fallback: status.Fallback{Router: status.RouterNotRunning}}, nil
	}
	health, fallback, ok := s.answers(ctx)
	switch {
	case !ok:
		return routerRead{fallback: fallback}, nil
	case status.BeforePools(health.ReportsPools, s.probe.pools):
		return routerRead{fallback: status.Fallback{Router: status.RouterBeforePools}}, nil
	}
	doc, err := s.document(ctx, r)
	if _, needs := errors.AsType[router.PoolNeeded](err); needs {
		return routerRead{health: health}, err
	}
	if err != nil {
		return routerRead{fallback: fallbackFrom(err)}, nil
	}
	logger.Debug("read the router", "refresh", r.Refresh, "healthy", doc.Router.Healthy)
	return routerRead{doc: doc.WorkedOut(claude.Policy()), health: health, ok: true}, nil
}

func (s usageSource) answers(ctx context.Context) (router.Health, status.Fallback, bool) {
	health, err := s.patience.Ask(ctx, s.router)
	return health, fallbackFrom(err), err == nil
}

// While the router answers, healthy or not, it posts the desktop notifications.
func (s usageSource) RouterAnswers(ctx context.Context) bool {
	if s.router == nil {
		return false
	}
	_, _, ok := s.answers(ctx)
	return ok
}

func (s usageSource) everyPool(ctx context.Context) ([]status.Document, error) {
	if s.router == nil {
		return nil, errRouterDown
	}
	health, fallback, ok := s.answers(ctx)
	if !ok {
		return nil, fmt.Errorf("the router doesn't answer: %s", fallback.Router)
	}
	return s.router.StatusInEveryPool(ctx, health)
}

func (s usageSource) History(ctx context.Context, window string, step time.Duration) (router.History, error) {
	if s.router == nil {
		return router.History{}, errRouterDown
	}
	return s.router.History(ctx, window, step)
}

func (s usageSource) Sessions(ctx context.Context) ([]status.Session, error) {
	if s.router == nil {
		return nil, errRouterDown
	}
	return s.router.Sessions(ctx)
}

func (s usageSource) Stream(ctx context.Context) (<-chan router.StreamEvent, error) {
	if s.router == nil {
		return nil, errRouterDown
	}
	return s.router.Stream(ctx)
}

func (s usageSource) document(ctx context.Context, r status.Read) (status.Document, error) {
	if r.Refresh > 0 {
		return s.router.Refresh(ctx, r)
	}
	return s.router.Status(ctx)
}

func fallbackFrom(err error) status.Fallback {
	switch {
	case err == nil:
		return status.Fallback{}
	case router.IsNotRunning(err):
		return status.Fallback{Router: status.RouterNotRunning}
	default:
		return status.Fallback{Router: status.RouterUnhealthy, Reason: err.Error()}
	}
}

func (s usageSource) Pin(ctx context.Context, accounts []string, move bool) error {
	if s.router == nil {
		return errRouterDown
	}
	_, err := s.router.Pin(ctx, router.PinRequest{Accounts: accounts, Move: move, By: router.ByDashboard})
	return fromRouterChange(err)
}

func (s usageSource) Unpin(ctx context.Context) error {
	if s.router == nil {
		return errRouterDown
	}
	_, err := s.router.Unpin(ctx, false, router.ByDashboard)
	return fromRouterChange(err)
}

func (s usageSource) PinSession(ctx context.Context, session, account string) error {
	if s.router == nil {
		return errRouterDown
	}
	_, err := s.router.PinSession(ctx, session, account, router.ByDashboard)
	return fromRouterChange(err)
}

func (s usageSource) UnpinSession(ctx context.Context, session string) error {
	if s.router == nil {
		return errRouterDown
	}
	_, err := s.router.UnpinSession(ctx, session, router.ByDashboard)
	return fromRouterChange(err)
}

type probeSource struct {
	deps       Deps
	readToken  func(id string) (tokens.Token, error)
	tokenTaken func(id string, token tokens.Token) (time.Time, error)
	upstream   string
	// nil in a source that only reads the router.
	pooled   func() (*config.Config, error)
	accounts []config.Account
	pool     config.Pool
	prime    config.Prime
}

func (s probeSource) pools() config.Pools {
	if s.pooled == nil {
		return nil
	}
	cfg, err := s.pooled()
	if err != nil {
		return nil
	}
	return cfg.Pools
}

func (s probeSource) inPool(named string) (probeSource, error) {
	cfg, err := s.pooled()
	if err != nil {
		return probeSource{}, err
	}
	s.accounts = cfg.Accounts
	if len(cfg.Pools) == 0 {
		return s, nil
	}
	p, err := askedPool(cfg.Pools, named)
	if err != nil {
		return probeSource{}, err
	}
	s.accounts, s.pool = cfg.Accounts.InPool(p.ID), p
	return s, nil
}

// Fetch never fails: an account that can't be read says why in the document.
func (s probeSource) Fetch(ctx context.Context) (status.Document, error) {
	version := s.deps.ClaudeVersion()
	collector := status.Collector{
		Prober: &claude.Prober{Upstream: s.upstream, Version: version},
		Policy: claude.Policy(),
		Prime:  s.prime,
		Token:  s.readToken,
		Taken:  s.tokenTaken,
		Now:    s.deps.Now,
	}
	doc := collector.Collect(ctx, s.accounts)
	doc.PoolID, doc.PoolLabel = s.pool.ID, s.pool.Label
	logger.Debug("probed accounts", "accounts", len(doc.Accounts), "best", doc.Best, "claude_version", version)
	return doc, nil
}
