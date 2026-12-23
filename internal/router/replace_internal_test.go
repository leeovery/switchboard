package router

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/logs/logstest"
)

func TestARouterToldToStopAsItComesToExecDoesntReplaceItself(t *testing.T) {
	log := logstest.Capture(t)
	h := newHolding(t)
	h.r.cfg.Binary = Watched{path: "/test/bin/switchboard"}
	execs := 0
	h.r.cfg.Exec = func(string, []string, []string) error {
		execs++
		return nil
	}
	_, _ = h.proxy.Close(), h.control.Close()
	stopped, stop := context.WithCancel(t.Context())
	stop()

	h.r.replace(stopped, h.held)
	if execs != 0 {
		t.Errorf("exec'd %d times, want none: the router was told to stop", execs)
	}
	for _, want := range []string{`msg="replacing itself"`, `msg="told to stop as it restarted; exiting"`} {
		if !log.Has("level=INFO", want) {
			t.Errorf("log reads\n%s\nwant a line with %s", log, want)
		}
	}
	if _, err := os.Stat(SocketPath(h.dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("control socket once exited: %v, want it gone", err)
	}
	if conn, err := net.Dial("tcp", h.proxy.Addr().String()); err == nil {
		_ = conn.Close()
		t.Error("the proxy's address takes a connection once the router exited, want nothing left holding its socket")
	}
}

func TestARouterToldToStopAsItRestartsLeavesNothingToConnectToAsItsControlAPIGoes(t *testing.T) {
	logstest.Capture(t)
	h := newHolding(t)
	proxySrv, controlSrv := newProxyServer(http.NotFoundHandler()), newControlServer(h.r.Control())
	// What's found as the control API goes. The proxy's listener is slow to
	// close, as on a loaded machine, until that has gone or a while has passed.
	type left struct{ proxy, socket bool }
	going, gone := make(chan left, 1), make(chan struct{})
	var serving sync.WaitGroup
	serving.Go(func() {
		_ = controlSrv.Serve(hooked{Listener: h.control, first: func() {
			conn, err := net.Dial("tcp", h.proxy.Addr().String())
			if err == nil {
				_ = conn.Close()
			}
			_, statErr := os.Stat(SocketPath(h.dir))
			going <- left{proxy: err == nil, socket: statErr == nil}
			close(gone)
		}})
	})
	serving.Go(func() {
		_ = proxySrv.Serve(hooked{Listener: h.proxy, first: func() {
			select {
			case <-gone:
			case <-time.After(50 * time.Millisecond):
			}
		}})
	})
	// Both have answered before the router is told to stop.
	if _, err := NewClient(SocketPath(h.dir)).Health(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + h.proxy.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	stopped, stop := context.WithCancel(t.Context())
	stop()

	if h.r.drainHandingOver(stopped, controlSrv, proxySrv, h.held, func() {}) != nil {
		t.Error("drainHandingOver returned the listeners held, want none: the router was told to stop")
	}
	serving.Wait()
	found := <-going
	if found.proxy {
		t.Error("the proxy's address took a connection as the control API went, want it refused: a launcher that finds the router gone must find nothing on its proxy's address")
	}
	if found.socket {
		t.Error("the control socket was there as the control API went, want it removed first: a launcher connecting to it as it closes can be left hanging")
	}
}

func TestARouterRestartingInPlaceAnswersOnItsControlSocketWhileTheRequestsItCutOffUnwind(t *testing.T) {
	logstest.Capture(t)
	h := newHolding(t)
	h.r.cfg.DrainFor = 50 * time.Millisecond
	upstream := &unwinding{sent: make(chan struct{}), cutOff: make(chan struct{}), release: make(chan struct{})}
	h.r.proxy.transport = upstream
	proxySrv, controlSrv := newProxyServer(h.r.Proxy()), newControlServer(h.r.Control())
	var serving sync.WaitGroup
	serving.Go(func() { _ = proxySrv.Serve(h.proxy) })
	serving.Go(func() { _ = controlSrv.Serve(h.control) })
	go func() {
		req, err := http.NewRequest(http.MethodPost, "http://"+h.proxy.Addr().String()+"/v1/messages", strings.NewReader(opusAsked))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+workToken)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-upstream.sent

	handed := make(chan *handover.Held, 1)
	go func() { handed <- h.r.drainHandingOver(t.Context(), controlSrv, proxySrv, h.held, func() {}) }()
	<-upstream.cutOff
	if _, err := NewClient(SocketPath(h.dir)).Health(t.Context()); err != nil {
		t.Errorf("Health() = %v while the request cut off unwinds, want the router answering: a claude launched meanwhile would go unrouted", err)
	}
	close(upstream.release)
	if <-handed == nil {
		t.Error("drainHandingOver returned no listeners, want those held, to hand over")
	}
	serving.Wait()
}

func TestARouterRestartingInPlaceStopsWhatItRunsBesideItsServersBeforeItsControlAPICloses(t *testing.T) {
	logstest.Capture(t)
	h := newHolding(t)
	proxySrv, controlSrv := newProxyServer(http.NotFoundHandler()), newControlServer(h.r.Control())
	var stopped atomic.Bool
	stoppedFirst := make(chan bool, 1)
	var serving sync.WaitGroup
	serving.Go(func() {
		_ = controlSrv.Serve(hooked{Listener: h.control, first: func() { stoppedFirst <- stopped.Load() }})
	})
	serving.Go(func() { _ = proxySrv.Serve(h.proxy) })
	var answering error
	stopBackground := func() {
		_, answering = NewClient(SocketPath(h.dir)).Health(t.Context())
		stopped.Store(true)
	}

	if h.r.drainHandingOver(t.Context(), controlSrv, proxySrv, h.held, stopBackground) == nil {
		t.Error("drainHandingOver returned no listeners, want those held, to hand over")
	}
	serving.Wait()
	if !stopped.Load() {
		t.Fatal("the background wasn't stopped")
	}
	if answering != nil {
		t.Errorf("Health() = %v as the background stopped, want the router answering: a claude launched meanwhile would go unrouted", answering)
	}
	if !<-stoppedFirst {
		t.Error("the control API closed before the background had stopped, want it answering until then")
	}
}

// holding is a router whose listeners are held, as one restarting in place
// holds them.
type holding struct {
	r              *Router
	dir            string
	proxy, control net.Listener
	held           *handover.Held
}

func newHolding(t *testing.T) holding {
	t.Helper()
	dir, err := os.MkdirTemp("", "sb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	r := newTestRouter(t, at(start), &stubProber{})
	r.cfg.StateDir = dir
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	control, err := net.Listen("unix", SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	held, err := handover.Hold(map[string]net.Listener{proxyListener: proxy, controlListener: control})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Close)
	return holding{r: r, dir: dir, proxy: proxy, control: control, held: held}
}

// unwinding holds its request until the router cuts it off, then gives it up
// once release closes.
type unwinding struct {
	sent, cutOff, release chan struct{}
}

func (u *unwinding) RoundTrip(r *http.Request) (*http.Response, error) {
	_ = r.Body.Close()
	close(u.sent)
	<-r.Context().Done()
	close(u.cutOff)
	<-u.release
	return nil, r.Context().Err()
}

type hooked struct {
	net.Listener
	first func()
}

func (h hooked) Close() error {
	h.first()
	return h.Listener.Close()
}
