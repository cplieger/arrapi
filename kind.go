package arrapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/cplieger/arrapi/v4/internal/noanswer"
	"github.com/cplieger/go/httpclient/v2"
)

// ErrorKind is the class of a failed call: what the caller can do about it.
type ErrorKind int

// The kinds KindOf reports.
const (
	KindUnknown        ErrorKind = iota // nil, or an error no other kind names, such as an argument arrapi refused
	KindOutcomeUnknown                  // ErrCommandOutcomeUnknown: the command may have run
	KindNotSent                         // ErrCommandNotSent: the command certainly did not run
	KindCanceled                        // the caller canceled the call
	KindChanged                         // the server behind the URL changed, or its version is no longer confirmed; a later call checks it again, and a sonarr.Pinned needs a new Pin
	KindNotAPI                          // no Sonarr or Radarr answers at this address
	KindUnsupported                     // the server answers, but this client cannot read it; the UnsupportedAPIError's Reason says what to repair
	KindRedirect                        // the server redirects to another address, or too often
	KindRefused                         // a grab the server refused, or a status no kind below names, a 404 without the server's version among them
	KindUnauthorized                    // 401, which a sign-in proxy can answer too, as each status below
	KindForbidden                       // 403
	KindNotFound                        // 404 with the server's version; it never says that an item is gone, which SeriesByID and MovieByID say with false
	KindRateLimited                     // 429; the StatusError's RetryAfterHint says how long
	KindTransient                       // another status that a later call can get past, such as 503
	KindBadAnswer                       // the answer does not decode or is over its cap
	KindNoAnswer                        // the server gave no whole answer: a connection that failed or broke off, a proxy that refused, a deadline
)

// KindOf is err's kind, the first in the order of the constants that fits it,
// KindUnknown last. The error's own type holds the details.
func KindOf(err error) ErrorKind {
	switch {
	case errors.Is(err, ErrCommandOutcomeUnknown):
		return KindOutcomeUnknown
	case errors.Is(err, ErrCommandNotSent):
		return KindNotSent
	case errors.Is(err, context.Canceled):
		return KindCanceled
	case has[*ServerChangedError](err):
		return KindChanged
	}
	if e, ok := errors.AsType[*UnsupportedAPIError](err); ok {
		return unsupportedKind(e.Reason)
	}
	if has[*RedirectRefusedError](err) {
		return KindRedirect
	}
	if has[*GrabError](err) {
		return KindRefused
	}
	if e, ok := errors.AsType[*StatusError](err); ok {
		return statusKind(e)
	}
	switch {
	case has[*DecodeError](err), has[*ResponseTooLargeError](err):
		return KindBadAnswer
	case errors.Is(err, noanswer.Err), errors.Is(err, context.DeadlineExceeded):
		return KindNoAnswer
	}
	return KindUnknown
}

func has[T error](err error) bool {
	_, ok := errors.AsType[T](err)
	return ok
}

func unsupportedKind(r UnsupportedReason) ErrorKind {
	switch r {
	case ReasonNotAPI:
		return KindNotAPI
	case ReasonDamagedAnswer:
		return KindBadAnswer
	}
	return KindUnsupported
}

func statusKind(e *StatusError) ErrorKind {
	code := e.Code
	switch {
	case code == http.StatusUnauthorized:
		return KindUnauthorized
	case code == http.StatusForbidden:
		return KindForbidden
	case code == http.StatusNotFound && e.Attributed:
		return KindNotFound
	case code == http.StatusTooManyRequests:
		return KindRateLimited
	case httpclient.IsRetryableStatus(code):
		return KindTransient
	}
	switch code { // to a command, which follows no redirect
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return KindRedirect
	}
	return KindRefused
}
