package router

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
)

var (
	ErrNotRunning     = errors.New("the router isn't running")
	ErrUnanswered     = errors.New("the router closed the connection without answering")
	ErrUnknownSession = errors.New("the router hasn't seen session")
	// Each ErrNo error can mean a router from before the endpoint existed.
	ErrNoRestart = errors.New("the router can't be asked to restart")
	ErrNoHistory = errors.New("the router can't be asked for a window's history")
	ErrNoStream  = errors.New("the router can't be asked for its request stream")
	ErrNoImport  = errors.New("the router can't be asked to import")
	ErrNoPace    = errors.New("the router can't be asked for the pool's pace")
)

type ExportUnderWay struct {
	Dir string
}

func (e ExportUnderWay) Error() string {
	return "an export into " + e.Dir + " is under way: try again once it ends"
}

const (
	clientTimeout  = 5 * time.Second
	refreshTimeout = refreshWait + clientTimeout
	restartTimeout = checkTimeout + clientTimeout
	// A hook asks at every tool call, and the session waits on it.
	toldTimeout = 250 * time.Millisecond
	// A router writes a few kilobytes at most. The rest is room for fields to
	// come.
	streamLineMost = 1 << 20
)

type Client struct {
	http *http.Client
	pool string
}

// NewClient dials through http.DefaultTransport's dialer, as tests guard every
// dial made with it.
func NewClient(path string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial(ctx, "unix", path)
	}
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	return &Client{http: &http.Client{Transport: transport}}
}

// InPool returns a client that asks about the pool with the given id. "" is the
// pool the verbs act on.
func (c *Client) InPool(pool string) *Client {
	named := *c
	named.pool = pool
	return &named
}

func (c *Client) inPool(path string, query url.Values) string {
	if c.pool != "" {
		query = maps.Clone(query)
		if query == nil {
			query = url.Values{}
		}
		query.Set(PoolQuery, c.pool)
	}
	return pathOf(path, query)
}

func pathOf(path string, query url.Values) string {
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	err := c.call(ctx, clientTimeout, http.MethodGet, "/health", nil, &h)
	return h, err
}

func (c *Client) Status(ctx context.Context) (status.Document, error) {
	var doc status.Document
	err := c.call(ctx, clientTimeout, http.MethodGet, c.inPool("/status", nil), nil, &doc)
	return doc, err
}

func (c *Client) StatusOf(ctx context.Context, pool string) (status.Document, error) {
	return c.InPool(pool).Status(ctx)
}

// A router from before pools gives it only in its status document.
func (c *Client) Moving(ctx context.Context) (status.Moving, error) {
	h, err := c.Health(ctx)
	if err != nil || h.ReportsPools {
		return h.Moving, err
	}
	doc, err := c.InPool("").Status(ctx)
	return doc.Moving, err
}

func (c *Client) SessionsInEveryPool(ctx context.Context) ([]status.Session, error) {
	h, err := c.Health(ctx)
	if err != nil {
		return nil, err
	}
	listed, err := inEveryPool(ctx, c, h, (*Client).Sessions)
	if err != nil {
		return nil, err
	}
	all := slices.Concat(listed...)
	slices.SortFunc(all, status.SeenLastFirst)
	return all, nil
}

func (c *Client) StatusInEveryPool(ctx context.Context, h Health) ([]status.Document, error) {
	return inEveryPool(ctx, c, h, (*Client).Status)
}

// A router from before pools reports none, and is asked once, naming none.
func inEveryPool[T any](ctx context.Context, c *Client, h Health, read func(*Client, context.Context) (T, error)) ([]T, error) {
	pools := []string{""}
	if len(h.Pools) > 0 {
		pools = pools[:0]
		for _, p := range h.Pools {
			pools = append(pools, p.ID)
		}
	}
	answers := make([]T, len(pools))
	for i, pool := range pools {
		var err error
		if answers[i], err = read(c.InPool(pool), ctx); err != nil {
			return nil, err
		}
	}
	return answers, nil
}

func (c *Client) Sessions(ctx context.Context) ([]status.Session, error) {
	var sessions []status.Session
	err := c.call(ctx, clientTimeout, http.MethodGet, c.inPool("/sessions", nil), nil, &sessions)
	return sessions, err
}

func (c *Client) Session(ctx context.Context, id string) (status.Session, error) {
	return c.session(ctx, http.MethodGet, id, c.inPool("", nil), nil)
}

func (c *Client) PinSession(ctx context.Context, id, account string, by By) (status.Session, error) {
	return c.session(ctx, http.MethodPost, id, c.inPool("/pin", nil), sessionPinRequest{Account: account, By: by})
}

func (c *Client) UnpinSession(ctx context.Context, id string, by By) (status.Session, error) {
	return c.session(ctx, http.MethodDelete, id, c.inPool("/pin", unpinQuery(by, false)), nil)
}

func (c *Client) session(ctx context.Context, method, id, path string, body any) (status.Session, error) {
	var s status.Session
	err := c.call(ctx, clientTimeout, method, "/sessions/"+url.PathEscape(id)+path, body, &s)
	// A 404 without a reason isn't the router's: something else is answering on
	// the socket.
	if d, ok := errors.AsType[declined](err); ok && d.status == http.StatusNotFound && d.reason != "" {
		return s, unknownSession(id)
	}
	return s, err
}

// A token can be pasted where an id goes.
func unknownSession(id string) error {
	return fmt.Errorf("%w %s", ErrUnknownSession, redact.Text(id))
}

// One account is also named as Account, for a router from before pins could
// name several: it runs on after an upgrade until it restarts.
func (c *Client) Pin(ctx context.Context, p PinRequest) (status.Document, error) {
	if len(p.Accounts) == 1 {
		p.Account = p.Accounts[0]
	}
	var doc status.Document
	err := c.call(ctx, clientTimeout, http.MethodPost, c.inPool("/pin", nil), p, &doc)
	return doc, err
}

func (c *Client) Unpin(ctx context.Context, force bool, by By) (status.Document, error) {
	var doc status.Document
	err := c.call(ctx, clientTimeout, http.MethodDelete, c.inPool("/pin", unpinQuery(by, force)), nil, &doc)
	return doc, err
}

func unpinQuery(by By, force bool) url.Values {
	query := url.Values{}
	if by != "" {
		query.Set("by", string(by))
	}
	if force {
		query.Set("force", "true")
	}
	return query
}

func (c *Client) Refresh(ctx context.Context, r status.Read) (status.Document, error) {
	var doc status.Document
	err := c.call(ctx, refreshTimeout, http.MethodPost, c.inPool("/refresh", nil), refreshRequest{MaxAge: r.Refresh.String(), Spaced: r.Spaced}, &doc)
	return doc, err
}

func (c *Client) Restart(ctx context.Context) (Restart, error) {
	var restart Restart
	err := c.call(ctx, restartTimeout, http.MethodPost, "/restart", nil, &restart)
	d, ok := errors.AsType[declined](err)
	switch {
	case ok && d.exporting != "":
		return Restart{}, ExportUnderWay{Dir: d.exporting}
	case ok && d.reason != "":
		return Restart{}, d
	}
	if err != nil {
		return Restart{}, fmt.Errorf("%w: %w", ErrNoRestart, err)
	}
	return restart, nil
}

func (c *Client) History(ctx context.Context, window string, step time.Duration) (History, error) {
	var h History
	query := url.Values{"window": {window}, "step": {step.String()}}
	err := c.call(ctx, clientTimeout, http.MethodGet, c.inPool("/history", query), nil, &h)
	if err = unknownPath(err, ErrNoHistory); err != nil {
		return History{}, err
	}
	return h, nil
}

func (c *Client) Pace(ctx context.Context) (status.Pace, error) {
	var p status.Pace
	if err := unknownPath(c.call(ctx, clientTimeout, http.MethodGet, c.inPool("/pace", nil), nil, &p), ErrNoPace); err != nil {
		return status.Pace{}, err
	}
	return p, nil
}

func (c *Client) PaceInEveryPool(ctx context.Context) ([]status.Pace, error) {
	h, err := c.Health(ctx)
	if err != nil {
		return nil, err
	}
	return inEveryPool(ctx, c, h, (*Client).Pace)
}

// PaceTold gives what the session is to be told now, and counts it as told. It
// reports false if that's nothing.
func (c *Client) PaceTold(ctx context.Context, session string) (status.PaceTold, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, toldTimeout)
	defer cancel()
	until, _ := ctx.Deadline()
	var told status.PaceTold
	err := c.ask(ctx, http.MethodPost, pathOf("/pace/told", url.Values{"session": {session}, untilQuery: {untilSaid(until)}}), nil, &told)
	if d, ok := errors.AsType[declined](err); ok && d.status == http.StatusNoContent {
		return status.PaceTold{}, false, nil
	}
	if err = unknownPath(err, ErrNoPace); err != nil {
		return status.PaceTold{}, false, err
	}
	return told, true, nil
}

// Import waits as long as ctx lets it, as it takes longer the more history
// there is.
func (c *Client) Import(ctx context.Context) (Imported, error) {
	var imported Imported
	if err := unknownPath(c.ask(ctx, http.MethodPost, "/import", nil, &imported), ErrNoImport); err != nil {
		return Imported{}, err
	}
	return imported, nil
}

func (c *Client) ImportRunning(ctx context.Context) (bool, error) {
	var running importRunning
	if err := unknownPath(c.call(ctx, clientTimeout, http.MethodGet, "/import", nil, &running), ErrNoImport); err != nil {
		return false, err
	}
	return running.Running, nil
}

// unknownPath adds no to an answer from a router that doesn't know the path.
func unknownPath(err, no error) error {
	if d, ok := errors.AsType[declined](err); ok && d.status == http.StatusNotFound && d.reason == "" {
		return fmt.Errorf("%w: %w", no, err)
	}
	return err
}

// Stream's channel must be read until it closes, or ctx ended. The router ends
// the stream of a reader that falls behind.
func (c *Client) Stream(ctx context.Context) (<-chan StreamEvent, error) {
	ctx, cancel := context.WithCancel(ctx)
	resp, err := c.openStream(ctx, cancel)
	if err != nil {
		cancel()
		return nil, err
	}
	events := make(chan StreamEvent)
	go func() {
		defer cancel()
		defer close(events)
		defer func() { _ = resp.Body.Close() }()
		readStream(ctx, resp.Body, events)
	}()
	return events, nil
}

func (c *Client) openStream(ctx context.Context, cancel context.CancelFunc) (*http.Response, error) {
	answering := time.AfterFunc(clientTimeout, cancel)
	resp, err := c.send(ctx, http.MethodGet, c.inPool("/stream", nil), nil)
	if !answering.Stop() {
		if err == nil {
			_ = resp.Body.Close()
		}
		return nil, fmt.Errorf("ask the router: no answer within %v", clientTimeout)
	}
	return resp, unknownPath(err, ErrNoStream)
}

func readStream(ctx context.Context, body io.Reader, events chan<- StreamEvent) {
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, streamLineMost)
	for lines.Scan() {
		var e StreamEvent
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			logger.Debug("the router's request stream held a line that isn't an event; leaving it", "error", err)
			return
		}
		select {
		case events <- e:
		case <-ctx.Done():
			return
		}
	}
	if err := lines.Err(); err != nil && ctx.Err() == nil {
		logger.Debug("the router's request stream broke off", "error", err)
	}
}

func (c *Client) call(ctx context.Context, timeout time.Duration, method, path string, body, answer any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.ask(ctx, method, path, body, answer)
}

func (c *Client) ask(ctx context.Context, method, path string, body, answer any) error {
	resp, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(answer); err != nil {
		return fmt.Errorf("read the router's answer to %s %s: %w", method, path, err)
	}
	return nil
}

func (c *Client) send(ctx context.Context, method, path string, body any) (*http.Response, error) {
	req, err := newControlRequest(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	switch {
	case err == nil:
	case isDial(err):
		return nil, fmt.Errorf("%w: %w", ErrNotRunning, err)
	case closedUnanswered(err):
		return nil, fmt.Errorf("%w: %w", ErrUnanswered, err)
	default:
		return nil, fmt.Errorf("ask the router: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		return nil, refused(resp, method, path)
	}
	return resp, nil
}

func newControlRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var content io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		content = bytes.NewReader(data)
	}
	return http.NewRequestWithContext(ctx, method, "http://switchboard"+path, content)
}

// reason is "" if the answer gave none, as from a router that doesn't know the
// path.
type declined struct {
	status            int
	reason, exporting string
	method, path      string
}

func (d declined) Error() string {
	if d.reason != "" {
		return d.reason
	}
	return fmt.Sprintf("the router answered %s %s with %d %s", d.method, d.path, d.status, http.StatusText(d.status))
}

func refused(resp *http.Response, method, path string) error {
	var p problem
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxControlBody)).Decode(&p)
	if resp.StatusCode == http.StatusBadRequest && len(p.Pools) > 0 {
		return PoolNeeded{Named: p.Named, Pools: p.Pools}
	}
	return declined{status: resp.StatusCode, reason: p.Error, exporting: p.Exporting, method: method, path: path}
}

func isDial(err error) bool {
	op, ok := errors.AsType[*net.OpError](err)
	return ok && op.Op == "dial"
}

// IsNotRunning also counts a connection closed before any answer, as a router
// that's stopping closes it.
func IsNotRunning(err error) bool {
	return errors.Is(err, ErrNotRunning) || errors.Is(err, ErrUnanswered)
}

// One close shows up in many ways, as the read, the write and the transport's
// own close race. ENOTCONN is macOS's, for a write to a socket already
// disconnected.
func closedUnanswered(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ENOTCONN) || errors.Is(err, net.ErrClosed) || strings.Contains(err.Error(), serverClosedIdle)
}

// How net/http's transport fails a request if the server closes the connection
// before reading it. The error is unexported and wraps neither EOF nor a reset,
// so only its text tells it.
const serverClosedIdle = "http: server closed idle connection"
