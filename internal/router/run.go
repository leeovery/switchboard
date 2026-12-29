package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/redact"
)

const (
	drainTimeout = 30 * time.Second
	// For the routed requests the drain cuts off to unwind, while what they
	// change is still saved, written and told of.
	unwindTimeout = 5 * time.Second
	// StopTimeout is the longest a stopping router waits on its requests and
	// notifications. Saving what it keeps takes a moment more.
	StopTimeout = drainTimeout + unwindTimeout + finishWait
	// Nothing bounds a response: it streams for as long as it takes.
	readHeaderTimeout = 10 * time.Second
	// A launcher's health check takes milliseconds, so one accepted as the
	// control API closes is still answered. It's short because, in a restart in
	// place, every request waits at the proxy's socket meanwhile.
	controlCloseWait = time.Second
)

var errCutOff = errors.New("cut off as the router stopped")

// Run serves until ctx ends, or a supervised router restarts. A router that
// can't replace itself then returns nil, for launchd to start it again. It
// fails if another router already answers.
func Run(ctx context.Context, cfg Config) error {
	r, err := New(cfg)
	if err != nil {
		return err
	}
	return r.run(ctx)
}

// Startable fails if Run would before it listens. It writes nothing, and reads
// only the token files.
func Startable(cfg Config) error {
	r, err := New(cfg)
	if err != nil {
		return err
	}
	_, err = r.socket()
	return err
}

func (r *Router) run(ctx context.Context) error {
	socket, err := r.socket()
	if err != nil {
		return err
	}
	ls, err := r.listen(ctx, socket)
	if err != nil {
		return err
	}
	r.proxyAddr = ls.proxy.Addr().String()
	// Only now are the state directory and the router's copy this router's:
	// another starting alongside would have failed by here.
	r.moving.settle()
	r.file.load(filepath.Join(r.cfg.StateDir, stateFileName))
	// Before the first probes, so each can hold its organization to its
	// account's.
	r.upkeep.keepRecord()
	r.upkeep.tidy()
	r.openHistory()
	r.openLedger(ledger.Dir(r.cfg.StateDir))
	return r.serve(ctx, ls)
}

func (r *Router) socket() (string, error) {
	path := SocketPath(r.cfg.StateDir)
	return path, checkSocketPath(path)
}

func (r *Router) openLedger(dir string) {
	r.ledger.open(dir, ledger.HistoryIn(r.history.files), idmove.FirstPool(r.cfg.StateDir, func() config.Pools { return r.state.pools.current().pools }),
		ledger.IdlePools(func(account string) (string, bool) { return r.state.pools.current().in(account) }), ledger.Holding(r.moving.holds))
	r.eventFiles = events.Open(dir, r.ledger.keep, r.cfg.Now, logger)
	r.recent.fileTo(r.eventFiles, r.started)
}

// The readings are taken up so the recent rates outlast a restart.
func (r *Router) openHistory() {
	r.history.open(readings.Dir(r.cfg.StateDir))
	kept := r.state.seed(r.history.readBack(r.cfg.Now()))
	logger.Info("took up the readings history", "readings", kept)
	r.state.restateNow()
}

type listeners struct {
	proxy, control net.Listener
}

func (ls listeners) close() {
	for _, ln := range []net.Listener{ls.proxy, ls.control} {
		if ln != nil {
			_ = ln.Close()
		}
	}
}

func (r *Router) listen(ctx context.Context, socket string) (listeners, error) {
	ls := r.inherit(socket)
	var err error
	if ls.control == nil {
		err = ensureAlone(ctx, socket)
	}
	// The proxy's address is taken first: of two routers starting at once,
	// the one that loses it must fail before it touches the other's socket.
	if err == nil && ls.proxy == nil {
		ls.proxy, err = listen(r.cfg.Listen)
	}
	if err == nil && ls.control == nil {
		ls.control, err = listenControl(socket)
	}
	if err != nil {
		ls.close()
		return listeners{}, err
	}
	return ls, nil
}

// The check runs on if ctx ends, which would otherwise read as something on the
// socket that doesn't answer.
func ensureAlone(ctx context.Context, path string) error {
	h, err := NewClient(path).Health(context.WithoutCancel(ctx))
	switch {
	case err == nil:
		return fmt.Errorf("switchboard is already running (pid %d)", h.PID)
	case errors.Is(err, ErrNotRunning):
		return nil
	default:
		return fmt.Errorf("something is listening on %s, but not answering as switchboard does: %w", path, err)
	}
}

func listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return nil, fmt.Errorf("can't listen on %s, as another program already is: stop it, or set listen in the config to another address (%w)", addr, err)
	case err != nil:
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}
	return ln, nil
}

func (r *Router) serve(ctx context.Context, ls listeners) error {
	proxySrv, controlSrv := newProxyServer(r.Proxy()), newControlServer(r.Control())
	var serving sync.WaitGroup
	failed := make(chan error, 2)
	serving.Go(func() { failed <- serveOn(proxySrv.Server, ls.proxy) })
	serving.Go(func() { failed <- serveOn(controlSrv.Server, ls.control) })
	r.logStart(ls.proxy.Addr(), ls.control.Addr())
	r.probes.start(r.accounts.sendable(), r.state.startDue)
	looking, stopLooking := context.WithCancel(ctx)
	var looked sync.WaitGroup
	looked.Go(func() { r.upkeep.run(looking) })
	if r.primer != nil {
		looked.Go(func() { r.primer.run(looking) })
	}
	looked.Go(func() { r.rounds.run(looking) })
	looked.Go(func() { r.pacing.run(looking) })
	looked.Go(func() { r.exports.run(looking, r.upkeep.firstLook()) })
	looked.Go(func() { r.moving.run(looking, r.historyFiles, r.takeUpPools) })
	// The requests still in flight as the router stops change what's saved and
	// told of, and each has a line in the ledger, so these outlast ctx.
	background, cancelBackground := context.WithCancel(context.WithoutCancel(ctx))
	var running sync.WaitGroup
	running.Go(func() { r.history.run(background) })
	running.Go(func() { r.ledger.run(background) })
	running.Go(func() { r.recent.run(background) })
	if r.notifications != nil {
		running.Go(func() { r.notifications.prepare(background) })
		running.Go(func() { r.notifications.run(background) })
	}
	stopBackground := func() {
		cancelBackground()
		running.Wait()
	}
	// These run until everything else has stopped. A restart in place closes
	// the control API last, and a request to it can still change what's saved
	// or make an event.
	keeping, stopKeeping := context.WithCancel(context.WithoutCancel(ctx))
	var kept sync.WaitGroup
	kept.Go(func() { r.file.keep(keeping) })
	kept.Go(func() { r.eventFiles.Run(keeping) })

	var err error
	var held *handover.Held
	select {
	case <-ctx.Done():
	case err = <-failed:
	case <-r.upkeep.restarted():
		held = r.hold(ls)
	}
	logger.Info("stopping")
	stopLooking()
	// The control API waits on an import's handler as it closes, so an import
	// is stopped first.
	r.imports.stop()
	looked.Wait()
	r.probes.stop()
	if held != nil {
		held = r.drainHandingOver(ctx, controlSrv, proxySrv, held, stopBackground)
	} else {
		r.shutdown(controlSrv, proxySrv)
	}
	serving.Wait()
	stopBackground()
	stopKeeping()
	kept.Wait()
	logger.Info("stopped")
	if held != nil {
		r.replace(ctx, held)
	}
	return err
}

func newServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ErrorLog:          logs.StdLogger("router", slog.LevelWarn),
	}
}

type proxyServer struct {
	*http.Server
	cut context.CancelCauseFunc
}

func newProxyServer(h http.Handler) proxyServer {
	requests, cut := context.WithCancelCause(context.Background())
	srv := newServer(h)
	srv.BaseContext = func(net.Listener) context.Context { return requests }
	return proxyServer{Server: srv, cut: cut}
}

// The contexts end before the connections close, so each request's cause is
// errCutOff, unless its client went first.
func (s proxyServer) cutOff() {
	s.cut(errCutOff)
	_ = s.Close()
}

type controlServer struct {
	*http.Server
	cut      context.CancelFunc
	handling *handling
}

func newControlServer(h http.Handler) controlServer {
	requests, cut := context.WithCancel(context.Background())
	handling := &handling{}
	srv := newServer(handling.count(h))
	srv.BaseContext = func(net.Listener) context.Context { return requests }
	return controlServer{Server: srv, cut: cut, handling: handling}
}

// What an accepted request changes, such as a pin, must be changed before the
// router saves its state, so this waits for every handler to be done.
func (s controlServer) close(within time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	_ = s.Shutdown(ctx)
	s.cut()
	_ = s.Close()
	s.handling.end()
}

// A connection caught as the server closes can bring a request once handling
// has ended. It's cut off unanswered.
type handling struct {
	mu      sync.Mutex
	ended   bool
	running sync.WaitGroup
}

func (h *handling) count(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.begin() {
			panic(http.ErrAbortHandler)
		}
		defer h.running.Done()
		next.ServeHTTP(w, r)
	})
}

func (h *handling) begin() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ended {
		return false
	}
	h.running.Add(1)
	return true
}

func (h *handling) end() {
	h.mu.Lock()
	h.ended = true
	h.mu.Unlock()
	h.running.Wait()
}

func serveOn(srv *http.Server, ln net.Listener) error {
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve on %s: %w", ln.Addr(), err)
	}
	return nil
}

// The control API closes from the start, so a launcher finds the router gone,
// and asks again rather than send a session to it.
func (r *Router) shutdown(control controlServer, proxy proxyServer) {
	var closing sync.WaitGroup
	closing.Go(func() { r.closeControl(control) })
	r.drain(proxy)
	closing.Wait()
}

// The stream's readers are requests the control API has accepted, so closing it
// gives them time to write what they've been told.
func (r *Router) closeControl(control controlServer) {
	r.stream.end(0)
	control.close(controlCloseWait)
}

// A Shutdown with no time left closes the listener and returns, without waiting
// for the requests in flight.
func refuse(proxy *http.Server) {
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	_ = proxy.Shutdown(expired)
}

func (r *Router) drain(proxy proxyServer) {
	within := cmp.Or(r.cfg.DrainFor, drainTimeout)
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	if proxy.Shutdown(ctx) == nil {
		return
	}
	logger.Warn("cut off requests still in flight", "after", within)
	proxy.cutOff()
	r.awaitUnwinding()
}

func (r *Router) awaitUnwinding() {
	select {
	case <-r.proxy.routing.quiet():
	case <-time.After(unwindTimeout):
		logger.Warn("requests still in flight as the router stops; their lines go unwritten", "requests", r.proxy.routing.requests(), "after", unwindTimeout)
	}
}

func (r *Router) logStart(proxy, control net.Addr) {
	tokens := make([]any, len(r.accounts))
	for i, a := range r.accounts {
		tokens[i] = slog.Bool(a.ID, a.hasToken())
		if !a.hasToken() {
			logger.Warn("account has no usable token; nothing will go out on it", "account", a.ID, "error", a.problem())
		}
	}
	if len(r.accounts.sendable()) == 0 {
		logger.Warn("no account has a usable token yet; nothing will be routed until one has")
	}
	logger.Info("listening", "address", proxy.String(), "control", control.String(),
		"upstream", redact.URL(r.upstream.String()), slog.Group("token_set", tokens...))
}
