// copy-of: radarr/options.go

package sonarr

import (
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/httpclient/v2"
)

// Option configures a Client. A nil Option is ignored.
type Option func(*options)

type options struct{ cfg transport.Config }

// WithHTTPClient sends every request, detection probes included, through copies of c whose
// Transport wraps c's, so arrapi sees every answer; nil is ignored. The caller owns c's
// transport. A read follows a redirect only where the default client would (the exact
// origin, httpclient's default hop cap) and c.CheckRedirect, when set, allows; a command
// follows none. c's Transport must not follow redirects itself (the http.RoundTripper
// contract): one that does hides a redirect from arrapi and can turn a command into a GET
// that reads as success. The context deadline, WithTimeout and
// c's Timeout bound each attempt. Behind a Transport that is no *http.Transport, a command
// is [arrapi.ErrCommandNotSent] only if that one sends through [httpclient.WitnessSend]. A
// non-nil WithProxy beside it is refused at construction: set the proxy on c's transport.
func WithHTTPClient(c *http.Client) Option {
	return func(o *options) {
		if c != nil {
			o.cfg.HTTPClient = c
		}
	}
}

// WithProxy sends the default client's requests through the proxy fn names for each
// one, as http.Transport.Proxy does: a nil URL dials direct. Without it, or with a nil
// fn, the client dials every server direct and reads no proxy from the environment.
// A non-nil fn beside WithHTTPClient, whose transport the caller owns, is refused at
// construction with an error naming both options. The proxy
// sees the X-Api-Key header of every request to an http base URL, and of one to an
// https base URL only the host and port its CONNECT names. httpclient.ProxyFunc builds
// fn from an app's proxy settings.
func WithProxy(fn func(*http.Request) (*url.URL, error)) Option {
	return func(o *options) { o.cfg.Proxy = fn }
}

// WithMaxAttempts bounds the attempts one read sends, wherever they go, and the attempts
// each detection probe sends; n < 1 means the default 3. A command is sent once.
func WithMaxAttempts(n int) Option { return func(o *options) { o.cfg.MaxAttempts = n } }

// WithBaseDelay sets the retry backoff base; d <= 0 means the default 1s.
func WithBaseDelay(d time.Duration) Option { return func(o *options) { o.cfg.BaseDelay = d } }

// WithTimeout bounds each attempt whose context has no deadline; d <= 0 means the
// default 120s.
func WithTimeout(d time.Duration) Option { return func(o *options) { o.cfg.Timeout = d } }

// WithLogger sets the logger of the retry and detection records and of a search
// answer the client could not read; nil is ignored, and the default is slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		if l != nil {
			o.cfg.Logger = l
		}
	}
}

// WithLoggedErrorText sets whether a record's error attribute is the error itself
// instead of the word of its arrapi.ErrorKind. The error's fields can hold text the
// server sent, with the key redacted. The default is false.
func WithLoggedErrorText(on bool) Option { return func(o *options) { o.cfg.LogErrText = on } }

// WithObserver reports each arrapi call to o as httpclient.Do reports its own: one
// httpclient.Attempt per attempt, then one httpclient.Outcome. One call is one read,
// command, interactive search or detection probe, and Attempt.Number counts within
// it, so a call arrapi retried twice reports three attempts of one call. arrapi runs
// its own retry loop, so an observer on the transport of a client passed to
// WithHTTPClient sees each HTTP try as a call of its own; this option neither
// replaces nor silences that one. o's funcs run on the calling goroutine; a nil func
// and the zero Observer report nothing. No error in a record prints the key, and a
// failed request's error does not print the request's URL.
func WithObserver(o httpclient.Observer) Option {
	return func(opt *options) { opt.cfg.Observer = o }
}
