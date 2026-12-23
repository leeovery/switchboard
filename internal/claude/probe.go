// Package claude is the Claude provider: it reads usage off the API's
// rate-limit headers, and probes for them when there's no traffic.
package claude

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/redact"
)

// Healthy probes answer in under a second, but an account/model pair that 529s
// has taken 12 seconds to fail.
const defaultTimeout = 5 * time.Second

// Must open the system prompt of a request made with a Claude Code token, or the
// API answers a generic 400. Haiku is exempt today; the probe doesn't rely on
// that.
const systemPrompt = "You are Claude Code, Anthropic's official CLI for Claude."

const (
	maxErrorBody    = 64 << 10
	maxErrorMessage = 60
)

// The headers report only the weekly caps of the model asked, so each family
// needs its own probe. The API's usage endpoint spends nothing but 429s
// aggressively (verified 2026-06: on the very first request).
type Prober struct {
	Upstream string
	// Empty means a floor version.
	Version string
	// Zero means five seconds.
	Timeout time.Duration
	// nil means http.DefaultTransport.
	Transport http.RoundTripper
}

type reading struct {
	model        string
	usage        quota.Usage
	admitted     bool
	organization string
	err          error
}

// A family that reads nothing isn't a failure if another read its window. Probe
// fails only when no family reads anything, with the base family's error, and
// the probe then names the organization alone.
func (p *Prober) Probe(ctx context.Context, token string) (quota.Probe, error) {
	readings := make([]reading, len(families))
	var wg sync.WaitGroup
	for i, f := range families {
		wg.Go(func() { readings[i] = p.probeFamily(ctx, token, f) })
	}
	wg.Wait()
	return combine(readings)
}

// Stops too once the API refuses the account itself, as it would for any model.
func (p *Prober) probeFamily(ctx context.Context, token string, f family) reading {
	var r reading
	organization := ""
	for _, model := range f.models {
		r = p.read(ctx, token, model)
		organization = cmp.Or(organization, r.organization)
		if r.err == nil || quota.RefusalOf(r.err) != "" {
			break
		}
	}
	r.organization = organization
	return r
}

func combine(readings []reading) (quota.Probe, error) {
	probe := quota.Probe{Models: make(map[string][]string)}
	for _, r := range readings {
		probe.Windows = quota.MergeMax(probe.Windows, r.usage.Windows)
		if !probe.Extra.Given() {
			probe.Extra = r.usage.Extra
		}
		probe.Admitted = probe.Admitted || r.admitted
		probe.Organization = cmp.Or(probe.Organization, r.organization)
		for _, w := range r.usage.Windows {
			probe.Models[w.Key] = append(probe.Models[w.Key], r.model)
		}
	}
	if len(probe.Windows) == 0 {
		return quota.Probe{Organization: probe.Organization}, readings[0].err
	}
	for i, f := range families {
		if r := readings[i]; r.err != nil && !hasWindow(probe.Windows, f.window) {
			probe.Failures = append(probe.Failures, quota.Failure{Label: f.label, Window: f.window, Error: r.err.Error()})
		}
	}
	return probe, nil
}

func hasWindow(windows []quota.Window, key string) bool {
	return slices.ContainsFunc(windows, func(w quota.Window) bool { return w.Key == key })
}

// Any response carrying the headers counts, a 429 as well as a 200. Errors never
// contain the token, and have Refused, APIStatus and RefusedRead methods.
func (p *Prober) ProbeModel(ctx context.Context, token, model string) ([]quota.Window, error) {
	r := p.read(ctx, token, model)
	return r.usage.Windows, r.err
}

func (p *Prober) read(ctx context.Context, token, model string) reading {
	got, err := p.probeModel(ctx, token, model)
	if err != nil {
		// Not wrapped: the cause's text can carry the token, as a transport error quotes
		// the URL.
		return reading{model: model, organization: got.organization, err: &probeError{
			text: redact.Text(err.Error(), token), status: got.status, own: got.own, refusedRead: got.refusedRead(),
		}}
	}
	return reading{model: model, usage: got.usage, admitted: got.status >= 200 && got.status < 300, organization: got.organization}
}

// status is 0 without a response. own means it carries Anthropic's id, in the
// Request-Id header or the body, so isn't a proxy answering in the API's place.
type answer struct {
	usage        quota.Usage
	organization string
	status       int
	own          bool
	message      string
}

func (a answer) refusedRead() quota.ReadRefusal {
	if !a.own {
		return ""
	}
	return refusalOf(a.status, a.message)
}

func (p *Prober) probeModel(ctx context.Context, token, model string) (answer, error) {
	timeout := cmp.Or(p.Timeout, defaultTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := p.newRequest(ctx, token, model)
	if err != nil {
		return answer{}, redact.URLError(err)
	}
	resp, err := p.client().Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return answer{}, fmt.Errorf("timed out after %s", timeout)
		}
		return answer{}, redact.URLError(err)
	}
	defer drainAndClose(resp.Body)
	got := answer{organization: organizationOf(resp.Header), status: resp.StatusCode, own: resp.Header.Get(requestIDHeader) != ""}
	if got.usage = ParseUsage(resp.Header); len(got.usage.Windows) > 0 {
		return got, nil
	}
	failed := apiErrorIn(resp.Body)
	got.message, got.own = redact.Text(failed.Error.Message, token), got.own || failed.RequestID != ""
	return got, errors.New(noUsageReason(got.status, got.message))
}

// Follows no redirect: a client that did would carry the token to the upstream's
// host or any subdomain, over plain http too.
func (p *Prober) client() *http.Client {
	return &http.Client{
		Transport:     p.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type probeError struct {
	text        string
	status      int
	own         bool
	refusedRead quota.ReadRefusal
}

func (e *probeError) Error() string {
	return e.text
}

func (e *probeError) Refused() bool {
	return e.status == http.StatusUnauthorized || e.status == http.StatusForbidden
}

// 0 where there's no answer, or it isn't the API's own.
func (e *probeError) APIStatus() int {
	if !e.own {
		return 0
	}
	return e.status
}

func (e *probeError) RefusedRead() quota.ReadRefusal {
	return e.refusedRead
}

type messagesRequest struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system"`
	Messages  []message `json:"messages"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (p *Prober) newRequest(ctx context.Context, token, model string) (*http.Request, error) {
	endpoint, err := url.JoinPath(p.Upstream, "v1", "messages")
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(messagesRequest{
		Model:     model,
		MaxTokens: 1,
		System:    systemPrompt,
		Messages:  []message{{Role: "user", Content: "."}},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	// A request that doesn't look like Claude Code lands in an aggressively
	// rate-limited bucket that 429s persistently.
	req.Header.Set("User-Agent", "claude-code/"+cmp.Or(p.Version, fallbackVersion))
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

const (
	answeredWith = "HTTP "
	messageAfter = " · "
)

func noUsageReason(status int, message string) string {
	reason := answeredWith + strconv.Itoa(status)
	if message == "" {
		return reason
	}
	// Redacted before it's cut short, so the cut can't leave part of the token.
	return reason + messageAfter + prose.Truncate(message, maxErrorMessage)
}

// What the API answers, with 403, for an ended subscription: "OAuth
// authentication is currently not allowed for this organization". Lower case,
// and short enough that maxErrorMessage keeps it whole.
const loginBarred = "oauth authentication is currently not allowed"

func refusalOf(status int, message string) quota.ReadRefusal {
	switch {
	case status == http.StatusUnauthorized:
		return quota.TokenRefused
	case status == http.StatusForbidden && strings.HasPrefix(strings.ToLower(message), loginBarred):
		return quota.SubscriptionEnded
	}
	return ""
}

// Judges a failure by its text alone, for a state file from an older router,
// which kept nothing else.
func refusedReadIn(text string) quota.ReadRefusal {
	status, message, ok := answerIn(text)
	if !ok {
		return ""
	}
	return refusalOf(status, message)
}

func answerIn(text string) (status int, message string, ok bool) {
	rest, ok := strings.CutPrefix(text, answeredWith)
	if !ok {
		return 0, "", false
	}
	code, message, _ := strings.Cut(rest, messageAfter)
	status, err := strconv.Atoi(code)
	return status, message, err == nil
}

func errorMessage(body io.Reader, token string) string {
	return redact.Text(apiErrorIn(body).Error.Message, token)
}

type apiError struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	RequestID string `json:"request_id"`
}

func apiErrorIn(body io.Reader) apiError {
	var failed apiError
	if err := json.NewDecoder(io.LimitReader(body, maxErrorBody)).Decode(&failed); err != nil {
		return apiError{}
	}
	return failed
}

// Read to its end so the connection can carry the next request.
func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}
