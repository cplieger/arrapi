package transport

import (
	"errors"
	"fmt"
	"slices"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/textsafe"
)

const maxOriginBytes = 255

// safeDoError is the only way a transport or body-read error leaves transport; the
// send check's refusal is arrapi's own error and needs none of this.
// net/http's *url.Error renders the request URL, which after a redirect is a Location
// a server chose and can carry the key; it is replaced by transport's own text, which
// leaves through leaving.
func (c *Client) safeDoError(path string, err error) error {
	cause := httpclient.LogSafeError(err)
	var safe error
	if r, ok := errors.AsType[*redirectRefusedError](cause); ok {
		refused := &arrapi.RedirectRefusedError{
			Path:     path,
			Origin:   c.Present(originOf(r.target), maxOriginBytes),
			Followed: r.followed,
			Reason:   arrapi.RedirectOtherOrigin,
		}
		// The cap first: httpclient judges the count before the target, so a refused hop past
		// the cap can also be an upgrade or another origin.
		switch {
		case r.tooMany:
			refused.Reason = arrapi.RedirectTooMany
		case r.upgrade:
			refused.Reason, refused.URL = arrapi.RedirectHTTPSUpgrade, refused.Origin+c.basePath
		}
		safe = refused
	} else {
		safe = fmt.Errorf("arrapi: request %s: %w", path, cause)
	}
	return c.leaving(safe)
}

// leaving is err as it leaves transport, rendering one line: a redacted copy of its
// text wrapping nothing when any error of its tree renders the key, else err behind
// oneLineError.
func (c *Client) leaving(err error) error {
	if c.treeRendersKey(err) {
		return errors.New(c.Present(err.Error(), maxMessageBytes))
	}
	return &oneLineError{err: err}
}

// oneLineError renders its error's text with every rune unsafe in a single-line sink
// a space: a cause httpclient leaves unclassified, a failure reading a response body
// for instance, can quote bytes the server sent. errors.Is and errors.As reach the
// error.
type oneLineError struct{ err error }

func (e *oneLineError) Error() string { return textsafe.SanitizeSingleLine(e.err.Error()) }
func (e *oneLineError) Unwrap() error { return e.err }

// treeRendersKey walks both Unwrap forms, as errors.Is and errors.As do, so a key
// below a branch whose parent renders it not is still found.
func (c *Client) treeRendersKey(err error) bool {
	if err == nil {
		return false
	}
	if c.containsKey(err.Error()) || c.containsKey(fmt.Sprintf("%+v", err)) {
		return true
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		return slices.ContainsFunc(multi.Unwrap(), c.treeRendersKey)
	}
	return c.treeRendersKey(errors.Unwrap(err))
}
