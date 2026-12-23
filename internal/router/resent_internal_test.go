package router

import (
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

func TestABodyTheTransportResendsOverHTTP2GoesUpWhole(t *testing.T) {
	const refusedStream, noError, noStream = 7, 0, 0
	tests := []struct {
		name   string
		refuse func(c http2Conn, stream uint32)
	}{
		{name: "its stream refused", refuse: func(c http2Conn, stream uint32) { c.send(frameRSTStream, 0, stream, words(refusedStream)) }},
		{name: "its connection closing", refuse: func(c http2Conn, _ uint32) { c.send(frameGoAway, 0, 0, words(noStream, noError)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const answered = `{"type":"message"}`
			up := &refusingUpstream{refuse: tt.refuse, answer: answered}
			r := newBodyRoutedTo(t, up.server())
			asked := bodyOf(4 * firstWindow)

			if got := read(t, r.ask(t, asked).Body); got != answered {
				t.Errorf("answered %q, want %q, once", got, answered)
			}

			got := up.received()
			if len(got) != 2 {
				t.Fatalf("the request reached the upstream %d times, want twice: refused, then sent again", len(got))
			}
			if got[0] != asked[:firstWindow] {
				t.Errorf("before it was refused, the request sent %d bytes that aren't the body's first %d", len(got[0]), firstWindow)
			}
			if got[1] != asked {
				t.Errorf("sent again, the request sent %d bytes, not the %d asked", len(got[1]), len(asked))
			}
		})
	}
}

// What a sender may send on a stream before the receiver allows it more.
const firstWindow = 1<<16 - 1

// It refuses the first request part-way through its body, which Go's own server
// can't be made to do, and answers the next.
type refusingUpstream struct {
	refuse func(c http2Conn, stream uint32)
	answer string

	mu     sync.Mutex
	bodies [][]byte
}

func (u *refusingUpstream) server() *httptest.Server {
	s := httptest.NewUnstartedServer(nil)
	s.EnableHTTP2 = true
	s.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) { u.serve(http2Conn{conn}) },
	}
	return s
}

// It goes on reading once it has refused, as the client closes the connection.
func (u *refusingUpstream) serve(c http2Conn) {
	const preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"
	if _, err := io.ReadFull(c, make([]byte, len(preface))); err != nil {
		return
	}
	c.send(frameSettings, 0, 0, nil)
	// Only a stream's own window holds a body back.
	c.send(frameWindowUpdate, 0, 0, words(1<<30))
	for {
		f, err := c.next()
		if err != nil {
			return
		}
		switch f.kind {
		case frameSettings:
			if f.flags&flagAck == 0 {
				c.send(frameSettings, flagAck, 0, nil)
			}
		case frameHeaders:
			if u.begin() > 1 {
				c.send(frameWindowUpdate, 0, f.stream, words(1<<30))
			}
		case frameData:
			attempts, sent := u.take(f.payload)
			switch {
			case attempts == 1 && sent == firstWindow:
				u.refuse(c, f.stream)
			case f.flags&flagEndStream != 0:
				const status200 = 0x88
				c.send(frameHeaders, flagEndHeaders, f.stream, []byte{status200})
				c.send(frameData, flagEndStream, f.stream, []byte(u.answer))
			}
		}
	}
}

func (u *refusingUpstream) begin() (attempts int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.bodies = append(u.bodies, nil)
	return len(u.bodies)
}

func (u *refusingUpstream) take(piece []byte) (attempts, sent int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	last := &u.bodies[len(u.bodies)-1]
	*last = append(*last, piece...)
	return len(u.bodies), len(*last)
}

func (u *refusingUpstream) received() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	bodies := make([]string, len(u.bodies))
	for i, body := range u.bodies {
		bodies[i] = string(body)
	}
	return bodies
}

const (
	frameData         = 0x0
	frameHeaders      = 0x1
	frameRSTStream    = 0x3
	frameSettings     = 0x4
	frameGoAway       = 0x7
	frameWindowUpdate = 0x8

	flagEndStream  = 0x1
	flagAck        = 0x1
	flagEndHeaders = 0x4
)

type http2Conn struct{ net.Conn }

type http2Frame struct {
	kind, flags byte
	stream      uint32
	payload     []byte
}

func (c http2Conn) next() (http2Frame, error) {
	head := make([]byte, 9)
	if _, err := io.ReadFull(c, head); err != nil {
		return http2Frame{}, err
	}
	f := http2Frame{kind: head[3], flags: head[4], stream: binary.BigEndian.Uint32(head[5:])}
	f.payload = make([]byte, binary.BigEndian.Uint32(head)>>8)
	_, err := io.ReadFull(c, f.payload)
	return f, err
}

func (c http2Conn) send(kind, flags byte, stream uint32, payload []byte) {
	head := binary.BigEndian.AppendUint32(nil, uint32(len(payload))<<8|uint32(kind))
	head = binary.BigEndian.AppendUint32(append(head, flags), stream)
	_, _ = c.Write(slices.Concat(head, payload))
}

func words(ws ...uint32) []byte {
	var b []byte
	for _, w := range ws {
		b = binary.BigEndian.AppendUint32(b, w)
	}
	return b
}
