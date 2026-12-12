package transport_test

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"syscall"
	"testing"

	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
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
// httpclient's *ProxyConnectError, retried only for a 5xx, and its text names neither
// the proxy, its login nor its answer. The key "proxy" is a word of that error's fixed
// text, which keeps neither the type nor the verdict from the caller.
func TestRefusedTunnelIsTyped(t *testing.T) {
	tests := []struct {
		reason string
		code   int
		next   transport.Next
	}{
		{"proxy_auth_required", http.StatusProxyAuthRequired, transport.NextDone},
		{"proxy_refused", http.StatusForbidden, transport.NextDone},
		{"proxy_unavailable", http.StatusServiceUnavailable, transport.NextRetry},
	}
	for _, key := range []string{testKeyText, "proxy"} {
		for _, tc := range tests {
			t.Run(fmt.Sprintf("%s/%d", key, tc.code), func(t *testing.T) {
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
