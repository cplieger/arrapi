package transport

import (
	"net/http"
	"time"

	"github.com/cplieger/go/httpclient/v2"
)

// Call is what a request asks for, which decides what its answer may mean.
type Call int

// The calls arrapi sends.
const (
	CallProbe    Call = iota + 1 // a detection GET
	CallRead                     // a list or query GET
	CallReadByID                 // a GET of one resource by id: its attributed 404 means absent
	CallMutation                 // a command POST, sent once
	CallSearch                   // a GET sent once whose 200 is decoded: an interactive search, which queries the server's indexers each time
)

// End is how one attempt ended, as endAttempt selected it.
type End struct {
	Header    http.Header // EndAnswer: the answer's header
	Kind      endKind
	Code      int  // EndAnswer: the answer's status
	Transient bool // EndTransport: fail's transient verdict on the attempt's error; false for a refused redirect
	HopFailed bool // EndTransport: a header-less 301, 302, 303, 307 or 308 whose hop failed marked the detection stale; never set for an unanchored probe
	Unsent    bool // EndNotSent, EndTransport: true proves no request byte of the attempt was written
}

// endKind is the kind of an attempt's terminal outcome. Callers name its values,
// never the type.
type endKind int

// The kinds of terminal outcome.
const (
	EndAnswer    endKind = iota + 1 // an answer, a redirect net/http discarded after a malformed Location included
	EndNotSent                      // the send check refused the attempt or one of its hops
	EndTransport                    // a transport error, a refused redirect included
)

// Verdict is what an attempt's outcome means for its call.
type Verdict uint8

// The verdicts.
const (
	VerdictAccept       Verdict = iota + 1 // a success: decode it; for a mutation, the command's success
	VerdictStatus                          // not a success, from the server sent to (or before the run anchored): its *arrapi.StatusError
	VerdictUnidentified                    // not a success and without the header: its *arrapi.StatusError
	VerdictAbsent                          // a 404 to a by-id read from the server it was sent to: the item is gone
	VerdictChanged                         // another server version answered: *arrapi.ServerChangedError
	VerdictNoHeader                        // *arrapi.UnsupportedAPIError{Reason: ReasonNoVersionHeader}
	VerdictUnconfirmed                     // a command's 2xx it cannot attribute: wraps ErrCommandOutcomeUnknown
	VerdictRefused                         // not sent: the send check's *arrapi.ServerChangedError
	VerdictTransport                       // a transport error, made safe
)

// Next is the attempt loop's step after one attempt, before the call's budget applies.
type Next uint8

// The steps.
const (
	NextDone  Next = iota + 1 // return the attempt's result
	NextRetry                 // send again on the same detection
	NextFresh                 // the detection is stale: move, or retry under the self mark, as the loop's budget table says; reads only
)

// Result is one attempt's outcome. Err is the public error: nil on Accept and Absent,
// except an accepted body over its cap or one that does not decode; a body that fails
// to read ends as VerdictTransport. Sent is what the call's retry budget charges, and
// is no proof that a request byte was written: End.Unsent is that proof. Status,
// RetryAfter, Cause and CutJSON are read from the answer as sent or from the error as
// fail or endAttempt reduce it, before Err is presented, which can drop them: the
// attempt loop, detection and the observer read them here.
type Result struct {
	Err        error
	Path       string        // the attempt's path as its errors carry it
	SelfMark   uint64        // the epoch the attempt's own header-less answer stored at its admitted epoch; 0 otherwise
	Status     int           // the status of the failure answer the attempt ended on, the one inside a version change included; 0 otherwise
	RetryAfter time.Duration // the wait the attempt asked for, clamped to [0, httpclient.RetryAfterCap]: a failure answer's Retry-After, or the RetryAfterHint of a transport, body-read or redirect-refusal error reduced by httpclient.LogSafeError; 0 when none
	Verdict    Verdict
	Next       Next
	Cause      httpclient.Cause // httpclient.CauseOf of the attempt's transport, body-read or redirect-refusal error reduced by httpclient.LogSafeError; CauseUnknown otherwise
	Sent       bool             // the call's retry budget charges this attempt; false when arrapi refused it before, or could not build its request
	CutJSON    bool             // an accepted answer whose media type, as sent, is JSON and whose JSON, as sent, does not parse
}

// Decide judges how one attempt ended, as transport selected it (an answer net/http
// returned or discarded after a malformed Location, a refused send, a transport error),
// against the Identity the request was sent on, before arrapi reads any body. An answer
// from another server version is never decoded. A success without the header is decoded
// only as a detection probe, whose status answer must still carry it; as data it is
// never decoded, and as a command's answer it is never success. So a Sonarr 5 answer to
// a request sent on a Sonarr 4 detection never becomes data.
func Decide(sent Identity, call Call, e End) (Verdict, Next) {
	read := call == CallRead || call == CallReadByID
	switch e.Kind {
	case EndNotSent:
		if read {
			return VerdictRefused, NextFresh
		}
		return VerdictRefused, NextDone
	case EndTransport:
		return VerdictTransport, decideTransport(call, read, e)
	case EndAnswer:
		return decideAnswer(sent, call, read, e)
	}
	return VerdictTransport, NextDone
}

func decideTransport(call Call, read bool, e End) Next {
	switch {
	case !e.Transient || sentOnce(call):
		return NextDone
	case e.HopFailed && read:
		return NextFresh
	case e.HopFailed:
		return NextDone
	}
	return NextRetry
}

func decideAnswer(sent Identity, call Call, read bool, e End) (Verdict, Next) {
	v, _, wellFormed := ParseAppVersion(e.Header)
	unanchoredProbe := call == CallProbe && sent.AppVersion == ""
	success := isSuccess(call, e.Code)
	transient := httpclient.IsRetryableStatus(e.Code)
	switch {
	case !wellFormed:
		return decideHeaderless(call, read, unanchoredProbe, success, transient)
	case v == sent.AppVersion || unanchoredProbe:
		return decideAttributed(call, success, transient, e.Code)
	case read:
		return VerdictChanged, NextFresh
	case call == CallMutation && success:
		return VerdictUnconfirmed, NextDone
	}
	return VerdictChanged, NextDone
}

// decideAttributed is rows 1 to 3: the answer carries the sent header.
func decideAttributed(call Call, success, transient bool, code int) (Verdict, Next) {
	switch {
	case success:
		return VerdictAccept, NextDone
	case call == CallReadByID && code == http.StatusNotFound:
		return VerdictAbsent, NextDone
	}
	return VerdictStatus, retryWhen(transient && !sentOnce(call))
}

func sentOnce(call Call) bool { return call == CallMutation || call == CallSearch }

// decideHeaderless is rows 4 to 7: the answer carries no well-formed header.
// Sonarr 4, and Sonarr 5 before 5.0.0.2701, send exception-built errors without
// X-Application-Version (Sonarr#9161), and proxies can strip it, so this arm is permanent.
func decideHeaderless(call Call, read, unanchoredProbe, success, transient bool) (Verdict, Next) {
	switch {
	case success && call == CallProbe:
		return VerdictAccept, NextDone
	case success && call == CallMutation:
		return VerdictUnconfirmed, NextDone
	case success:
		return VerdictNoHeader, NextDone
	case unanchoredProbe:
		return VerdictStatus, retryWhen(transient)
	case read && transient:
		return VerdictUnidentified, NextFresh
	}
	return VerdictUnidentified, NextDone
}

func retryWhen(retry bool) Next {
	if retry {
		return NextRetry
	}
	return NextDone
}
