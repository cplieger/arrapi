package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"slices"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/noanswer"
	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/httpclient/v2"
)

const maxOriginBytes = 255

// safeDoError is how a Do or body-read error leaves transport; the send check's
// refusal is arrapi's own error and needs none of this. It reduces err with
// httpclient.LogSafeError first: net/http's *url.Error renders the request URL, which
// after a redirect is a Location a server chose and can carry the key, so transport's
// own text with the request path replaces it and leaves through leaving.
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
		safe = fmt.Errorf("arrapi: request %s: %w", path, unansweredError{cause})
	}
	return c.leaving(safe)
}

// unansweredError is a request that got no complete answer, in the words of
// httpclient.Describe.
type unansweredError struct{ error }

func (e unansweredError) Error() string { return httpclient.Describe(e.error) }
func (e unansweredError) Unwrap() error { return e.error }

// leaving is err as it leaves transport, rendering one line. When any error of its
// tree renders the key, its text is a redacted copy of err's and it wraps only what
// keyFree keeps.
func (c *Client) leaving(err error) error {
	if c.treeRendersKey(err) {
		return &redactedError{text: c.Present(err.Error(), maxMessageBytes), kept: c.keyFree(err, nil)}
	}
	return &oneLineError{err: err}
}

type redactedError struct {
	text string
	kept []error
}

func (e *redactedError) Error() string   { return e.text }
func (e *redactedError) Unwrap() []error { return e.kept }

func (*redactedError) Is(target error) bool { return target == noanswer.Err }

// keyFree appends to kept each largest subtree of err that renders no key, a copy of a
// *arrapi.RedirectRefusedError with Path, Origin and URL redacted, a
// *httpclient.ProxyConnectError whose dial cause renders no key, and each leaf that
// renders the key behind keyedLeafError, which forwards the leaf's errors.Is, so a key
// that is a word of fixed wording ("refused", "transport", "proxy") keeps those
// matches; a key-rendering wrapper's own Is method is not kept.
func (c *Client) keyFree(err error, kept []error) []error {
	if err == nil {
		return kept
	}
	if !c.treeRendersKey(err) {
		return append(kept, err)
	}
	if pce, ok := err.(*httpclient.ProxyConnectError); ok {
		// Its own text is httpclient's fixed wording, which renders a key only as a word of
		// that wording, so only a dial cause rendering the key costs the caller the type.
		if cause := proxyDialCause(pce); c.treeRendersKey(cause) {
			return c.keyFree(cause, kept)
		}
		return append(kept, pce)
	}
	if r, ok := err.(*arrapi.RedirectRefusedError); ok {
		redacted := *r
		redacted.Path = c.Present(r.Path, maxMessageBytes)
		redacted.Origin = c.Present(r.Origin, maxOriginBytes)
		redacted.URL = c.Present(r.URL, maxMessageBytes)
		return append(kept, &redacted)
	}
	switch u := err.(type) {
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			kept = c.keyFree(e, kept)
		}
		return kept
	case interface{ Unwrap() error }:
		return c.keyFree(u.Unwrap(), kept)
	}
	return append(kept, &keyedLeafError{
		text: c.Present(err.Error(), maxMessageBytes), err: err, rendersKey: c.treeRendersKey,
		// The leaf breaks the identity walk httpclient tells a caller's deadline by, so As
		// reaching the deadline value would make it a transient timeout.
		as: !errors.Is(err, context.DeadlineExceeded),
	})
}

// keyedLeafError stands for an error whose text renders the key. Is answers as err
// does, and As reaches only a value that renders no key.
type keyedLeafError struct {
	err        error
	rendersKey func(error) bool
	text       string
	as         bool
}

func (e *keyedLeafError) Error() string { return e.text }

func (e *keyedLeafError) Is(target error) bool { return errors.Is(e.err, target) }

func (e *keyedLeafError) As(target any) bool {
	if !e.as || !errors.As(e.err, target) {
		return false
	}
	found := reflect.ValueOf(target).Elem()
	if v, ok := reflect.TypeAssert[error](found); ok && !e.rendersKey(v) {
		return true
	}
	found.SetZero()
	return false
}

// oneLineError renders its error's text with every rune unsafe in a single-line sink
// a space, capped at maxMessageBytes as the key-bearing branch of leaving is: a request
// path a caller's argument shaped can hold such runes. errors.Is and errors.As reach
// the error.
type oneLineError struct{ err error }

func (e *oneLineError) Error() string {
	text, _ := textsafe.SanitizeSingleLineCapped(e.err.Error(), maxMessageBytes, cutMarker)
	return text
}
func (e *oneLineError) Unwrap() error { return e.err }

func (*oneLineError) Is(target error) bool { return target == noanswer.Err }

// treeRendersKey checks Error and %+v of err and of every error below it, through both
// Unwrap forms as errors.Is walks them, and of the copies errors.As reaches from each,
// so a key below a parent that renders none is still found. It goes into each error once.
func (c *Client) treeRendersKey(err error) bool {
	if err == nil {
		return false
	}
	if c.ContainsKey(err.Error()) || c.ContainsKey(fmt.Sprintf("%+v", err)) || c.copyRendersKey(err) {
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(u.Unwrap(), c.treeRendersKey)
	case interface{ Unwrap() error }:
		return c.treeRendersKey(u.Unwrap())
	}
	// Only a *httpclient.ProxyConnectError hands out a copy without unwrapping to its cause.
	return c.treeRendersKey(proxyDialCause(err))
}

// copyRendersKey reports whether a copy httpclient's reduction leaves behind err for
// errors.As, which no Unwrap reaches, renders the key: the *net.OpError a dial-side
// *httpclient.ProxyConnectError holds, and the *net.OpError, *net.DNSError and
// *os.SyscallError a reduced cause stands for, whose Op, Net, lookup and Syscall words
// stay in their text.
func (c *Client) copyRendersKey(err error) bool {
	if op, ok := errors.AsType[*net.OpError](err); ok && c.ContainsKey(op.Error()) {
		return true
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok && c.ContainsKey(dns.Error()) {
		return true
	}
	sys, ok := errors.AsType[*os.SyscallError](err)
	return ok && c.ContainsKey(sys.Error())
}

// proxyDialCause is the *net.OpError behind a dial-side or SOCKS5
// *httpclient.ProxyConnectError, which its As reaches and no Unwrap does; nil for a
// refused CONNECT answer.
func proxyDialCause(err error) error {
	if pce, ok := err.(*httpclient.ProxyConnectError); ok {
		if op, ok := errors.AsType[*net.OpError](pce); ok {
			return op
		}
	}
	return nil
}
