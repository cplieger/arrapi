package transport

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/cplieger/go/httpclient/v2"
)

// redirectPolicy is a variable so tests can stub the built policy's answer.
var redirectPolicy = httpclient.RedirectPolicy

// redirectRefusedError is readRedirectPolicy's error: the policy's refusal
// plus what safeDoError needs to name the cap or the fix. It never leaves transport,
// because target is a Location a server chose and can carry the key, and it wraps
// nothing, so the policy's own refusal reaches no error arrapi returns.
type redirectRefusedError struct {
	cause    error
	target   *url.URL
	followed int  // the redirects followed before the refused one
	tooMany  bool // the policy's hop cap refused it
	upgrade  bool
}

func (e *redirectRefusedError) Error() string { return e.cause.Error() }

// callerRefusalError carries the caller's own error through the policy, which returns
// next's error as it is, so readRedirectPolicy hands it back unwrapped.
type callerRefusalError struct{ err error }

func (e *callerRefusalError) Error() string { return e.err.Error() }

// readRedirectPolicy is the CheckRedirect of every probe and read: the exact origin
// (RFC 6454) under httpclient's own hop cap, then the caller's own policy, if any,
// which can only refuse more. net/http forwards X-Api-Key on every followed redirect,
// and a caller hook can rewrite req.URL in place, so a hop the hook allows is judged
// again. The hook is handed the hop with net/http's Referer already deleted. A hook
// that clears the hop's or the original request's URL gets the other-origin refusal,
// with no origin to name.
func readRedirectPolicy(caller func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	opts := []httpclient.RedirectOption{httpclient.WithSameOrigin(true)}
	if caller != nil {
		opts = append(opts, httpclient.WithNext(func(req *http.Request, via []*http.Request) error {
			req.Header.Del("Referer")
			if err := caller(req, via); err != nil {
				return &callerRefusalError{err: err}
			}
			return nil
		}))
	}
	policy := redirectPolicy(opts...)
	return func(req *http.Request, via []*http.Request) error {
		hop := req.URL
		err := policy(req, via)
		target := req.URL
		if target == nil {
			// net/http renders req.URL when it wraps the refusal and no response names a request.
			req.URL = hop
		}
		if err == nil || errors.Is(err, http.ErrUseLastResponse) {
			return err
		}
		if c, ok := errors.AsType[*callerRefusalError](err); ok {
			return c.err
		}
		refused, typed := errors.AsType[*httpclient.RedirectRefusedError](err)
		from := via[0].URL
		return &redirectRefusedError{
			cause:    err,
			target:   target,
			followed: len(via) - 1,
			tooMany:  typed && refused.Reason == httpclient.RedirectTooMany,
			upgrade: from != nil && target != nil &&
				strings.EqualFold(from.Scheme, "http") && strings.EqualFold(target.Scheme, "https") &&
				asciiLower(from.Hostname()) == asciiLower(target.Hostname()),
		}
	}
}

// asciiLower folds only A-Z: strings.ToLower also folds other bytes and runes, which
// could make two different hosts compare equal.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
