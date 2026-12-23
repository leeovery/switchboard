package router

import (
	"net/http"
	"sync"
	"time"
)

// A pool of connections upstream, not of accounts. It's safe for concurrent
// use.
type pool struct {
	mu        sync.Mutex
	transport *http.Transport
}

func newPool() *pool {
	return &pool{transport: newTransport()}
}

func (p *pool) RoundTrip(r *http.Request) (*http.Response, error) {
	return p.current().RoundTrip(r)
}

func (p *pool) current() *http.Transport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.transport
}

// After the Mac sleeps, the connections kept may be dead. Closing the idle ones
// isn't enough: HTTP/2 carries every request on one connection, and one with a
// request under way would take the next, and hang it until its pings failed. So
// new requests get a new transport, and those under way finish on the old one.
func (p *pool) renew() {
	p.mu.Lock()
	before := p.transport
	p.transport = newTransport()
	p.mu.Unlock()
	before.CloseIdleConnections()
}

func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP1(true)
	t.Protocols.SetHTTP2(true)
	// A pooled HTTP/2 connection can be dead after the Mac sleeps, and a
	// request on it would hang for minutes until TCP gave up. The ping finds
	// out first.
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second}
	// A long thinking request can take minutes to send its first byte.
	t.ResponseHeaderTimeout = 0
	// Otherwise the transport asks for gzip and decodes the answer itself. The
	// client's own Accept-Encoding, or none, goes upstream.
	t.DisableCompression = true
	return t
}
