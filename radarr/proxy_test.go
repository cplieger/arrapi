package radarr

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
)

// forwardProxy is an HTTP forward proxy that answers every request with h itself,
// recording each request's target host and X-Api-Key.
type forwardProxy struct {
	srv   *httptest.Server
	hosts []string
	keys  []string
	mu    sync.Mutex
}

func newForwardProxy(t *testing.T, h http.Handler) *forwardProxy {
	t.Helper()
	p := &forwardProxy{}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.hosts = append(p.hosts, r.URL.Host)
		p.keys = append(p.keys, r.Header.Get("X-Api-Key"))
		p.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *forwardProxy) url(t *testing.T) *url.URL {
	t.Helper()
	u, err := url.Parse(p.srv.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	return u
}

func (p *forwardProxy) seen() (hosts, keys []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.hosts...), append([]string(nil), p.keys...)
}

func proxiedClient(t *testing.T, opts ...Option) *Client {
	t.Helper()
	base := []Option{WithBaseDelay(time.Millisecond), WithLogger(slog.New(slog.DiscardHandler))}
	c, err := New(fakeBase, testKey, append(base, opts...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestWithProxySendsEveryRequestThroughIt(t *testing.T) {
	f := newFake().radarr(vRadarr)
	p := newForwardProxy(t, f)
	c := proxiedClient(t, WithProxy(http.ProxyURL(p.url(t))))
	if _, err := c.Movies(t.Context()); err != nil {
		t.Fatalf("Movies: %v", err)
	}
	wantRequests(t, f, join(detectRadarr, []string{movies})...)
	hosts, keys := p.seen()
	if len(hosts) != len(f.requests()) {
		t.Errorf("proxy saw %d requests, want the %d the server answered", len(hosts), len(f.requests()))
	}
	for i, h := range hosts {
		if h != "radarr.test" || keys[i] != testKeyText {
			t.Errorf("proxied request %d went to %q with key %q, want radarr.test with the client's key", i, h, keys[i])
		}
	}

	t.Run("Check", func(t *testing.T) {
		before, _ := p.seen()
		if _, err := Check(t.Context(), fakeBase, testKey, WithProxy(http.ProxyURL(p.url(t)))); err != nil {
			t.Fatalf("Check: %v", err)
		}
		if after, _ := p.seen(); len(after) == len(before) {
			t.Error("Check sent nothing through the proxy")
		}
	})
}

func TestWithProxyRedactsTheKeyAProxiedAnswerEchoes(t *testing.T) {
	f := newFake().radarr(vRadarr)
	f.on(movies, ans(502, vRadarr, `{"message":"refused key `+testKeyText+`"}`))
	p := newForwardProxy(t, f)
	c := proxiedClient(t, WithProxy(http.ProxyURL(p.url(t))), WithMaxAttempts(1))
	_, err := c.Movies(t.Context())
	se := wantStatus(t, err, 502)
	for name, text := range map[string]string{"Error()": err.Error(), "Message": se.Message, "Body": se.Body} {
		if strings.Contains(text, testKeyText) {
			t.Errorf("%s = %q holds the key", name, text)
		}
	}
	if !strings.Contains(se.Body, "[redacted]") {
		t.Errorf("Body = %q, want the echoed key masked", se.Body)
	}
}

// net/http reads the proxy environment once per process, so the check runs in a
// fresh test process that no earlier request has cached it in. fakeBase does not
// resolve: a client that dials direct fails, and one that took the proxy reaches it.
func TestNoProxyWithoutWithProxyDespiteEnvironment(t *testing.T) {
	const child = "ARRAPI_PROXY_ENV_CHILD"
	if os.Getenv(child) != "1" {
		name := "TestNoProxyWithoutWithProxyDespiteEnvironment"
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+name+"$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: "+name) {
			t.Fatalf("fresh test process: %v\n%s", err, out)
		}
		return
	}
	p := newForwardProxy(t, newFake().radarr(vRadarr))
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		t.Setenv(k, p.srv.URL)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	for name, opts := range map[string][]Option{"no option": nil, "nil proxy": {WithProxy(nil)}} {
		t.Run(name, func(t *testing.T) {
			c := proxiedClient(t, append(opts, WithMaxAttempts(1), WithTimeout(5*time.Second))...)
			if _, err := c.Movies(t.Context()); err == nil {
				t.Fatal("Movies succeeded against a host that does not resolve")
			}
			if hosts, _ := p.seen(); len(hosts) != 0 {
				t.Errorf("the environment's proxy received %v, want nothing", hosts)
			}
		})
	}
}

func TestWithProxyBesideWithHTTPClient(t *testing.T) {
	own := WithHTTPClient(&http.Client{Transport: newFake().radarr(vRadarr)})
	proxy := WithProxy(http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy.test:3128"}))
	refused := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("err = nil, want the refusal of WithProxy beside WithHTTPClient")
		}
		if _, ok := errors.AsType[*arrapi.CheckError](err); ok {
			t.Errorf("err = %v, a *arrapi.CheckError; want New's refusal itself", err)
		}
		for _, name := range []string{"WithProxy", "WithHTTPClient"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("err = %q, want it to name %s", err, name)
			}
		}
		if strings.Contains(err.Error(), "proxy.test") || strings.Contains(err.Error(), testKeyText) {
			t.Errorf("err = %q renders a value", err)
		}
	}
	t.Run("New refuses", func(t *testing.T) {
		c, err := New(fakeBase, testKey, own, proxy)
		if c != nil {
			t.Error("New returned a client beside its error")
		}
		refused(t, err)
	})
	t.Run("Check refuses", func(t *testing.T) {
		_, err := Check(t.Context(), fakeBase, testKey, proxy, own)
		refused(t, err)
	})
	t.Run("a nil proxy is accepted", func(t *testing.T) {
		c, err := New(fakeBase, testKey, own, WithProxy(nil))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		c.Close()
	})
}

// TestWithProxyTypesARefusedTunnel: a proxy that refuses the tunnel to an https base
// URL fails the call with httpclient's *ProxyConnectError, which names neither the
// proxy, its login nor its answer, and only a 5xx refusal is sent again.
func TestWithProxyTypesARefusedTunnel(t *testing.T) {
	tests := []struct {
		reason    httpclient.ProxyConnectReason
		code      int
		transient bool
	}{
		{httpclient.ProxyAuthRequired, http.StatusProxyAuthRequired, false},
		{httpclient.ProxyRefused, http.StatusForbidden, false},
		{httpclient.ProxyUnavailable, http.StatusServiceUnavailable, true},
	}
	for _, tc := range tests {
		t.Run(strconv.Itoa(tc.code), func(t *testing.T) {
			var connects atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodConnect {
					connects.Add(1)
				}
				w.WriteHeader(tc.code)
			}))
			t.Cleanup(srv.Close)
			proxy, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatalf("parse proxy URL: %v", err)
			}
			proxy.User = url.UserPassword("proxy-user", "proxy-pass-91c2")
			c, err := New("https://radarr.test", testKey, WithProxy(http.ProxyURL(proxy)), WithMaxAttempts(3),
				WithBaseDelay(time.Millisecond), WithLogger(slog.New(slog.DiscardHandler)))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			t.Cleanup(c.Close)
			_, err = c.Movies(t.Context())
			if err == nil {
				t.Fatal("Movies succeeded through a proxy that refuses every tunnel")
			}
			if pce, ok := httpclient.ProxyConnectErrorOf(err); !ok || pce.ProxyConnectReason() != tc.reason {
				t.Errorf("ProxyConnectErrorOf(%q) = %v, %v, want reason %s", err, pce, ok, tc.reason)
			}
			for _, s := range []string{proxy.Host, "proxy-user", "proxy-pass-91c2", http.StatusText(tc.code)} {
				if strings.Contains(err.Error(), s) {
					t.Errorf("Error() = %q holds %q", err, s)
				}
			}
			if got := httpclient.IsTransient(err); got != tc.transient {
				t.Errorf("IsTransient = %v, want %v", got, tc.transient)
			}
			if n := connects.Load(); (n > 1) != tc.transient || n == 0 {
				t.Errorf("the proxy saw %d CONNECTs, want one, or several for a transient refusal", n)
			}
		})
	}
}
