package arrapi

import "errors"

var (
	// ErrKey is an API key New does not take. The text around it says why and
	// never repeats it.
	ErrKey = errors.New("the API key")
	// ErrArgument is an argument a call does not take, so nothing was sent.
	// The text around it names the argument and the rule, never the value.
	ErrArgument = errors.New("not a valid argument")
)

// GrabReason is why a server refused a grab.
type GrabReason int

// The reasons a server names itself. The zero GrabReason is any other.
const (
	// GrabNotCached is a release that is not, or no longer, among the results the
	// server keeps for 30 minutes: search again.
	GrabNotCached GrabReason = iota + 1
	// GrabUnmapped is a release the server cannot match to episodes or a movie.
	GrabUnmapped
	// GrabUnavailable is a release the server could not get from the indexer.
	GrabUnavailable
)

func (r GrabReason) String() string {
	switch r {
	case GrabNotCached:
		return "it is not among the server's last search results"
	case GrabUnmapped:
		return "the server cannot match it to the library"
	case GrabUnavailable:
		return "the server could not get it from the indexer"
	}
	return "the server gave no known reason"
}

// GrabError is a grab the server refused, so nothing was grabbed. Any other error of
// a grab that is neither [ErrArgument] nor rest.ErrNotSent leaves that open: the
// release may have been grabbed. Look for it in the queue or the history before
// another try.
type GrabError struct {
	Err    error // the refusal: a *rest.RefusedError
	Reason GrabReason
}

func (e *GrabError) Error() string {
	return "the grab was refused, " + e.Reason.String() + ": " + e.Err.Error()
}

// Unwrap gives Err.
func (e *GrabError) Unwrap() error { return e.Err }
