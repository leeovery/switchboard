package router

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
	"unsafe"
	"weak"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/claude/claudetest"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

func TestABodyIsLetGoOnceItsAnswerBegins(t *testing.T) {
	limited := func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Anthropic-Ratelimit-Unified-Status", "rejected")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	tests := []struct {
		name  string
		http2 bool
		// What the upstream answers before the attempt that's streamed.
		limits []http.HandlerFunc
	}{
		{name: "over HTTP/1.1"},
		{name: "over HTTP/2", http2: true},
		{name: "over HTTP/1.1, moved at a limit", limits: []http.HandlerFunc{limited}},
		{name: "over HTTP/2, moved at a limit", http2: true, limits: []http.HandlerFunc{limited}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pieces := claudetest.AnswerPieces("Hello")
			ending := make(chan struct{})
			streams := func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				_, _ = io.WriteString(w, pieces[0])
				_ = http.NewResponseController(w).Flush()
				<-ending
				_, _ = io.WriteString(w, strings.Join(pieces[1:], ""))
			}
			r := newBodyRouted(t, tt.http2, append(tt.limits, streams)...)
			end := closingOnce(t, ending)

			answer := r.ask(t, bodyOf(2<<20))
			begun := readPiece(t, answer, pieces[0])
			waitLetGo(t, "the body is let go, its answer still coming", r.body(t))
			end()

			if rest := read(t, answer.Body); begun+rest != strings.Join(pieces, "") {
				t.Errorf("the answer reads %q, want it whole, as the upstream gave it", begun+rest)
			}
		})
	}
}

func TestABodyIsLetGoBeforeTheRouterAnswersItself(t *testing.T) {
	tests := []struct {
		name   string
		choice Choice
		want   int
	}{
		{name: "the upstream can't be reached", choice: Choice{Account: "work"}, want: http.StatusBadGateway},
		{name: "only reserves have room", choice: Choice{Reserved: true}, want: http.StatusTooManyRequests},
		{name: "none in the pool can take it", choice: Choice{Closed: true}, want: http.StatusTooManyRequests},
		{name: "the account chosen has no token", choice: Choice{Account: "personal"}, want: http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodies := make(watchedBodies, 1)
			cfg := testConfig(at(start), &stubProber{}, testTokens.Read)
			cfg.Provider = watching{bodies: bodies}
			r := newTestRouterOf(t, cfg)
			r.proxy.chooser = alwaysChoosing{Chooser: r.proxy.chooser, choice: tt.choice}
			w := &beginning{ResponseRecorder: httptest.NewRecorder(), begins: func() {
				waitLetGo(t, "the body is let go as the router answers", <-bodies)
			}}

			r.Proxy().ServeHTTP(w, claudeCodeAsks(t.Context(), "/v1/messages", "one", strings.NewReader(bodyOf(2<<20))))

			if w.Code != tt.want {
				t.Errorf("answered %d %s, want %d", w.Code, w.Body, tt.want)
			}
		})
	}
}

func TestAnUpstreamThatAnswersBeforeItReadsTheBodyStillGetsItWhole(t *testing.T) {
	for _, tt := range []struct {
		name  string
		http2 bool
	}{{name: "over HTTP/1.1"}, {name: "over HTTP/2", http2: true}} {
		t.Run(tt.name, func(t *testing.T) {
			pieces := claudetest.AnswerPieces("Hello")
			reading, ending := make(chan struct{}), make(chan struct{})
			got := make(chan string, 1)
			r := newBodyRouted(t, tt.http2, func(w http.ResponseWriter, r *http.Request) {
				answer := http.NewResponseController(w)
				// An HTTP/1.1 server reads the body before it answers, unless told not
				// to, and an HTTP/2 one can't be told.
				if err := answer.EnableFullDuplex(); err != nil && r.ProtoMajor == 1 {
					t.Errorf("upstream: %v", err)
				}
				_, _ = io.WriteString(w, pieces[0])
				_ = answer.Flush()
				<-reading
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("upstream: read request body: %v", err)
				}
				got <- string(body)
				<-ending
			})
			readOn, end := closingOnce(t, reading), closingOnce(t, ending)
			// More than the connections buffer, so the rest can't have been sent when
			// the answer comes.
			asked := bodyOf(16 << 20)

			answer := r.ask(t, asked)
			readPiece(t, answer, pieces[0])
			held := r.body(t)
			for range 3 {
				runtime.GC()
			}
			if held.Value() == nil {
				t.Fatal("the body is gone as the upstream has yet to read it")
			}
			readOn()

			if body := <-got; body != asked {
				t.Errorf("the upstream read %d bytes, not the %d sent", len(body), len(asked))
			}
			waitLetGo(t, "the body is let go once it's all sent, its answer still coming", held)
			end()
			_ = read(t, answer.Body)
		})
	}
}

func TestABodyOfNoStatedLengthGoesUpWholeAndWithNoneStated(t *testing.T) {
	tests := []struct {
		name  string
		http2 bool
		body  string
	}{
		{name: "over HTTP/1.1", body: bodyOf(100 << 10)},
		{name: "over HTTP/2", http2: true, body: bodyOf(100 << 10)},
		{name: "empty, over HTTP/1.1"},
		{name: "empty, over HTTP/2", http2: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := make(chan string, 1)
			r := newBodyRouted(t, tt.http2, func(w http.ResponseWriter, r *http.Request) {
				if r.ContentLength != -1 {
					t.Errorf("the upstream was told of a body of %d bytes, want no length stated", r.ContentLength)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("upstream: read request body: %v", err)
				}
				got <- string(body)
			})

			// net/http states no length for a reader it doesn't know.
			_ = read(t, r.askReading(t, io.MultiReader(strings.NewReader(tt.body))).Body)

			if body := <-got; body != tt.body {
				t.Errorf("the upstream read %d bytes, not the %d sent", len(body), len(tt.body))
			}
		})
	}
}

func TestARequestThatGoesOutAgainSendsItsBodyWholeEachTime(t *testing.T) {
	tests := []struct {
		name string
		work []answer
		// The transport sends each attempt again itself, once it has read some.
		resends bool
		want    []string
	}{
		{name: "on the same account", work: []answer{throttled("1"), throttled("1"), served}, want: []string{"work", "work", "work"}},
		{name: "on another", work: []answer{limitHit}, want: []string{"work", "side"}},
		{name: "on the same account, then another", work: []answer{throttled("1"), limitHit}, want: []string{"work", "work", "side"}},
		{name: "on a new connection of the transport's", work: []answer{throttled("1"), served}, resends: true, want: []string{"work", "work"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTestRouter(t, at(start), &stubProber{})
				readWeeks(r, map[string]quota.Window{"work": soonWeek, "side": laterWeek})
				upstream := &readingUpstream{scriptedUpstream: &scriptedUpstream{answers: map[string][]answer{workToken: tt.work, sideToken: {served}}}, resends: tt.resends}
				r.proxy.transport = upstream
				asked := bodyOf(100 << 10)

				if rec := routeAsking(t.Context(), r, "one", asked); rec.Code != http.StatusOK {
					t.Fatalf("answered %d %s, want 200", rec.Code, rec.Body)
				}

				if got := upstream.sent(); !slices.Equal(got, tt.want) {
					t.Errorf("the request went out on %q, want %q", got, tt.want)
				}
				for i, got := range upstream.bodies {
					if got != asked {
						t.Errorf("attempt %d sent %d bytes, not the %d asked", i+1, len(got), len(asked))
					}
				}
			})
		})
	}
}

func TestABodyLetGoIsNeverSentEmpty(t *testing.T) {
	r := newTestRouter(t, at(start), &stubProber{})
	readWeeks(r, map[string]quota.Window{"work": soonWeek, "side": laterWeek})
	upstream := &readingUpstream{scriptedUpstream: scripted(served, served)}
	r.proxy.transport = upstream
	if rec := routeAsking(t.Context(), r, "one", opusAsked); rec.Code != http.StatusOK {
		t.Fatalf("answered %d %s, want 200", rec.Code, rec.Body)
	}

	if body, err := upstream.last.GetBody(); !errors.Is(err, errBodyLetGo) || body != nil {
		t.Errorf("GetBody() = %v, %v once the request can't go out again, want no body, and why", body, err)
	}
}

func TestAnUploadReadsAsTheBodyDoes(t *testing.T) {
	for _, body := range []string{"", opusAsked, bodyOf(100 << 10)} {
		t.Run(fmt.Sprintf("%d bytes", len(body)), func(t *testing.T) {
			held := newHeldBody([]byte(body))
			for range 2 {
				u, err := held.open()
				if err != nil {
					t.Fatalf("open() error = %v", err)
				}
				if err := iotest.TestReader(u, []byte(body)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestAnUploadClosedEarlyLetsGoAndDoesntReadAsEnded(t *testing.T) {
	body := []byte(opusAsked)
	u, held := &upload{rest: body}, weak.Make(&body[0])
	if _, err := io.ReadFull(u, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	if err := u.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	waitLetGo(t, "the closed upload lets go of the body", held)
	if n, err := u.Read(make([]byte, 5)); n != 0 || !errors.Is(err, http.ErrBodyReadAfterClose) {
		t.Errorf("Read() = %d, %v after Close, want nothing read, and that it's closed", n, err)
	}
}

func TestAnUploadCanBeClosedAsItsRead(t *testing.T) {
	body := bodyOf(8 << 20)
	u := &upload{rest: []byte(body)}
	begun := make(chan struct{})
	var got bytes.Buffer
	read := make(chan error, 1)
	go func() {
		piece := make([]byte, 512)
		n, err := u.Read(piece)
		close(begun)
		for ; err == nil; n, err = u.Read(piece) {
			got.Write(piece[:n])
		}
		read <- err
	}()
	<-begun
	if err := u.Close(); err != nil {
		t.Errorf("Close() error = %v", err)
	}
	if err := <-read; !errors.Is(err, http.ErrBodyReadAfterClose) && (!errors.Is(err, io.EOF) || got.Len() < len(body)) {
		t.Errorf("reading ended in %v at %d of %d bytes, want that it's closed", err, got.Len(), len(body))
	}
	if !strings.HasPrefix(body, got.String()) {
		t.Error("what was read before Close isn't the body's start")
	}
}

func TestABodyIsReadWholeWhateverLengthItsSaidToBe(t *testing.T) {
	const sent = "ten bytes."
	tests := []struct {
		name string
		said int64
		body io.Reader
		want string
		// The room the body takes, 0 for whatever it's read into.
		wantRoom int
		wantErr  error
	}{
		{name: "its length", said: 10, body: strings.NewReader(sent), want: sent, wantRoom: 10},
		{name: "none said", said: -1, body: strings.NewReader(sent), want: sent},
		{name: "none said, and none sent", said: -1, body: http.NoBody},
		{name: "empty", body: http.NoBody},
		{name: "at the limit", said: maxBody, body: io.LimitReader(zeros{}, maxBody), want: strings.Repeat("\x00", maxBody), wantRoom: maxBody},
		{name: "cut short", said: 100, body: io.MultiReader(strings.NewReader(sent), iotest.ErrReader(io.ErrUnexpectedEOF)), want: sent, wantRoom: 100, wantErr: io.ErrUnexpectedEOF},
		{name: "said to be past what memory holds", said: 1 << 60, body: strings.NewReader(sent), want: sent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/messages", tt.body)
			r.ContentLength = tt.said

			got, err := readBody(httptest.NewRecorder(), r)

			if string(got) != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("readBody() read %d bytes, %v; want the %d sent, %v", len(got), err, len(tt.want), tt.wantErr)
			}
			if tt.wantRoom > 0 && cap(got) != tt.wantRoom {
				t.Errorf("readBody() read %d bytes into %d, want room for %d and no more", len(got), cap(got), tt.wantRoom)
			}
		})
	}
}

func bodyOf(size int) string {
	var b strings.Builder
	b.WriteString(`{"model":"` + opus + `","stream":true,"messages":[{"role":"user","content":"`)
	for i := 0; b.Len() < size; i++ {
		_, _ = fmt.Fprintf(&b, "%d ", i)
	}
	b.WriteString(`"}]}`)
	return b.String()
}

type watchedBodies chan weak.Pointer[byte]

// Asks is given the very bytes the router holds.
type watching struct {
	claude.Provider
	bodies watchedBodies
}

func (w watching) Asks(body []byte) (string, bool, ledger.Shape) {
	w.bodies <- weak.Make(unsafe.SliceData(body))
	return w.Provider.Asks(body)
}

func waitLetGo(t *testing.T, what string, body weak.Pointer[byte]) {
	t.Helper()
	waitFor(t, what, func() bool {
		runtime.GC()
		return body.Value() == nil
	})
}

// A router and its upstream, each listening, for a request at a time.
type bodyRouted struct {
	url    string
	bodies watchedBodies
}

// The upstream answers each attempt with the next of answers.
func newBodyRouted(t *testing.T, http2 bool, answers ...http.HandlerFunc) *bodyRouted {
	t.Helper()
	var attempts atomic.Int32
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if over2 := r.ProtoMajor == 2; over2 != http2 {
			t.Errorf("the upstream was asked over %s, want HTTP/2: %v", r.Proto, http2)
		}
		answers[attempts.Add(1)-1](w, r)
	}))
	up.EnableHTTP2 = http2
	return newBodyRoutedTo(t, up)
}

// It starts up, over TLS if that's to speak HTTP/2.
func newBodyRoutedTo(t *testing.T, up *httptest.Server) *bodyRouted {
	t.Helper()
	transport := newTransport()
	if up.EnableHTTP2 {
		up.StartTLS()
		transport.TLSClientConfig = up.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	} else {
		up.Start()
	}
	t.Cleanup(up.Close)
	t.Cleanup(transport.CloseIdleConnections)

	routed := &bodyRouted{bodies: make(watchedBodies, 1)}
	cfg := testConfig(at(start), &stubProber{}, testTokens.Read)
	cfg.Upstream, cfg.Provider = up.URL, watching{bodies: routed.bodies}
	r := newTestRouterOf(t, cfg)
	r.proxy.transport = transport
	readWeeks(r, map[string]quota.Window{"work": soonWeek, "side": laterWeek})
	proxy := httptest.NewServer(r.Proxy())
	t.Cleanup(proxy.Close)
	routed.url = proxy.URL
	return routed
}

func (r *bodyRouted) ask(t *testing.T, body string) *http.Response {
	t.Helper()
	return r.askReading(t, strings.NewReader(body))
}

func (r *bodyRouted) askReading(t *testing.T, body io.Reader) *http.Response {
	t.Helper()
	req := claudeCodeAsks(t.Context(), r.url+"/v1/messages", "one", body)
	req.RequestURI = ""
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("answered %d, want 200", resp.StatusCode)
	}
	return resp
}

func (r *bodyRouted) body(t *testing.T) weak.Pointer[byte] {
	t.Helper()
	select {
	case body := <-r.bodies:
		return body
	case <-time.After(5 * time.Second):
		t.Fatal("the router never read the body")
		return weak.Pointer[byte]{}
	}
}

// It's closed even if the test fails first, or the upstream would never stop.
func closingOnce(t *testing.T, c chan struct{}) func() {
	once := sync.OnceFunc(func() { close(c) })
	t.Cleanup(once)
	return once
}

func readPiece(t *testing.T, resp *http.Response, want string) string {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(resp.Body, got); err != nil || string(got) != want {
		t.Fatalf("the answer begins %q, %v; want %q", got, err, want)
	}
	return string(got)
}

type alwaysChoosing struct {
	Chooser
	choice Choice
}

func (c alwaysChoosing) Choose(context.Context, Request) Choice {
	return c.choice
}

type beginning struct {
	*httptest.ResponseRecorder
	begins func()
}

func (b *beginning) WriteHeader(status int) {
	b.begins()
	b.ResponseRecorder.WriteHeader(status)
}

type readingUpstream struct {
	*scriptedUpstream
	resends bool
	bodies  []string
	last    *http.Request
}

func (u *readingUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	if u.resends {
		if _, err := io.ReadFull(r.Body, make([]byte, 1<<10)); err != nil {
			return nil, err
		}
		_ = r.Body.Close()
		again, err := r.GetBody()
		if err != nil {
			return nil, err
		}
		r = r.Clone(r.Context())
		r.Body = again
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	u.bodies, u.last = append(u.bodies, string(body)), r
	return u.scriptedUpstream.RoundTrip(r)
}
