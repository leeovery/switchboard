package testguard

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// dialGuard lets connections reach only loopback, and unix sockets in the
// temporary directory, where tests make theirs, but never a live router's.
type dialGuard struct {
	tempDir string
	live    []string

	mu      sync.Mutex
	blocked map[string]int
}

func newDialGuard(tempDir string, live ...string) *dialGuard {
	g := &dialGuard{tempDir: resolve(tempDir)}
	for _, dir := range live {
		g.live = append(g.live, resolve(dir))
	}
	return g
}

func (g *dialGuard) install(rt http.RoundTripper) error {
	t, ok := rt.(*http.Transport)
	if !ok {
		return fmt.Errorf("can't guard the dials of a %T, only an *http.Transport's", rt)
	}
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t.DialContext = g.wrap(dial)
	return nil
}

func (g *dialGuard) wrap(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !g.allows(network, addr) {
			g.note(addr)
			return nil, fmt.Errorf("testguard: blocked dial to %s", addr)
		}
		return dial(ctx, network, addr)
	}
}

func (g *dialGuard) note(addr string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.blocked == nil {
		g.blocked = make(map[string]int)
	}
	g.blocked[addr]++
}

func (g *dialGuard) escapes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var lines []string
	for _, addr := range slices.Sorted(maps.Keys(g.blocked)) {
		line := "blocked dial to " + addr
		if n := g.blocked[addr]; n > 1 {
			line += fmt.Sprintf(" (%d times)", n)
		}
		lines = append(lines, line)
	}
	return lines
}

// A name other than localhost counts as off the machine, as resolving it could
// reach the network.
func (g *dialGuard) allows(network, addr string) bool {
	if strings.HasPrefix(network, "unix") {
		return g.allowsSocket(addr)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (g *dialGuard) allowsSocket(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	path = resolve(path)
	inLive := func(dir string) bool { return within(dir, path) }
	return within(g.tempDir, path) && !slices.ContainsFunc(g.live, inLive)
}
