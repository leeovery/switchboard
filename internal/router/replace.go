package router

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"time"

	"github.com/leeovery/switchboard/internal/handover"
)

const (
	proxyListener   = "proxy"
	controlListener = "control"
)

const (
	// An upgrade leaves the binary's link missing for a moment as it moves it
	// on.
	execTries = 5
	execRetry = 500 * time.Millisecond
)

var errStopped = errors.New("told to stop")

// If it can't, it exits for launchd to start it again.
func (r *Router) replaceable() bool {
	return r.cfg.Exec != nil && r.cfg.Binary.path != ""
}

func (r *Router) hold(ls listeners) *handover.Held {
	if !r.replaceable() {
		if r.cfg.Exec != nil {
			logger.Warn("can't replace itself, not knowing its binary; exiting for launchd to start it again")
		}
		return nil
	}
	held, err := handover.Hold(map[string]net.Listener{proxyListener: ls.proxy, controlListener: ls.control})
	if err != nil {
		logger.Warn("can't replace itself; exiting for launchd to start it again", "error", err)
		return nil
	}
	return held
}

// The control API answers till last. A session launched meanwhile sends its
// requests to the proxy's socket, held open, where they wait for the router
// this one becomes. It returns nil if it's told to stop meanwhile, once the
// requests in flight have finished.
func (r *Router) drainHandingOver(ctx context.Context, control controlServer, proxy proxyServer, held *handover.Held, stopBackground func()) *handover.Held {
	refuse(proxy.Server)
	drained := make(chan struct{})
	go func() {
		r.drain(proxy)
		close(drained)
	}()
	select {
	case <-drained:
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		logger.Info("told to stop as it restarted; stopping instead")
		// Closed first, so no request waits on a socket nothing will take up,
		// and a launcher that finds the router gone finds nothing at its
		// proxy's address either.
		held.Close()
		// Removed before the control API closes its socket: macOS can leave a
		// connection made to a unix socket as it closes hanging, neither
		// answered nor closed (proven by experiment).
		r.removeSocket()
		r.closeControl(control)
		<-drained
		return nil
	}
	r.stream.end(streamEndWait)
	stopBackground()
	r.closeControl(control)
	return held
}

// An exec keeps the process, as macOS can refuse to start a binary afresh once
// an upgrade has replaced it. The listeners stay open, so no connection is
// refused. It returns only if the exec fails, or the router is told to stop.
func (r *Router) replace(ctx context.Context, held *handover.Held) {
	defer held.Close()
	why := r.upkeep.restartReason()
	exec := func(path string, argv, env []string) error {
		logger.Info("replacing itself", "path", path, "reason", why, "listeners", handover.Named(env))
		// From here on a signal to stop reaches only this process, never the
		// router it becomes, so it's looked for as late as can be.
		if ctx.Err() != nil {
			return errStopped
		}
		return r.cfg.Exec(path, argv, env)
	}
	err := r.execute(ctx, held, exec)
	switch {
	case err == nil:
		return
	case errors.Is(err, errStopped):
		logger.Info("told to stop as it restarted; exiting")
	default:
		logger.Warn("couldn't replace itself; exiting for launchd to start it again", "path", r.cfg.Binary.path, "error", err)
	}
	r.removeSocket()
}

func (r *Router) execute(ctx context.Context, held *handover.Held, exec func(path string, argv, env []string) error) error {
	path := r.cfg.Binary.path
	for try := 1; ; try++ {
		err := held.Exec(exec, path, r.cfg.Args, r.cfg.Environ)
		if !errors.Is(err, fs.ErrNotExist) || try == execTries {
			return err
		}
		logger.Info("its binary isn't there; trying again", "path", path, "try", try)
		select {
		case <-ctx.Done():
			return errStopped
		case <-time.After(cmp.Or(r.cfg.ExecRetry, execRetry)):
		}
	}
}

// A held listener's closing doesn't remove its socket file.
func (r *Router) removeSocket() {
	if err := os.Remove(SocketPath(r.cfg.StateDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("can't remove the control socket", "error", err)
	}
}

func (r *Router) inherit(socket string) listeners {
	if r.cfg.Handed == "" {
		return listeners{}
	}
	taken, err := handover.Take(r.cfg.Handed)
	if err != nil {
		logger.Warn("couldn't take up the listeners handed over; listening afresh", "handed", r.cfg.Handed, "error", err)
	}
	var ls listeners
	for name, ln := range taken {
		switch {
		case name == proxyListener && listensAt(ln.Addr(), r.cfg.Listen):
			ls.proxy = ln
		case name == controlListener && ln.Addr().String() == socket:
			ls.control = ln
		default:
			logger.Info("closed a listener handed over, as the router doesn't listen there", "listener", name, "address", ln.Addr().String())
			_ = ln.Close()
			continue
		}
		logger.Info("took up the listener handed over", "listener", name, "address", ln.Addr().String())
	}
	return ls
}

func listensAt(addr net.Addr, address string) bool {
	tcp, ok := addr.(*net.TCPAddr)
	want, err := netip.ParseAddrPort(address)
	if !ok || err != nil {
		return false
	}
	got := tcp.AddrPort()
	return got.Addr().Unmap() == want.Addr().Unmap() && (want.Port() == 0 || got.Port() == want.Port())
}
