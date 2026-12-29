package transport_test

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"syscall"
	"testing"

	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
)

const (
	proxyUser = "proxy-user"
	proxyPass = "proxy-pass-91c2"
)

// refusingProxy is a forward proxy with a login that answers every request with code.
func refusingProxy(t *testing.T, code int) *url.URL {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	u.User = url.UserPassword(proxyUser, proxyPass)
	return u
}

func proxiedClient(t *testing.T, key string, proxy *url.URL) *transport.Client {
	t.Helper()
	c, err := transport.New("https://sonarr.test", masked.NewSecret(key), transport.Config{Proxy: http.ProxyURL(proxy)})
	if err != nil {
		t.Fatalf("transport.New: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

// TestRefusedTunnelIsTyped: a proxy's refusal of the tunnel to an https base URL is
// httpclient's *ProxyConnectError, retried only for a 5xx a retry can change, and its text names neither
// the proxy, its login nor its answer. The key "proxy" is a word of that error's fixed
// text, which keeps neither the type nor the verdict from the caller.
func TestRefusedTunnelIsTyped(t *testing.T) {
	tests := []struct {
		reason httpclient.ProxyConnectReason
		code   int
		next   transport.Next
	}{
		{httpclient.ProxyAuthRequired, http.StatusProxyAuthRequired, transport.NextDone},
		{httpclient.ProxyRefused, http.StatusForbidden, transport.NextDone},
		{httpclient.ProxyUnavailable, http.StatusServiceUnavailable, transport.NextRetry},
		{httpclient.ProxyRefused, http.StatusNotImplemented, transport.NextDone},
	}
	for _, key := range []string{testKeyText, "proxy"} {
		for _, tc := range tests {
			t.Run(fmt.Sprintf("%s %d", key, tc.code), func(t *testing.T) {
				proxy := refusingProxy(t, tc.code)
				var out any
				res := proxiedClient(t, key, proxy).GetJSON(t.Context(), &transport.Detection{}, "/api/v3/series", transport.MaxListBytes, &out)
				if res.Err == nil {
					t.Fatal("a refused tunnel returned no error")
				}
				if pce, ok := httpclient.ProxyConnectErrorOf(res.Err); !ok || pce.ProxyConnectReason() != tc.reason {
					t.Errorf("ProxyConnectErrorOf(%q) = %v, %v, want reason %s", res.Err, pce, ok, tc.reason)
				}
				if res.Verdict != transport.VerdictTransport || res.Next != tc.next {
					t.Errorf("Verdict, Next = %v, %v, want %v, %v", res.Verdict, res.Next, transport.VerdictTransport, tc.next)
				}
				if got, want := httpclient.IsTransient(res.Err), tc.next == transport.NextRetry; got != want {
					t.Errorf("IsTransient = %v, want %v", got, want)
				}
				assertNoNeedle(t, "Error()", res.Err.Error(), key, proxy.Host, proxyUser, proxyPass, http.StatusText(tc.code))
			})
		}
	}
}

// TestProxyDialCauseRendersNoKey: a dial-side *ProxyConnectError's As reaches net/http's
// *net.OpError, which no Unwrap does, so a key that is a word of that error's text is
// kept from it, and the cause still decides the verdict.
func TestProxyDialCauseRendersNoKey(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closed := &url.URL{Scheme: "http", Host: ln.Addr().String()}
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	const key = "tcp"
	var out any
	res := proxiedClient(t, key, closed).GetJSON(t.Context(), &transport.Detection{}, "/api/v3/series", transport.MaxListBytes, &out)
	if res.Err == nil {
		t.Fatal("a proxy that refuses the connection returned no error")
	}
	assertChainClean(t, res.Err, key)
	if op, ok := errors.AsType[*net.OpError](res.Err); ok {
		assertNoNeedle(t, "the *net.OpError errors.As reaches", op.Error(), key)
	}
	if !errors.Is(res.Err, syscall.ECONNREFUSED) || !httpclient.IsTransient(res.Err) || res.Next != transport.NextRetry {
		t.Errorf("Err = %q, Next = %v, want ECONNREFUSED reachable, transient and retried", res.Err, res.Next)
	}
}

// hangUpProxy is a forward proxy that takes the CONNECT and closes the connection
// before it answers.
func hangUpProxy(t *testing.T) *url.URL {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	return &url.URL{Scheme: "http", Host: srv.Listener.Addr().String(), User: url.UserPassword(proxyUser, proxyPass)}
}

// socksProxy is a SOCKS5 proxy that asks for the login and answers each connection
// with reply: 0 refuses the login, any other value is the CONNECT reply code.
func socksProxy(t *testing.T, reply byte) *url.URL {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go socksAnswer(conn, reply)
		}
	}()
	return &url.URL{Scheme: "socks5", Host: ln.Addr().String(), User: url.UserPassword(proxyUser, proxyPass)}
}

// socksAnswer reads the RFC 1928 greeting and RFC 1929 login, then refuses the login
// or replies with reply to the CONNECT, which names a host name (address type 03).
func socksAnswer(conn net.Conn, reply byte) {
	defer func() { _ = conn.Close() }()
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(conn, b); err != nil {
			return nil
		}
		return b
	}
	write := func(b ...byte) { _, _ = conn.Write(b) }
	hello := read(2)
	if hello == nil || read(int(hello[1])) == nil {
		return
	}
	write(5, 2)
	login := read(2)
	if login == nil || read(int(login[1])) == nil {
		return
	}
	passLen := read(1)
	if passLen == nil || read(int(passLen[0])) == nil {
		return
	}
	if reply == 0 {
		write(1, 1)
		return
	}
	write(1, 0)
	req := read(5)
	if req == nil || read(int(req[4])+2) == nil {
		return
	}
	write(5, reply, 0, 1, 0, 0, 0, 0, 0, 0)
}

// TestProxyFailureBeforeTheTunnelIsTyped: a proxy that hangs up after the CONNECT and
// a SOCKS5 proxy's refusal are httpclient's *ProxyConnectError, retried only when the
// proxy failed on its side, and their text names neither the proxy nor its login.
func TestProxyFailureBeforeTheTunnelIsTyped(t *testing.T) {
	tests := []struct {
		name   string
		proxy  func(*testing.T) *url.URL
		reason httpclient.ProxyConnectReason
		next   transport.Next
	}{
		{"http hang-up", hangUpProxy, httpclient.ProxyDialFailed, transport.NextRetry},
		{"socks login refused", func(t *testing.T) *url.URL { return socksProxy(t, 0) }, httpclient.ProxyAuthRequired, transport.NextDone},
		{"socks connection refused", func(t *testing.T) *url.URL { return socksProxy(t, 5) }, httpclient.ProxyUnavailable, transport.NextRetry},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			proxy := tc.proxy(t)
			var out any
			res := proxiedClient(t, testKeyText, proxy).GetJSON(t.Context(), &transport.Detection{}, "/api/v3/series", transport.MaxListBytes, &out)
			if res.Err == nil {
				t.Fatal("a failed tunnel returned no error")
			}
			if pce, ok := httpclient.ProxyConnectErrorOf(res.Err); !ok || pce.ProxyConnectReason() != tc.reason {
				t.Errorf("ProxyConnectErrorOf(%q) = %v, %v, want reason %s", res.Err, pce, ok, tc.reason)
			}
			if res.Verdict != transport.VerdictTransport || res.Next != tc.next {
				t.Errorf("Verdict, Next = %v, %v, want %v, %v", res.Verdict, res.Next, transport.VerdictTransport, tc.next)
			}
			assertNoNeedle(t, "Error()", res.Err.Error(), testKeyText, proxy.Host, proxyUser, proxyPass)
		})
	}
}
