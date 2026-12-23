package router

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

const (
	healthWindow = 5 * time.Minute
	minFailures  = 5
)

type result struct {
	at     time.Time
	failed bool
}

// Only the router's own failures and answers the upstream breaks off count
// against its health, not an error the upstream answers with.
type health struct {
	now  func() time.Time
	emit func(Event)
	// Why the router routes nothing because its pools are closed, "" while it
	// routes. nil for never.
	closed func() string

	mu      sync.Mutex
	results []result
	healthy bool
	awoke   time.Time
}

func newHealth(now func() time.Time, emit func(Event)) *health {
	return &health{now: now, emit: emit, healthy: true}
}

// A failed request that arrived before the last wake isn't counted, as the
// sleep may have left its connection dead.
func (h *health) record(arrived time.Time, failed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if !failed || !arrived.Before(h.awoke) {
		h.results = append(h.results, result{at: now, failed: failed})
	}
	h.judge(now)
}

func (h *health) wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.awoke = h.now()
}

func (h *health) report() status.Health {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.judge(h.now())
}

// Called so a change is told even if no request comes, such as failures leaving
// the window.
func (h *health) look() {
	h.report()
}

// h.mu must be held. A change is announced under it, so two announcements can't
// cross.
func (h *health) judge(now time.Time) status.Health {
	h.results = slices.DeleteFunc(h.results, func(r result) bool { return !inWindow(r, now) })
	judged := assess(h.results, now)
	if h.closed != nil {
		if why := h.closed(); why != "" {
			judged.Healthy, judged.Reason = false, why
		}
	}
	if judged.Healthy == h.healthy {
		return judged
	}
	h.healthy = judged.Healthy
	if judged.Healthy {
		logger.Info("healthy again", "requests", judged.Requests, "failures", judged.Failures)
	} else {
		logger.Warn("unhealthy", "reason", judged.Reason)
	}
	h.emit(HealthChanged{Healthy: judged.Healthy, Reason: judged.Reason})
	return judged
}

func assess(results []result, now time.Time) status.Health {
	var judged status.Health
	for _, r := range results {
		if !inWindow(r, now) {
			continue
		}
		judged.Requests++
		if r.failed {
			judged.Failures++
		}
	}
	judged.Healthy = judged.Failures < minFailures || 2*judged.Failures < judged.Requests
	if !judged.Healthy {
		judged.Reason = fmt.Sprintf("%d of the %d requests in the last %d minutes failed",
			judged.Failures, judged.Requests, int(healthWindow/time.Minute))
	}
	return judged
}

func inWindow(r result, now time.Time) bool {
	return now.Sub(r.at) < healthWindow
}
