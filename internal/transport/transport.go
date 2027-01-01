// Package transport is arrapi's HTTP core. Each of Probe, GetJSON, GetByID and Post
// sends exactly one attempt and returns one Result: Decide judges how the attempt
// ended against the Identity it was sent on, and the caller's attempt loop decides
// what happens next. Every request and response passes one observer, which keeps the
// client's State current and refuses a send once an answer has contradicted the
// detection it was drawn on.
package transport

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/httpclient/v2"
)

const (
	headerAPIKey = "X-Api-Key" //nolint:gosec // G101: an HTTP header name, not a credential
	userAgent    = "arrapi (+https://github.com/escarcelle/arrapi)"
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
	ownTimeout   time.Duration // of the caller's HTTPClient: net/http tells its own timeout from the caller's deadline reliably only right over an *http.Transport
}

// New reads baseURL with httpclient.ParseBaseURL, http allowed, and checks key (not empty or whitespace; only letters,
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
		base:     u.String(),
		basePath: u.EscapedPath(),
		cfg:      cfg.resolved(),
	}
	if c.ContainsKey(u.Path) || c.ContainsKey(u.RawPath) || c.ContainsKey(c.basePath) {
		c.basePath = textsafe.SanitizeSingleLine("/"+key.Reveal(), key.Reveal())
	}
	c.origin = c.Present(originOf(u), maxOriginBytes)
	c.state.Store(&State{})

	base := c.cfg.HTTPClient
	if base == nil {
		// No http.Client.Timeout: each attempt's context bounds it. No environment proxy:
		// it would see the API key of every request to an http base URL.
		pooled, err := httpclient.CredentialTransport(httpclient.CredentialConfig{Proxy: c.cfg.Proxy, MaxIdlePerHost: 5})
		if err != nil {
			return nil, err
		}
		base = &http.Client{Transport: pooled}
	}
	next := base.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	observed := func(next http.RoundTripper) *observer {
		if c.cfg.HTTPClient == nil {
			next = httpclient.StallTimeout(next, bodyStallTimeout)
		}
		return &observer{next: httpclient.WitnessSend(next), c: c}
	}
	obs := observed(next)
	data, cmd := *base, *base
	c.ownTimeout, data.Timeout, cmd.Timeout = base.Timeout, 0, 0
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
