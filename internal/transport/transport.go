// Package transport is arrapi's HTTP core. Each of Probe, GetJSON, GetByID and Post
// sends exactly one attempt and returns one Result: Decide judges how the attempt
// ended against the Identity it was sent on, and the caller's attempt loop decides
// what happens next. Every request and response passes one observer, which keeps the
// client's State current and refuses a send once an answer has contradicted the
// detection it was drawn on.
package transport

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
)

const (
	headerAPIKey = "X-Api-Key" //nolint:gosec // G101: an HTTP header name, not a credential
	userAgent    = "arrapi (+https://github.com/cplieger/arrapi)"
)

// Client sends arrapi's requests to one server. It is safe for concurrent use; its
// only shared mutable state is the State pointer, changed by compare-and-swap.
type Client struct {
	state atomic.Pointer[State]
	data  *http.Client // probes and reads: the exact-origin policy, then the caller's CheckRedirect
	cmd   *http.Client // commands: no redirect is ever followed
	// search is data for a CallSearch, over freshConns.
	search *http.Client
	// afterCompare, set only by internal tests while no call runs, runs after each
	// version comparison in observeVersion and each matching epoch check in
	// MarkUnknown, before any store or anchor.
	afterCompare func()
	key          masked.Secret
	base         string // the configured base URL without a trailing slash
	basePath     string // its escaped path without a trailing slash; one mask when the path holds the key
	origin       string // scheme://host[:port] of base, presented
	cfg          Config
}

// New validates baseURL (absolute http or https, a host, no query or fragment, no user
// name or password; a path is allowed) and key (not empty or whitespace; only letters,
// digits, '.', '_' and '-'), and sends nothing. It refuses a Proxy beside an HTTPClient
// before either. A validation error is one fixed sentence that renders neither the URL
// nor the key.
func New(baseURL string, key masked.Secret, cfg Config) (*Client, error) {
	if cfg.Proxy != nil && cfg.HTTPClient != nil {
		return nil, errProxyWithHTTPClient
	}
	u, err := validate(baseURL, key)
	if err != nil {
		return nil, err
	}
	c := &Client{
		key:      key,
		base:     strings.TrimRight(baseURL, "/"),
		basePath: strings.TrimRight(u.EscapedPath(), "/"),
		cfg:      cfg.resolved(),
	}
	if c.containsKey(u.Path) || c.containsKey(u.RawPath) || c.containsKey(c.basePath) {
		c.basePath = c.purge("/" + redactedMask)
	}
	c.origin = c.Present(originOf(u), maxOriginBytes)
	c.state.Store(&State{})

	base := c.cfg.HTTPClient
	if base == nil {
		base = &http.Client{Transport: pooledTransport(c.cfg.Proxy)}
	}
	next := base.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	observed := func(next http.RoundTripper) *observer {
		if c.cfg.HTTPClient == nil {
			next = httpclient.StallTimeout(next, bodyStallTimeout)
		}
		return &observer{next: next, c: c}
	}
	obs := observed(next)
	data, cmd := *base, *base
	data.Transport, cmd.Transport = obs, obs
	data.CheckRedirect = readRedirectPolicy(base.CheckRedirect)
	search := data
	search.Transport = observed(freshConns(next))
	// Commands follow no redirect: net/http rewrites a POST answered 301, 302 or 303
	// into a GET (net/http/client.go redirectBehavior), whose 2xx would read as the
	// command's success.
	cmd.CheckRedirect = httpclient.RefuseAllRedirects
	c.data, c.cmd, c.search = &data, &cmd, &search
	return c, nil
}

// bodyStallTimeout gives up an answer whose body stops coming in the middle: the longest
// one read of it may wait. net/http unpacks gzip 32 KB at a time, so it accepts about
// 1 KB a second. A variable so a test can shorten it.
var bodyStallTimeout = 30 * time.Second

// pooledTransport is sized for a single server. The client it serves sets no
// http.Client.Timeout: each attempt is bounded by its own context. It sends through
// proxy, or direct when proxy is nil, and never through the environment's proxy: a
// proxy sees the API key of every request to an http base URL. A proxy's refusal of a
// tunnel is an *httpclient.ProxyConnectError.
func pooledTransport(proxy func(*http.Request) (*url.URL, error)) *http.Transport {
	// Never a clone of http.DefaultTransport: a program that wraps or retunes the global
	// neither fails New nor changes arrapi's TLS settings.
	t := httpclient.Transport(httpclient.WithProxy(proxy))
	t.MaxIdleConns, t.MaxIdleConnsPerHost = 20, 5
	t.IdleConnTimeout, t.TLSHandshakeTimeout = 90*time.Second, 10*time.Second
	return t
}

// freshConns is next with a connection of its own for every request. net/http sends a
// GET again when a kept HTTP/1.1 connection breaks before the answer, never when a new
// one does (net/http/transport.go shouldRetryRequest); over HTTP/2 it repeats only what
// the server refused to process. A RoundTripper that is not an *http.Transport has no
// such setting and is returned as it is.
func freshConns(next http.RoundTripper) http.RoundTripper {
	t, ok := next.(*http.Transport)
	if !ok {
		return next
	}
	fresh := t.Clone()
	fresh.DisableKeepAlives = true
	return fresh
}

// BaseURL returns the configured base URL without a trailing slash.
func (c *Client) BaseURL() string { return c.base }

// Config returns the configuration with its defaults and clamps applied.
func (c *Client) Config() Config { return c.cfg }

// Close releases idle connections of the transport arrapi sends through, the
// caller's included; it is idempotent.
func (c *Client) Close() { c.data.CloseIdleConnections() }
