package transport_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

const cmdPath = "/api/v3/command"

// commandBody is the body these commands post.
var commandBody = map[string]any{"name": "RescanSeries", "seriesId": 41}

// dialFailure is what a testDialer's dials meet once a test installs it.
type dialFailure func(network string) (net.Conn, error)

// testDialer dials for real until a test installs a failure, after which every dial
// meets it. net/http's own transport dials through it, so httpclient's witness sees the
// attempt; it cannot see into a caller RoundTripper standing in for the server.
type testDialer struct{ fail atomic.Pointer[dialFailure] }

func (d *testDialer) set(f dialFailure) { d.fail.Store(&f) }

func (d *testDialer) client() *http.Client {
	return &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if f := d.fail.Load(); f != nil {
				return (*f)(network)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
}

// refused fails the dial as a closed port does, and cut hands back a connection that
// breaks while the request is still going out.
func refused(network string) (net.Conn, error) {
	return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
}

func cut(string) (net.Conn, error) { return &cutConn{wrote: make(chan struct{})}, nil }

// cutConn takes its first write and fails every one after it, as a peer closing the
// socket while the request is still going out does.
type cutConn struct {
	wrote chan struct{}
	once  sync.Once
}

// Read waits for the first write: an earlier end is a connection nothing went out on.
func (c *cutConn) Read([]byte) (int, error) {
	<-c.wrote
	return 0, io.EOF
}

func (c *cutConn) Write(p []byte) (int, error) {
	err := error(syscall.EPIPE)
	c.once.Do(func() {
		close(c.wrote)
		err = nil
	})
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (*cutConn) Close() error                     { return nil }
func (*cutConn) LocalAddr() net.Addr              { return cutAddr{} }
func (*cutConn) RemoteAddr() net.Addr             { return cutAddr{} }
func (*cutConn) SetDeadline(time.Time) error      { return nil }
func (*cutConn) SetReadDeadline(time.Time) error  { return nil }
func (*cutConn) SetWriteDeadline(time.Time) error { return nil }

type cutAddr struct{}

func (cutAddr) Network() string { return "tcp" }
func (cutAddr) String() string  { return "sonarr.test:8989" }

// hijackAndClose closes the connection without answering, as a server or proxy that
// drops the exchange after reading the request does.
func hijackAndClose(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// commands counts the commands f received.
func commands(f *fake) int {
	n := 0
	for _, r := range f.requests() {
		if strings.HasPrefix(r, "POST ") {
			n++
		}
	}
	return n
}

// TestCommandSentVerdict is the boundary of the two command verdicts, each case
// counting the commands the server received. A request that may have reached the
// server is never certainly-not-sent, however unlikely its delivery.
func TestCommandSentVerdict(t *testing.T) {
	tests := map[string]struct {
		send     func(*testing.T, *fake) transport.Result
		commands int
		notSent  bool
		unknown  bool
	}{
		"a refused dial": {
			notSent: true,
			send: func(t *testing.T, f *fake) transport.Result {
				d := &testDialer{}
				c := newClient(t, f.srv.URL, transport.Config{HTTPClient: d.client()})
				det := detect(t, c, f, v4)
				d.set(refused)
				return c.Post(t.Context(), det, cmdPath, commandBody)
			},
		},
		"a dial that the caller's client gives up": {
			notSent: true,
			send: func(t *testing.T, f *fake) transport.Result {
				d := &testDialer{}
				hc := d.client()
				hc.Timeout = time.Second
				c := newClient(t, f.srv.URL, transport.Config{HTTPClient: hc})
				det := detect(t, c, f, v4)
				ended := t.Context().Done()
				d.set(func(string) (net.Conn, error) { <-ended; return nil, net.ErrClosed })
				return c.Post(t.Context(), det, cmdPath, commandBody)
			},
		},
		"a context canceled before dispatch": {
			notSent: true,
			send: func(t *testing.T, f *fake) transport.Result {
				c := newClient(t, f.srv.URL, transport.Config{})
				det := detect(t, c, f, v4)
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				return c.Post(ctx, det, cmdPath, commandBody)
			},
		},
		"the send check refusing a stale detection": {
			notSent: true,
			send: func(t *testing.T, f *fake) transport.Result {
				c := newClient(t, f.srv.URL, transport.Config{})
				det := detect(t, c, f, v4)
				f.set(reply(200, v5, `[]`))
				var out []any
				if res := c.GetJSON(t.Context(), det, "/api/v3/series", transport.MaxListBytes, &out); res.Verdict != transport.VerdictChanged {
					t.Fatalf("the read that advances the epoch = %v, want VerdictChanged", res.Verdict)
				}
				return c.Post(t.Context(), det, cmdPath, commandBody)
			},
		},
		"a reply lost before any answer arrived": {
			unknown: true, commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				c := newClient(t, f.srv.URL, transport.Config{})
				det := detect(t, c, f, v4)
				f.set(hijackAndClose)
				return c.Post(t.Context(), det, cmdPath, commandBody)
			},
		},
		"a write cut short on a connection it got": {
			unknown: true,
			send: func(t *testing.T, f *fake) transport.Result {
				d := &testDialer{}
				c := newClient(t, f.srv.URL, transport.Config{HTTPClient: d.client()})
				det := detect(t, c, f, v4)
				d.set(cut)
				return c.Post(t.Context(), det, cmdPath, commandBody)
			},
		},
		"a header-less 502": {
			unknown: true, commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				return answeredCommand(t, f, reply(http.StatusBadGateway, "", "bad gateway"))
			},
		},
		"a header-less 504": {
			unknown: true, commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				return answeredCommand(t, f, reply(http.StatusGatewayTimeout, "", "gateway timeout"))
			},
		},
		"a header-less 500": {
			commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				return answeredCommand(t, f, reply(http.StatusInternalServerError, "", "boom"))
			},
		},
		"an attributed 502": {
			commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				return answeredCommand(t, f, reply(http.StatusBadGateway, v4, "bad gateway"))
			},
		},
		"a 2xx from another version": {
			unknown: true, commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				return answeredCommand(t, f, reply(http.StatusCreated, v5, `{"id":77}`))
			},
		},
		"a transport the witness cannot see into": {
			unknown: true,
			send: func(t *testing.T, f *fake) transport.Result {
				next := &http.Transport{DisableKeepAlives: true}
				t.Cleanup(next.CloseIdleConnections)
				ignores := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodPost {
						return next.RoundTrip(req)
					}
					_, _ = io.Copy(io.Discard, req.Body)
					_ = req.Body.Close()
					return nil, errors.New("took the request, then failed")
				})
				c := newClient(t, f.srv.URL, transport.Config{HTTPClient: &http.Client{Transport: ignores}})
				det := detect(t, c, f, v4)
				return c.Post(t.Context(), det, cmdPath, commandBody)
			},
		},
		"an attributed 400": {
			commands: 1,
			send: func(t *testing.T, f *fake) transport.Result {
				return answeredCommand(t, f, reply(http.StatusBadRequest, v4, `{"message":"no such series"}`))
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, nil)
			res := tc.send(t, f)
			if res.Err == nil {
				t.Fatalf("the command succeeded, want an error (verdict %v)", res.Verdict)
			}
			if got := errors.Is(res.Err, arrapi.ErrCommandNotSent); got != tc.notSent {
				t.Errorf("errors.Is(err, ErrCommandNotSent) = %v, want %v: %v", got, tc.notSent, res.Err)
			}
			if got := errors.Is(res.Err, arrapi.ErrCommandOutcomeUnknown); got != tc.unknown {
				t.Errorf("errors.Is(err, ErrCommandOutcomeUnknown) = %v, want %v: %v", got, tc.unknown, res.Err)
			}
			if n := commands(f); n != tc.commands {
				t.Errorf("the server received %d commands, want %d", n, tc.commands)
			}
		})
	}
}

// TestCommandSentVerdictOverHTTP2 is TestCommandSentVerdict's boundary on an HTTP/2
// connection, where the HTTP/2 transport, not Transport.getConn, fires GotConn: a
// command the server received is never certainly-not-sent.
func TestCommandSentVerdictOverHTTP2(t *testing.T) {
	tests := map[string]struct {
		answer  http.HandlerFunc
		unknown bool
	}{
		"a stream reset before any answer arrived": {
			unknown: true,
			answer:  func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		},
		"an attributed 400": {answer: reply(http.StatusBadRequest, v4, `{"message":"no such series"}`)},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, hc := newH2Fake(t)
			c := newClient(t, f.srv.URL, transport.Config{HTTPClient: hc})
			det := detect(t, c, f, v4)
			var proto atomic.Int32
			f.set(func(w http.ResponseWriter, r *http.Request) {
				proto.Store(int32(r.ProtoMajor))
				tc.answer(w, r)
			})
			res := c.Post(t.Context(), det, cmdPath, commandBody)
			if res.Err == nil {
				t.Fatalf("the command succeeded, want an error (verdict %v)", res.Verdict)
			}
			if p := proto.Load(); p != 2 {
				t.Fatalf("the command arrived over HTTP/%d, want HTTP/2", p)
			}
			if errors.Is(res.Err, arrapi.ErrCommandNotSent) {
				t.Errorf("errors.Is(err, ErrCommandNotSent) = true for a command the server received: %v", res.Err)
			}
			if got := errors.Is(res.Err, arrapi.ErrCommandOutcomeUnknown); got != tc.unknown {
				t.Errorf("errors.Is(err, ErrCommandOutcomeUnknown) = %v, want %v: %v", got, tc.unknown, res.Err)
			}
			if n := commands(f); n != 1 {
				t.Errorf("the server received %d commands, want 1", n)
			}
		})
	}
}

// answeredCommand posts one command to f answering with h, on a detection at v4.
func answeredCommand(t *testing.T, f *fake, h http.HandlerFunc) transport.Result {
	t.Helper()
	c := newClient(t, f.srv.URL, transport.Config{})
	det := detect(t, c, f, v4)
	f.set(h)
	return c.Post(t.Context(), det, cmdPath, commandBody)
}

func TestReadsCarryNoCommandSentinel(t *testing.T) {
	sends := map[string]func(*transport.Client, *transport.Detection) transport.Result{
		"a read": func(c *transport.Client, d *transport.Detection) transport.Result {
			var out []any
			return c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
		},
		"a by-id read": func(c *transport.Client, d *transport.Detection) transport.Result {
			var out any
			return c.GetByID(t.Context(), d, "/api/v3/series/7", &out)
		},
		"an interactive search": func(c *transport.Client, d *transport.Detection) transport.Result {
			var out []any
			return c.GetOnce(t.Context(), d, "/api/v3/release?seriesId=7", transport.MaxListBytes, &out)
		},
	}
	for name, send := range sends {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, nil)
			d := &testDialer{}
			c := newClient(t, f.srv.URL, transport.Config{HTTPClient: d.client(), MaxAttempts: 1})
			det := detect(t, c, f, v4)
			d.set(refused)
			res := send(c, det)
			if res.Err == nil {
				t.Fatalf("the read succeeded, want the refused dial (verdict %v)", res.Verdict)
			}
			if errors.Is(res.Err, arrapi.ErrCommandNotSent) || errors.Is(res.Err, arrapi.ErrCommandOutcomeUnknown) {
				t.Errorf("err = %v, want neither command sentinel", res.Err)
			}
		})
	}
}
